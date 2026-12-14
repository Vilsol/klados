package core

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// Column is one column the table shows, from the kind's descriptor.
type Column struct {
	ID    string
	Title string
	// Width in device-independent pixels; 0 means "share what is left".
	Width int
	Age   bool
}

// Table is one list page's View, as the frontend's ViewListPage uses it:
// the toolkit asks for the rows it can see each frame, and the View sorts
// and filters on the engine side. Safe for concurrent use; onChange runs on
// the engine's goroutines and must only schedule a redraw.
type Table struct {
	eng      *Engine
	gvr      string
	Columns  []Column
	onChange func()

	windows atomic.Int64 // View.Window calls, for the readout

	mu      sync.Mutex
	query   realtime.Query
	search  string
	view    realtime.View
	release func()
	cancel  func()
	gen     uint64
}

// OpenTable opens the View of gvr across all namespaces, in the
// descriptor's default order. Columns are the descriptor's visible ones plus
// extra (hidden ones the spike wants anyway, such as Node).
func (e *Engine) OpenTable(gvr string, onChange func(), extra ...string) *Table {
	t := &Table{eng: e, gvr: gvr, onChange: onChange}
	t.Columns = columnsOf(e.descriptor(gvr), extra)
	t.query = realtime.Query{Scope: realtime.Scope{Context: e.Context, GVR: gvr}}
	t.acquire(t.query)
	return t
}

func (e *Engine) descriptor(gvr string) *resource.Descriptor {
	if d, ok := e.reg.Get(gvr); ok {
		return d
	}
	return nil
}

func columnsOf(d *resource.Descriptor, extra []string) []Column {
	if d == nil {
		return []Column{{ID: "Name", Title: "Name"}, {ID: "Namespace", Title: "Namespace", Width: 150}}
	}
	var out []Column
	for _, c := range d.Columns {
		want := !c.Hidden
		for _, x := range extra {
			want = want || x == c.ColumnID()
		}
		if want {
			out = append(out, Column{ID: c.ColumnID(), Title: c.Name, Width: c.Width, Age: c.RenderType == resource.RenderAge})
		}
	}
	return out
}

// acquire swaps the View for q on a goroutine of its own: the new one is
// acquired before the old one is released, so the Stores stay warm.
func (t *Table) acquire(q realtime.Query) {
	t.mu.Lock()
	t.gen++
	gen := t.gen
	t.mu.Unlock()
	go func() {
		view, release, err := t.eng.Views.Acquire(t.eng.ctx, q)
		if err != nil {
			slox.Warn(t.eng.ctx, "acquiring view", "error", err)
			return
		}
		t.mu.Lock()
		if gen != t.gen {
			t.mu.Unlock()
			release()
			return
		}
		oldRelease, oldCancel := t.release, t.cancel
		t.view, t.release = view, release
		t.cancel = view.Subscribe(t.onChange)
		t.mu.Unlock()
		if oldCancel != nil {
			oldCancel()
			oldRelease()
		}
		t.onChange()
	}()
}

// SetSearch filters by name, as the list page's search box does without
// prefixes (case-insensitive substring, a FilterName term).
func (t *Table) SetSearch(s string) {
	t.mu.Lock()
	if s == t.search {
		t.mu.Unlock()
		return
	}
	t.search = s
	q := t.query
	q.Filter = realtime.Filter{}
	if s = strings.TrimSpace(s); s != "" {
		q.Filter.Terms = []realtime.FilterTerm{{Field: realtime.FilterName, Value: s}}
	}
	t.query = q
	t.mu.Unlock()
	t.acquire(q)
}

// ToggleSort sorts by column id, ascending first, descending on a second
// click on the same column, back to the default order on a third.
func (t *Table) ToggleSort(id string) {
	t.mu.Lock()
	s := t.query.Sort
	switch {
	case s.ColumnID != id:
		s = realtime.Sort{ColumnID: id}
	case !s.Descending:
		s.Descending = true
	default:
		s = realtime.Sort{}
	}
	t.query.Sort = s
	q := t.query
	t.mu.Unlock()
	t.acquire(q)
}

