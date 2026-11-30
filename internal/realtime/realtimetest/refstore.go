package realtimetest

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

type nsName struct{ ns, name string }

type storeEvent struct {
	seq     uint64
	changes []realtime.Change
	status  *realtime.Status
}

// refStep is one step of a reference Store's plan (realtime package
// comment, "Load plans").
type refStep struct {
	seq     uint64
	role    realtime.StepRole
	step    realtime.LoadStep
	partial *realtime.Partial
	started bool
	stopped bool
	cancel  context.CancelFunc

	status    realtime.Status
	last      realtime.Status
	replacing bool
	seen      map[string]struct{}
	// The highest parsable resourceVersion the step delivered.
	watermark uint64
}

func (s *refStep) advance(rv string) {
	if v, err := strconv.ParseUint(rv, 10, 64); err == nil && v > s.watermark {
		s.watermark = v
	}
}

func (s *refStep) reached(rv string) bool {
	v, err := strconv.ParseUint(rv, 10, 64)
	return err != nil || s.watermark >= v
}

// refEntry is what one step holds for one UID. raw keeps the stored bytes
// for reprojection also in rows-only mode, where rec.Object is nil.
type refEntry struct {
	rec *realtime.Record
	raw []byte
}

type refStore struct {
	parent *RefStores
	key    realtime.SourceKey
	refs   int
	grace  *time.Timer

	commitMu sync.Mutex // the single committer

	mu       sync.Mutex
	stopped  bool
	plan     realtime.LoadPlan
	fellBack bool
	first    *refStep
	steps    []*refStep
	retiring []*refStep
	// Retired steps whose entries newer than every list are kept a while.
	frozen                    []*refStep
	frozenTime                *time.Timer
	nextSeq                   uint64
	firstDone                 bool
	demanded                  bool
	autoDecided, autoOnDemand bool

	entries map[string]map[*refStep]*refEntry
	visible map[string]*realtime.Record
	lastVer map[string]uint64
	byName  map[nsName]string
	tombs   map[string]string

	status realtime.Status
	seq    uint64
	events fanout[storeEvent]
}

func newRefStore(parent *RefStores, key realtime.SourceKey) *refStore {
	return &refStore{
		parent:  parent,
		key:     key,
		entries: map[string]map[*refStep]*refEntry{},
		visible: map[string]*realtime.Record{},
		lastVer: map[string]uint64{},
		byName:  map[nsName]string{},
		tombs:   map[string]string{},
		status:  realtime.Status{State: realtime.StateSyncing, Since: time.Now()},
	}
}

func (st *refStore) newStep(role realtime.StepRole, step realtime.LoadStep) *refStep {
	st.nextSeq++
	return &refStep{seq: st.nextSeq, role: role, step: step, partial: realtime.PartialFor(step, role == realtime.RoleFirst),
		status: realtime.Status{State: realtime.StateSyncing}}
}

func (st *refStore) start() {
	plan := st.parent.planFor(st.key)
	if st.key.Namespace == "" && st.key.FieldSelector == "" {
		st.Subscribe(forbiddenWatch{st})
	}
	st.commitMu.Lock()
	defer st.commitMu.Unlock()
	st.mu.Lock()
	st.plan = plan
	if plan.First != nil {
		st.first = st.newStep(realtime.RoleFirst, *plan.First)
	}
	for _, s := range plan.Steps {
		st.steps = append(st.steps, st.newStep(realtime.RoleStep, s))
	}
	st.advanceLocked()
	st.mu.Unlock()
	st.flush(nil)
}

func (st *refStore) stop() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.stopped = true
	for _, s := range st.allSteps() {
		st.stopStepLocked(s)
	}
	if st.frozenTime != nil {
		st.frozenTime.Stop()
	}
}

