package store

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// Objects is the realtime.Objects of the app: single-object watches served
// from the Store covering the object, with a single-object Store only where
// the rules on realtime.Objects call for one.
type Objects struct {
	stores    realtime.Stores
	projector realtime.Projector
}

var _ realtime.Objects = (*Objects)(nil)

func NewObjects(stores realtime.Stores, projector realtime.Projector) *Objects {
	return &Objects{stores: stores, projector: projector}
}

// ObjectKey is the key of the single-object Store for ref.
func ObjectKey(ref realtime.ObjectRef) realtime.SourceKey { return realtime.SingleObjectKey(ref) }

func (o *Objects) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cellIDs []string) (realtime.ObjectWatch, func(), error) {
	if !ValidGVR(ref.GVR) {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "malformed GVR %q", ref.GVR)
	}
	if ref.Name == "" {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "object name is empty")
	}
	if err := validateKey(ref.GVR, ObjectKey(ref).FieldSelector); err != nil {
		return nil, nil, err
	}
	start := time.Now()
	releaseCells := o.require(ref.GVR, cellIDs)
	w := &objectWatch{
		stores: o.stores, ctx: ctx, dbg: realtime.DebugEnabled(ctx), ref: ref, need: need,
		wake: make(chan struct{}, 1), quit: make(chan struct{}), opened: start,
	}
	for _, key := range []realtime.SourceKey{
		{Context: ref.Context, GVR: ref.GVR},
		{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace},
	} {
		st, release, ok := o.stores.AcquireExisting(ctx, key)
		if !ok {
			continue
		}
		if refused(st.Status().State) {
			release()
			continue
		}
		w.cov = w.hold(st, release)
		break
	}
	cancelCols := o.projector.OnColumnsChanged(func(gvr string) {
		if gvr == ref.GVR {
			w.signal()
		}
	})
	why := w.evaluate()
	if w.dbg {
		w.mu.Lock()
		cov, ded := w.cov, w.ded
		w.mu.Unlock()
		served, state, has := "", "", false
		if cov != nil {
			served, state = realtime.LogKey(cov.store.Key()), realtime.StateName(cov.store.Status().State)
			has = cov.store.GetByName(ref.Namespace, ref.Name) != nil
		}
		dedicated := ""
		if ded != nil {
			dedicated = realtime.LogKey(ded.store.Key())
		}
		slox.Debug(ctx, "rt.objects.watch", "object", w.logName(), "need", fidelityName(need), "covering", served,
			"covering_state", state, "covering_has_object", has, "dedicated", dedicated, "why", why,
			"watch_ms", realtime.Ms(time.Since(start)))
	}
	go caught.Loop(ctx, "following an object", w.run)
	var once sync.Once
	return w, func() {
		once.Do(func() {
			close(w.quit)
			cancelCols()
			w.mu.Lock()
			w.closed = true
			cov, ded := w.cov, w.ded
			w.cov, w.ded = nil, nil
			if ded != nil {
				w.dedicatedFor += time.Since(ded.since)
			}
			acquired, held := w.dedicatedAcquired, w.dedicatedFor
			w.mu.Unlock()
			cov.drop()
			ded.drop()
			releaseCells()
			if w.dbg {
				slox.Debug(ctx, "rt.objects.unwatch", "object", w.logName(), "open_ms", realtime.Ms(time.Since(start)),
					"dedicated_acquired", acquired, "dedicated_ms", realtime.Ms(held))
			}
		})
	}, nil
}

// require holds cellIDs, leaving out the ones the Projector refuses.
func (o *Objects) require(gvr string, cellIDs []string) func() {
	if len(cellIDs) == 0 {
		return func() {}
	}
	if release, err := o.projector.Require(gvr, cellIDs); err == nil {
		return release
	}
	var releases []func()
	for _, id := range cellIDs {
		if release, err := o.projector.Require(gvr, []string{id}); err == nil {
			releases = append(releases, release)
		}
	}
	return func() {
		for _, r := range releases {
			r()
		}
	}
}

// refused: the Store holds nothing and will not soon (section 9.2).
func refused(s realtime.SourceState) bool {
	return s == realtime.StateForbidden || s == realtime.StateTooLarge
}

func loading(s realtime.SourceState) bool {
	return s == realtime.StateSyncing || s == realtime.StateRelisting || s == realtime.StateUnspecified
}

// better reports whether a is a better state of the object than b: higher
// fidelity, then a newer resourceVersion.
func better(a, b *realtime.Record) bool {
	if a == nil {
		return false
	}
	if b == nil || a.Fidelity() != b.Fidelity() {
		return b == nil || a.Fidelity() > b.Fidelity()
	}
	ra, errA := strconv.ParseUint(a.ResourceVersion, 10, 64)
	rb, errB := strconv.ParseUint(b.ResourceVersion, 10, 64)
	return errA == nil && errB == nil && ra > rb
}

func fidelityName(f realtime.Fidelity) string {
	switch f {
	case realtime.FidelityFull:
		return "full"
	case realtime.FidelityMetadata:
		return "metadata"
	}
	return "none"
}

// heldStore is one Store a watch holds a reference to.
type heldStore struct {
	store   realtime.Store
	release func()
	cancel  func()
	since   time.Time
}

func (h *heldStore) drop() {
	if h != nil {
		h.cancel()
		h.release()
	}
}

