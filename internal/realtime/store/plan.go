package store

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

// Load plans inside one Store (realtime package comment, "Load plans";
// docs/REALTIME_REDESIGN.md, section 22.4).
//
// A Store with one step and no first sweep (every Store without a plan) runs
// in single mode: byUID is that step's entries and nothing below costs
// anything. Otherwise (multi mode) every step keeps its own entries, and
// settle derives the visible Record of a UID from them with realtime.Visible.
// All of it runs in the committer, under mu.

// step is one step of a Store's plan.
type step struct {
	seq     uint64
	role    realtime.StepRole
	spec    realtime.LoadStep
	partial *realtime.Partial
	// "first", "0", "1", ... for the debug log.
	name string
	ctx  context.Context

	// Guarded by the Store's mu; written by the committer. entries is nil in
	// single mode.
	entries   map[string]*realtime.Record
	status    realtime.Status
	last      realtime.Status
	started   bool
	watermark uint64
	// Entries projected before the state outside their object last changed
	// (backfill.go); nil or empty almost always.
	redo map[string]struct{}

	// Set by the committer when the step stops (retired, restarted): its
	// Sink drops further calls and its queued jobs are ignored.
	dead atomic.Bool
	// A snapshot of the step is open: set by its Sink's BeginReplace, before
	// the snapshot's objects are queued, cleared by its EndReplace in the
	// committer, or when the step reports that its list failed.
	listing atomic.Bool
	// The run whose Sink may write; bumped by every run.
	gen atomic.Uint64
	// The run whose snapshot brings back the objects the backfill needs
	// (Store.relist), or any later one; 0 when it waits for none.
	relistFrom atomic.Uint64

	// Guarded by the Store's runMu.
	cancel context.CancelFunc
	done   chan struct{}
	src    bool

	// Debug logging only.
	load *loadDiag
}

func (s *step) advance(rv string) {
	if v, err := strconv.ParseUint(rv, 10, 64); err == nil && v > s.watermark {
		s.watermark = v
	}
}

func fidelityLabel(f realtime.Fidelity) string {
	if f == realtime.FidelityMetadata {
		return "metadata"
	}
	return "full"
}

func (st *Store) newStep(role realtime.StepRole, spec realtime.LoadStep, name string, multi bool) *step {
	st.nextSeq++
	s := &step{seq: st.nextSeq, role: role, spec: spec, partial: realtime.PartialFor(spec, role == realtime.RoleFirst), name: name,
		status: realtime.Status{State: realtime.StateSyncing}}
	s.ctx = slox.With(st.ctx, "step", name, "fidelity", fidelityLabel(spec.Fidelity))
	if multi {
		s.entries = map[string]*realtime.Record{}
	}
	if st.d != nil {
		s.load = &loadDiag{}
	}
	return s
}

// planFor is the validated plan a Store of key starts with.
func (s *Stores) planFor(st *Store) realtime.LoadPlan {
	if st.key.FieldSelector != "" || s.cfg.Plans == nil {
		return realtime.DefaultPlan()
	}
	p := s.cfg.Plans.Plan(st.key.Context, st.key.GVR)
	if err := realtime.ValidatePlan(p); err != nil {
		if st.invalidPlanLogged.CompareAndSwap(false, true) {
			slox.Warn(st.ctx, "realtime store: invalid load plan, loading by the default plan", "key", st.key, "error", err)
		}
		return realtime.DefaultPlan()
	}
	return p
}

// planChanged applies "Plan changes" of the realtime package comment for
// Stores of contextName ("" for every context).
func (s *Stores) planChanged(contextName string) {
	for _, st := range s.storesOf(func(k realtime.SourceKey) bool {
		return k.FieldSelector == "" && (contextName == "" || k.Context == contextName)
	}) {
		plan := s.planFor(st)
		st.barrier(func(t *tx) { t.planChanged(plan) })
	}
}

