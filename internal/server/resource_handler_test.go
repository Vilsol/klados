package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectinprocess"
	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/cluster"
)

const fakeContext = "fake-api"

var (
	storedDeployment = map[string]any{
		"apiVersion": "apps/v1",
		"kind":       "Deployment",
		"metadata":   map[string]any{"name": "web", "namespace": "default", "resourceVersion": "7"},
		"spec":       map[string]any{"replicas": float64(3)},
		"status":     map[string]any{"readyReplicas": float64(2)},
	}
	storedConfigMap = map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": "cfg", "namespace": "default", "resourceVersion": "9"},
		"data":       map[string]any{"a": "1", "b": "2"},
	}
)

// fakeAPIServer answers like a Kubernetes API server: reads of web and cfg,
// a replace of cfg echoed back, and a Status error for everything else.
func fakeAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	deployments := schema.GroupResource{Group: "apps", Resource: "deployments"}
	configmaps := schema.GroupResource{Resource: "configmaps"}
	routes := map[string]any{
		"GET /apis/apps/v1/namespaces/default/deployments/web": storedDeployment,
		"GET /api/v1/namespaces/default/configmaps/cfg":        storedConfigMap,
		"PUT /apis/apps/v1/namespaces/default/deployments/web": apierrors.NewConflict(deployments, "web",
			errors.New("the object has been modified; please apply your changes to the latest version and try again")),
		"PUT /api/v1/namespaces/default/configmaps/locked": apierrors.NewForbidden(configmaps, "locked",
			errors.New(`User "dev" cannot update resource "configmaps" in API group "" in the namespace "default"`)),
		"GET /api/v1/namespaces/default/configmaps/missing":    apierrors.NewNotFound(configmaps, "missing"),
		"DELETE /api/v1/namespaces/default/configmaps/missing": apierrors.NewNotFound(configmaps, "missing"),
		"PUT /api/v1/namespaces/default/configmaps/bad": apierrors.NewInvalid(schema.GroupKind{Kind: "ConfigMap"}, "bad",
			field.ErrorList{field.Invalid(field.NewPath("data"), "x", "must be a map")}),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut && r.URL.Path == "/api/v1/namespaces/default/configmaps/cfg" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		switch v := routes[r.Method+" "+r.URL.Path].(type) {
		case map[string]any:
			_ = json.NewEncoder(w).Encode(v)
		case *apierrors.StatusError:
			writeStatus(w, v.ErrStatus)
		default:
			writeStatus(w, apierrors.NewNotFound(schema.GroupResource{Resource: "unrouted"}, r.URL.Path).ErrStatus)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeStatus(w http.ResponseWriter, status metav1.Status) {
	status.TypeMeta = metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}
	w.WriteHeader(int(status.Code))
	_ = json.NewEncoder(w).Encode(status)
}

// resourceClient drives the real handler graph (connectServer) against a
// fake API server registered as the fakeContext connection.
func resourceClient(t *testing.T) kladosv1connect.ResourceServiceClient {
	t.Helper()
	srv := bootstrapServer(t)
	api := fakeAPIServer(t)
	dyn, err := dynamic.NewForConfig(&rest.Config{Host: api.URL})
	testza.AssertNoError(t, err)
	conn := cluster.NewTestConnection(dyn, nil)
	t.Cleanup(conn.CloseForTest)
	srv.deps.App.ClusterManager().SetConnectionForTest(fakeContext, conn)
	return kladosv1connect.NewResourceServiceClient(connect.NewClient(connectinprocess.New(srv.connectServer())))
}

func TestResourceHandlerKeepsAPIErrorMeaning(t *testing.T) {
	ctx := context.Background()
	c := resourceClient(t)
	update := func(gvr, name string) error {
		obj, _ := json.Marshal(map[string]any{"metadata": map[string]any{"name": name, "namespace": "default"}})
		_, err := c.UpdateResource(ctx, &kladosv1.MutateResourceRequest{Context: fakeContext, Gvr: gvr, Namespace: "default", ObjectJson: obj})
		return err
	}

	cases := []struct {
		name    string
		err     error
		code    connect.Code
		message string
	}{
		{"409 conflict", update("apps.v1.deployments", "web"), connect.CodeAborted,
			`updating apps.v1.deployments/web: Operation cannot be fulfilled on deployments.apps "web": the object has been modified; please apply your changes to the latest version and try again`},
		{"403 forbidden", update("core.v1.configmaps", "locked"), connect.CodePermissionDenied,
			`updating core.v1.configmaps/locked: configmaps "locked" is forbidden: User "dev" cannot update resource "configmaps" in API group "" in the namespace "default"`},
		{"422 invalid", update("core.v1.configmaps", "bad"), connect.CodeInvalidArgument,
			`updating core.v1.configmaps/bad: ConfigMap "bad" is invalid: data: Invalid value: "x": must be a map`},
		{"404 on get", func() error {
			_, err := c.GetResource(ctx, &kladosv1.GetResourceRequest{Context: fakeContext, Gvr: "core.v1.configmaps", Namespace: "default", Name: "missing"})
			return err
		}(), connect.CodeNotFound, `getting core.v1.configmaps/missing: configmaps "missing" not found`},
		{"404 on raw get", func() error {
			_, err := c.GetResourceRaw(ctx, &kladosv1.GetResourceRequest{Context: fakeContext, Gvr: "core.v1.configmaps", Namespace: "default", Name: "missing"})
			return err
		}(), connect.CodeNotFound, `getting core.v1.configmaps/missing: configmaps "missing" not found`},
		{"404 on delete", func() error {
			_, err := c.DeleteResource(ctx, &kladosv1.ResourceRefRequest{Context: fakeContext, Gvr: "core.v1.configmaps", Namespace: "default", Name: "missing"})
			return err
		}(), connect.CodeNotFound, `configmaps "missing" not found`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cerr, ok := errors.AsType[*connect.Error](tc.err)
			testza.AssertTrue(t, ok, tc.err)
			if !ok {
				return
			}
			testza.AssertEqual(t, tc.code, cerr.Code())
			testza.AssertEqual(t, tc.message, cerr.Message())
		})
	}
}

