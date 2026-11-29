package store

import (
	"context"
	"sync"

	"github.com/Vilsol/klados/internal/realtime"
)

// Objects is the realtime.Objects of the app: single-object watches served
// from a warm Store covering the object, or from a single-object Store.
type Objects struct {
	stores    realtime.Stores
	projector realtime.Projector
}

var _ realtime.Objects = (*Objects)(nil)

func NewObjects(stores realtime.Stores, projector realtime.Projector) *Objects {
	return &Objects{stores: stores, projector: projector}
}

// ObjectKey is the key of the single-object Store for ref.
func ObjectKey(ref realtime.ObjectRef) realtime.SourceKey {
	return realtime.SourceKey{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace, FieldSelector: "metadata.name=" + ref.Name}
}

func (o *Objects) Watch(ctx context.Context, ref realtime.ObjectRef, cellIDs []string) (realtime.ObjectWatch, func(), error) {
	if !validGVR(ref.GVR) {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "malformed GVR %q", ref.GVR)
	}
	if ref.Name == "" {
		return nil, nil, realtime.Errorf(realtime.CodeInvalidArgument, "object name is empty")
	}
	key := ObjectKey(ref)
	for _, warm := range []realtime.SourceKey{
		{Context: ref.Context, GVR: ref.GVR},
		{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace},
	} {
		if o.stores.Lookup(warm) != nil {
			key = warm
			break
		}
	}
	releaseCells := o.require(ref.GVR, cellIDs)
	st, releaseStore, err := o.stores.Acquire(ctx, key)
	if err != nil {
		releaseCells()
		return nil, nil, err
	}
	w := &objectWatch{store: st, ref: ref, wake: make(chan struct{}, 1), quit: make(chan struct{})}
	_, cancel := st.Subscribe(w)
	go w.run()
	var once sync.Once
	return w, func() {
		once.Do(func() {
			cancel()
			close(w.quit)
			releaseStore()
			releaseCells()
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

// objectWatch filters its Store's commits down to one name. The Store's
// dispatcher only sets a wake flag; the watch's own goroutine calls the
// subscribers, so a subscriber that blocks never holds up the Store.
type objectWatch struct {
	store realtime.Store
	ref   realtime.ObjectRef
	subs  fanout[struct{}]
	wake  chan struct{}
	quit  chan struct{}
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
			w.subs.Publish(struct{}{})
		}
	}
}

func (w *objectWatch) Current() (*realtime.Record, realtime.Status) {
	return w.store.GetByName(w.ref.Namespace, w.ref.Name), w.store.Status()
}

func (w *objectWatch) Subscribe(fn func()) func() {
	return w.subs.Subscribe(func(struct{}) { fn() })
}
