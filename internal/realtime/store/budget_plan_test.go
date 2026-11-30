package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

func planFixture(t *testing.T, cfg store.Config) (*realtimetest.StoresFixture, *store.Stores) {
	var s *store.Stores
	f := realtimetest.NewStoresFixture(t, func(t *testing.T, deps realtimetest.StoresDeps) realtime.Stores {
		cfg.Info, cfg.Projector, cfg.Sources, cfg.Plans = deps.Info, deps.Projector, deps.Sources, deps.Plans
		if cfg.Grace == 0 {
			cfg.Grace = time.Minute
		}
		s = store.New(context.Background(), cfg)
		t.Cleanup(s.Close)
		return s
	})
	return f, s
}

func payloadObjs(n int) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	for i := range n {
		o := realtimetest.Obj(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("p%d", i), "5", int64(i))
		_ = unstructured.SetNestedField(o.Object, strings.Repeat("x", 2000), "spec", "payload")
		out = append(out, o)
	}
	return out
}

func labelledMetaObjs(n int) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	for i := range n {
		o := realtimetest.MetaObj(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("p%d", i), "5")
		o.SetLabels(map[string]string{"app": strings.Repeat("l", 400) + fmt.Sprint(i)})
		out = append(out, o)
	}
	return out
}

// A Store whose steady state fits the budget, but whose two sweeps together
// do not, sheds the first sweep's bytes the full step has replaced instead
// of going rows-only, and keeps its objects after retirement, as the same
// objects loaded without a plan would.
func TestTheOverlapOfTwoSweepsDoesNotLeaveAStoreRowsOnly(t *testing.T) {
	key := realtimetest.Key("")
	g, _ := planFixture(t, store.Config{Budget: -1})
	ctl, _ := g.Acquire(key)
	g.Snapshot(key, realtimetest.FullStep, "10", payloadObjs(30)...)
	realtimetest.Eventually(t, "control loaded", func() bool { return ctl.(*store.Store).Len() == 30 })
	steady := ctl.(*store.Store).Bytes()

	f, s := planFixture(t, store.Config{Budget: -1})
	f.Plans.Set(key.Context, key.GVR, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways))
	acquired, _ := f.Acquire(key)
	st := acquired.(*store.Store)
	f.Snapshot(key, realtimetest.FirstStep, "10", labelledMetaObjs(30)...)
	realtimetest.Eventually(t, "first loaded", func() bool { return st.Len() == 30 })
	limit := steady + st.Bytes()/2
	s.SetBudget(limit)
	f.PushStep(key, realtimetest.FullStep, func(sk realtime.Sink) {
		sk.BeginReplace()
		for _, o := range payloadObjs(30) {
			sk.Upsert(o)
		}
	})
	realtimetest.Eventually(t, "upgraded and under budget", func() bool {
		r := st.Get("u29")
		return r != nil && !r.MetadataOnly && s.Stats().Bytes <= limit
	})
	// The entries that lost their bytes are not shown: a column-set change
	// needs no relist for them.
	f.Proj.SetColumns(key.GVR, []string{"name", "n", "metadata.uid"})
	realtimetest.Eventually(t, "backfilled", func() bool {
		c, ok := st.Get("u29").Cell("metadata.uid")
		return ok && c.Str() == "u29"
	})
	realtimetest.Never(t, "a relist", 100*time.Millisecond, func() bool {
		return f.Sources.StartedStep(key, realtimetest.FullStep) > 1 || f.Sources.StartedStep(key, realtimetest.FirstStep) > 1
	})
	f.PushStep(key, realtimetest.FullStep, func(sk realtime.Sink) {
		sk.EndReplace("11")
		sk.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(t, "retired", func() bool { return st.Status().Details == (realtime.Details{}) })
	s.SetBudget(limit)
	realtimetest.Never(t, "rows-only", 300*time.Millisecond, st.RowsOnly)
	if r := st.Get("u0"); r == nil || r.Object == nil || r.MetadataOnly {
		t.Fatal("the Store lost its objects")
	}
}