func (t *tx) planChanged(plan realtime.LoadPlan) {
	st := t.st
	if !st.begun {
		// start asks for the plan itself.
		return
	}
	if st.fellBack {
		plan = realtime.DefaultPlan()
	}
	if !slicesEqualSteps(plan.Steps, st.plan.Steps) {
		if st.refused.Load() {
			// Refused by the budget: the retry starts by the new plan.
			st.plan = plan
			return
		}
		t.restart(plan, "steps_changed")
		return
	}
	if st.waitsForDemand() && (plan.First == nil || plan.FullSweep == realtime.FullSweepAlways) {
		st.demanded.Store(true)
		t.advance()
		t.refresh(false)
	}
}

func slicesEqualSteps(a, b []realtime.LoadStep) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

// begin sets up plan's steps and starts what may start.
func (t *tx) begin(plan realtime.LoadPlan, reason string) {
	st := t.st
	st.plan = plan
	st.multi = plan.First != nil || len(plan.Steps) > 1
	st.first, st.steps, st.frozen = nil, nil, nil
	if plan.First != nil {
		st.first = st.newStep(realtime.RoleFirst, *plan.First, "first", true)
	}
	for i, spec := range plan.Steps {
		st.steps = append(st.steps, st.newStep(realtime.RoleStep, spec, strconv.Itoa(i), st.multi))
	}
	if st.multi {
		st.tombs = map[string]tombstone{}
	}
	st.firstLoaded, st.autoDecided, st.autoOnDemand, st.singleRefused = false, false, false, false
	st.held = 0
	st.retireDropped, st.retireKept, st.retireExpired = 0, 0, 0
	if d := st.d; d != nil {
		steps := make([]string, len(plan.Steps))
		for i, s := range plan.Steps {
			steps[i] = fidelityLabel(s.Fidelity) + ":" + s.FieldSelector
		}
		first, onDemand := plan.First != nil, plan.FullSweep != realtime.FullSweepAlways
		t.after = append(t.after, func() {
			slox.Debug(d.ctx, "rt.store.plan", "store", d.store, "first", first, "steps", steps, "on_demand", onDemand, "reason", reason)
		})
	}
	t.advance()
	t.refresh(false)
}

// restart stops every step, drops every entry and tombstone in one commit,
// and begins plan, SYNCING (package comment, "Restart"). Only the demand
// survives.
func (t *tx) restart(plan realtime.LoadPlan, reason string) {
	st := t.st
	t.clear()
	st.rowsOnly.Store(st.parent.cfg.RowsOnly)
	t.setStatus(realtime.Status{State: realtime.StateSyncing})
	t.begin(plan, reason)
}

// clear stops every step and drops every entry, tombstone and Record.
func (t *tx) clear() {
	st := t.st
	for _, s := range st.allSteps() {
		st.stopStep(s)
		for _, rec := range s.entries {
			t.account(rec, nil)
		}
	}
	if st.frozenTimer != nil {
		st.frozenTimer.Stop()
		st.frozenTimer = nil
	}
	if st.tombTimer != nil {
		st.tombTimer.Stop()
		st.tombTimer = nil
	}
	for _, rec := range st.byUID {
		if !st.multi {
			t.account(rec, nil)
		}
		t.publish(rec, nil)
	}
	clear(st.byUID)
	clear(st.byName)
	clear(st.lacks)
	st.tombs = nil
	st.first, st.steps, st.frozen = nil, nil, nil
	st.held = 0
}

// fallBack restarts by DefaultPlan for good (a refused step, an unparsable
// resourceVersion).
func (t *tx) fallBack(reason string) {
	t.st.fellBack = true
	t.restart(realtime.DefaultPlan(), reason)
}

func (st *Store) allSteps() []*step {
	out := make([]*step, 0, len(st.steps)+2)
	if st.first != nil {
		out = append(out, st.first)
	}
	out = append(out, st.steps...)
	if st.frozen != nil {
		out = append(out, st.frozen)
	}
	return out
}

// waitsForDemand reports whether the full steps wait for Upgrade.
func (st *Store) waitsForDemand() bool {
	if st.first == nil || st.demanded.Load() {
		return false
	}
	switch st.plan.FullSweep {
	case realtime.FullSweepOnDemand:
		return true
	case realtime.FullSweepAuto:
		return st.autoDecided && st.autoOnDemand
	}
	return false
}

func loaded(s realtime.SourceState) bool {
	return s == realtime.StateLive || s == realtime.StatePolling || s == realtime.StateRelisting
}

