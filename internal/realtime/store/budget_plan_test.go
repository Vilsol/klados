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

func metaObjs(n int) []*unstructured.Unstructured {
	var out []*unstructured.Unstructured
	for i := range n {
		out = append(out, realtimetest.MetaObj(fmt.Sprintf("u%d", i), "ns", fmt.Sprintf("p%d", i), "5"))
	}
	return out
}

// A Store whose steady state fits the budget never ends rows-only because
// both sweeps hold the objects for a while, whatever the margin: a step's
// entry replaces the first sweep's, so the overlap holds no more than the
// steady state. It keeps its objects after retirement, as the same objects
// loaded without a plan would. The margins include the final review's
// re-check case (half the metadata Records' overhead without their bytes).
func TestTheOverlapOfTwoSweepsDoesNotLeaveAStoreRowsOnly(t *testing.T) {
	key := realtimetest.Key("")
	g, _ := planFixture(t, store.Config{Budget: -1})
	ctl, _ := g.Acquire(key)
	g.Snapshot(key, realtimetest.FullStep, "10", payloadObjs(30)...)
	realtimetest.Eventually(t, "control loaded", func() bool { return ctl.(*store.Store).Len() == 30 })
	steady := ctl.(*store.Store).Bytes()

	for _, tc := range []struct {
		name     string
		labelled bool
		// limit from the steady size, the metadata sweep's size and its
		// size without object bytes.
		limit func(steady, meta, bare int64) int64
	}{
		{"no margin", false, func(steady, _, _ int64) int64 { return steady }},
		{"half the bare metadata Records", false, func(steady, _, bare int64) int64 { return steady + bare/2 }},
		{"half the metadata sweep", true, func(steady, meta, _ int64) int64 { return steady + meta/2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := planFixture(t, store.Config{Budget: -1})
			f.Plans.Set(key.Context, key.GVR, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways))
			acquired, _ := f.Acquire(key)
			st := acquired.(*store.Store)
			metas := metaObjs(30)
			if tc.labelled {
				metas = labelledMetaObjs(30)
			}
			f.Snapshot(key, realtimetest.FirstStep, "10", metas...)
			realtimetest.Eventually(t, "first loaded", func() bool { return st.Len() == 30 })
			meta, bare := st.Bytes(), st.Bytes()
			for i := range 30 {
				bare -= int64(len(st.Get(fmt.Sprintf("u%d", i)).Object))
			}
			limit := tc.limit(steady, meta, bare)
			s.SetBudget(limit)
			rowsOnly := false
			f.PushStep(key, realtimetest.FullStep, func(sk realtime.Sink) {
				sk.BeginReplace()
				for _, o := range payloadObjs(30) {
					sk.Upsert(o)
					rowsOnly = rowsOnly || st.RowsOnly()
				}
			})
			realtimetest.Eventually(t, "upgraded and under budget", func() bool {
				r := st.Get("u29")
				rowsOnly = rowsOnly || st.RowsOnly()
				return r != nil && !r.MetadataOnly && s.Stats().Bytes <= limit
			})
			// A column-set change during the overlap needs no relist.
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
			if rowsOnly {
				t.Fatalf("rows-only during the overlap (steady %d, limit %d)", steady, limit)
			}
			if r := st.Get("u0"); r == nil || r.Object == nil || r.MetadataOnly {
				t.Fatal("the Store lost its objects")
			}
		})
	}
}
