package realtimetest

import (
	"context"
	"strconv"
	"sync"

	"github.com/Vilsol/klados/internal/realtime"
)

// ObjectsDeps is what an Objects implementation is built from in the
// conformance suite.
type ObjectsDeps struct {
	Stores    realtime.Stores
	Projector realtime.Projector
}

// RefObjects is the reference realtime.Objects.
type RefObjects struct{ deps ObjectsDeps }

func NewRefObjects(deps ObjectsDeps) *RefObjects { return &RefObjects{deps: deps} }

var _ realtime.Objects = (*RefObjects)(nil)

// ObjectKeyFor is the Store key Objects uses for ref when no Store covers
// it.
func ObjectKeyFor(ref realtime.ObjectRef) realtime.SourceKey { return realtime.SingleObjectKey(ref) }

func (o *RefObjects) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cellIDs []string) (realtime.ObjectWatch, func(), error) {
	if !validGVR(ref.GVR) {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "malformed GVR %q", ref.GVR)
	}
	releaseReq := o.require(ref.GVR, cellIDs)
	w := &refWatch{stores: o.deps.Stores, ref: ref, need: need, wake: make(chan struct{}, 1), quit: make(chan struct{})}
	for _, key := range []realtime.SourceKey{
		{Context: ref.Context, GVR: ref.GVR},
		{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace},
	} {
		if st, release, ok := o.deps.Stores.AcquireExisting(ctx, key); ok {
			if !refStoreRefused(st.Status().State) {
				w.cov = w.hold(st, release)
				break
			}
			release()
		}
	}
	w.evaluate(ctx)
	go func() {
		for {
			select {
			case <-w.quit:
				return
			case <-w.wake:
				w.evaluate(ctx)
				w.subs.Publish(struct{}{})
			}
		}
	}()
	var once sync.Once
	return w, func() {
		once.Do(func() {
			close(w.quit)
			w.mu.Lock()
			w.closed = true
			held := []*refHeld{w.cov, w.ded}
			w.cov, w.ded = nil, nil
			w.mu.Unlock()
			for _, h := range held {
				h.drop()
			}
			releaseReq()
		})
	}, nil
}

// require holds cellIDs, leaving out the ones the Projector refuses.
func (o *RefObjects) require(gvr string, cellIDs []string) func() {
	if release, err := o.deps.Projector.Require(gvr, cellIDs); err == nil {
		return release
	}
	var releases []func()
	for _, id := range cellIDs {
		if release, err := o.deps.Projector.Require(gvr, []string{id}); err == nil {
			releases = append(releases, release)
		}
	}
	return func() {
		for _, r := range releases {
			r()
		}
	}
}

func refStoreRefused(s realtime.SourceState) bool {
	return s == realtime.StateForbidden || s == realtime.StateTooLarge
}

func refStoreLoading(s realtime.SourceState) bool {
	return s == realtime.StateSyncing || s == realtime.StateRelisting || s == realtime.StateUnspecified
}

// refBetter: higher fidelity, then a newer resourceVersion.
func refBetter(a, b *realtime.Record) bool {
	switch {
	case a == nil:
		return false
	case b == nil:
		return true
	case a.Fidelity() != b.Fidelity():
		return a.Fidelity() > b.Fidelity()
	}
	ra, errA := strconv.ParseUint(a.ResourceVersion, 10, 64)
	rb, errB := strconv.ParseUint(b.ResourceVersion, 10, 64)
	return errA == nil && errB == nil && ra > rb
}

type refHeld struct {
	store   realtime.Store
	release func()
	cancel  func()
}

func (h *refHeld) drop() {
	if h != nil {
		h.cancel()
		h.release()
	}
}

type refWatch struct {
	stores realtime.Stores
	ref    realtime.ObjectRef
	need   realtime.Fidelity
	subs   fanout[struct{}]
	wake   chan struct{}
	quit   chan struct{}

	mu       sync.Mutex
	cov, ded *refHeld
	closed   bool
}

func (w *refWatch) hold(st realtime.Store, release func()) *refHeld {
	h := &refHeld{store: st, release: release}
	_, h.cancel = st.Subscribe(w)
	return h
}

func (w *refWatch) get(h *refHeld) (*realtime.Record, realtime.Status) {
	if h == nil {
		return nil, realtime.Status{}
	}
	return h.store.GetByName(w.ref.Namespace, w.ref.Name), h.store.Status()
}

// evaluate applies the rules on realtime.Objects to the Stores held.
func (w *refWatch) evaluate(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if w.cov != nil && refStoreRefused(w.cov.store.Status().State) {
		w.cov.drop()
		w.cov = nil
	}
	rc, sc := w.get(w.cov)
	rd, _ := w.get(w.ded)
	need := w.cov == nil ||
		(rc != nil && rc.Fidelity() < w.need) ||
		(rc == nil && refStoreLoading(sc.State)) ||
		(w.ded != nil && refBetter(rd, rc))
	switch {
	case need && w.ded == nil:
		if st, release, err := w.stores.Acquire(ctx, ObjectKeyFor(w.ref)); err == nil {
			w.ded = w.hold(st, release)
		}
	case !need && w.ded != nil:
		w.ded.drop()
		w.ded = nil
	}
}

func (w *refWatch) concerns(r *realtime.Record) bool {
	return r != nil && r.Namespace == w.ref.Namespace && r.Name == w.ref.Name
}

func (w *refWatch) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *refWatch) OnChanges(changes []realtime.Change) {
	for _, c := range changes {
		if w.concerns(c.Old) || w.concerns(c.New) {
			w.signal()
			return
		}
	}
}

func (w *refWatch) OnStatus(realtime.Status) { w.signal() }

func (w *refWatch) Current() (*realtime.Record, realtime.Status) {
	w.mu.Lock()
	cov, ded := w.cov, w.ded
	w.mu.Unlock()
	rc, sc := w.get(cov)
	rd, sd := w.get(ded)
	switch {
	case rc != nil && !refBetter(rd, rc):
		return rc, sc
	case rd != nil:
		return rd, sd
	case cov != nil && !refStoreLoading(sc.State):
		return nil, sc
	case ded != nil && !refStoreLoading(sd.State):
		return nil, sd
	case cov != nil:
		return nil, sc
	}
	return nil, sd
}

func (w *refWatch) Subscribe(fn func()) func() {
	return w.subs.Subscribe(func(struct{}) { fn() })
}