// advance starts the steps the order of steps allows and retires the first
// sweep once every step is done.
func (t *tx) advance() {
	st := t.st
	if st.refused.Load() {
		return
	}
	if f := st.first; f != nil {
		t.startStep(f)
		if !st.firstLoaded && loaded(f.status.State) {
			st.firstLoaded = true
			st.stepsStarted = time.Now()
			if st.plan.FullSweep == realtime.FullSweepAuto && !st.autoDecided {
				limit := st.parent.cfg.AutoLimit
				if limit <= 0 {
					limit = realtime.AutoFullSweepLimit
				}
				st.autoDecided, st.autoOnDemand = true, len(st.byUID) > limit
			}
		}
		if !st.firstLoaded {
			return
		}
	}
	wait := st.waitsForDemand()
	onDemand := st.first != nil && st.demanded.Load() &&
		(st.plan.FullSweep == realtime.FullSweepOnDemand || (st.plan.FullSweep == realtime.FullSweepAuto && st.autoOnDemand))
	upgraded := false
	for _, s := range st.steps {
		if s.started || (s.spec.Fidelity == realtime.FidelityFull && wait) {
			continue
		}
		upgraded = upgraded || (onDemand && s.spec.Fidelity == realtime.FidelityFull)
		t.startStep(s)
	}
	if d := st.d; d != nil && upgraded {
		t.after = append(t.after, func() { slox.Debug(d.ctx, "rt.store.upgrade", "store", d.store, "records", st.Len()) })
	}
	if st.first == nil {
		return
	}
	for _, s := range st.steps {
		if !s.started || !realtime.StepDone(s.status.State) {
			return
		}
	}
	t.retire()
}

func (t *tx) startStep(s *step) {
	if s.started {
		return
	}
	s.started = true
	if err := t.st.runStep(s); err != nil {
		slox.Warn(s.ctx, "realtime store: no source", "key", t.st.key, "error", err)
		s.status = realtime.Status{State: realtime.StateError, Message: err.Error()}
		realtime.KeepProgress(&s.last, s.status)
	}
}

// retire stops the first sweep and drops its entries, keeping those a step
// may still deliver (package comment, "Retirement").
func (t *tx) retire() {
	st := t.st
	f := st.first
	st.first, st.frozen = nil, f
	st.held = 0
	st.stopStep(f)
	for uid, rec := range f.entries {
		if st.heldByStep(uid) {
			t.dropEntry(f, uid)
			continue
		}
		if !st.everyStepReached(rec.ResourceVersion) {
			st.retireKept++
			continue
		}
		st.retireDropped++
		t.dropEntry(f, uid)
	}
	if len(f.entries) == 0 {
		t.retired()
		return
	}
	st.frozenTimer = time.AfterFunc(st.retireTimeout(), func() {
		st.barrier(func(t *tx) {
			if st.frozen != f {
				return
			}
			for uid := range f.entries {
				st.retireExpired++
				t.dropEntry(f, uid)
			}
			t.retired()
		})
	})
}

// retired ends retirement: no entry of the first sweep is left.
func (t *tx) retired() {
	st := t.st
	st.frozen = nil
	if st.frozenTimer != nil {
		st.frozenTimer.Stop()
		st.frozenTimer = nil
	}
	t.pruneAllTombs()
	// The first sweep's memory is free now: a Store the overlap made
	// rows-only may get its objects back.
	t.after = append(t.after, st.parent.kickBudget)
	if d := st.d; d != nil {
		dropped, kept, expired, ms := st.retireDropped, st.retireKept, st.retireExpired, realtime.Ms(time.Since(st.stepsStarted))
		t.after = append(t.after, func() {
			slox.Debug(d.ctx, "rt.store.retire", "store", d.store, "dropped", dropped, "kept_newer", kept, "expired", expired, "retire_ms", ms)
		})
	}
}

// pruneFrozen drops kept entries every step's watermark has passed.
func (t *tx) pruneFrozen() {
	st := t.st
	f := st.frozen
	if f == nil {
		return
	}
	for uid, rec := range f.entries {
		if st.everyStepReached(rec.ResourceVersion) {
			t.dropEntry(f, uid)
		}
	}
	t.checkFrozen()
}