func decodeObject(t *testing.T, res *kladosv1.JsonResponse, err error) map[string]any {
	t.Helper()
	testza.AssertNoError(t, err)
	var obj map[string]any
	testza.AssertNoError(t, json.Unmarshal(res.GetResultJson(), &obj))
	return obj
}

// An edit read is the stored object, while GetResource keeps the enricher
// fields the old engine's panels evaluate CEL against.
func TestResourceHandlerRawReadHasNoInjectedFields(t *testing.T) {
	ctx := context.Background()
	c := resourceClient(t)
	for _, tc := range []struct {
		gvr, name string
		stored    map[string]any
		injected  string
	}{
		{"apps.v1.deployments", "web", storedDeployment, "readyDisplay"},
		{"core.v1.configmaps", "cfg", storedConfigMap, "dataKeysCount"},
	} {
		t.Run(tc.gvr, func(t *testing.T) {
			req := &kladosv1.GetResourceRequest{Context: fakeContext, Gvr: tc.gvr, Namespace: "default", Name: tc.name}

			res, err := c.GetResource(ctx, req)
			enriched := decodeObject(t, res, err)
			status, _ := enriched["status"].(map[string]any)
			testza.AssertNotNil(t, status[tc.injected], "GetResource still enriches")

			res, err = c.GetResourceRaw(ctx, req)
			testza.AssertEqual(t, tc.stored, decodeObject(t, res, err))
		})
	}
}

func TestResourceHandlerRawUpdateAnswersStoredObject(t *testing.T) {
	ctx := context.Background()
	c := resourceClient(t)
	obj, _ := json.Marshal(storedConfigMap)
	req := &kladosv1.MutateResourceRequest{Context: fakeContext, Gvr: "core.v1.configmaps", Namespace: "default", ObjectJson: obj}

	res, err := c.UpdateResourceRaw(ctx, req)
	testza.AssertEqual(t, storedConfigMap, decodeObject(t, res, err))

	res, err = c.UpdateResource(ctx, req)
	_, enriched := decodeObject(t, res, err)["status"]
	testza.AssertTrue(t, enriched, "UpdateResource still enriches")
}
