package store_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// falls panics at the objects of one name.
type falls struct {
	realtime.Projector
	at       atomic.Pointer[string]
	panicked atomic.Int32
}

func (f *falls) Project(contextName, gvr string, cols *realtime.ColumnSet, obj *unstructured.Unstructured, partial *realtime.Partial) []realtime.Cell {
	if at := f.at.Load(); at != nil && obj.GetName() == *at {
		f.panicked.Add(1)
		panic("on purpose")
	}
	return f.Projector.Project(contextName, gvr, cols, obj, partial)
}

// An object that klados panics at is missing, and the Store says so; the others, and
// what comes after it, are there.
func TestAPanicAtAnObjectCostsThatObject(t *testing.T) {
	caught.Expect(t)
	proj := &falls{}
	name := "b"
	proj.at.Store(&name)
	f := realtimetest.NewStoresFixture(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		proj.Projector = deps.Projector
		s := store.New(t.Context(), store.Config{Info: deps.Info, Projector: proj, Sources: deps.Sources})
		t.Cleanup(s.Close)
		return s
	})
	key := realtimetest.Key("ns")
	st, release := f.Acquire(key)
	defer release()
	f.Push(key, func(s realtime.Sink) {
		s.BeginReplace()
		for _, name := range []string{"a", "b", "c"} {
			s.Upsert(realtimetest.Obj(name, "ns", name, "1", 0))
		}
		s.EndReplace("1")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(t, "the others, and the status", func() bool {
		s := st.Status()
		return s.State == realtime.StateLive && s.Message != "" && st.Get("a") != nil && st.Get("c") != nil
	})
	testza.AssertNil(t, st.Get("b"))
	f.Push(key, func(s realtime.Sink) { s.Upsert(realtimetest.Obj("d", "ns", "d", "2", 0)) })
	realtimetest.Eventually(t, "what comes later", func() bool { return st.Get("d") != nil })
}

// A new column that klados panics at is an error in that cell alone, and is not tried
// again and again.
func TestAPanicAtANewColumn(t *testing.T) {
	caught.Expect(t)
	proj := &falls{}
	f := realtimetest.NewStoresFixture(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		proj.Projector = deps.Projector
		s := store.New(t.Context(), store.Config{Info: deps.Info, Projector: proj, Sources: deps.Sources})
		t.Cleanup(s.Close)
		return s
	})
	key := realtimetest.Key("ns")
	st, release := f.Acquire(key)
	defer release()
	f.Live(key, [4]string{"a", "ns", "a", "1"}, [4]string{"b", "ns", "b", "1"})
	realtimetest.Eventually(t, "both", func() bool { return st.Get("a") != nil && st.Get("b") != nil })
	name := "b"
	proj.at.Store(&name)
	f.Proj.Offer(key.GVR, "metadata.uid")
	release2, err := proj.Require(key.GVR, []string{"metadata.uid"})
	testza.AssertNoError(t, err)
	defer release2()
	cell := func(uid string) realtime.CellKind {
		c, _ := st.Get(uid).Cell("metadata.uid")
		return c.Kind()
	}
	realtimetest.Eventually(t, "the new cells", func() bool { return cell("a") == realtime.CellString && cell("b") == realtime.CellError })
	testza.AssertEqual(t, "b", st.Get("b").Name)
	was := proj.panicked.Load()
	time.Sleep(200 * time.Millisecond)
	testza.AssertEqual(t, was, proj.panicked.Load(), "it is not tried again")
}

// A list says so for as long as an object is missing, and no longer: once klados could
// read it, or it is gone, or its cells are other ones.
func TestAListIsWholeAgain(t *testing.T) {
	caught.Expect(t)
	proj := &falls{}
	name := "b"
	f := realtimetest.NewStoresFixture(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		proj.Projector = deps.Projector
		s := store.New(t.Context(), store.Config{Info: deps.Info, Projector: proj, Sources: deps.Sources})
		t.Cleanup(s.Close)
		return s
	})
	key := realtimetest.Key("ns")
	st, release := f.Acquire(key)
	defer release()
	b := func(rv string) *unstructured.Unstructured { return realtimetest.Obj("b", "ns", "b", rv, 0) }
	list := func(rv string, objs ...*unstructured.Unstructured) {
		f.Push(key, func(s realtime.Sink) {
			s.BeginReplace()
			for _, obj := range append(objs, realtimetest.Obj("a", "ns", "a", "1", 0)) {
				s.Upsert(obj)
			}
			s.EndReplace(rv)
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
	}
	is := func(what string, whole bool) {
		t.Helper()
		realtimetest.Eventually(t, what, func() bool {
			s := st.Status()
			return s.State == realtime.StateLive && (s.Message == "") == whole
		})
	}
	breaks := func(rv string) {
		t.Helper()
		proj.at.Store(&name)
		f.Push(key, func(s realtime.Sink) { s.Upsert(b(rv)) })
		is("a list that lacks one at "+rv, false)
	}
	list("1", b("1"))
	is("a whole list", true)

	breaks("2")
	testza.AssertEqual(t, "1", st.Get("b").ResourceVersion)
	proj.at.Store(nil)
	f.Push(key, func(s realtime.Sink) { s.Upsert(b("3")) })
	is("the object that changed", true)
	testza.AssertEqual(t, "3", st.Get("b").ResourceVersion)

	breaks("4")
	f.Push(key, func(s realtime.Sink) { s.Delete("b", "5") })
	is("the object that was deleted", true)

	breaks("6")
	list("7")
	is("the object that is in no list", true)

	breaks("8")
	proj.at.Store(nil)
	list("9", b("8"))
	is("the object that is listed again", true)

	// The cause was a column, which is gone: klados lists again by itself.
	breaks("10")
	proj.at.Store(nil)
	src, err := f.Sources.Latest(key)
	testza.AssertNoError(t, err)
	f.Proj.Offer(key.GVR, "metadata.uid")
	release2, err := proj.Require(key.GVR, []string{"metadata.uid"})
	testza.AssertNoError(t, err)
	defer release2()
	realtimetest.Eventually(t, "a list of its own", func() bool {
		now, err := f.Sources.Latest(key)
		return err == nil && now != src
	})
	list("11", b("10"))
	is("the object after another column", true)
}
