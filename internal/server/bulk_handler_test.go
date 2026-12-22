package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	dynfake "k8s.io/client-go/dynamic/fake"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
)

func bulkMux(t *testing.T, readOnly bool, connErr error, objs ...runtime.Object) (*http.ServeMux, *dynfake.FakeDynamicClient) {
	t.Helper()
	dyn := dynfake.NewSimpleDynamicClient(runtime.NewScheme(), objs...)
	cfg := config.DefaultConfig()
	cfg.ReadOnly = readOnly
	bulk := services.NewBulk(testLogCtx, services.NewAppService(cfg, nil, testLogCtx, nil, nil), func(string) (dynamic.Interface, error) { return dyn, connErr })
	mux := http.NewServeMux()
	mux.Handle("POST /bulk/{op}", NewBulkHandler(bulk, nil))
	return mux, dyn
}

func testPod(name, uid string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Pod"}}
	o.SetNamespace("ns")
	o.SetName(name)
	o.SetUID(types.UID(uid))
	return o
}

func postBulk(mux http.Handler, op, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/bulk/"+op, strings.NewReader(body)))
	return rec
}

func TestBulkHandler_Delete(t *testing.T) {
	mux, dyn := bulkMux(t, false, nil, testPod("p1", "u1"))
	rec := postBulk(mux, "delete", `{"context":"c","gvr":"core.v1.pods","targets":[{"uid":"u1","namespace":"ns","name":"p1"},{"uid":"u2","namespace":"ns","name":"p2"}]}`)

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "application/json", rec.Header().Get("Content-Type"))
	testza.AssertEqual(t, `{"results":[{"uid":"u1","namespace":"ns","name":"p1","status":"ok"},{"uid":"u2","namespace":"ns","name":"p2","status":"gone"}]}`+"\n", rec.Body.String())
	_, err := dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).Namespace("ns").Get(context.Background(), "p1", metav1.GetOptions{})
	testza.AssertNotNil(t, err)
}

func TestBulkHandler_Label(t *testing.T) {
	mux, dyn := bulkMux(t, false, nil, testPod("p1", "u1"))
	rec := postBulk(mux, "label", `{"context":"c","gvr":"core.v1.pods","targets":[{"uid":"u1","namespace":"ns","name":"p1"}],"set":{"team":"a"}}`)
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	obj, err := dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).Namespace("ns").Get(context.Background(), "p1", metav1.GetOptions{})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, map[string]string{"team": "a"}, obj.GetLabels())
}

func TestBulkHandler_Refusals(t *testing.T) {
	var many []string
	for i := range maxBulkTargets + 1 {
		many = append(many, fmt.Sprintf(`{"uid":"u%d","namespace":"ns","name":"p%d"}`, i, i))
	}
	tooMany := `{"context":"c","gvr":"core.v1.pods","targets":[` + strings.Join(many, ",") + `]}`
	one := `{"context":"c","gvr":"core.v1.pods","targets":[{"uid":"u1","namespace":"ns","name":"p1"}]}`

	for name, tc := range map[string]struct {
		readOnly bool
		connErr  error
		op, body string
		code     int
	}{
		"too many targets": {op: "delete", body: tooMany, code: http.StatusBadRequest},
		"target sans uid":  {op: "delete", body: `{"context":"c","gvr":"core.v1.pods","targets":[{"namespace":"ns","name":"p1"}]}`, code: http.StatusBadRequest},
		"target sans name": {op: "delete", body: `{"context":"c","gvr":"core.v1.pods","targets":[{"uid":"u1","namespace":"ns"}]}`, code: http.StatusBadRequest},
		"unknown op":       {op: "restart", body: one, code: http.StatusBadRequest},
		"bad json":         {op: "delete", body: `{`, code: http.StatusBadRequest},
		"read-only":        {readOnly: true, op: "delete", body: one, code: http.StatusForbidden},
		"not connected":    {connErr: errors.New(`not connected to "c"`), op: "delete", body: one, code: http.StatusBadGateway},
	} {
		mux, dyn := bulkMux(t, tc.readOnly, tc.connErr, testPod("p1", "u1"))
		rec := postBulk(mux, tc.op, tc.body)
		testza.AssertEqual(t, tc.code, rec.Code, name)
		testza.AssertLen(t, dyn.Actions(), 0, name)
		var probe map[string]any
		testza.AssertNotNil(t, json.Unmarshal(rec.Body.Bytes(), &probe), name+": errors are plain text")
	}
}
