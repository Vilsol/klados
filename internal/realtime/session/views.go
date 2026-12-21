package session

import (
	"maps"
	"math"
	"slices"
	"time"

	"github.com/Vilsol/slox"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

type window struct {
	offset, limit int
	anchorUID     string
	anchorPos     int
}

// heldRow is a row as it was last sent: its Record, and the newest column
// set then.
type heldRow struct {
	uid     string
	version uint64
	cols    *realtime.ColumnSet
}

// viewSub is one OpenView of this Session: the Session-side window, row ids
// and the client's row cache, over a shared realtime.View.
type viewSub struct {
	id      uint32
	rev     uint32
	columns []string
	view    realtime.View
	release func()
	cancel  func()
	win     window
	dirty   bool

	// The client's row cache, as of the last WindowState sent.
	cacheRev uint32
	nextRow  uint32
	rowOf    map[string]uint32
	held     map[uint32]heldRow

	// The last WindowState sent.
	sentAny    bool
	lastIDs    []uint32
	lastUIDs   []string
	lastOffset int
	lastTotal  int
	lastAnchor uint32
	// Whether that state's order was provisional.
	lastProvisional bool

	statusSent    bool
	statusAt      time.Time
	statusRev     uint32
	lastStatus    realtime.Status
	statusPending bool

	// Debug logging only; nil otherwise.
	diag *viewDiag
}

// progressInterval bounds ViewStatus updates that only change synced, which
// cost no credit and would otherwise reach a hidden window every tick.
const progressInterval = time.Second

// maxRowID leaves headroom below the uint32 limit; a view that reaches it
// (weeks of heavy churn) is closed and the client reopens it.
var maxRowID uint64 = math.MaxUint32 - 1<<16

var errNoViews = realtime.Errorf(realtime.CodeUnimplemented, "views are not available")

func (s *session) openView(m *kladosv1.OpenView) {
	id := m.GetViewId()
	if s.views[id] != nil {
		s.closeView(id)
		s.subError(kladosv1.SubKind_SUB_KIND_VIEW, id, realtime.Errorf(realtime.CodeAlreadyExists, "view %d is already open", id))
		return
	}
	if len(s.views) >= s.cfg.Limits.MaxViews {
		s.subError(kladosv1.SubKind_SUB_KIND_VIEW, id, realtime.Errorf(realtime.CodeResourceExhausted, "at most %d views per window", s.cfg.Limits.MaxViews))
		return
	}
	v := &viewSub{id: id, rowOf: map[string]uint32{}, held: map[uint32]heldRow{}}
	var t time.Time
	if s.d != nil {
		s.d.viewsOpened++
		v.diag = &viewDiag{ctx: s.viewCtx(id)}
		v.diag.started(m.GetQueryRev())
		t = time.Now()
	}
	if err := s.bindView(v, m.GetQuery(), m.GetQueryRev()); err != nil {
		if v.diag != nil {
			slox.Debug(v.diag.ctx, "rt.session.view.refused", "error", err)
		}
		s.subError(kladosv1.SubKind_SUB_KIND_VIEW, id, err)
		return
	}
	v.win = s.toWindow(m.GetWindow())
	s.views[id] = v
	if v.diag != nil {
		args := append(queryArgs(m.GetQuery(), m.GetQueryRev(), m.GetWindow()), "acquire_ms", realtime.Ms(time.Since(t)))
		slox.Debug(v.diag.ctx, "rt.session.view.open", args...)
	}
}

func (s *session) bindView(v *viewSub, q *kladosv1.ViewQuery, rev uint32) error {
	if s.h.backend.Views == nil {
		return errNoViews
	}
	ctx := s.ctx
	if v.diag != nil {
		ctx = slox.With(s.ctx, "session", s.id, "view", v.id)
	}
	view, release, err := s.h.backend.Views.Acquire(ctx, toQuery(q))
	if err != nil {
		return err
	}
	if v.release != nil {
		v.cancel()
		v.release()
	}
	v.view, v.release = view, release
	v.cancel = view.Subscribe(s.notes.mark(s.notes.views, v.id))
	v.rev = rev
	v.columns = slices.Clone(q.GetColumnIds())
	v.dirty = true
	v.statusPending = true
	return nil
}

func (s *session) updateView(m *kladosv1.UpdateView) {
	id := m.GetViewId()
	v := s.views[id]
	if v == nil {
		s.subError(kladosv1.SubKind_SUB_KIND_VIEW, id, realtime.Errorf(realtime.CodeNotFound, "view %d is not open", id))
		return
	}
	var err error
	var t time.Time
	prev := v.rev
	if v.diag != nil {
		t = time.Now()
	}
	if m.GetQueryRev() <= v.rev {
		err = realtime.Errorf(realtime.CodeInvalidArgument, "query_rev %d does not increase on %d", m.GetQueryRev(), v.rev)
	} else {
		err = s.bindView(v, m.GetQuery(), m.GetQueryRev())
	}
	if v.diag != nil && err == nil {
		v.diag.started(m.GetQueryRev())
		args := append(queryArgs(m.GetQuery(), m.GetQueryRev(), m.GetWindow()), "prev_rev", prev, "acquire_ms", realtime.Ms(time.Since(t)))
		slox.Debug(v.diag.ctx, "rt.session.view.update", args...)
	}
	if err != nil {
		s.closeView(id)
		s.subError(kladosv1.SubKind_SUB_KIND_VIEW, id, err)
		return
	}
	s.endViewRequests(id, realtime.Errorf(realtime.CodeFailedPrecondition, "view %d changed query", id))
	if m.GetWindow() != nil {
		v.win = s.toWindow(m.GetWindow())
	} else {
		v.win.anchorUID = ""
	}
}

func (s *session) setWindow(m *kladosv1.SetWindow) {
	v := s.views[m.GetViewId()]
	if v == nil {
		s.subError(kladosv1.SubKind_SUB_KIND_VIEW, m.GetViewId(), realtime.Errorf(realtime.CodeNotFound, "view %d is not open", m.GetViewId()))
		return
	}
	v.win = s.toWindow(m.GetWindow())
	if v.diag != nil {
		v.diag.setWindows++
		v.diag.markDirty(v.dirty)
	}
	v.dirty = true
}

func (s *session) closeView(id uint32) {
	v := s.views[id]
	if v == nil {
		return
	}
	if v.diag != nil {
		v.diag.closed("close")
	}
	delete(s.views, id)
	v.cancel()
	v.release()
	s.endViewRequests(id, nil)
}

func (s *session) toWindow(w *kladosv1.Window) window {
	limit := min(int(w.GetLimit()), s.cfg.Limits.MaxWindowRows)
	out := window{offset: int(w.GetOffset()), limit: limit}
	if w.GetAnchorUid() != "" && limit > 0 {
		out.anchorUID = w.GetAnchorUid()
		out.anchorPos = min(max(int(w.GetAnchorIndex())-out.offset, 0), limit-1)
	}
	return out
}

// vouchesForRows reports whether a status tells the client its rows are
// complete. Such a status goes out only after a WindowState computed after
// it was read (proto ViewStatus), never ahead of the rows that made it true.
func vouchesForRows(s realtime.SourceState) bool {
	return s == realtime.StateLive || s == realtime.StatePartial || s == realtime.StatePolling
}

// waitsForRows reports whether st may go out only after a WindowState
// computed after it was read: it vouches for the rows, or it ends the
// details the client last got (proto ViewStatus, details_pending), so the
// chip never says done over cells still pending.
func (v *viewSub) waitsForRows(st realtime.Status) bool {
	return vouchesForRows(st.State) || (v.statusSent && v.lastStatus.Details.Pending > 0 && st.Details.Pending == 0)
}

func (s *session) queueStatuses() {
	for _, id := range slices.Sorted(maps.Keys(s.views)) {
		v := s.views[id]
		st := v.view.Status()
		if !v.statusDue(st) {
			continue
		}
		if v.waitsForRows(st) {
			// sendWindow reads it again before the window and queues it after.
			v.dirty = true
			continue
		}
		s.queueStatus(v, st)
	}
}

// stateChanged reports whether st differs from last in more than progress:
// state, message, details on demand or trouble, or details starting or
// ending.
func stateChanged(st, last realtime.Status) bool {
	d, l := st.Details, last.Details
	return st.State != last.State || st.Message != last.Message || d.OnDemand != l.OnDemand || d.State != l.State ||
		d.Message != l.Message || (d.Pending == 0) != (l.Pending == 0)
}

// statusDue reports whether st differs from what the client last got:
// state or message at once, progress alone once per progressInterval.
func (v *viewSub) statusDue(st realtime.Status) bool {
	last := v.lastStatus
	changed := !v.statusSent || v.statusRev != v.rev || stateChanged(st, last)
	progress := (st.Synced != last.Synced || st.Loaded != last.Loaded || st.Expected != last.Expected ||
		st.Details.Pending != last.Details.Pending || st.Details.Loaded != last.Details.Loaded) &&
		time.Since(v.statusAt) >= progressInterval
	return changed || progress || v.statusPending
}

func (s *session) queueStatus(v *viewSub, st realtime.Status) {
	if v.diag != nil {
		v.diag.statusQueued(st, v.statusSent && v.statusRev == v.rev && !stateChanged(st, v.lastStatus) && !v.statusPending)
	}
	v.statusPending = false
	v.statusSent, v.statusRev, v.lastStatus, v.statusAt = true, v.rev, st, time.Now()
	s.control = append(s.control, &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_ViewStatus{ViewStatus: &kladosv1.ViewStatus{
		ViewId:          v.id,
		QueryRev:        v.rev,
		State:           kladosv1.SourceState(st.State),
		Message:         st.Message,
		Synced:          uint32(st.Synced),
		Since:           toTimestamp(st.Since),
		Loaded:          clampCount(st.Loaded),
		Expected:        clampCount(st.Expected),
		DetailsPending:  clampCount(st.Details.Pending),
		DetailsLoaded:   clampCount(st.Details.Loaded),
		DetailsOnDemand: st.Details.OnDemand,
		DetailsState:    kladosv1.SourceState(st.Details.State),
		DetailsMessage:  st.Details.Message,
	}}})
}

