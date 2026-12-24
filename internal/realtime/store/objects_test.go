package store_test

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// A covering Store below the watch's need (rows-only here, metadata-only
// later) serves cells at once; a watch that needs the object gets it from a
// dedicated single-object Store, and one that needs cells only starts none.
func TestObjectWatchBelowNeedUsesADedicatedStore(t *testing.T) {
	f, s := fixture(t, store.Config{Budget: -1})
	key := realtimetest.Key("a")
	st, _ := f.Acquire(key)
	load(f, key, 30, 2000)
	s.SetBudget(st.(*store.Store).Bytes() / 2)
	realtimetest.Eventually(t, "rows-only", func() bool {
		r := st.GetByName("a", "p3")
		return st.(*store.Store).RowsOnly() && r != nil && r.Object.None()
	})
	objs := store.NewObjects(s, f.Proj)
	ref := realtime.ObjectRef{Context: "c", GVR: "core.v1.pods", Namespace: "a", Name: "p3"}

	cells, releaseCells, err := objs.Watch(context.Background(), ref, realtime.FidelityNone, nil)
	testza.AssertNoError(t, err)
	t.Cleanup(releaseCells)
	rec, _ := cells.Current()
	testza.AssertNotNil(t, rec)
	testza.AssertEqual(t, 0, f.Sources.Started(store.ObjectKey(ref)), "a cells-only watch started a Source")

	full, releaseFull, err := objs.Watch(context.Background(), ref, realtime.FidelityFull, nil)
	testza.AssertNoError(t, err)
	t.Cleanup(releaseFull)
	rec, _ = full.Current()
	testza.AssertEqual(t, realtime.FidelityNone, rec.Fidelity(), "the rows-only Record is served until a better one arrives")
	f.Live(store.ObjectKey(ref), [4]string{"a-u3", "a", "p3", "1"})
	realtimetest.Eventually(t, "the object from the dedicated Store", func() bool {
		r, _ := full.Current()
		return r != nil && r.Fidelity() == realtime.FidelityFull
	})
}
