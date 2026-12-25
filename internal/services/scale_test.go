package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	authv1 "k8s.io/api/authorization/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/resource"
)

// A role may name deployments, or deployments/scale as kubectl scale needs it. Who has
// one of them can scale, one object and many.
func TestScale_ByEitherRight(t *testing.T) {
	const gvr, path = "apps.v1.deployments", "/apis/apps/v1/namespaces/ns/deployments/x"
	for _, c := range []struct{ allowed, one, many string }{
		{"deployments", path, path},
		{"deployments/scale", path + "/scale", path + "/scale"},
		{"deployments deployments/scale", path + "/scale", path},
	} {
		var mu sync.Mutex
		var sent []string
		api := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			resource := "deployments"
			if strings.HasSuffix(r.URL.Path, "/scale") {
				resource += "/scale"
			}
			switch {
			case strings.HasSuffix(r.URL.Path, "/selfsubjectrulesreviews"):
				_ = json.NewEncoder(w).Encode(authv1.SelfSubjectRulesReview{Status: authv1.SubjectRulesReviewStatus{Incomplete: true}})
			case strings.HasSuffix(r.URL.Path, "/selfsubjectaccessreviews"):
				var review authv1.SelfSubjectAccessReview
				body, _ := io.ReadAll(r.Body)
				_, _, _ = scheme.Codecs.UniversalDeserializer().Decode(body, nil, &review)
				if of := review.Spec.ResourceAttributes; of != nil {
					review.Status.Allowed = slices.Contains(strings.Fields(c.allowed), strings.TrimSuffix(of.Resource+"/"+of.Subresource, "/"))
				}
				_ = json.NewEncoder(w).Encode(review)
			case r.Method == http.MethodPatch && !slices.Contains(strings.Fields(c.allowed), resource):
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)
			case strings.HasPrefix(r.URL.Path, path):
				if r.Method == http.MethodPatch {
					mu.Lock()
					sent = append(sent, r.URL.Path)
					mu.Unlock()
				}
				_, _ = io.WriteString(w, `{"kind":"Scale","apiVersion":"autoscaling/v1","metadata":{"name":"x","namespace":"ns","uid":"u1","resourceVersion":"7"}}`)
			default:
				_, _ = io.WriteString(w, "{}")
			}
		}))
		t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": api.URL()}))
		mgr := cluster.NewManager(func(string, any) {}, nil, context.Background())
		mgr.QuickMonitorForTest()
		testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
		id := string(mgr.ListContexts()[0].ID)
		testza.AssertNoError(t, mgr.Connect(t.Context(), id))
		mgr.SetDiscoveredResourcesForTest(id, []cluster.APIResource{{GVR: gvr, Namespaced: true, Subresources: cluster.ResourceSubresources{Scale: true}}})
		app := &AppService{clusterMgr: mgr}
		svc := &ResourceService{appService: app, engine: resource.NewResourceEngine(mgr, resource.NewEnricherRegistry()), ctx: t.Context()}

		testza.AssertNoError(t, svc.ScaleResource(id, gvr, "ns", "x", 3), c.allowed)
		done, err := NewBulk(t.Context(), app, func(string) (dynamic.Interface, error) {
			conn, err := mgr.GetConnection(id)
			return conn.Dynamic, err
		}).Run(t.Context(), BulkScale, BulkRequest{Context: id, GVR: gvr, Replicas: new(int64(3)), Targets: []BulkTarget{{UID: "u1", Namespace: "ns", Name: "x"}}})
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, BulkOK, done[0].Status, c.allowed+": "+done[0].Error)
		testza.AssertEqual(t, []string{c.one, c.many}, sent, c.allowed)
		_ = mgr.DisconnectAll()
	}
}
