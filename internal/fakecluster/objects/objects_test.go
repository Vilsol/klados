package objects_test

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/fakecluster/objects"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

const files = `
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: proxies.example.com}
spec: {group: example.com, scope: Cluster, names: {plural: proxies, kind: Proxy}, versions: [{name: v1, served: true}, {name: v1beta1, served: false}]}
---
{apiVersion: example.com/v1, kind: Proxy, metadata: {name: edge}}
---
{apiVersion: flows.io/v2, kind: Policy, metadata: {name: a, namespace: shop, labels: {app: web}}, spec: {suspend: false}}
---
{apiVersion: flows.io/v2, kind: Policy, metadata: {name: b, namespace: other}}
---
{apiVersion: apps/v1, kind: Deployment, metadata: {name: mine, namespace: shop}, spec: {replicas: 1}}
`

// The objects of a file are served with their kinds beside those of the synthetic
// cluster, which takes those of the kinds that it has, and changes to them are told
// to those who watch.
func TestObjects(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.yaml")
	testza.AssertNoError(t, os.WriteFile(file, []byte(files), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(filepath.Dir(file), "inputs.yaml"), []byte("object: a.yaml\n"), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(filepath.Dir(file), "actions.yaml"), []byte("- kind: patch\n"), 0o600))
	all, err := objects.Read(filepath.Dir(file))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, all, 5)
	cfg, err := synthetic.ParseSpec("objects=" + file)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, file, cfg.Objects)
	h, err := objects.Handler(synthetic.New(cfg).Handler(), all)
	testza.AssertNoError(t, err)
	srv := httptest.NewServer(h)
	defer srv.Close()
	send := func(method, path, contentType, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
		testza.AssertNoError(t, err)
		req.Header.Set("Content-Type", contentType)
		res, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		return res
	}
	do := func(code int, method, path, contentType, body string) string {
		t.Helper()
		res := send(method, path, contentType, body)
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, code, res.StatusCode, string(b))
		return string(b)
	}
	get := func(path string) string { t.Helper(); return do(200, "GET", path, "", "") }

	groups := get("/apis")
	for _, g := range []string{"apps/v1", "example.com/v1", "flows.io/v2", "apiextensions.k8s.io/v1"} {
		testza.AssertContains(t, groups, `"groupVersion":"`+g+`"`)
	}
	testza.AssertNotContains(t, groups, "v1beta1")
	testza.AssertContains(t, get("/apis/example.com/v1"), `"name":"proxies","singularName":"proxy","namespaced":false,"kind":"Proxy"`)
	testza.AssertContains(t, get("/apis/flows.io/v2"), `"name":"policies","singularName":"policy","namespaced":true`)
	testza.AssertContains(t, get("/api/v1"), `"pods"`)
	testza.AssertContains(t, get("/api/v1/namespaces/other"), `"name":"other"`)
	testza.AssertContains(t, get("/apis/example.com/v1/proxies/edge"), `"name":"edge"`)
	testza.AssertContains(t, get("/apis/apps/v1/namespaces/shop/deployments/mine"), `"name":"mine"`)

	names := func(path string) (out []string) {
		t.Helper()
		var list struct {
			Items []struct{ Metadata struct{ Name string } }
		}
		testza.AssertNoError(t, json.Unmarshal([]byte(get(path)), &list))
		for _, i := range list.Items {
			out = append(out, i.Metadata.Name)
		}
		return out
	}
	testza.AssertEqual(t, []string{"policies.flows.io", "proxies.example.com"}, names("/apis/apiextensions.k8s.io/v1/customresourcedefinitions"))
	testza.AssertEqual(t, []string{"b", "a"}, names("/apis/flows.io/v2/policies"))
	testza.AssertEqual(t, []string{"a"}, names("/apis/flows.io/v2/namespaces/shop/policies"))
	testza.AssertEqual(t, []string{"a"}, names("/apis/flows.io/v2/policies?labelSelector=app%3Dweb"))
	testza.AssertEqual(t, []string{"b"}, names("/apis/flows.io/v2/policies?fieldSelector=metadata.name%3Db"))

	watch := send("GET", "/apis/flows.io/v2/namespaces/shop/policies?watch=true&sendInitialEvents=true", "", "")
	defer watch.Body.Close()
	lines := bufio.NewScanner(watch.Body)
	next := func() string {
		t.Helper()
		testza.AssertTrue(t, lines.Scan())
		return lines.Text()
	}
	testza.AssertContains(t, next(), `"type":"ADDED"`)
	testza.AssertContains(t, next(), `"type":"BOOKMARK"`)

	const a, merge = "/apis/flows.io/v2/namespaces/shop/policies/a", "application/merge-patch+json"
	testza.AssertContains(t, do(200, "PATCH", a+"?dryRun=All", merge, `{"spec":{"suspend":true}}`), `"suspend":true`)
	testza.AssertContains(t, get(a), `"suspend":false`)
	do(200, "PATCH", a, merge, `{"spec":{"suspend":true}}`)
	testza.AssertContains(t, next(), `"suspend":true`)
	do(200, "PATCH", a, "application/json-patch+json", `[{"op":"add","path":"/spec/x","value":1}]`)
	testza.AssertContains(t, next(), `"x":1`)
	do(200, "POST", "/apis/flows.io/v2/namespaces/shop/policies", "application/json", `{"apiVersion":"flows.io/v2","kind":"Policy","metadata":{"name":"c","namespace":"shop"}}`)
	testza.AssertContains(t, next(), `"name":"c"`)
	do(200, "DELETE", a, "", "")
	testza.AssertContains(t, next(), `"type":"DELETED"`)
	do(404, "GET", a, "", "")
	do(409, "POST", "/apis/flows.io/v2/namespaces/shop/policies", "application/json", `{"apiVersion":"flows.io/v2","kind":"Policy","metadata":{"name":"c","namespace":"shop"}}`)

	_, err = objects.Read(filepath.Join(t.TempDir(), "none"))
	testza.AssertNotNil(t, err)
}
