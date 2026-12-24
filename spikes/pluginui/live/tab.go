package live

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// Mode is where a tab's object expressions are computed.
type Mode int

const (
	// ModeEvaluate: the tab evaluates its template on every object change,
	// over the stored object plus the plugin's output, which the object
	// watch carries as the one cell `cel:plugins.<key>`.
	ModeEvaluate Mode = iota
	// ModeCells: every object expression is a `cel:` cell id of the object
	// watch, computed by the Projector at ingest; the tab only assembles
	// the view model (rows, chips and interpolated text still evaluate).
	ModeCells
)

// Stats are a tab's update costs.
type Stats struct {
	Updates int
	// Decoding the stored object and the cells, then Evaluate.
	Eval time.Duration
	Max  time.Duration
}

// Tab is a detail tab template following one object through the realtime
// object watch.
type Tab struct {
	T    *tmpl.Compiled
	eng  *Engine
	ref  realtime.ObjectRef
	mode Mode

	plugCell string
	cells    []string
	watch    realtime.ObjectWatch
	release  func()
	cancel   func()
	onChange func()

	mu      sync.Mutex
	view    tmpl.View
	diags   []tmpl.Diag
	version uint64
	ro      bool
	stats   Stats
	closed  bool
}

// OpenTab watches ns/name of the template's GVR. onChange runs after the
// view changed, on an engine goroutine.
func (e *Engine) OpenTab(c *tmpl.Compiled, ns, name string, mode Mode, onChange func()) (*Tab, error) {
	t := &Tab{T: c, eng: e, mode: mode, onChange: onChange,
		ref:      realtime.ObjectRef{Context: e.Context, GVR: c.T.GVR, Namespace: ns, Name: name},
		plugCell: realtime.CELCellID("plugins." + plugin.PluginKey(c.Plugin))}
	ids := []string{t.plugCell}
	if mode == ModeCells {
		for _, expr := range c.ObjectExprs() {
			ids = append(ids, realtime.CELCellID(expr))
		}
	}
	t.cells = ids
	w, release, err := e.Objects.Watch(e.ctx, t.ref, realtime.FidelityFull, ids)
	if err != nil {
		return nil, err
	}
	t.watch, t.release = w, release
	t.cancel = w.Subscribe(func() { t.update(false) })
	t.update(false)
	return t, nil
}

// Refresh re-evaluates against host state (read-only changed).
func (t *Tab) Refresh() { t.update(true) }

func (t *Tab) update(force bool) {
	rec, st := t.watch.Current()
	ro := t.eng.ReadOnly()
	t.mu.Lock()
	if t.closed || (rec != nil && rec.Version == t.version && ro == t.ro && !force) {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	start := time.Now()
	var v tmpl.View
	var diags []tmpl.Diag
	if rec == nil || rec.Object.None() {
		v = tmpl.View{Plugin: t.T.Plugin, Slot: t.T.T.Slot, ID: t.T.T.ID, Label: t.T.T.Label, Error: "pending"}
		if st.State != realtime.StateSyncing && st.State != realtime.StateUnspecified {
			v.Error = fmt.Sprintf("object not available (%v)", st.State)
		}
	} else {
		env := t.env(rec, ro)
		v, diags = t.T.Evaluate(env)
	}
	took := time.Since(start)
	t.mu.Lock()
	if rec != nil {
		t.version = rec.Version
	}
	t.ro = ro
	t.view, t.diags = v, diags
	t.stats.Updates++
	t.stats.Eval += took
	t.stats.Max = max(t.stats.Max, took)
	t.mu.Unlock()
	if t.onChange != nil {
		t.onChange()
	}
}

func (t *Tab) env(rec *realtime.Record, ro bool) *tmpl.Env {
	var obj map[string]any
	_ = json.Unmarshal(rec.Object.JSON(), &obj)
	if obj == nil {
		obj = map[string]any{}
	}
	if c, ok := rec.Cell(t.plugCell); ok {
		if v, ok := cellValue(c); ok && v != nil {
			obj["plugins"] = map[string]any{plugin.PluginKey(t.T.Plugin): v}
		}
	}
	env := &tmpl.Env{Object: obj, Host: tmpl.Host{Cluster: FakeContext, ReadOnly: ro, Now: time.Now(), Plugin: t.T.Plugin, Version: "0.1.0"}}
	if t.mode == ModeCells {
		env.Cells = map[string]any{}
		for _, expr := range t.T.ObjectExprs() {
			if c, ok := rec.Cell(realtime.CELCellID(expr)); ok {
				if v, ok := cellValue(c); ok {
					env.Cells[expr] = v
				}
			}
		}
	}
	return env
}

// cellValue converts a cell to the plain value an expression would have
// produced; ok is false for a state cell (pending, unavailable, error).
func cellValue(c realtime.Cell) (any, bool) {
	switch c.Kind() {
	case realtime.CellNull:
		return nil, true
	case realtime.CellString:
		return c.Str(), true
	case realtime.CellInt:
		return c.Int(), true
	case realtime.CellDouble:
		return c.Double(), true
	case realtime.CellBool:
		return c.Bool(), true
	case realtime.CellTime:
		return c.Time(), true
	case realtime.CellJSON:
		var v any
		if json.Unmarshal(c.JSON(), &v) != nil {
			return nil, false
		}
		return normalize(v), true
	}
	return nil, false
}

// normalize turns JSON numbers that are whole into int64, as CEL would see
// them from the object.
func normalize(v any) any {
	switch t := v.(type) {
	case float64:
		if t == float64(int64(t)) {
			return int64(t)
		}
	case map[string]any:
		for k, x := range t {
			t[k] = normalize(x)
		}
	case []any:
		for i, x := range t {
			t[i] = normalize(x)
		}
	}
	return v
}

// View is the current view model and its diagnostics.
func (t *Tab) View() (tmpl.View, []tmpl.Diag) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.view, t.diags
}

// Stats returns the update costs so far.
func (t *Tab) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stats
}

// Close ends the watch; idempotent.
func (t *Tab) Close() {
	t.mu.Lock()
	closed := t.closed
	t.closed = true
	t.mu.Unlock()
	if !closed {
		t.cancel()
		t.release()
	}
}

// ErrDisabled is what the UI side does with a disabled action: nothing.
var ErrDisabled = errors.New("action disabled")

// Run performs an action of the tab's current view as a frontend would: a
// disabled action does nothing (the button is disabled); a command passes
// its target through the plugin's storage and is invoked through the real
// PluginService.InvokeCommand, which refuses every command in read-only
// mode. It returns once the command is dispatched (InvokeCommand is
// asynchronous); the tab sees the result through the object watch.
func (t *Tab) Run(a tmpl.VAction) error {
	if a.Disabled {
		return fmt.Errorf("%w: %s", ErrDisabled, a.DisabledReason)
	}
	return t.Force(a)
}

// Force skips the UI's disabled check, as a modified or stale client would.
func (t *Tab) Force(a tmpl.VAction) error {
	if a.Kind != "command" {
		return fmt.Errorf("only commands run on the host (%s)", a.Kind)
	}
	target, _ := json.Marshal(map[string]string{"namespace": t.ref.Namespace, "name": t.ref.Name, "now": time.Now().UTC().Format(time.RFC3339)})
	if err := t.eng.Deps.Plugin.SetPluginStorageKey(t.T.Plugin, "renew:target", string(target)); err != nil {
		return err
	}
	return t.eng.Deps.Plugin.InvokeCommand(t.ref.Context, t.T.Plugin, a.Command)
}
