package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

func fixture(t *testing.T, cfg store.Config) (*realtimetest.StoresFixture, *store.Stores) {
	var s *store.Stores
	f := realtimetest.NewStoresFixture(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		cfg.Info, cfg.Projector, cfg.Sources = deps.Info, deps.Projector, deps.Sources
		if cfg.Grace == 0 {
			cfg.Grace = time.Minute
		}
		s = store.New(context.Background(), cfg)
		t.Cleanup(s.Close)
		return s
	})
	return f, s
}

func load(f *realtimetest.StoresFixture, key realtime.SourceKey, n int, payload int) {
	f.Push(key, func(s realtime.Sink) {
		s.BeginReplace()
		for i := range n {
			o := realtimetest.Obj(fmt.Sprintf("%s-u%d", key.Namespace, i), key.Namespace, fmt.Sprintf("p%d", i), "1", int64(i))
			if payload > 0 {
				_ = unstructured.SetNestedField(o.Object, noise(i, payload), "spec", "payload")
			}
			s.Upsert(o)
		}
		s.EndReplace("1")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(f.T, "loaded", func() bool {
		st := f.Stores.Lookup(key)
		return st != nil && st.(*store.Store).Len() == n
	})
}

func TestReferencesAndGraceUseTimerIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := fixture(t, store.Config{Grace: 500 * time.Millisecond})
		key := realtimetest.Key("a")
		_, r1, err := f.Stores.Acquire(context.Background(), key)
		testza.AssertNoError(t, err)
		_, r2, err := f.Stores.Acquire(context.Background(), key)
		testza.AssertNoError(t, err)
		load(f, key, 1, 0)
		src, err := f.Sources.Latest(key)
		testza.AssertNoError(t, err)

		r1()
		realtimetest.Never(t, "stopped while referenced", 600*time.Millisecond, src.Stopped)

		r2()
		time.Sleep(250 * time.Millisecond)
		_, r3, err := f.Stores.Acquire(context.Background(), key)
		testza.AssertNoError(t, err)
		r3()
		// The first release's timer would fire at 500 ms; only the second one,
		// at 750 ms, may stop the Store.
		time.Sleep(350 * time.Millisecond)
		testza.AssertFalse(t, src.Stopped(), "an outdated grace timer stopped the Store")
		testza.AssertNotNil(t, f.Stores.Lookup(key))
		realtimetest.Eventually(t, "stopped after the second grace", src.Stopped)
		testza.AssertEqual(t, 1, f.Sources.Started(key))
	})
}

// noise is n letters that do not compress.
func noise(seed, n int) string {
	rng := rand.New(rand.NewPCG(uint64(seed), 1))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + rng.IntN(26))
	}
	return string(b)
}

func TestBudgetEvictsIdleStoresFirst(t *testing.T) {
	f, s := fixture(t, store.Config{Budget: -1})
	a, b := realtimetest.Key("a"), realtimetest.Key("b")
	_, releaseA := f.Acquire(a)
	load(f, a, 40, 0)
	releaseA()
	stB, _ := f.Acquire(b)
	load(f, b, 40, 0)
	srcA, _ := f.Sources.Latest(a)

	s.SetBudget(stB.(*store.Store).Bytes() + 1000)
	realtimetest.Eventually(t, "idle store evicted", srcA.Stopped)
	testza.AssertNil(t, f.Stores.Lookup(a))
	testza.AssertFalse(t, stB.(*store.Store).RowsOnly())
	testza.AssertEqual(t, 40, stB.(*store.Store).Len())
}

func TestBudgetSwitchesToRowsOnly(t *testing.T) {
	f, s := fixture(t, store.Config{Budget: -1})
	key := realtimetest.Key("a")
	st, _ := f.Acquire(key)
	load(f, key, 30, 2000)
	before := st.(*store.Store).Bytes()
	testza.AssertFalse(t, st.Get("a-u0").Object.None())

	s.SetBudget(before / 2)
	realtimetest.Eventually(t, "rows-only", func() bool { return st.(*store.Store).RowsOnly() && st.Get("a-u0").Object.None() })
	testza.AssertTrue(t, st.(*store.Store).Bytes() <= before/2, "bytes %d of %d", st.(*store.Store).Bytes(), before)
	testza.AssertEqual(t, realtime.StateLive, st.Status().State)
	testza.AssertEqual(t, 30, st.(*store.Store).Len())
	c, ok := st.Get("a-u3").Cell("spec.n")
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, int64(3), c.Int())

	// New commits stay without bytes.
	f.Push(key, func(s realtime.Sink) { s.Upsert(realtimetest.Obj("a-u3", "a", "p3", "2", 33)) })
	realtimetest.Eventually(t, "update", func() bool { return st.Get("a-u3").ResourceVersion == "2" })
	testza.AssertTrue(t, st.Get("a-u3").Object.None())

	// A new column cannot be backfilled without bytes: the Store relists.
	f.Proj.SetColumns(key.GVR, []string{"metadata.name", "spec.n", "gen", "metadata.uid"})
	realtimetest.Eventually(t, "relist started", func() bool { return f.Sources.Started(key) == 2 })
	load(f, key, 30, 2000)
	realtimetest.Eventually(t, "new column after the relist", func() bool {
		c, ok := st.Get("a-u5").Cell("metadata.uid")
		return ok && c.Str() == "a-u5"
	})
}

