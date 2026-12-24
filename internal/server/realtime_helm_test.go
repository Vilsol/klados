package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
)

// syntheticDeps is the app over a synthetic API server, connected under the
// context "fake" as --fake-cluster does. The server closes after the app, so
// no watch is left open on it.
func syntheticDeps(t *testing.T, cfg synthetic.Config) (Deps, string) {
	t.Helper()
	srv := httptest.NewServer(synthetic.New(cfg).Handler())
	t.Cleanup(srv.Close)
	_, _, deps := bootstrapDeps(t)
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	testza.AssertNoError(t, synthetic.WriteKubeconfig(kubeconfig, "fake", srv.URL))
	mgr := deps.App.ClusterManager()
	testza.AssertNoError(t, mgr.LoadKubeconfigs([]string{kubeconfig}))
	id := firstID(t, mgr, "fake")
	testza.AssertNoError(t, mgr.Connect(context.Background(), id))
	_, err := mgr.DiscoverResources(id)
	testza.AssertNoError(t, err)
	return deps, id
}

// helmDescriptor is the descriptor the frontend's sidebar and list page use
// for Helm releases; its GVR is what the list opens.
func helmDescriptor(t *testing.T, deps Deps) *resource.Descriptor {
	t.Helper()
	for _, d := range deps.Resource.Registry().List() {
		if d.IsVirtual && d.GroupLabel == "Helm" {
			return d
		}
	}
	t.Fatal("no Helm releases descriptor")
	return nil
}

func cellText(rec *realtime.Record, col string) string {
	i, ok := rec.Columns.Index(col)
	if !ok {
		return "<no column " + col + ">"
	}
	switch c := rec.Cells[i]; c.Kind() {
	case realtime.CellString:
		return c.Str()
	case realtime.CellTime:
		return c.Time().Format(time.RFC3339)
	default:
		return fmt.Sprintf("<cell kind %d>", c.Kind())
	}
}

// The Helm releases list on the realtime engine, opened by the GVR the
// frontend uses: one row per release (latest revision) with the enricher's
// columns, sortable, served from the release Secrets of a fake cluster.
func TestRealtimeHelmReleasesList(t *testing.T) {
	// 23 release Secrets: seven releases with three revisions, the eighth
	// with two; release-00003 failed.
	deps, fake := syntheticDeps(t, synthetic.Config{
		Count:      map[string]int{synthetic.GVRSecrets: 30, synthetic.GVRPods: 1},
		Namespaces: 3, HelmSecrets: 23, HelmPayloadBytes: 4096,
	})
	gvr := helmDescriptor(t, deps).GVR()
	// A virtual kind loads by DefaultPlan whatever the settings say.
	testza.AssertNoError(t, deps.Config.SetRealtimeLoading(config.LoadingConfig{MetadataFirst: new(true)}))
	realtimetest.Eventually(t, "metadata first", func() bool { return deps.Realtime.Plans.Plan(fake, "core.v1.pods").First != nil })
	testza.AssertEqual(t, realtime.DefaultPlan(), deps.Realtime.Plans.Plan(fake, gvr))

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	v, release, err := deps.Realtime.Views.Acquire(ctx, realtime.Query{
		Scope: realtime.Scope{Context: fake, GVR: gvr},
		Sort:  realtime.Sort{ColumnID: "Name", Descending: true},
	})
	testza.AssertNoError(t, err)
	defer release()

	var keys []realtime.ObjectKey
	for ctx.Err() == nil {
		keys, _, _ = v.Keys(0, 0)
		if len(keys) == 8 && v.Status().State == realtime.StateLive {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := v.Status()
	testza.AssertEqual(t, 8, len(keys), "rows of %s; status %v %q", gvr, st.State, st.Message)

	var names []string
	for _, k := range keys {
		names = append(names, k.Name)
	}
	want := []string{"release-00007", "release-00006", "release-00005", "release-00004", "release-00003", "release-00002", "release-00001", "release-00000"}
	testza.AssertEqual(t, want, names, "sorted by name, descending")

	byName := map[string]*realtime.Record{}
	for _, k := range keys {
		rec := v.Get(k.UID)
		testza.AssertNotNil(t, rec, k.Name)
		byName[k.Name] = rec
	}
	r0 := byName["release-00000"]
	testza.AssertEqual(t, "release-00000", cellText(r0, "Name"))
	testza.AssertNotEqual(t, "", cellText(r0, "Namespace"))
	testza.AssertEqual(t, "Deployed", cellText(r0, "Status"))
	testza.AssertEqual(t, "rev 3", cellText(r0, "Revision"))
	testza.AssertEqual(t, "chart-0-1.3.0", cellText(r0, "Chart"))
	testza.AssertEqual(t, "2.0", cellText(r0, "App Version"))
	testza.AssertNotEqual(t, "", cellText(r0, "Last Deployed"))
	testza.AssertEqual(t, "Failed", cellText(byName["release-00003"], "Status"))
	testza.AssertEqual(t, "rev 2", cellText(byName["release-00007"], "Revision"))

	// The object the drawer gets is the release, with the descriptor's
	// apiVersion and kind, and none of the Secret's data.
	var obj map[string]any
	testza.AssertNoError(t, json.Unmarshal(r0.Object.JSON(), &obj))
	testza.AssertEqual(t, "helm/v1", obj["apiVersion"])
	testza.AssertEqual(t, "HelmRelease", obj["kind"])
	testza.AssertNil(t, obj["data"])
}
