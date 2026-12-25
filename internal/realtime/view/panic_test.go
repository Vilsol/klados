package view

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// falls panics the next times that it is asked for columns.
type falls struct {
	realtime.Projector
	times atomic.Int32
}

func (f *falls) Columns(gvr string) *realtime.ColumnSet {
	if f.times.Add(-1) >= 0 {
		panic("on purpose")
	}
	return f.Projector.Columns(gvr)
}

func TestAPanicOfAView(t *testing.T) {
	caught.Expect(t)
	proj := &falls{}
	f := realtimetest.NewViewsFixture(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		proj.Projector = deps.Projector
		return New(context.Background(), deps.Stores, proj)
	})
	key := realtimetest.Key("")
	f.Acquire(key)
	f.Live(key, [4]string{"a", "ns", "a", "1"}, [4]string{"b", "ns", "b", "1"})
	q := realtime.Query{Scope: pods()}
	v, release := f.View(q)
	live := func(v realtime.View, n int) func() bool {
		return func() bool {
			return v.Status().State == realtime.StateLive && v.Window(realtime.WindowRequest{}).Total == n
		}
	}
	realtimetest.Eventually(t, "live", live(v, 2))

	// Once: the next step builds it anew, with what it missed.
	proj.times.Store(1)
	f.Push(key, func(s realtime.Sink) { s.Upsert(realtimetest.Obj("c", "ns", "c", "2", 0)) })
	realtimetest.Eventually(t, "live again", live(v, 3))

	// Twice: it says that it failed, and who asks again gets another one.
	proj.times.Store(2)
	f.Push(key, func(s realtime.Sink) { s.Upsert(realtimetest.Obj("d", "ns", "d", "3", 0)) })
	realtimetest.Eventually(t, "the failure", func() bool { return v.Status().State == realtime.StateError })
	testza.AssertEqual(t, caught.Err.Error(), v.Status().Message)
	again, _ := f.View(q)
	testza.AssertFalse(t, v == again)
	realtimetest.Eventually(t, "the other one", live(again, 4))
	release()
}

// What a Store could not read is missing in a View, which has the order of the user all
// the same.
func TestAViewOfAStoreThatLacksAnObject(t *testing.T) {
	f := fixture(t)
	key := realtimetest.Key("")
	f.Acquire(key)
	f.Push(key, func(s realtime.Sink) {
		s.BeginReplace()
		s.Upsert(realtimetest.Obj("a", "ns", "a", "1", 0))
		s.Upsert(realtimetest.Obj("b", "ns", "b", "1", 1))
		s.EndReplace("1")
		s.SetStatus(realtime.Status{State: realtime.StateLive, Message: "one is missing"})
	})
	v, _ := f.View(realtime.Query{Scope: pods(), Sort: realtime.Sort{ColumnID: "metadata.name", Descending: true}})
	realtimetest.Eventually(t, "the order, and what is missing", func() bool {
		st := v.Status()
		return st.State == realtime.StatePartial && st.Message == "one is missing" && slices.Equal(uidsOf(v.Window(realtime.WindowRequest{Limit: 10}).Records), []string{"b", "a"})
	})
}

// Whoever reads the rows does not wait for a lock that a panic left.
func TestSwap_AfterAPanicTheRowsCanBeRead(t *testing.T) {
	f := &family{}
	testza.AssertPanics(t, func() { f.swap(func() { panic("on purpose") }) })
	testza.AssertTrue(t, f.mu.TryLock())
}
