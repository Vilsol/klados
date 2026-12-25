//go:build realapi && linux

package realapi_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/realtime"
)

const widgets = `
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: widgets.shop.example.com}
spec:
  group: shop.example.com
  scope: Namespaced
  names: {plural: widgets, singular: widget, kind: Widget, listKind: WidgetList}
  versions:
  - name: v1
    served: true
    storage: true
    subresources: {status: {}, scale: {specReplicasPath: .spec.replicas, statusReplicasPath: .status.replicas}}
    additionalPrinterColumns: [{name: Colour, type: string, jsonPath: .spec.colour}]
    schema:
      openAPIV3Schema:
        type: object
        required: [spec]
        properties:
          spec:
            type: object
            required: [colour]
            properties:
              colour: {type: string, enum: [red, blue], description: What it is painted.}
              replicas: {type: integer, minimum: 0}
          status: {type: object, x-kubernetes-preserve-unknown-fields: true}
`

var makeWidgets sync.Once

// withWidgets has the API server know a custom kind, and a.
func withWidgets(a *app) {
	a.t.Helper()
	makeWidgets.Do(func() { a.put("apiextensions.k8s.io.v1.customresourcedefinitions", "", widgets) })
	a.awaitKind("shop.example.com.v1.widgets")
}

// What can be scaled is known from discovery, and is scaled by its own request.
func TestScaleOfACustomKind(t *testing.T) {
	const gvr = "shop.example.com.v1.widgets"
	a := connected(t, realapi.Admin)
	withWidgets(a)
	testza.AssertTrue(t, a.App.ClusterManager().HasScaleSubresource(a.id, gvr))
	testza.AssertTrue(t, a.App.ClusterManager().HasScaleSubresource(a.id, deployments))
	testza.AssertFalse(t, a.App.ClusterManager().HasScaleSubresource(a.id, "core.v1.pods"))

	ns := a.namespace()
	a.put(gvr, ns, "apiVersion: shop.example.com/v1\nkind: Widget\nmetadata: {name: one}\nspec: {colour: red, replicas: 1}")
	must(t, a.Resource.ScaleResource(a.id, gvr, ns, "one", 3))
	one := a.get(gvr, ns, "one")
	replicas, _, err := unstructured.NestedInt64(one.Object, "spec", "replicas")
	must(t, err)
	testza.AssertEqual(t, int64(3), replicas)
	testza.AssertTrue(t, slices.ContainsFunc(one.GetManagedFields(), func(f metav1.ManagedFieldsEntry) bool { return f.Subresource == "scale" }))
}

func TestNamespaces(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	names, err := a.App.ClusterManager().ListNamespaces(a.ctx, a.id)
	must(t, err)
	testza.AssertContains(t, names, "default")
	testza.AssertContains(t, names, ns)
}

// Every kind that the API server lists opens as a list, and is told from those
// that it only answers questions with.
func TestEveryKindLoads(t *testing.T) {
	a := connected(t, realapi.Admin)
	withWidgets(a)
	kinds, err := a.Resource.ListAPIResources(a.id)
	must(t, err)
	testza.AssertGreater(t, len(kinds), 50)
	for _, k := range kinds {
		v := a.view(realtime.Query{Scope: realtime.Scope{GVR: k.GVR}})
		a.eventually(k.GVR, func() bool {
			s := v.Status().State
			return s != realtime.StateSyncing && s != realtime.StateUnspecified
		})
		s := v.Status()
		if live := s.State == realtime.StateLive || s.State == realtime.StatePolling; live == k.Unlisted {
			t.Errorf("%s, unlisted %v: %+v", k.GVR, k.Unlisted, s)
		}
	}
}

// aggregated is an extension API server with one kind, that only lists.
func aggregated(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body any
		switch r.URL.Path {
		case "/apis/usage.example.com/v1":
			body = map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": "usage.example.com/v1", "resources": []any{
				map[string]any{"name": "podusages", "singularName": "", "kind": "PodUsage", "namespaced": true, "verbs": []string{"get", "list"}}}}
		case "/apis/usage.example.com/v1/podusages":
			body = map[string]any{"kind": "PodUsageList", "apiVersion": "usage.example.com/v1", "metadata": map[string]any{}, "items": []any{
				map[string]any{"metadata": map[string]any{"name": "a", "namespace": "default"}, "cpu": "1m"}}}
		default:
			w.WriteHeader(http.StatusNotFound)
			body = apierrors.NewNotFound(schema.GroupResource{}, "").Status()
		}
		if r.URL.Query().Has("watch") {
			w.WriteHeader(http.StatusMethodNotAllowed)
			body = apierrors.NewMethodNotSupported(schema.GroupResource{Group: "usage.example.com", Resource: "podusages"}, "watch").Status()
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// An extension API server that is registered while klados is connected brings its
// kinds, and one that is out of reach takes nothing away.
func TestAggregatedGroups(t *testing.T) {
	a := connected(t, realapi.Admin)
	_, port, err := net.SplitHostPort(strings.TrimPrefix(aggregated(t).URL, "https://"))
	must(t, err)
	services := a.dyn.Resource(parse(t, "apiregistration.k8s.io.v1.apiservices"))
	register := func(group, service, port string) {
		a.put("apiregistration.k8s.io.v1.apiservices", "", `
apiVersion: apiregistration.k8s.io/v1
kind: APIService
metadata: {name: v1.`+group+`}
spec: {group: `+group+`, version: v1, groupPriorityMinimum: 100, versionPriority: 100, insecureSkipTLSVerify: true, service: {name: `+service+`, namespace: default, port: `+port+`}}`)
		t.Cleanup(func() { must(t, services.Delete(context.Background(), "v1."+group, deleteNow)) })
	}
	a.put("core.v1.services", "default", `
apiVersion: v1
kind: Service
metadata: {name: usage}
spec: {type: ExternalName, externalName: localhost, ports: [{port: `+port+`}]}`)
	t.Cleanup(func() { must(t, a.kube.CoreV1().Services("default").Delete(context.Background(), "usage", deleteNow)) })
	register("gone.example.com", "nothing", "443")
	register("usage.example.com", "usage", port)

	v := a.view(realtime.Query{Scope: realtime.Scope{GVR: "usage.example.com.v1.podusages"}})
	a.eventually("the list of the extension", func() bool { return v.Status().State == realtime.StatePolling })
	a.eventually("its object, which has no UID", func() bool { return rows(v)["a"] != nil })

	// It goes, and its kinds are still known.
	_, err = services.Patch(a.ctx, "v1.usage.example.com", types.MergePatchType, []byte(`{"spec":{"service":{"name":"nothing"}}}`), metav1.PatchOptions{})
	must(t, err)
	has := func(gvr string) bool {
		kinds, err := a.App.ClusterManager().Resources(a.id)
		must(t, err)
		return slices.ContainsFunc(kinds, func(r cluster.APIResource) bool { return r.GVR == gvr })
	}
	a.eventually("the group to fail", func() bool {
		_, err := a.App.ClusterManager().DiscoverResources(a.id)
		return err != nil && strings.Contains(err.Error(), "usage.example.com")
	})
	testza.AssertTrue(t, has("usage.example.com.v1.podusages"))
	testza.AssertTrue(t, has(deployments))
}
