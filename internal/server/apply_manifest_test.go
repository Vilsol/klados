package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
)

func manifestOf(t *testing.T, res *kladosv1.JsonResponse, err error) (out services.ManifestResult) {
	t.Helper()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &out))
	return out
}

const threeMaps = `{apiVersion: v1, kind: ConfigMap, metadata: {name: one, namespace: ns-000}}
---
{apiVersion: v1, kind: ConfigMap, metadata: {name: two, namespace: ns-000}, data: {size: "3"}}
---
{apiVersion: v1, kind: ConfigMap, metadata: {name: three, namespace: ns-000}}
`

// The question goes to the browser and the answer comes back, and a read-only
// cluster answers a trial.
func TestApplyManifest_QuestionAndAnswer(t *testing.T) {
	c, srv, _, id := oneCluster(t, synthetic.New(synthetic.Config{Namespaces: 1}).Handler(), nil)
	ctx := context.Background()
	testza.AssertNoError(t, srv.deps.App.ClusterManager().Connect(ctx, id))
	object, err := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "data": map[string]any{"size": "5"},
		"metadata": map[string]any{"name": "two", "namespace": "ns-000", "annotations": map[string]any{synthetic.ManagersAnnotation: `{"data.size":"hpa"}`}},
	})
	testza.AssertNoError(t, err)
	_, err = c.resource.CreateResource(ctx, &kladosv1.MutateResourceRequest{Context: id, Gvr: "core.v1.configmaps", Namespace: "ns-000", ObjectJson: object})
	testza.AssertNoError(t, err)

	req := &kladosv1.ApplyManifestRequest{Context: id, YamlContent: threeMaps}
	res, err := c.resource.ApplyManifest(ctx, req)
	asked := manifestOf(t, res, err)
	testza.AssertFalse(t, asked.Sent)
	testza.AssertEqual(t, []services.FieldConflict{{Field: "data.size", Manager: "hpa", From: `"5"`, To: `"3"`}}, asked.Objects[1].Conflicts)

	setReadOnly := func(on bool) {
		testza.AssertNoError(t, srv.deps.App.Config().Update(func(c *config.Config) { c.ReadOnly = on }))
	}
	setReadOnly(true)
	req.Answers = []*kladosv1.ManifestAnswer{{Object: 0, Done: true}, {Object: 1, Ticket: asked.Objects[1].Ticket}}
	_, err = c.resource.ApplyManifest(ctx, req)
	testza.AssertTrue(t, isPermissionDenied(err), "%v", err)
	res, err = c.resource.TryManifest(ctx, req)
	tried := manifestOf(t, res, err)
	testza.AssertFalse(t, tried.Sent)
	testza.AssertEqual(t, "created", tried.Objects[2].Action)
	testza.AssertEqual(t, asked.Objects[1].Ticket, tried.Objects[1].Ticket)

	setReadOnly(false)
	res, err = c.resource.ApplyManifest(ctx, req)
	sent := manifestOf(t, res, err)
	testza.AssertTrue(t, sent.Sent)
	testza.AssertEqual(t, []int{1, 2}, []int{sent.Objects[0].Object, sent.Objects[1].Object})
	testza.AssertEqual(t, "configured created", sent.Objects[0].Action+" "+sent.Objects[1].Action)
}

// When the cluster goes away in the middle it is known of each object whether it
// was applied.
func TestApplyManifest_ClusterGoesAway(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	api := synthetic.New(synthetic.Config{Namespaces: 1}).Handler()
	c, srv, outage, id := oneCluster(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && r.URL.Query().Get("dryRun") == "" && r.URL.Path == "/api/v1/namespaces/ns-000/configmaps/two" {
			arrived <- struct{}{}
			<-release
		}
		api.ServeHTTP(w, r)
	}), nil)
	defer close(release)
	ctx := context.Background()
	testza.AssertNoError(t, srv.deps.App.ClusterManager().Connect(ctx, id))
	done := make(chan services.ManifestResult, 1)
	go func() {
		res, err := c.resource.ApplyManifest(ctx, &kladosv1.ApplyManifestRequest{Context: id, YamlContent: threeMaps})
		done <- manifestOf(t, res, err)
	}()
	<-arrived
	outage.Refuse()
	got := <-done
	testza.AssertTrue(t, got.Sent)
	testza.AssertEqual(t, "created", got.Objects[0].Action)
	testza.AssertContains(t, got.Objects[1].Error, "was already sent and may still take effect")
	testza.AssertEqual(t, []bool{false, true, false}, []bool{got.Objects[0].Unsure, got.Objects[1].Unsure, got.Objects[2].Unsure})
	testza.AssertContains(t, got.Objects[2].Error, "is unreachable")
	testza.AssertNotContains(t, got.Objects[2].Error, "already sent")
	testza.AssertEqual(t, "ConfigMap three", got.Objects[2].Kind+" "+got.Objects[2].Name)
}