// Sort is the current sort column ("" for the default order) and direction.
func (t *Table) Sort() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.query.Sort.ColumnID, t.query.Sort.Descending
}

func (t *Table) current() realtime.View {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.view
}

// Window returns rows [offset, offset+limit) of the current View; empty
// until the first View is acquired.
func (t *Table) Window(offset, limit int) realtime.WindowResult {
	v := t.current()
	if v == nil {
		return realtime.WindowResult{}
	}
	t.windows.Add(1)
	return v.Window(realtime.WindowRequest{Offset: offset, Limit: limit})
}

// KeyAt returns the identity of row i, for selection by keyboard past the
// rows on screen.
func (t *Table) KeyAt(i int) (realtime.ObjectKey, bool) {
	v := t.current()
	if v == nil || i < 0 {
		return realtime.ObjectKey{}, false
	}
	keys, _, _ := v.Keys(i, 1)
	if len(keys) == 0 {
		return realtime.ObjectKey{}, false
	}
	return keys[0], true
}

// StatusLine is the View's state, total and load progress, for a status bar.
func (t *Table) StatusLine(total int) string {
	v := t.current()
	if v == nil {
		return "opening view…"
	}
	st := v.Status()
	line := fmt.Sprintf("%s · %d rows", StateName(st.State), total)
	if st.Expected > 0 && st.Loaded < st.Expected {
		line += fmt.Sprintf(" · loading %d/%d", st.Loaded, st.Expected)
	}
	if st.Message != "" {
		line += " · " + st.Message
	}
	return line
}

// Live reports whether the View is LIVE with its sort applied.
func (t *Table) Live() bool {
	v := t.current()
	if v == nil || v.Status().State != realtime.StateLive {
		return false
	}
	return !v.Window(realtime.WindowRequest{Limit: 0}).Provisional
}

// Close releases the View.
func (t *Table) Close() {
	t.mu.Lock()
	t.gen++
	release, cancel := t.release, t.cancel
	t.view, t.release, t.cancel = nil, nil, nil
	t.mu.Unlock()
	if cancel != nil {
		cancel()
		release()
	}
}

// StateName is the status bar's word for a SourceState.
func StateName(s realtime.SourceState) string {
	switch s {
	case realtime.StateSyncing:
		return "syncing"
	case realtime.StateLive:
		return "live"
	case realtime.StateRelisting:
		return "relisting"
	case realtime.StatePartial:
		return "partial"
	case realtime.StateForbidden:
		return "forbidden"
	case realtime.StateUnsupported:
		return "unsupported"
	case realtime.StatePolling:
		return "polling"
	case realtime.StateDisconnected:
		return "disconnected"
	case realtime.StateTooLarge:
		return "too large"
	case realtime.StateError:
		return "error"
	case realtime.StateInvalidQuery:
		return "invalid query"
	}
	return "starting"
}

// CellText renders one cell as text. now is passed in so a frame formats
// every age against the same instant.
func CellText(rec *realtime.Record, col Column, now time.Time) string {
	c, ok := rec.Cell(col.ID)
	if !ok {
		return ""
	}
	switch c.Kind() {
	case realtime.CellString:
		return c.Str()
	case realtime.CellInt:
		return strconv.FormatInt(c.Int(), 10)
	case realtime.CellDouble:
		return strconv.FormatFloat(c.Double(), 'f', -1, 64)
	case realtime.CellBool:
		return strconv.FormatBool(c.Bool())
	case realtime.CellTime:
		if col.Age {
			return Age(now.Sub(c.Time()))
		}
		return c.Time().Format(time.RFC3339)
	case realtime.CellJSON:
		// The pod Containers cell: one square per container.
		var sq struct{ Containers []json.RawMessage }
		if json.Unmarshal(c.JSON(), &sq) == nil && len(sq.Containers) > 0 {
			return strings.Repeat("■", len(sq.Containers))
		}
		return string(c.JSON())
	case realtime.CellPending:
		return "…"
	case realtime.CellError:
		return "!"
	}
	return ""
}

// Age formats a duration the way kubectl does, coarsely.
func Age(d time.Duration) string {
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d"
}
