package plugin

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/testenv"
)

// A panic of klados in a call of a guest is the error of that call.
func TestRuntime_APanicInACall(t *testing.T) {
	caught.Expect(t)
	r := newRuntimeIn(t, context.Background())
	r.calls, r.wake, r.stop, r.exited = make(chan *syncCall), make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	go r.run()
	defer func() { close(r.stop); <-r.exited }()
	testza.AssertErrorIs(t, r.do(t.Context(), func() error { panic("on purpose") }), caught.Err)
	ran := false
	testza.AssertNoError(t, r.do(t.Context(), func() error { ran = true; return nil }))
	testza.AssertTrue(t, ran)
}

// falling is the Coverage of a scope, which has one Store, and fails while falls is set.
type falling struct {
	realtime.Stores
	falls   atomic.Bool
	store   realtime.Store
	changed func()
}

func (c *falling) Subscribe(fn func()) func() { c.changed = fn; return func() {} }
func (c *falling) Current() realtime.CoverageState {
	return realtime.CoverageState{Stores: []realtime.Store{c.store}}
}

func (c *falling) AcquireScope(context.Context, realtime.Scope) (realtime.Coverage, func(), error) {
	return c, func() {}, nil
}

type fallingStore struct {
	realtime.Store
	c      *falling
	ended  atomic.Int32
	object *realtime.Record
}

func (s *fallingStore) Key() realtime.SourceKey {
	return realtime.SourceKey{Context: "c", GVR: "core.v1.pods"}
}

func (s *fallingStore) Subscribe(realtime.StoreListener) ([]*realtime.Record, func()) {
	if s.c.falls.Load() {
		panic("on purpose")
	}
	return []*realtime.Record{s.object}, func() { s.ended.Add(1) }
}

// What klados panics at while the Stores of a list become others is told, and tried
// again when they do so once more.
func TestEnrichment_APanicWhileTheStoresChange(t *testing.T) {
	count := caught.Expect(t)
	e := NewEnrichment(t.Context())
	defer e.Close()
	first, second := &fallingStore{object: &realtime.Record{UID: "a"}}, &fallingStore{object: &realtime.Record{UID: "b"}}
	c := &falling{store: first}
	first.c, second.c = c, c
	_, release, err := e.WrapStores(c).AcquireScope(t.Context(), realtime.Scope{})
	testza.AssertNoError(t, err)

	follows := func(s *fallingStore) bool {
		_, rec := e.held(kindKey{"c", "core.v1.pods"}, s.object.UID)
		return rec != nil
	}
	testza.AssertTrue(t, follows(first))
	c.falls.Store(true)
	c.store = second
	c.changed()
	testenv.Eventually(t, "the panic", func() bool { return count() == 1 })
	c.falls.Store(false)
	c.changed()
	testenv.Eventually(t, "the other Store", func() bool { return follows(second) && !follows(first) })
	release()
	testza.AssertEqual(t, int32(1), first.ended.Load())
	testza.AssertEqual(t, int32(1), second.ended.Load())
	testza.AssertEqual(t, 0, len(e.attached))
}
