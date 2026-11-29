package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// Review wave 7: one view naming 5,000 namespaces, for a user without a
// cluster-wide list (what cluster.RealtimeInfo reports), started 5,000 API
// watches.
func TestOneScopeStartsABoundedNumberOfSources(t *testing.T) {
	info := realtimetest.NewClusterInfo()
	info.SetAccess("c", "core.v1.pods", realtime.ListAccess{ClusterWideDenied: true, Namespaces: []string{"zz-default"}})
	srcs := realtimetest.NewSources()
	stores := store.New(context.Background(), store.Config{Info: info, Projector: realtimetest.NewProjector(), Sources: srcs.Factory, Budget: -1})
	t.Cleanup(stores.Close)
	ns := make([]string, 5000)
	for i := range ns {
		ns[i] = fmt.Sprintf("n%04d", i)
	}
	ns = append(ns, "zz-default")
	cov, release, err := stores.AcquireScope(context.Background(), realtime.Scope{Context: "c", GVR: "core.v1.pods", Namespaces: ns})
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	time.Sleep(100 * time.Millisecond)
	testza.AssertEqual(t, realtime.MaxNamespacedStores, len(srcs.Keys()))
	cs := cov.Current()
	testza.AssertEqual(t, realtime.MaxNamespacedStores, len(cs.Stores))
	testza.AssertNotEqual(t, "", cs.Partial, "the namespaces left out are not reported")
	testza.AssertTrue(t, slices.Contains(srcs.Keys(), realtime.SourceKey{Context: "c", GVR: "core.v1.pods", Namespace: "zz-default"}),
		"a namespace the permissions name was left out for one they do not")
}