// loadDetails is the "Load details" button: demand for the view's Stores.
func (s *session) loadDetails(id uint32) {
	v := s.views[id]
	if v == nil {
		return
	}
	slox.Debug(s.h.ctx, "rt.view.upgrade", "reason", "button", "session", s.id, "view", id)
	v.view.Upgrade()
}

func clampCount(n int64) uint32 { return uint32(min(max(n, 0), math.MaxUint32)) }

// flushViews sends a WindowState for every dirty view whose visible state
// changed. blocked is true when the credit ran out.
func (s *session) flushViews() (blocked bool, err error) {
	ids := slices.Sorted(maps.Keys(s.views))
	start, _ := slices.BinarySearch(ids, s.viewCursor+1)
	for i := range ids {
		v := s.views[ids[(start+i)%len(ids)]]
		if !v.dirty {
			continue
		}
		sent, err := s.sendWindow(v)
		if err != nil {
			return false, err
		}
		if !sent {
			return true, nil
		}
		s.viewCursor = v.id
	}
	return false, nil
}

func (v *viewSub) anchors() []realtime.Anchor {
	if v.win.anchorUID == "" {
		return nil
	}
	out := []realtime.Anchor{{UID: v.win.anchorUID, Pos: v.win.anchorPos}}
	at := slices.Index(v.lastUIDs, v.win.anchorUID)
	if at < 0 {
		return out
	}
	for d := 1; at+d < len(v.lastUIDs) || at-d >= 0; d++ {
		for _, j := range []int{at + d, at - d} {
			if j >= 0 && j < len(v.lastUIDs) {
				out = append(out, realtime.Anchor{UID: v.lastUIDs[j], Pos: v.win.anchorPos + j - at})
			}
		}
	}
	return out
}