func TestRowsOnlyStoreGetsItsObjectsBackWhenTheBudgetFrees(t *testing.T) {
	f, s := fixture(t, store.Config{Budget: -1})
	key := realtimetest.Key("a")
	st, _ := f.Acquire(key)
	load(f, key, 30, 2000)
	full := st.(*store.Store).Bytes()
	s.SetBudget(full / 2)
	realtimetest.Eventually(t, "rows-only", func() bool { return st.(*store.Store).RowsOnly() && st.Get("a-u0").Object.None() })

	s.SetBudget(full)
	realtimetest.Never(t, "restored without headroom", 50*time.Millisecond, func() bool { return !st.(*store.Store).RowsOnly() })
	s.SetBudget(4 * full)
	realtimetest.Eventually(t, "relisted for its objects", func() bool { return f.Sources.Started(key) == 2 })
	testza.AssertFalse(t, st.(*store.Store).RowsOnly())
	load(f, key, 30, 2000)
	realtimetest.Eventually(t, "objects back for unchanged records", func() bool {
		return !st.Get("a-u0").Object.None() && !st.Get("a-u29").Object.None()
	})
	testza.AssertEqual(t, 30, st.(*store.Store).Len())
}

func TestBudgetRefusesNewestStoreAndRetriesWhenFreed(t *testing.T) {
	f, s := fixture(t, store.Config{Budget: -1, Grace: 50 * time.Millisecond})
	a, b := realtimetest.Key("a"), realtimetest.Key("b")
	stA, releaseA := f.Acquire(a)
	load(f, a, 20, 0)
	stB, _ := f.Acquire(b)
	load(f, b, 10, 0)

	s.SetBudget(stA.(*store.Store).Bytes())
	realtimetest.Eventually(t, "b refused", func() bool { return stB.Status().State == realtime.StateTooLarge })
	testza.AssertEqual(t, 0, stB.(*store.Store).Len())
	testza.AssertEqual(t, realtime.StateLive, stA.Status().State)
	testza.AssertEqual(t, 20, stA.(*store.Store).Len())
	testza.AssertTrue(t, s.Stats().Bytes <= s.Stats().Budget)

	releaseA()
	realtimetest.Eventually(t, "b retried", func() bool { return f.Sources.Started(b) == 2 })
	load(f, b, 10, 0)
	testza.AssertEqual(t, realtime.StateLive, stB.Status().State)
}

func TestStripsWhatTheCacheNeverKeeps(t *testing.T) {
	f, _ := fixture(t, store.Config{})
	key := realtime.SourceKey{Context: "c", GVR: "core.v1.secrets", Namespace: "ns"}
	st, _ := f.Acquire(key)
	secret := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]any{
			"name": "s", "namespace": "ns", "uid": "u", "resourceVersion": "1",
			"annotations":   map[string]any{"kubectl.kubernetes.io/last-applied-configuration": "{huge}", "keep": "me"},
			"managedFields": []any{map[string]any{"manager": "kubectl"}},
		},
		"data":       map[string]any{"password": "aHVudGVyMg=="},
		"stringData": map[string]any{"token": "plain"},
	}}
	f.Push(key, func(s realtime.Sink) { s.Upsert(secret) })
	realtimetest.Eventually(t, "secret", func() bool { return st.Get("u") != nil })
	rec := st.Get("u")
	var stored map[string]any
	testza.AssertNoError(t, json.Unmarshal(rec.Object.JSON(), &stored))
	testza.AssertEqual(t, map[string]any{"password": ""}, stored["data"])
	testza.AssertEqual(t, map[string]any{"token": ""}, stored["stringData"])
	meta := stored["metadata"].(map[string]any)
	testza.AssertNil(t, meta["managedFields"])
	testza.AssertEqual(t, map[string]any{"keep": "me"}, meta["annotations"])
	testza.AssertEqual(t, map[string]string{"keep": "me"}, rec.Annotations)
	testza.AssertFalse(t, strings.Contains(string(rec.Object.JSON()), "aHVudGVyMg"))
}