// checkFrozen ends retirement once no kept entry is left.
func (t *tx) checkFrozen() {
	if f := t.st.frozen; f != nil && len(f.entries) == 0 {
		t.retired()
	}
}

func (st *Store) heldByStep(uid string) bool {
	for _, s := range st.steps {
		if s.entries[uid] != nil {
			return true
		}
	}
	return false
}

func (st *Store) everyStepReached(rv string) bool {
	v, err := strconv.ParseUint(rv, 10, 64)
	if err != nil {
		return true
	}
	for _, s := range st.steps {
		if s.watermark < v {
			return false
		}
	}
	return true
}

// minStepWatermark is the lowest watermark of the steps of Steps.
func (st *Store) minStepWatermark() uint64 {
	var m uint64
	for i, s := range st.steps {
		if i == 0 || s.watermark < m {
			m = s.watermark
		}
	}
	return m
}

// singleStep reports whether no rule compares resourceVersions across steps
// any more: no first sweep, no kept entries, one step.
func (st *Store) singleStep() bool { return st.first == nil && st.frozen == nil && len(st.steps) == 1 }

// heldVisible reports whether uid is visible and a step of Steps holds it
// (Details.Loaded). Only meaningful while a first sweep exists.
func (st *Store) heldVisible(uid string) bool {
	return st.first != nil && st.byUID[uid] != nil && st.heldByStep(uid)
}

// putEntry makes rec s's entry for its UID.
func (t *tx) putEntry(s *step, prev, rec *realtime.Record) {
	if t.st.rowsOnly.Load() {
		rec.Object = realtime.Packed{}
	}
	rec.Version = realtime.NextVersion()
	s.entries[rec.UID] = rec
	t.account(prev, rec)
}

// dropEntry removes s's entry for uid and settles uid.
func (t *tx) dropEntry(s *step, uid string) {
	rec := s.entries[uid]
	if rec == nil {
		return
	}
	held := t.st.heldVisible(uid)
	delete(s.entries, uid)
	t.account(rec, nil)
	t.settle(uid, held)
}

// settle recomputes the visible Record of uid from its entries: tombstones,
// realtime.Visible, names across steps, the Version re-stamp. heldBefore is
// heldVisible(uid) before the caller changed its entries.
func (t *tx) settle(uid string, heldBefore bool) {
	st := t.st
	if f := st.frozen; f != nil && f.entries[uid] != nil && st.heldByStep(uid) {
		rec := f.entries[uid]
		delete(f.entries, uid)
		t.account(rec, nil)
	}
	var (
		list   [realtime.MaxLoadSteps + 2]realtime.Entry
		owners [realtime.MaxLoadSteps + 2]*step
	)
	n := 0
	tomb, tombed := st.tombs[uid]
	visit := func(s *step) {
		rec := s.entries[uid]
		if rec == nil || n == len(list) {
			return
		}
		rv, _ := strconv.ParseUint(rec.ResourceVersion, 10, 64)
		list[n] = realtime.Entry{Role: s.role, Fidelity: s.spec.Fidelity, ResourceVersion: rec.ResourceVersion, Seq: s.seq, Hidden: tombed && rv < tomb.rv}
		owners[n] = s
		n++
	}
	if st.first != nil {
		visit(st.first)
	}
	for _, s := range st.steps {
		visit(s)
	}
	if st.frozen != nil {
		visit(st.frozen)
	}
	old := st.byUID[uid]
	var win *realtime.Record
	var ws *step
	if i := realtime.Visible(list[:n]); i >= 0 {
		ws = owners[i]
		win = ws.entries[uid]
	}
	if win != nil {
		win = t.current(ws, win)
		if other := st.byName[nsName{win.Namespace, win.Name}]; other != nil && other.UID != uid {
			incoming := st.ownerOf(other) == ws || realtime.CompareResourceVersions(win.ResourceVersion, other.ResourceVersion) >= 0
			loser, survivor := other.UID, win.ResourceVersion
			if !incoming {
				loser, survivor = uid, other.ResourceVersion
			}
			var known *bool
			if loser == uid {
				known = &heldBefore
			}
			t.dropUID(loser, survivor, known)
			if !incoming {
				t.pruneTomb(uid)
				return
			}
		}
	}
	if win != old {
		if win != nil && old != nil && win.Version <= old.Version {
			cp := *win
			cp.Version = realtime.NextVersion()
			win = &cp
			ws.entries[uid] = win
		}
		if old != nil && (win == nil || old.Namespace != win.Namespace || old.Name != win.Name) && st.byName[nsName{old.Namespace, old.Name}] == old {
			delete(st.byName, nsName{old.Namespace, old.Name})
		}
		if win == nil {
			delete(st.byUID, uid)
		} else {
			st.byUID[uid] = win
			st.byName[nsName{win.Namespace, win.Name}] = win
		}
		t.publish(old, win)
	}
	if st.first != nil {
		if heldBefore {
			st.held--
		}
		if st.heldVisible(uid) {
			st.held++
		}
	}
	t.pruneTomb(uid)
}