// objectWatch serves one name from its covering Store, a dedicated
// single-object Store, or both. The Stores' dispatchers only set a wake
// flag; the watch's own goroutine re-evaluates which Stores it needs and
// calls the subscribers, so a subscriber that blocks never holds up a Store.
type objectWatch struct {
	stores realtime.Stores
	ctx    context.Context
	dbg    bool
	ref    realtime.ObjectRef
	need   realtime.Fidelity
	subs   fanout[struct{}]
	wake   chan struct{}
	quit   chan struct{}
	opened time.Time

	mu     sync.Mutex
	cov    *heldStore
	ded    *heldStore
	closed bool
	// Debug totals.
	dedicatedAcquired int
	dedicatedFor      time.Duration
}

func (w *objectWatch) hold(st realtime.Store, release func()) *heldStore {
	h := &heldStore{store: st, release: release, since: time.Now()}
	_, h.cancel = st.Subscribe(w)
	return h
}

func (w *objectWatch) logName() string {
	return realtime.LogKey(realtime.SourceKey{Context: w.ref.Context, GVR: w.ref.GVR, Namespace: w.ref.Namespace}) + "/" + w.ref.Name
}

func (w *objectWatch) get(h *heldStore) *realtime.Record {
	if h == nil {
		return nil
	}
	return h.store.GetByName(w.ref.Namespace, w.ref.Name)
}

// dedicatedReason says why the watch needs its dedicated Store now, or ""
// when it does not (the rules on realtime.Objects).
func (w *objectWatch) dedicatedReason(cov, ded *heldStore) string {
	if cov == nil {
		return "no_covering_store"
	}
	rc, rd := w.get(cov), w.get(ded)
	switch {
	case rc != nil && rc.Fidelity() < w.need:
		return "covering_below_need"
	case rc == nil && loading(cov.store.Status().State):
		return "covering_loading_without_object"
	case ded != nil && better(rd, rc):
		return "dedicated_ahead"
	}
	return ""
}

// evaluate drops a refused covering Store and acquires or releases the
// dedicated one. It runs on Watch's goroutine before run starts, then only
// on run's, so it never races itself. It returns the reason for the
// dedicated Store, or why there is none.
func (w *objectWatch) evaluate() string {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return "closed"
	}
	cov, ded := w.cov, w.ded
	if cov != nil && refused(cov.store.Status().State) {
		w.cov = nil
		w.mu.Unlock()
		if w.dbg {
			slox.Debug(w.ctx, "rt.objects.covering.drop", "object", w.logName(), "store", realtime.LogKey(cov.store.Key()),
				"state", realtime.StateName(cov.store.Status().State))
		}
		cov.drop()
		return w.evaluate()
	}
	w.mu.Unlock()
	why := w.dedicatedReason(cov, ded)
	switch {
	case why != "" && ded == nil:
		st, release, err := w.stores.Acquire(w.ctx, realtime.SingleObjectKey(w.ref))
		if err != nil {
			return "dedicated_refused"
		}
		h := w.hold(st, release)
		w.mu.Lock()
		if w.closed {
			w.mu.Unlock()
			h.drop()
			return "closed"
		}
		w.ded = h
		w.dedicatedAcquired++
		w.mu.Unlock()
		if w.dbg {
			slox.Debug(w.ctx, "rt.objects.dedicated", "object", w.logName(), "action", "acquire", "why", why,
				"store", realtime.LogKey(st.Key()), "since_watch_ms", realtime.Ms(time.Since(w.opened)))
		}
	case why == "" && ded != nil:
		w.mu.Lock()
		w.ded = nil
		w.dedicatedFor += time.Since(ded.since)
		w.mu.Unlock()
		ded.drop()
		if w.dbg {
			why := "covering_loaded_without_object"
			if w.get(cov) != nil {
				why = "covering_has_object"
			}
			slox.Debug(w.ctx, "rt.objects.dedicated", "object", w.logName(), "action", "release", "why", why,
				"store", realtime.LogKey(ded.store.Key()), "held_ms", realtime.Ms(time.Since(ded.since)))
		}
	}
	if why == "" {
		if w.get(cov) != nil {
			return "covering_has_object"
		}
		return "covering_without_object"
	}
	return why
}

func (w *objectWatch) concerns(r *realtime.Record) bool {
	return r != nil && r.Namespace == w.ref.Namespace && r.Name == w.ref.Name
}

func (w *objectWatch) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *objectWatch) OnChanges(changes []realtime.Change) {
	for _, c := range changes {
		if w.concerns(c.Old) || w.concerns(c.New) {
			w.signal()
			return
		}
	}
}

func (w *objectWatch) OnStatus(realtime.Status) { w.signal() }

func (w *objectWatch) run() {
	for {
		select {
		case <-w.quit:
			return
		case <-w.wake:
			w.evaluate()
			w.subs.Publish(struct{}{})
		}
	}
}

func (w *objectWatch) Current() (*realtime.Record, realtime.Status) {
	w.mu.Lock()
	cov, ded := w.cov, w.ded
	w.mu.Unlock()
	return pickCurrent(w.get(cov), status(cov), cov != nil, w.get(ded), status(ded), ded != nil)
}

func status(h *heldStore) realtime.Status {
	if h == nil {
		return realtime.Status{}
	}
	return h.store.Status()
}

// pickCurrent applies the Current rule on realtime.Objects: c is the
// covering Store's answer, d the dedicated one's.
func pickCurrent(rc *realtime.Record, sc realtime.Status, hasC bool, rd *realtime.Record, sd realtime.Status, hasD bool) (*realtime.Record, realtime.Status) {
	switch {
	case rc != nil && !better(rd, rc):
		return rc, sc
	case rd != nil:
		return rd, sd
	case hasC && !loading(sc.State):
		return nil, sc
	case hasD && !loading(sd.State):
		return nil, sd
	case hasC:
		return nil, sc
	}
	return nil, sd
}

func (w *objectWatch) Subscribe(fn func()) func() {
	return w.subs.Subscribe(func(struct{}) { fn() })
}
