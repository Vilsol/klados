package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// objectsAPI serves the metadata of objects by path, one a page if asked for
// one, and refuses the paths in forbidden.
type objectsAPI struct {
	lists     map[string][]map[string]any
	objects   map[string]map[string]any
	forbidden string
}

func owned(uid, owner string) map[string]any {
	meta := map[string]any{"name": uid, "namespace": "a", "uid": uid}
	if owner != "" {
		meta["ownerReferences"] = []any{map[string]any{"apiVersion": "v1", "kind": "X", "name": owner, "uid": owner}}
	}
	return map[string]any{"apiVersion": "meta.k8s.io/v1", "kind": "PartialObjectMetadata", "metadata": meta}
}

func (a objectsAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	answer := func(code int, v map[string]any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	path := r.URL.Path
	if s := r.URL.Query().Get("fieldSelector"); s != "" {
		path += "?" + s
	}
	items, ok := a.lists[path]
	switch object := a.objects[path]; {
	case path == "/version":
		answer(200, map[string]any{"gitVersion": "v1.36.0"})
	case a.forbidden != "" && strings.HasSuffix(path, a.forbidden):
		answer(403, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "Forbidden", "code": 403})
	case object != nil:
		answer(200, object)
	case ok:
		meta := map[string]any{"resourceVersion": "1"}
		if r.URL.Query().Get("limit") == "1" && len(items) > 1 {
			meta["continue"], meta["remainingItemCount"] = "next", len(items)-1
			items = items[:1]
		}
		answer(200, map[string]any{"apiVersion": "meta.k8s.io/v1", "kind": "PartialObjectMetadataList", "metadata": meta, "items": items})
	default:
		answer(404, map[string]any{"kind": "Status", "apiVersion": "v1", "status": "Failure", "reason": "NotFound", "code": 404})
	}
}

func TestDependents(t *testing.T) {
	var many []map[string]any
	for i := range 40 {
		many = append(many, owned(fmt.Sprintf("s%d", i), ""))
	}
	api := objectsAPI{
		lists: map[string][]map[string]any{
			"/apis/apps/v1/namespaces/a/replicasets":      {owned("rs1", "d1"), owned("rs2", "d1"), owned("rs9", "d9")},
			"/api/v1/namespaces/a/pods":                   {owned("p1", "rs2"), owned("p2", "rs2"), owned("p3", "rs9"), owned("p4", "")},
			"/api/v1/namespaces/a/services":               many,
			"/api/v1/pods?spec.nodeName=n1":               {owned("p1", ""), owned("p3", "")},
			"/apis/acme.io/v2/widgets":                    many[:7],
			"/apis/batch/v1/namespaces/a/jobs":            {},
			"/apis/apps/v1/namespaces/b/replicasets":      {},
			"/api/v1/namespaces/b/pods":                   {},
			"/apis/batch/v1/namespaces/a/cronjobs":        {},
			"/apis/apps/v1/namespaces/a/deployments":      {owned("d1", "")},
			"/api/v1/namespaces/a/persistentvolumeclaims": {},
		},
		objects: map[string]map[string]any{
			"/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.acme.io": {
				"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": map[string]any{"name": "widgets.acme.io"},
				"spec": map[string]any{"group": "acme.io", "names": map[string]any{"plural": "widgets"}, "versions": []any{
					map[string]any{"name": "v1", "storage": false}, map[string]any{"name": "v2", "storage": true},
				}},
			},
		},
	}
	of := func(uid, namespace, name string) BulkTarget {
		return BulkTarget{UID: uid, Namespace: namespace, Name: name}
	}
	for name, tc := range map[string]struct {
		gvr     string
		targets []BulkTarget
		want    []Dependents
	}{
		"what a deployment made, and that made": {"apps.v1.deployments", []BulkTarget{of("d1", "a", "d1"), of("d2", "b", "d2")}, []Dependents{{GVR: "apps.v1.replicasets", Count: 2}, {GVR: podsKind, Count: 2}}},
		"what is in a namespace": {"core.v1.namespaces", []BulkTarget{of("ns", "", "a")}, []Dependents{
			{GVR: podsKind, Count: 4}, {GVR: "apps.v1.deployments", Count: 1}, {GVR: "core.v1.services", Count: 40},
		}},
		"the pods of a node":                      {"core.v1.nodes", []BulkTarget{of("n", "", "n1")}, []Dependents{{GVR: podsKind, Count: 2}}},
		"the objects of a custom kind":            {crdKind, []BulkTarget{of("crd", "", "widgets.acme.io")}, []Dependents{{GVR: "acme.io.v2.widgets", Count: 7}}},
		"nothing":                                 {"batch.v1.cronjobs", []BulkTarget{of("c", "a", "c")}, nil},
		"kinds that are not served":               {"apps.v1.deployments", []BulkTarget{of("d", "c", "d")}, nil},
		"a kind that nothing is known to go with": {"core.v1.configmaps", []BulkTarget{of("c", "a", "c")}, nil},
	} {
		app, _, id := servedApp(t, api)
		got, err := NewBulkForApp(app).Dependents(context.Background(), id, tc.gvr, tc.targets)
		testza.AssertNoError(t, err, name)
		testza.AssertEqual(t, tc.want, got, name)
	}

	api.forbidden = "/pods"
	app, _, id := servedApp(t, api)
	got, err := NewBulkForApp(app).Dependents(context.Background(), id, "apps.v1.deployments", []BulkTarget{of("d1", "a", "d1")})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []Dependents{{GVR: "apps.v1.replicasets", Count: 2}}, got, "what may not be listed is left out")
	_, err = NewBulkForApp(app).Dependents(context.Background(), id, "apps.v1.statefulsets", []BulkTarget{of("s", "a", "s")})
	testza.AssertNotNil(t, err, "nothing may be listed")
}