func (st *refStore) allSteps() []*refStep {
	var out []*refStep
	if st.first != nil {
		out = append(out, st.first)
	}
	out = append(out, st.steps...)
	out = append(out, st.retiring...)
	return append(out, st.frozen...)
}

// startStepLocked runs a Source for s. Callers hold mu.
func (st *refStore) startStepLocked(s *refStep) {
	if s.started || st.stopped {
		return
	}
	s.started = true
	src, err := st.parent.deps.Sources(st.key, s.step)
	if err != nil {
		s.status = realtime.Status{State: realtime.StateError, Message: err.Error()}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	go src.Run(ctx, &refSink{st: st, s: s})
}

func (st *refStore) stopStepLocked(s *refStep) {
	s.stopped = true
	if s.cancel != nil {
		s.cancel()
	}
}

// waitsForDemand reports whether full steps wait for Upgrade. Callers hold
// mu.
func (st *refStore) waitsForDemand() bool {
	if st.first == nil || st.demanded {
		return false
	}
	return st.plan.FullSweep == realtime.FullSweepOnDemand || (st.plan.FullSweep == realtime.FullSweepAuto && st.autoDecided && st.autoOnDemand)
}

// advanceLocked starts the steps the order of steps allows and retires what
// may retire. Callers hold commitMu and mu.
func (st *refStore) advanceLocked() {
	if st.stopped {
		return
	}
	if st.first != nil {
		st.startStepLocked(st.first)
		if realtime.StepDone(st.first.status.State) {
			st.firstDone = true
		}
		if !st.firstDone {
			return
		}
		if st.plan.FullSweep == realtime.FullSweepAuto && !st.autoDecided {
			limit := st.parent.deps.AutoLimit
			if limit == 0 {
				limit = realtime.AutoFullSweepLimit
			}
			st.autoDecided, st.autoOnDemand = true, len(st.visible) > limit
		}
	}
	wait := st.waitsForDemand()
	for _, s := range st.steps {
		if s.step.Fidelity == realtime.FidelityMetadata || !wait {
			st.startStepLocked(s)
		}
	}
	if st.first == nil && len(st.retiring) == 0 {
		return
	}
	for _, s := range st.steps {
		if !s.started || !realtime.StepDone(s.status.State) {
			return
		}
	}
	st.retireLocked()
}

// retireLocked stops the first sweep and the retiring steps and drops their
// entries, keeping those newer than some step's watermark. Callers hold
// commitMu and mu.
func (st *refStore) retireLocked() {
	var gone []*refStep
	if st.first != nil {
		gone = append(gone, st.first)
	}
	gone = append(gone, st.retiring...)
	st.first, st.retiring = nil, nil
	st.plan.First, st.plan.FullSweep = nil, realtime.FullSweepAlways
	for _, s := range gone {
		st.stopStepLocked(s)
		keep := false
		for uid, byStep := range st.entries {
			e := byStep[s]
			if e == nil {
				continue
			}
			if st.heldByStep(uid) || st.everyStepReached(e.rec.ResourceVersion) {
				delete(byStep, s)
				continue
			}
			keep = true
		}
		if keep {
			st.frozen = append(st.frozen, s)
		}
	}
	if len(st.frozen) > 0 && st.frozenTime == nil {
		timeout := st.parent.deps.RetireTimeout
		if timeout == 0 {
			timeout = realtime.RetireTimeout
		}
		st.frozenTime = time.AfterFunc(timeout, st.expireFrozen)
	}
}

func (st *refStore) expireFrozen() {
	st.commitMu.Lock()
	defer st.commitMu.Unlock()
	st.mu.Lock()
	for _, s := range st.frozen {
		for _, byStep := range st.entries {
			delete(byStep, s)
		}
	}
	st.frozen, st.frozenTime = nil, nil
	st.mu.Unlock()
	st.flush(nil)
}

// pruneFrozenLocked drops kept entries a step has delivered or every step's
// watermark has passed, adding their UIDs to touched. Callers hold mu.
func (st *refStore) pruneFrozenLocked(touched map[string]bool) {
	for _, s := range st.frozen {
		for uid, byStep := range st.entries {
			if e := byStep[s]; e != nil && (st.heldByStep(uid) || st.everyStepReached(e.rec.ResourceVersion)) {
				delete(byStep, s)
				touched[uid] = true
			}
		}
	}
	st.frozen = slices.DeleteFunc(st.frozen, func(s *refStep) bool {
		for _, byStep := range st.entries {
			if byStep[s] != nil {
				return false
			}
		}
		return true
	})
	if len(st.frozen) == 0 && st.frozenTime != nil {
		st.frozenTime.Stop()
		st.frozenTime = nil
	}
}

func (st *refStore) heldByStep(uid string) bool {
	for s := range st.entries[uid] {
		if s.role == realtime.RoleStep && slices.Contains(st.steps, s) {
			return true
		}
	}
	return false
}

func (st *refStore) everyStepReached(rv string) bool {
	if _, err := strconv.ParseUint(rv, 10, 64); err != nil {
		return true
	}
	for _, s := range st.steps {
		if !s.reached(rv) {
			return false
		}
	}
	return true
}

func (st *refStore) singleStep() bool {
	return st.first == nil && len(st.retiring) == 0 && len(st.frozen) == 0 && len(st.steps) == 1
}

// pruneTombsLocked drops tombstones of UIDs without entries that no step
// can still contradict. Callers hold mu.
func (st *refStore) pruneTombsLocked() {
	for uid, rv := range st.tombs {
		if len(st.entries[uid]) > 0 {
			continue
		}
		drop := st.singleStep()
		if !drop {
			drop = true
			for _, s := range st.allSteps() {
				if s.started && !s.stopped && !s.reached(rv) {
					drop = false
				}
			}
		}
		if drop {
			delete(st.tombs, uid)
		}
	}
}

func (st *refStore) Key() realtime.SourceKey { return st.key }

func (st *refStore) Status() realtime.Status {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.status
}

func (st *refStore) Get(uid string) *realtime.Record {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.visible[uid]
}

func (st *refStore) GetByName(namespace, name string) *realtime.Record {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.visible[st.byName[nsName{namespace, name}]]
}

func (st *refStore) Subscribe(l realtime.StoreListener) ([]*realtime.Record, func()) {
	st.mu.Lock()
	defer st.mu.Unlock()
	snap := slices.Collect(maps.Values(st.visible))
	after := st.seq
	cancel := st.events.Subscribe(func(e storeEvent) {
		if e.seq <= after {
			return
		}
		if e.status != nil {
			l.OnStatus(*e.status)
			return
		}
		l.OnChanges(e.changes)
	})
	return snap, cancel
}

func (st *refStore) Upgrade() {
	go func() {
		st.commitMu.Lock()
		defer st.commitMu.Unlock()
		st.mu.Lock()
		st.demanded = true
		st.advanceLocked()
		st.mu.Unlock()
		st.flush(nil)
	}()
}

// event numbers a batch; it runs under mu in the same critical section as the
// mutation, so Subscribe's snapshot and its "after" agree.
func (st *refStore) event(changes []realtime.Change, status *realtime.Status) storeEvent {
	st.seq++
	return storeEvent{seq: st.seq, changes: changes, status: status}
}

func stripped(obj *unstructured.Unstructured) []byte {
	cp := obj.DeepCopy()
	unstructured.RemoveNestedField(cp.Object, "metadata", "managedFields")
	ann := cp.GetAnnotations()
	if _, ok := ann["kubectl.kubernetes.io/last-applied-configuration"]; ok {
		delete(ann, "kubectl.kubernetes.io/last-applied-configuration")
		cp.SetAnnotations(ann)
	}
	raw, _ := json.Marshal(cp.Object)
	return raw
}

// project builds a step's entry from stored bytes against the newest
// column set.
func (st *refStore) project(raw []byte, s *refStep) *refEntry {
	var obj unstructured.Unstructured
	if err := obj.UnmarshalJSON(raw); err != nil {
		_ = json.Unmarshal(raw, &obj.Object)
	}
	cols := st.parent.deps.Projector.Columns(st.key.GVR)
	rec := &realtime.Record{
		UID:             string(obj.GetUID()),
		Namespace:       obj.GetNamespace(),
		Name:            obj.GetName(),
		ResourceVersion: obj.GetResourceVersion(),
		Labels:          obj.GetLabels(),
		Annotations:     obj.GetAnnotations(),
		Columns:         cols,
		Object:          raw,
		MetadataOnly:    s.step.Fidelity == realtime.FidelityMetadata,
	}
	if st.parent.deps.RowsOnly {
		rec.Object = nil
	}
	for _, ref := range obj.GetOwnerReferences() {
		rec.OwnerUIDs = append(rec.OwnerUIDs, string(ref.UID))
	}
	rec.Cells = st.parent.deps.Projector.Project(st.key.Context, st.key.GVR, cols, &obj, s.partial)
	return &refEntry{rec: rec, raw: raw}
}

func (st *refStore) put(uid string, s *refStep, e *refEntry) {
	if st.entries[uid] == nil {
		st.entries[uid] = map[*refStep]*refEntry{}
	}
	e.rec.Version = realtime.NextVersion()
	st.entries[uid][s] = e
}

// winner is the entry Visible chooses for uid. Callers hold mu.
func (st *refStore) winner(uid string) (*refStep, *refEntry) {
	byStep := st.entries[uid]
	steps := slices.SortedFunc(maps.Keys(byStep), func(a, b *refStep) int { return int(a.seq) - int(b.seq) })
	list := make([]realtime.Entry, len(steps))
	tomb, tombed := st.tombs[uid]
	for i, s := range steps {
		rv := byStep[s].rec.ResourceVersion
		list[i] = realtime.Entry{Role: s.role, Fidelity: s.step.Fidelity, ResourceVersion: rv, Seq: s.seq,
			Hidden: tombed && realtime.CompareResourceVersions(rv, tomb) < 0}
	}
	if i := realtime.Visible(list); i >= 0 {
		return steps[i], byStep[steps[i]]
	}
	return nil, nil
}

// settleLocked recomputes the visible Record of every UID in touched (all
// UIDs when nil) and returns the changes, name conflicts resolved. Callers
// hold commitMu and mu.
func (st *refStore) settleLocked(touched map[string]bool) []realtime.Change {
	if touched != nil {
		st.pruneFrozenLocked(touched)
	} else {
		st.pruneFrozenLocked(map[string]bool{})
		touched = map[string]bool{}
		for uid := range st.entries {
			touched[uid] = true
		}
		for uid := range st.visible {
			touched[uid] = true
		}
	}
	var changes []realtime.Change
	for _, uid := range slices.Sorted(maps.Keys(touched)) {
		changes = append(changes, st.settleUID(uid)...)
	}
	for uid, byStep := range st.entries {
		if len(byStep) == 0 {
			delete(st.entries, uid)
		}
	}
	st.pruneTombsLocked()
	return changes
}

func (st *refStore) settleUID(uid string) []realtime.Change {
	s, e := st.winner(uid)
	old := st.visible[uid]
	var changes []realtime.Change
	if e != nil {
		for e.rec.Columns != st.parent.deps.Projector.Columns(st.key.GVR) {
			e = st.project(e.raw, s)
			st.put(uid, s, e)
		}
		name := nsName{e.rec.Namespace, e.rec.Name}
		if other, ok := st.byName[name]; ok && other != uid {
			os, oe := st.winner(other)
			incomingWins := oe == nil || os == s ||
				realtime.CompareResourceVersions(e.rec.ResourceVersion, oe.rec.ResourceVersion) >= 0
			loser, survivor := other, e.rec.ResourceVersion
			if !incomingWins {
				loser, survivor = uid, oe.rec.ResourceVersion
			}
			if _, err := strconv.ParseUint(survivor, 10, 64); err == nil {
				st.tombs[loser] = maxRV(st.tombs[loser], survivor)
			}
			delete(st.entries, loser)
			if lv := st.visible[loser]; lv != nil {
				changes = append(changes, realtime.Change{Old: lv})
				delete(st.visible, loser)
				if st.byName[nsName{lv.Namespace, lv.Name}] == loser {
					delete(st.byName, nsName{lv.Namespace, lv.Name})
				}
			}
			if !incomingWins {
				delete(st.lastVer, uid)
				return changes
			}
		}
	}
	var rec *realtime.Record
	if e != nil {
		rec = e.rec
		if rec != old && rec.Version <= st.lastVer[uid] {
			cp := *rec
			cp.Version = realtime.NextVersion()
			rec = &cp
			e.rec = rec
		}
	}
	if rec == old {
		return changes
	}
	if old != nil && (rec == nil || old.Namespace != rec.Namespace || old.Name != rec.Name) &&
		st.byName[nsName{old.Namespace, old.Name}] == uid {
		delete(st.byName, nsName{old.Namespace, old.Name})
	}
	if rec == nil {
		delete(st.visible, uid)
		delete(st.lastVer, uid)
	} else {
		st.visible[uid] = rec
		st.lastVer[uid] = rec.Version
		st.byName[nsName{rec.Namespace, rec.Name}] = uid
	}
	return append(changes, realtime.Change{Old: old, New: rec})
}

func maxRV(a, b string) string {
	if a == "" || realtime.CompareResourceVersions(b, a) > 0 {
		return b
	}
	return a
}

// computeStatusLocked applies the Status rules of the package comment.
// Callers hold mu.
func (st *refStore) computeStatusLocked() realtime.Status {
	var out realtime.Status
	statuses := func(list []*refStep) ([]realtime.Status, []realtime.Status) {
		var cur, last []realtime.Status
		for _, s := range list {
			cur, last = append(cur, s.status), append(last, s.last)
		}
		return cur, last
	}
	switch {
	case st.first != nil:
		f := st.first.status
		out = realtime.Status{State: f.State, Message: f.Message, Synced: f.Synced, Loaded: f.Loaded, Expected: f.Expected}
	case len(st.retiring) > 0:
		out = realtime.CombineSteps(statuses(st.retiring))
	default:
		out = realtime.CombineSteps(statuses(st.steps))
	}
	if st.first != nil || len(st.retiring) > 0 {
		for uid := range st.visible {
			if st.heldByStep(uid) {
				out.Details.Loaded++
			} else {
				out.Details.Pending++
			}
		}
		if st.waitsForDemand() {
			for _, s := range st.steps {
				if !s.started && s.step.Fidelity == realtime.FidelityFull {
					out.Details.OnDemand = true
				}
			}
		}
	}
	out.Since = st.status.Since
	if out.State != st.status.State {
		out.Since = time.Now()
	}
	return out
}

// flush settles touched UIDs, publishes their changes and then the status
// if it changed. Callers hold commitMu, not mu.
func (st *refStore) flush(touched map[string]bool) {
	st.mu.Lock()
	changes := st.settleLocked(touched)
	var events []storeEvent
	if len(changes) > 0 {
		events = append(events, st.event(changes, nil))
	}
	if status := st.computeStatusLocked(); !sameStatus(status, st.status) {
		st.status = status
		events = append(events, st.event(nil, &status))
	}
	st.mu.Unlock()
	for _, e := range events {
		st.events.Publish(e)
	}
}

func sameStatus(a, b realtime.Status) bool {
	a.Since, b.Since = time.Time{}, time.Time{}
	return a == b
}

func (st *refStore) reproject(keys []realtime.ObjectKey) {
	type target struct {
		uid string
		s   *refStep
		e   *refEntry
	}
	st.mu.Lock()
	var targets []target
	for uid, byStep := range st.entries {
		for s, e := range byStep {
			if keys == nil || slices.ContainsFunc(keys, func(k realtime.ObjectKey) bool {
				return k.UID == uid || (k.UID == "" && k.Namespace == e.rec.Namespace && k.Name == e.rec.Name)
			}) {
				targets = append(targets, target{uid, s, e})
			}
		}
	}
	st.mu.Unlock()
	for _, t := range targets {
		e := st.project(t.e.raw, t.s)
		st.commitMu.Lock()
		st.mu.Lock()
		if cur := st.entries[t.uid][t.s]; cur != nil && bytes.Equal(cur.raw, t.e.raw) {
			st.put(t.uid, t.s, e)
		}
		st.mu.Unlock()
		st.flush(map[string]bool{t.uid: true})
		st.commitMu.Unlock()
	}
}

// replan applies the Re-planning rules of the package comment.
func (st *refStore) replan() {
	plan := st.parent.planFor(st.key)
	st.commitMu.Lock()
	defer st.commitMu.Unlock()
	st.mu.Lock()
	if st.stopped {
		st.mu.Unlock()
		return
	}
	if st.fellBack {
		plan.Steps = realtime.DefaultPlan().Steps
	}
	if st.first == nil {
		plan.First = nil
	}
	if plan.First == nil {
		plan.FullSweep = realtime.FullSweepAlways
	}
	if plan.Equal(st.plan) {
		st.mu.Unlock()
		return
	}
	st.applyPlanLocked(plan)
	st.mu.Unlock()
	st.flush(nil)
}

// applyPlanLocked switches to plan, carrying equal steps over. Callers hold
// commitMu and mu.
func (st *refStore) applyPlanLocked(plan realtime.LoadPlan) {
	old := st.steps
	st.steps = nil
	for _, ns := range plan.Steps {
		i := slices.IndexFunc(old, func(s *refStep) bool { return s.step.Equal(ns) })
		if i >= 0 {
			st.steps = append(st.steps, old[i])
			old = slices.Delete(old, i, i+1)
			continue
		}
		st.steps = append(st.steps, st.newStep(realtime.RoleStep, ns))
	}
	for _, s := range old {
		if s.started {
			s.role = realtime.RoleRetiring
			st.retiring = append(st.retiring, s)
		}
	}
	if st.first != nil && plan.First == nil {
		st.first.role = realtime.RoleRetiring
		st.retiring = append(st.retiring, st.first)
		st.first = nil
	}
	st.plan = plan
	st.advanceLocked()
}

// refuse handles a step whose Source reported StateInvalidQuery. Callers
// hold commitMu and mu.
func (st *refStore) refuseLocked(s *refStep) bool {
	switch {
	case s == st.first:
		st.stopStepLocked(s)
		for _, byStep := range st.entries {
			delete(byStep, s)
		}
		st.first = nil
		st.plan.First, st.plan.FullSweep = nil, realtime.FullSweepAlways
		st.advanceLocked()
		return true
	case s.role == realtime.RoleStep && !st.fellBack && !st.plan.IsDefault():
		st.fellBack = true
		st.stopStepLocked(s)
		for _, byStep := range st.entries {
			delete(byStep, s)
		}
		st.steps = slices.DeleteFunc(st.steps, func(x *refStep) bool { return x == s })
		plan := st.plan
		plan.Steps = realtime.DefaultPlan().Steps
		st.applyPlanLocked(plan)
		return true
	}
	return false
}

type forbiddenWatch struct{ st *refStore }

func (forbiddenWatch) OnChanges([]realtime.Change) {}
func (f forbiddenWatch) OnStatus(s realtime.Status) {
	if s.State == realtime.StateForbidden {
		f.st.parent.clusterForbidden(f.st.key)
	}
}

// refSink is one step's Sink.
type refSink struct {
	st *refStore
	s  *refStep
}

// do runs fn under the committer unless the step has stopped, then settles
// the UIDs fn touched and publishes; with status set it publishes the
// status even when unchanged, as a Store reports every SetStatus.
func (k *refSink) do(status bool, fn func() map[string]bool) {
	st := k.st
	st.commitMu.Lock()
	defer st.commitMu.Unlock()
	st.mu.Lock()
	if k.s.stopped {
		st.mu.Unlock()
		return
	}
	touched := fn()
	st.mu.Unlock()
	if status {
		st.flushStatus()
	} else if touched != nil {
		st.flush(touched)
	}
}

func (k *refSink) BeginReplace() {
	k.do(false, func() map[string]bool {
		k.s.replacing = true
		k.s.seen = map[string]struct{}{}
		return nil
	})
}

func (k *refSink) Upsert(obj *unstructured.Unstructured) {
	st, s := k.st, k.s
	uid := string(obj.GetUID())
	if uid == "" {
		return
	}
	rv := obj.GetResourceVersion()
	st.mu.Lock()
	if s.stopped {
		st.mu.Unlock()
		return
	}
	if s.replacing {
		s.seen[uid] = struct{}{}
	}
	s.advance(rv)
	old := st.entries[uid][s]
	st.mu.Unlock()
	if old != nil && rv != "" && old.rec.ResourceVersion == rv {
		return
	}
	e := st.project(stripped(obj), s)
	k.do(false, func() map[string]bool {
		st.put(uid, s, e)
		return map[string]bool{uid: true}
	})
}

func (k *refSink) Delete(uid, resourceVersion string) {
	k.do(false, func() map[string]bool {
		s := k.s
		if s.replacing {
			delete(s.seen, uid)
		}
		s.advance(resourceVersion)
		if _, err := strconv.ParseUint(resourceVersion, 10, 64); err == nil {
			k.st.tombs[uid] = maxRV(k.st.tombs[uid], resourceVersion)
		}
		delete(k.st.entries[uid], s)
		return map[string]bool{uid: true}
	})
}

func (k *refSink) EndReplace(resourceVersion string) {
	k.do(false, func() map[string]bool {
		s := k.s
		if !s.replacing {
			return nil
		}
		s.replacing = false
		s.advance(resourceVersion)
		touched := map[string]bool{}
		for uid, byStep := range k.st.entries {
			if _, ok := s.seen[uid]; !ok && byStep[s] != nil {
				delete(byStep, s)
				touched[uid] = true
			}
		}
		s.seen = nil
		return touched
	})
}

func (k *refSink) SetStatus(status realtime.Status) {
	k.do(true, func() map[string]bool {
		s := k.s
		expected := status.Expected
		status.Loaded, status.Expected, status.Since = 0, 0, time.Time{}
		if s.replacing {
			status.Loaded = int64(len(s.seen))
			if expected > 0 {
				status.Expected = max(expected, status.Loaded)
			}
		}
		s.status = status
		realtime.KeepProgress(&s.last, status)
		if status.State != realtime.StateInvalidQuery || !k.st.refuseLocked(s) {
			k.st.advanceLocked()
		}
		return nil
	})
}

// flushStatus settles everything and publishes the status. Callers hold
// commitMu.
func (st *refStore) flushStatus() {
	st.mu.Lock()
	changes := st.settleLocked(nil)
	var events []storeEvent
	if len(changes) > 0 {
		events = append(events, st.event(changes, nil))
	}
	status := st.computeStatusLocked()
	st.status = status
	events = append(events, st.event(nil, &status))
	st.mu.Unlock()
	for _, e := range events {
		st.events.Publish(e)
	}
}
