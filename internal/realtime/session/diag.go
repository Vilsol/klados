package session

import (
	"context"
	"strings"
	"time"

	"github.com/Vilsol/slox"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

// Debug logging of a Session (docs/REALTIME_REDESIGN.md, section 21). A
// Session measures nothing unless its Handler's logger emits debug lines;
// views then carry a viewDiag.

// FeatureDebugLog in Welcome.features tells the client that the server logs
// at debug level, so its own diagnostics are worth sending.
const FeatureDebugLog = "debug_log"

// sessionDiag is the Session-wide part. Owned by the Session goroutine.
type sessionDiag struct {
	opened                 time.Time
	dataMsgs, controlMsgs  int
	dataBytes              int64
	viewsOpened            int
	blockedSince           time.Time
	blocked                int
	blockedTotal, blockMax time.Duration
	// Over the whole Session, for rt.session.close.
	stalls         int
	stallTime      time.Duration
	lastCreditLine time.Time
	lastSize       uint64
}

// creditEvery bounds rt.session.credit lines to one per Session per second.
const creditEvery = time.Second

// viewDiag follows one view from OpenView (or UpdateView) to live and close.
type viewDiag struct {
	ctx    context.Context
	opened time.Time
	rev    uint32

	firstWindow, firstRows, live time.Duration
	sentWindow, sentRows, isLive bool

	marks, setWindows, windows, unchanged, rows int
	bytes                                       int64
	reads                                       int
	readTotal, readMax                          time.Duration
	dirtyAt                                     time.Time
	waits                                       int
	waitTotal, waitMax                          time.Duration
	statuses, progress                          int
	lastState                                   realtime.SourceState
}

func (s *session) viewCtx(id uint32) context.Context {
	return slox.With(s.h.ctx, "session", s.id, "view", id)
}

// queryArgs describes a view's query for its open and update lines.
func queryArgs(q *kladosv1.ViewQuery, rev uint32, w *kladosv1.Window) []any {
	terms := make([]string, 0, len(q.GetFilter().GetTerms()))
	for _, t := range q.GetFilter().GetTerms() {
		neg := ""
		if t.GetNegated() {
			neg = "-"
		}
		terms = append(terms, neg+strings.ToLower(strings.TrimPrefix(t.GetField().String(), "FILTER_FIELD_"))+":"+t.GetValue())
	}
	return []any{"rev", rev, "context", q.GetContext(), "gvr", q.GetGvr(), "namespaces", q.GetNamespaces(),
		"field_selector", q.GetFieldSelector(), "sort", q.GetSort().GetColumnId(), "descending", q.GetSort().GetDescending(),
		"terms", terms, "cel", q.GetFilter().GetCel(), "columns", len(q.GetColumnIds()),
		"offset", w.GetOffset(), "limit", w.GetLimit(), "anchored", w.GetAnchorUid() != ""}
}

// started resets the view's timeline for a new query revision.
func (d *viewDiag) started(rev uint32) {
	*d = viewDiag{ctx: d.ctx, opened: time.Now(), rev: rev}
}

func (d *viewDiag) sinceOpen() float64 { return realtime.Ms(time.Since(d.opened)) }

func (d *viewDiag) markDirty(dirty bool) {
	if !dirty {
		d.dirtyAt = time.Now()
	}
}

// totals are the aggregates every summary line of a view carries.
func (d *viewDiag) totals() []any {
	return []any{"marks", d.marks, "set_windows", d.setWindows, "windows", d.windows, "unchanged", d.unchanged, "rows_sent", d.rows,
		"bytes", d.bytes, "reads", d.reads, "read_ms", realtime.Ms(d.readTotal), "read_max_ms", realtime.Ms(d.readMax),
		"waits", d.waits, "wait_ms", realtime.Ms(d.waitTotal), "wait_max_ms", realtime.Ms(d.waitMax),
		"statuses", d.statuses, "progress_statuses", d.progress}
}

// windowRead records one View.Window call.
func (d *viewDiag) windowRead(took time.Duration) {
	d.reads++
	d.readTotal += took
	d.readMax = max(d.readMax, took)
}

// windowSent records a WindowState that went out and logs the first ones.
func (d *viewDiag) windowSent(total, rows, size int, offset int) {
	d.windows++
	d.rows += rows
	d.bytes += int64(size)
	if !d.dirtyAt.IsZero() {
		w := time.Since(d.dirtyAt)
		d.waits++
		d.waitTotal += w
		d.waitMax = max(d.waitMax, w)
		d.dirtyAt = time.Time{}
	}
	if !d.sentWindow {
		d.sentWindow = true
		d.firstWindow = time.Since(d.opened)
		slox.Debug(d.ctx, "rt.session.view.first_window", "rev", d.rev, "total", total, "rows", rows, "offset", offset,
			"bytes", size, "state", realtime.StateName(d.lastState), "since_open_ms", realtime.Ms(d.firstWindow))
	}
	if !d.sentRows && total > 0 {
		d.sentRows = true
		d.firstRows = time.Since(d.opened)
		slox.Debug(d.ctx, "rt.session.view.first_rows", "rev", d.rev, "total", total, "rows", rows, "offset", offset,
			"state", realtime.StateName(d.lastState), "since_open_ms", realtime.Ms(d.firstRows))
	}
}

// statusQueued logs one ViewStatus and the view's first LIVE.
func (d *viewDiag) statusQueued(st realtime.Status, progressOnly bool) {
	d.statuses++
	if progressOnly {
		d.progress++
	}
	d.lastState = st.State
	slox.Debug(d.ctx, "rt.session.view.status", "rev", d.rev, "state", realtime.StateName(st.State), "message", st.Message,
		"synced", st.Synced, "details_pending", st.Details.Pending, "details_loaded", st.Details.Loaded,
		"details_on_demand", st.Details.OnDemand, "details_state", realtime.StateName(st.Details.State),
		"progress_only", progressOnly, "since_open_ms", d.sinceOpen())
	if !d.isLive && (st.State == realtime.StateLive || st.State == realtime.StatePartial || st.State == realtime.StatePolling) {
		d.isLive = true
		d.live = time.Since(d.opened)
		args := append([]any{"rev", d.rev, "state", realtime.StateName(st.State), "since_open_ms", realtime.Ms(d.live),
			"first_window_ms", msOrNil(d.sentWindow, d.firstWindow), "first_rows_ms", msOrNil(d.sentRows, d.firstRows)}, d.totals()...)
		slox.Debug(d.ctx, "rt.session.view.live", args...)
	}
}

// msOrNil is -1 for a milestone not reached.
func msOrNil(reached bool, d time.Duration) float64 {
	if !reached {
		return -1
	}
	return realtime.Ms(d)
}

func (d *viewDiag) closed(reason string) {
	args := append([]any{"rev", d.rev, "reason", reason, "open_ms", d.sinceOpen(), "live", d.isLive,
		"first_window_ms", msOrNil(d.sentWindow, d.firstWindow), "first_rows_ms", msOrNil(d.sentRows, d.firstRows),
		"live_ms", msOrNil(d.isLive, d.live)}, d.totals()...)
	slox.Debug(d.ctx, "rt.session.view.close", args...)
}

// flushBlocked tracks how long data waited for the client's acks, from the
// first flush the credit stopped to the next one that was not stopped.
func (s *session) flushBlocked(blocked bool) {
	d := s.d
	now := time.Now()
	switch {
	case blocked && d.blockedSince.IsZero():
		d.blockedSince = now
		d.blocked++
		d.stalls++
	case !blocked && !d.blockedSince.IsZero():
		w := now.Sub(d.blockedSince)
		d.blockedTotal += w
		d.stallTime += w
		d.blockMax = max(d.blockMax, w)
		d.blockedSince = time.Time{}
	}
	if d.blocked > 0 && now.Sub(d.lastCreditLine) >= creditEvery && d.blockedSince.IsZero() {
		slox.Debug(s.h.ctx, "rt.session.credit", "session", s.id, "stalls", d.blocked, "stall_ms", realtime.Ms(d.blockedTotal),
			"stall_max_ms", realtime.Ms(d.blockMax), "in_flight_bytes", s.inBytes, "credit", s.credit)
		d.blocked, d.blockedTotal, d.blockMax, d.lastCreditLine = 0, 0, 0, now
	}
}