// sendWindow computes v's window and sends it when something visible
// changed. sent is false only when the credit did not allow it; v stays
// dirty then.
func (s *session) sendWindow(v *viewSub) (sent bool, err error) {
	var t time.Time
	if v.diag != nil {
		t = time.Now()
	}
	// Read before the window, so the window is at least as new as a status
	// that vouches for its rows; queued after it is sent.
	st := v.view.Status()
	res := v.view.Window(realtime.WindowRequest{Offset: v.win.offset, Limit: v.win.limit, Anchors: v.anchors()})
	if v.diag != nil {
		v.diag.windowRead(time.Since(t))
	}
	reset := !v.sentAny || v.cacheRev != v.rev
	if uint64(v.nextRow)+uint64(len(res.Records)) > maxRowID {
		s.closeView(v.id)
		s.subError(kladosv1.SubKind_SUB_KIND_VIEW, v.id, realtime.Errorf(realtime.CodeResourceExhausted, "view %d used up its row ids; reopen it", v.id))
		return true, nil
	}

	nextRow := v.nextRow
	ids := make([]uint32, len(res.Records))
	uids := make([]string, len(res.Records))
	var rows []*kladosv1.Row
	var anchorRow uint32
	// The newest set each of rows is sent by.
	var sets []*realtime.ColumnSet
	for i, rec := range res.Records {
		id, ok := v.rowOf[rec.UID]
		if !ok || reset {
			nextRow++
			id = nextRow
		}
		ids[i], uids[i] = id, rec.UID
		latest := rec.Columns.Latest()
		if h, ok := v.held[id]; reset || !ok || h.version != rec.Version || outdated(rec, h.cols, latest, v.columns) {
			rows = append(rows, toRow(id, rec, latest, v.columns))
			sets = append(sets, latest)
		}
		if rec.UID == res.AnchorUID {
			anchorRow = id
		}
	}
	var forget []uint32
	if !reset {
		inWindow := make(map[uint32]struct{}, len(ids))
		for _, id := range ids {
			inWindow[id] = struct{}{}
		}
		for _, id := range slices.Sorted(maps.Keys(v.held)) {
			if _, ok := inWindow[id]; !ok {
				forget = append(forget, id)
			}
		}
		if len(rows) == 0 && len(forget) == 0 && res.Total == v.lastTotal && res.Offset == v.lastOffset &&
			anchorRow == v.lastAnchor && res.Provisional == v.lastProvisional && slices.Equal(ids, v.lastIDs) {
			v.dirty = false
			if v.diag != nil {
				v.diag.unchanged++
				v.diag.dirtyAt = time.Time{}
			}
			s.queueRowStatus(v, st)
			return true, nil
		}
	}

	sent, err = s.sendData(&kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_WindowState{WindowState: &kladosv1.WindowState{
		ViewId:       v.id,
		QueryRev:     v.rev,
		ViewVersion:  res.Version,
		Total:        uint32(res.Total),
		Offset:       uint32(res.Offset),
		RowIds:       ids,
		Rows:         rows,
		ForgetRowIds:     forget,
		AnchorRowId:      anchorRow,
		ProvisionalOrder: res.Provisional,
	}}})
	if !sent || err != nil {
		return sent, err
	}
	s.queueRowStatus(v, st)

	v.dirty = false
	if v.diag != nil {
		v.diag.windowSent(res.Total, len(rows), int(s.d.lastSize), res.Offset)
	}
	v.nextRow = nextRow
	v.cacheRev = v.rev
	v.sentAny = true
	clear(v.rowOf)
	for i, rec := range res.Records {
		v.rowOf[rec.UID] = ids[i]
	}
	if reset {
		clear(v.held)
	}
	for _, id := range forget {
		delete(v.held, id)
	}
	for i, row := range rows {
		v.held[row.GetRowId()] = heldRow{uid: row.GetUid(), version: row.GetVersion(), cols: sets[i]}
	}
	v.lastIDs, v.lastUIDs, v.lastOffset, v.lastTotal, v.lastAnchor = ids, uids, res.Offset, res.Total, anchorRow
	v.lastProvisional = res.Provisional
	v.win.offset = res.Offset
	if res.AnchorUID != "" {
		v.win.anchorUID = res.AnchorUID
		v.win.anchorPos = slices.Index(uids, res.AnchorUID)
	}
	return true, nil
}

// queueRowStatus queues st, read before the window just handled, when it is
// a status that waited for its rows. It goes out after the data of this
// flush.
func (s *session) queueRowStatus(v *viewSub, st realtime.Status) {
	if v.waitsForRows(st) && v.statusDue(st) {
		s.queueStatus(v, st)
	}
}
