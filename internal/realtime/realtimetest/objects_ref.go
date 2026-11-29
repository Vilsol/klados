package realtimetest

import (
	"context"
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

// ObjectKeyFor is the Store key Objects uses for ref when no warm Store
// covers it.
func ObjectKeyFor(ref realtime.ObjectRef) realtime.SourceKey {
	return realtime.SourceKey{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace, FieldSelector: "metadata.name=" + ref.Name}
}

func (o *RefObjects) Watch(ctx context.Context, ref realtime.ObjectRef, cellIDs []string) (realtime.ObjectWatch, func(), error) {
	key := ObjectKeyFor(ref)
	for _, warm := range []realtime.SourceKey{
		{Context: ref.Context, GVR: ref.GVR},
		{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace},
	} {
		if o.deps.Stores.Lookup(warm) != nil {
			key = warm
			break
		}
	}
	releaseReq := o.require(ref.GVR, cellIDs)
	store, releaseStore, err := o.deps.Stores.Acquire(ctx, key)
	if err != nil {
		releaseReq()
		return nil, nil, err
	}
	w := &refWatch{store: store, ref: ref}
	_, cancel := store.Subscribe(w)
	var once sync.Once
	return w, func() {
		once.Do(func() {
			cancel()
			releaseStore()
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

type refWatch struct {
	store realtime.Store
	ref   realtime.ObjectRef
	subs  fanout[struct{}]
}

func (w *refWatch) concerns(r *realtime.Record) bool {
	return r != nil && r.Namespace == w.ref.Namespace && r.Name == w.ref.Name
}

func (w *refWatch) OnChanges(changes []realtime.Change) {
	for _, c := range changes {
		if w.concerns(c.Old) || w.concerns(c.New) {
			w.subs.Publish(struct{}{})
			return
		}
	}
}

func (w *refWatch) OnStatus(realtime.Status) { w.subs.Publish(struct{}{}) }

func (w *refWatch) Current() (*realtime.Record, realtime.Status) {
	return w.store.GetByName(w.ref.Namespace, w.ref.Name), w.store.Status()
}

func (w *refWatch) Subscribe(fn func()) func() {
	return w.subs.Subscribe(func(struct{}) { fn() })
}