// current returns s's entry rec reprojected when its column set is not the
// newest (an entry that becomes visible without a commit of its own).
func (t *tx) current(s *step, rec *realtime.Record) *realtime.Record {
	st := t.st
	proj := st.parent.cfg.Projector
	cols := proj.Columns(st.key.GVR)
	if rec.Columns == cols {
		return rec
	}
	cp := st.recompute(rec, cols, s.partial, st.intern, st.cplans)
	if cp == nil {
		return rec
	}
	cp.Version = rec.Version
	s.entries[rec.UID] = cp
	t.account(rec, cp)
	return cp
}

// ownerOf returns the step whose entry rec is.
func (st *Store) ownerOf(rec *realtime.Record) *step {
	for _, s := range st.allSteps() {
		if s.entries[rec.UID] == rec {
			return s
		}
	}
	return nil
}

// dropUID drops every entry of uid, the loser of a name, with a tombstone at
// the winner's resourceVersion, and unpublishes it.
func (t *tx) dropUID(uid, survivor string, known *bool) {
	st := t.st
	heldBefore := st.heldVisible(uid)
	if known != nil {
		heldBefore = *known
	}
	t.recordTomb(uid, survivor)
	for _, s := range st.allSteps() {
		if rec := s.entries[uid]; rec != nil {
			delete(s.entries, uid)
			t.account(rec, nil)
		}
	}
	if rec := st.byUID[uid]; rec != nil {
		delete(st.byUID, uid)
		if st.byName[nsName{rec.Namespace, rec.Name}] == rec {
			delete(st.byName, nsName{rec.Namespace, rec.Name})
		}
		t.publish(rec, nil)
	}
	if heldBefore && st.first != nil {
		st.held--
	}
	t.pruneTomb(uid)
}

// tombstone hides older entries of a deleted UID (package comment,
// "Deletes").
type tombstone struct {
	rv uint64
	// When it was recorded or last raised, for its expiry.
	at time.Time
}

// recordTomb records a tombstone of uid at a parsable rv, or raises it.
func (t *tx) recordTomb(uid, rv string) {
	st := t.st
	v, err := strconv.ParseUint(rv, 10, 64)
	if err != nil {
		return
	}
	if cur, ok := st.tombs[uid]; ok && cur.rv >= v {
		return
	}
	st.tombs[uid] = tombstone{rv: v, at: t.time()}
	t.armNextTomb()
}

func (st *Store) retireTimeout() time.Duration {
	if t := st.parent.cfg.RetireTimeout; t > 0 {
		return t
	}
	return realtime.RetireTimeout
}

// armTombTimer expires tombstones after d. Callers hold mu.
func (st *Store) armTombTimer(d time.Duration) {
	st.tombGen++
	gen := st.tombGen
	st.tombTimer = time.AfterFunc(d, func() {
		st.barrier(func(t *tx) { t.tombTimerFired(gen) })
	})
}

// tombTimerFired prunes the tombstones that expired and arms the timer for
// the next one.
func (t *tx) tombTimerFired(gen uint64) {
	st := t.st
	if st.tombGen != gen {
		return
	}
	st.tombTimer = nil
	t.pruneAllTombs()
	t.armNextTomb()
}