func TestSharesIdenticalLabelSets(t *testing.T) {
	f, _ := fixture(t, store.Config{Workers: 1})
	key := realtimetest.Key("ns")
	st, _ := f.Acquire(key)
	f.Push(key, func(s realtime.Sink) {
		for _, uid := range []string{"a", "b"} {
			o := realtimetest.Obj(uid, "ns", uid, "1", 0)
			o.SetLabels(map[string]string{"app": "web", "pod-template-hash": "abc"})
			o.SetOwnerReferences(nil)
			_ = unstructured.SetNestedSlice(o.Object, []any{map[string]any{"uid": "rs-1", "kind": "ReplicaSet", "name": "web", "apiVersion": "apps/v1"}}, "metadata", "ownerReferences")
			s.Upsert(o)
		}
	})
	realtimetest.Eventually(t, "both", func() bool { return st.Get("a") != nil && st.Get("b") != nil })
	la, lb := st.Get("a").Labels, st.Get("b").Labels
	testza.AssertEqual(t, "web", la["app"])
	testza.AssertEqual(t, reflect.ValueOf(la).UnsafePointer(), reflect.ValueOf(lb).UnsafePointer(), "label maps not shared")
	testza.AssertEqual(t, []string{"rs-1"}, st.Get("a").OwnerUIDs)
	testza.AssertEqual(t, reflect.ValueOf(st.Get("a").OwnerUIDs).UnsafePointer(), reflect.ValueOf(st.Get("b").OwnerUIDs).UnsafePointer())
}

// A shrinking column set is served from cells already computed (at once
// here: no ShrinkDelay).
func TestColumnShrinkRemapsWithoutProjecting(t *testing.T) {
	f, _ := fixture(t, store.Config{ShrinkDelay: -1})
	key := realtimetest.Key("a")
	st, _ := f.Acquire(key)
	load(f, key, 20, 0)
	calls := f.Proj.ProjectCalls()
	f.Proj.SetColumns(key.GVR, []string{"spec.n", "metadata.name"})
	cur := f.Proj.Columns(key.GVR)
	realtimetest.Eventually(t, "remapped", func() bool {
		for i := range 20 {
			if st.Get(fmt.Sprintf("a-u%d", i)).Columns != cur {
				return false
			}
		}
		return true
	})
	testza.AssertEqual(t, calls, f.Proj.ProjectCalls())
	c, _ := st.Get("a-u7").Cell("spec.n")
	testza.AssertEqual(t, int64(7), c.Int())
}

func TestFieldSelectorsAreAllowListed(t *testing.T) {
	f, _ := fixture(t, store.Config{})
	for _, ok := range []string{"metadata.name=x", "spec.nodeName=n1,status.phase!=Running"} {
		_, release, err := f.Stores.Acquire(context.Background(), realtime.SourceKey{Context: "c", GVR: "core.v1.pods", FieldSelector: ok})
		testza.AssertNoError(t, err, ok)
		release()
	}
	for _, bad := range []string{"spec.secret=x", "metadata.name"} {
		_, _, err := f.Stores.AcquireScope(context.Background(), realtime.Scope{Context: "c", GVR: "core.v1.pods", FieldSelector: bad})
		testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(err), bad)
	}
}

func TestDeleteAndRecreateInOneSnapshot(t *testing.T) {
	f, _ := fixture(t, store.Config{})
	key := realtimetest.Key("ns")
	st, _ := f.Acquire(key)
	load(f, key, 3, 0)
	f.Push(key, func(s realtime.Sink) {
		s.BeginReplace()
		s.Upsert(realtimetest.Obj("ns-u0", "ns", "p0", "1", 0))
		o := realtimetest.Obj("new", "ns", "p1", "5", 0)
		o.SetUID(types.UID("new"))
		s.Upsert(o)
		s.EndReplace("5")
	})
	realtimetest.Eventually(t, "reconciled", func() bool {
		return st.Get("ns-u1") == nil && st.Get("ns-u2") == nil && st.Get("new") != nil && st.GetByName("ns", "p1").UID == "new"
	})
}
