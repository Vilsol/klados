package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/resource"
)

// thingsCluster serves one custom resource, whose schema has the field, and
// counts the documents it sends.
func thingsCluster(t *testing.T, field *atomic.Value, sent *atomic.Int32) *AppService {
	answers := map[string]func() any{
		"/api": func() any { return metav1.APIVersions{} },
		"/apis": func() any {
			gv := metav1.GroupVersionForDiscovery{GroupVersion: "xyz.io/v1", Version: "v1"}
			return metav1.APIGroupList{Groups: []metav1.APIGroup{{Name: "xyz.io", Versions: []metav1.GroupVersionForDiscovery{gv}, PreferredVersion: gv}}}
		},
		"/apis/xyz.io/v1": func() any {
			return metav1.APIResourceList{GroupVersion: "xyz.io/v1", APIResources: []metav1.APIResource{{Name: "proxies", Kind: "Proxy"}}}
		},
		"/openapi/v3": func() any {
			return map[string]any{"paths": map[string]any{"apis/xyz.io/v1": map[string]any{"serverRelativeURL": "/openapi/v3/apis/xyz.io/v1?hash=" + field.Load().(string)}}}
		},
		"/openapi/v3/apis/xyz.io/v1": func() any {
			sent.Add(1)
			return map[string]any{"components": map[string]any{"schemas": map[string]any{"io.xyz.v1.Proxy": map[string]any{
				"properties":                      map[string]any{field.Load().(string): map[string]any{"type": "string"}},
				"x-kubernetes-group-version-kind": []any{map[string]any{"group": "xyz.io", "version": "v1", "kind": "Proxy"}},
			}}}}
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := answers[r.URL.Path]
		if answer == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer())
	}))
	t.Cleanup(srv.Close)
	cfg := &rest.Config{Host: srv.URL}
	cs, err := kubernetes.NewForConfig(cfg)
	testza.AssertNoError(t, err)
	mgr := cluster.NewManager(func(string, any) {}, &config.Config{}, context.Background())
	mgr.SetConnectionForTest("c", &cluster.Connection{Clientset: cs, Discovery: cs.Discovery(), Config: cfg})
	return &AppService{clusterMgr: mgr}
}

// A CRD changes without the version of the server.
func TestGetSchema_FollowsTheCRD(t *testing.T) {
	var field atomic.Value
	var sent atomic.Int32
	field.Store("size")
	svc := &SchemaService{appSvc: thingsCluster(t, &field, &sent), ctx: context.Background()}
	has := func(name, kind string) bool {
		schema, err := svc.GetSchema("c", "xyz.io.v1.proxies", kind)
		testza.AssertNoError(t, err)
		properties, _ := schema["properties"].(map[string]any)
		return properties[name] != nil
	}
	testza.AssertTrue(t, has("size", "Proxy"))
	testza.AssertTrue(t, has("size", "")) // the kind is looked up
	testza.AssertEqual(t, int32(1), sent.Load())

	field.Store("weight")
	testza.AssertTrue(t, has("weight", "Proxy"))
	testza.AssertEqual(t, int32(2), sent.Load())

	// What has no schema gets the whole document, and does not get it for good.
	field.Store("other")
	testza.AssertFalse(t, has("other", "Unknown"))
	testza.AssertTrue(t, has("other", "Proxy"))
}

func TestGetTemplates_OfACustomResource(t *testing.T) {
	var field atomic.Value
	var sent atomic.Int32
	app := thingsCluster(t, &field, &sent)
	s := &ResourceService{appService: app, templateReg: resource.NewTemplateRegistry(), ctx: context.Background()}
	for name, want := range map[string]string{
		"spec":     "apiVersion: xyz.io/v1\nkind: Proxy\nmetadata:\n    name: \"\"\nspec: {}",
		"provider": "apiVersion: xyz.io/v1\nkind: Proxy\nmetadata:\n    name: \"\"",
	} {
		field.Store(name)
		got, err := s.GetTemplates("c", "xyz.io.v1.proxies")
		testza.AssertNoError(t, err)
		testza.AssertLen(t, got, 1)
		testza.AssertEqual(t, want, got[0].Content)
	}
	all, err := s.GetAllTemplateGVRs("c")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"xyz.io.v1.proxies"}, all)
}