// armNextTomb arms the tomb timer for the next tombstone whose RetireTimeout
// is still ahead. Tombstones past it that stay (their UID has entries, or a
// step below them still lists) are pruned when that ends: settle when the
// entries go, the step's EndReplace when its snapshot closes.
func (t *tx) armNextTomb() {
	st := t.st
	if st.tombTimer != nil {
		return
	}
	now, timeout := t.time(), st.retireTimeout()
	var next time.Time
	for _, tb := range st.tombs {
		if at := tb.at.Add(timeout); at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	if !next.IsZero() {
		st.armTombTimer(next.Sub(now))
	}
}

// pruneTomb drops uid's tombstone once no entry of uid remains and no
// running step can still contradict it, or it is older than RetireTimeout.
func (t *tx) pruneTomb(uid string) {
	st := t.st
	tb, ok := st.tombs[uid]
	if !ok {
		return
	}
	for _, s := range st.allSteps() {
		if s.entries[uid] != nil {
			return
		}
	}
	if !st.singleStep() {
		// Watermarks have passed it, or it is RetireTimeout old and no step
		// below it still lists: a list may deliver an object's state from
		// before its delete however long it runs (a step watching delivers
		// in resourceVersion order, so its lag stays short).
		expired := t.time().Sub(tb.at) >= st.retireTimeout()
		for _, s := range st.runningSteps() {
			if s.watermark < tb.rv && (!expired || s.listing.Load()) {
				return
			}
		}
	}
	delete(st.tombs, uid)
}

// shownByStep reports whether a step of Steps holds uid with an entry no
// tombstone hides.
func (st *Store) shownByStep(uid string) bool {
	for _, s := range st.steps {
		if rec := s.entries[uid]; rec != nil && !st.hidden(rec) {
			return true
		}
	}
	return false
}

// hidden reports whether a tombstone of rec's UID is above rec.
func (st *Store) hidden(rec *realtime.Record) bool {
	tb, ok := st.tombs[rec.UID]
	if !ok {
		return false
	}
	rv, _ := strconv.ParseUint(rec.ResourceVersion, 10, 64)
	return rv < tb.rv
}

func (t *tx) pruneAllTombs() {
	for uid := range t.st.tombs {
		t.pruneTomb(uid)
	}
}

// runningSteps are the started steps that have not stopped: first and Steps.
func (st *Store) runningSteps() []*step {
	out := make([]*step, 0, len(st.steps)+1)
	if f := st.first; f != nil && f.started && !f.dead.Load() {
		out = append(out, f)
	}
	for _, s := range st.steps {
		if s.started && !s.dead.Load() {
			out = append(out, s)
		}
	}
	return out
}

// minRunningWatermark is the lowest watermark of the running steps.
func (st *Store) minRunningWatermark() uint64 {
	var m uint64
	for i, s := range st.runningSteps() {
		if i == 0 || s.watermark < m {
			m = s.watermark
		}
	}
	return m
}

// endPass runs the rules that depend on watermarks once per committer pass,
// and keeps Status exact.
func (t *tx) endPass() {
	st := t.st
	if !st.multi {
		return
	}
	if st.frozen != nil {
		if m := st.minStepWatermark(); m != st.frozenWM {
			st.frozenWM = m
			t.pruneFrozen()
		}
		t.checkFrozen()
	}
	if len(st.tombs) > 0 {
		if m := st.minRunningWatermark(); m != st.tombWM {
			st.tombWM = m
			t.pruneAllTombs()
		}
	}
	if st.first != nil {
		t.refresh(false)
	}
	t.toSingle()
}

// toSingle returns a Store whose first sweep retired, with one step and no
// tombstone left, to single mode: nothing compares resourceVersions across
// steps any more, and byUID is that step's entries again, so the steady
// state costs what a Store without a plan costs (the second index of every
// entry goes). Every entry of the step is then its UID's visible Record
// (settle stores re-stamped copies back); a Store where that does not hold
// stays in multi mode.
func (t *tx) toSingle() {
	st := t.st
	if !st.singleStep() || len(st.tombs) > 0 || st.singleRefused {
		return
	}
	s := st.steps[0]
	if len(s.entries) != len(st.byUID) {
		st.singleRefused = true
		return
	}
	for uid, rec := range s.entries {
		if st.byUID[uid] != rec {
			st.singleRefused = true
			return
		}
	}
	st.multi = false
	s.entries = nil
	st.tombs = nil
	if st.tombTimer != nil {
		st.tombTimer.Stop()
		st.tombTimer = nil
	}
	if d := st.d; d != nil {
		records := len(st.byUID)
		t.after = append(t.after, func() { slox.Debug(d.ctx, "rt.store.single", "store", d.store, "records", records) })
	}
}

// computeStatus is the Store's status by the Status rules of the package
// comment. Multi mode only.
func (st *Store) computeStatus() realtime.Status {
	var out realtime.Status
	if f := st.first; f != nil {
		s := f.status
		out = realtime.Status{State: s.State, Message: s.Message, Synced: s.Synced, Loaded: s.Loaded, Expected: s.Expected}
		for _, s := range st.steps {
			state := s.status.State
			if !s.started || realtime.StepDone(state) || state == realtime.StateSyncing || state == realtime.StateUnspecified {
				continue
			}
			if out.Details.State == realtime.StateUnspecified || realtime.Worst(out.Details.State, state) != out.Details.State {
				out.Details.State, out.Details.Message = state, s.status.Message
			}
		}
		out.Details.Loaded = st.held
		out.Details.Pending = int64(len(st.byUID)) - st.held
		if st.waitsForDemand() {
			for _, s := range st.steps {
				if !s.started && s.spec.Fidelity == realtime.FidelityFull {
					out.Details.OnDemand = true
				}
			}
		}
	} else {
		cur := make([]realtime.Status, len(st.steps))
		last := make([]realtime.Status, len(st.steps))
		for i, s := range st.steps {
			cur[i], last[i] = s.status, s.last
		}
		out = realtime.CombineSteps(cur, last)
	}
	out.Since = st.status.Since
	if out.State != st.status.State {
		out.Since = time.Time{}
	}
	return out
}

// refresh recomputes the Store's status in multi mode. A change of anything
// but Details' counts is published now, as is Pending reaching 0 and, with
// force, any status; count-only changes are published when the committer is
// idle (Status() is exact at once).
func (t *tx) refresh(force bool) {
	st := t.st
	if !st.multi || st.refused.Load() {
		return
	}
	s := st.honest(st.computeStatus())
	prev := st.status
	a, b := s, prev
	a.Details.Pending, a.Details.Loaded, b.Details.Pending, b.Details.Loaded = 0, 0, 0, 0
	if force || a != b || (prev.Details.Pending > 0 && s.Details.Pending == 0) {
		t.setStatus(s)
		return
	}
	if s != prev {
		st.status = s
		st.statusDirty.Store(true)
	}
}

// Upgrade starts the full steps that wait for demand, asynchronously.
func (st *Store) Upgrade() {
	if st.demanded.Swap(true) {
		return
	}
	go st.barrier(func(t *tx) {
		t.advance()
		t.refresh(false)
	})
}

// runStep runs a Source for s. It never waits.
func (st *Store) runStep(s *step) error {
	st.runMu.Lock()
	defer st.runMu.Unlock()
	if !st.srcOn || s.dead.Load() {
		return nil
	}
	st.active[s] = struct{}{}
	src, err := st.parent.cfg.Sources(st.key, s.spec)
	if err != nil {
		s.cancel, s.done, s.src = nil, nil, false
		return err
	}
	// A run still recorded on the step is stopped here, never orphaned: its
	// cancel would be lost with the new one, and shutdown waits for every run.
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	gen := s.gen.Add(1)
	s.cancel, s.done, s.src = cancel, done, true
	st.runs.Add(1)
	go func() {
		defer st.runs.Done()
		defer close(done)
		src.Run(ctx, &sink{st: st, step: s, gen: gen})
	}()
	return nil
}

// stopStep stops s for good. It never waits.
func (st *Store) stopStep(s *step) {
	s.dead.Store(true)
	st.runMu.Lock()
	defer st.runMu.Unlock()
	delete(st.active, s)
	if s.cancel != nil {
		s.cancel()
	}
}
