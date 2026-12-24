//go:build realapi && linux

package realapi_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"

	"github.com/Vilsol/klados/internal/cluster/realapi"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

const (
	metaList = "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1,application/json"
	metaOne  = "application/json;as=PartialObjectMetadata;g=meta.k8s.io;v=v1,application/json"
)

// asked are requests as klados makes them, with {ns}, {pod}, {uid} and so on for
// what each cluster has.
var asked = []struct {
	name, method, path, accept, contentType, body string
	// lacks: the fake does not have that, on purpose.
	lacks bool
}{
	{name: "list", path: "/api/v1/pods"},
	{name: "list of a namespace", path: "/api/v1/namespaces/{ns}/pods"},
	{name: "list of no namespace", path: "/api/v1/namespaces/nowhere/pods"},
	{name: "list at any version", path: "/api/v1/pods?resourceVersion=0&limit=1"},
	{name: "page", path: "/api/v1/namespaces/{ns}/pods?limit=1"},
	{name: "bad continue", path: "/api/v1/pods?limit=1&continue=x"},
	{name: "bad version", path: "/api/v1/pods?resourceVersion=x"},
	{name: "bad limit", path: "/api/v1/pods?limit=x"},
	{name: "version of the future", path: "/api/v1/pods?resourceVersion=99999999999"},
	{name: "exact version without match", path: "/api/v1/pods?resourceVersionMatch=Exact"},
	{name: "match without version", path: "/api/v1/pods?resourceVersionMatch=NotOlderThan"},
	{name: "metadata list", path: "/api/v1/pods", accept: metaList},
	{name: "metadata", path: "/api/v1/namespaces/{ns}/pods/{pod}", accept: metaOne},
	{name: "get", path: "/api/v1/namespaces/{ns}/pods/{pod}"},
	{name: "get without a namespace", path: "/api/v1/pods/{pod}"},
	{name: "get missing", path: "/api/v1/namespaces/{ns}/pods/nope"},
	{name: "get in a cluster kind's namespace", path: "/api/v1/namespaces/{ns}/nodes/{node}"},
	{name: "unknown kind", path: "/api/v1/namespaces/{ns}/nopes"},
	{name: "unknown group", path: "/apis/nope.example.com/v1/nopes"},
	{name: "field name", path: "/api/v1/pods?fieldSelector=metadata.name%3D{pod}"},
	{name: "field node", path: "/api/v1/pods?fieldSelector=spec.nodeName%3D{node}"},
	{name: "field unknown", path: "/api/v1/pods?fieldSelector=spec.nope%3Dx"},
	{name: "field without operator", path: "/api/v1/pods?fieldSelector=spec.nodeName"},
	{name: "field of another kind", path: "/api/v1/nodes?fieldSelector=spec.nodeName%3Dx"},
	{name: "field namespace of nodes", path: "/api/v1/nodes?fieldSelector=metadata.namespace%3Dx"},
	{name: "field namespace of namespaces", path: "/api/v1/namespaces?fieldSelector=metadata.namespace%3Dx"},
	{name: "field phase", path: "/api/v1/pods?fieldSelector=status.phase%3DRunning", lacks: true},
	{name: "field of events", path: "/api/v1/events?fieldSelector=involvedObject.uid%3Dx"},
	{name: "field name of events", path: "/api/v1/events?fieldSelector=involvedObject.name%3Dx"},
	{name: "field type", path: "/api/v1/secrets?fieldSelector=type%21%3Dhelm.sh/release.v1"},
	{name: "field type of configmaps", path: "/api/v1/configmaps?fieldSelector=type%3Dx"},
	{name: "label", path: "/api/v1/pods?labelSelector=nope%3Dx"},
	{name: "label bad", path: "/api/v1/pods?labelSelector=a%3D%3D%3Db"},
	{name: "watch bad version", path: "/api/v1/pods?watch=true&resourceVersion=x&timeoutSeconds=1"},
	{name: "watch initial events", path: "/api/v1/namespaces/{ns}/pods?watch=true&sendInitialEvents=true&resourceVersionMatch=NotOlderThan&allowWatchBookmarks=true&timeoutSeconds=1"},
	{name: "watch initial events, no match", path: "/api/v1/pods?watch=true&sendInitialEvents=true&allowWatchBookmarks=true&timeoutSeconds=1"},
	{name: "watch metadata", path: "/api/v1/namespaces/{ns}/pods?watch=true&sendInitialEvents=true&resourceVersionMatch=NotOlderThan&allowWatchBookmarks=true&timeoutSeconds=1", accept: metaOne},
	{name: "create without a namespace", method: "POST", path: "/api/v1/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}`},
	{name: "create dry", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps?dryRun=All", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}`},
	{name: "create", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}`},
	{name: "create again", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}`},
	{name: "create generated", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"generateName":"a-"}}`},
	{name: "create without a name", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{}}`},
	{name: "create a bad name", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"A_b"}}`},
	{name: "create in another namespace", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"b","namespace":"default"}}`},
	{name: "create in no namespace", method: "POST", path: "/api/v1/namespaces/nowhere/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"b"}}`},
	{name: "create another kind", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"b"}}`},
	{name: "create no JSON", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{`},
	{name: "create with a version", method: "POST", path: "/api/v1/namespaces/{ns}/configmaps", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"v","resourceVersion":"1"}}`},
	{name: "merge patch", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/a", contentType: "application/merge-patch+json", body: `{"data":{"a":"b"}}`},
	{name: "merge patch another", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/a", contentType: "application/merge-patch+json", body: `{"metadata":{"uid":"x"}}`},
	{name: "merge patch missing", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/nope", contentType: "application/merge-patch+json", body: `{"data":{"a":"b"}}`},
	{name: "merge patch stale", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/a", contentType: "application/merge-patch+json", body: `{"metadata":{"resourceVersion":"1"},"data":{"a":"c"}}`},
	{name: "JSON patch", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/a", contentType: "application/json-patch+json", body: `[{"op":"add","path":"/data/c","value":"d"}]`, lacks: true},
	{name: "JSON patch of nothing", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/a", contentType: "application/json-patch+json", body: `[{"op":"test","path":"/data/a","value":"other"}]`, lacks: true},
	{name: "patch of no type", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/a", contentType: "text/plain", body: `{}`},
	{name: "apply without a manager", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/a", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"}}`},
	{name: "apply", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/new?fieldManager=k", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"new"},"data":{"a":"b"}}`},
	{name: "apply again", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/new?fieldManager=k", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"new"},"data":{"a":"b"}}`},
	{name: "apply in conflict", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/new?fieldManager=other", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"new"},"data":{"a":"c"}}`, lacks: true},
	{name: "apply by force", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/new?fieldManager=other&force=true", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"new"},"data":{"a":"c"}}`},
	{name: "apply under another name", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/new?fieldManager=k", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"other"}}`},
	{name: "apply without a namespace", method: "PATCH", path: "/api/v1/configmaps/new?fieldManager=k", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"new"}}`},
	{name: "apply managed fields", method: "PATCH", path: "/api/v1/namespaces/{ns}/configmaps/new?fieldManager=k", contentType: "application/apply-patch+yaml", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"new","managedFields":[{"manager":"x","operation":"Update","apiVersion":"v1","fieldsType":"FieldsV1","fieldsV1":{}}]}}`},
	{name: "create a Secret that is too large", method: "POST", path: "/api/v1/namespaces/{ns}/secrets", body: `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"large"},"data":{"a":"` + strings.Repeat("AAAA", 1<<20/3+2) + `"}}`},
	{name: "replace", method: "PUT", path: "/api/v1/namespaces/{ns}/configmaps/a", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","namespace":"{ns}"},"data":{"x":"y"}}`},
	{name: "replace stale", method: "PUT", path: "/api/v1/namespaces/{ns}/configmaps/a", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","resourceVersion":"1"},"data":{"x":"z"}}`},
	{name: "replace another", method: "PUT", path: "/api/v1/namespaces/{ns}/configmaps/a", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"b"}}`},
	{name: "replace dry", method: "PUT", path: "/api/v1/namespaces/{ns}/configmaps/a?dryRun=All", body: `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a"},"data":{"dry":"run"}}`},
	{name: "after a dry run", path: "/api/v1/namespaces/{ns}/configmaps/a"},
	{name: "delete another", method: "DELETE", path: "/api/v1/namespaces/{ns}/configmaps/a", body: `{"preconditions":{"uid":"x"}}`},
	{name: "delete dry", method: "DELETE", path: "/api/v1/namespaces/{ns}/configmaps/a", body: `{"dryRun":["All"]}`},
	{name: "get after a dry delete", path: "/api/v1/namespaces/{ns}/configmaps/a"},
	{name: "delete", method: "DELETE", path: "/api/v1/namespaces/{ns}/configmaps/a"},
	{name: "delete missing", method: "DELETE", path: "/api/v1/namespaces/{ns}/configmaps/a"},
	{name: "evict missing", method: "POST", path: "/api/v1/namespaces/{ns}/pods/nope/eviction", body: `{"apiVersion":"policy/v1","kind":"Eviction","metadata":{"name":"nope","namespace":"{ns}"}}`},
	{name: "evict dry", method: "POST", path: "/api/v1/namespaces/{ns}/pods/{pod}/eviction", body: `{"apiVersion":"policy/v1","kind":"Eviction","metadata":{"name":"{pod}","namespace":"{ns}"},"deleteOptions":{"dryRun":["All"]}}`},
	{name: "get after a dry eviction", path: "/api/v1/namespaces/{ns}/pods/{pod}"},
	{name: "version", path: "/version"},
	{name: "groups", path: "/apis"},
	{name: "core kinds", path: "/api/v1"},
	{name: "nothing", path: "/nope"},
}

// answer is what a server said to one of asked, in a few words.
func answer(t *testing.T, client *http.Client, url string, names *strings.Replacer, i int) string {
	t.Helper()
	q := asked[i]
	req, err := http.NewRequest(q.method, url+names.Replace(q.path), strings.NewReader(names.Replace(q.body)))
	must(t, err)
	if q.accept != "" {
		req.Header.Set("Accept", q.accept)
	}
	if req.Header.Set("Content-Type", "application/json"); q.contentType != "" {
		req.Header.Set("Content-Type", q.contentType)
	}
	res, err := client.Do(req)
	must(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	must(t, err)
	out := fmt.Sprint(res.StatusCode, " ", res.Header.Get("Content-Type"))
	if strings.Contains(q.path, "watch=true") && res.StatusCode == http.StatusOK {
		seen := map[string]bool{}
		for lines := bufio.NewScanner(bytes.NewReader(body)); lines.Scan(); {
			var ev struct {
				Type   string
				Object map[string]any
			}
			must(t, json.Unmarshal(lines.Bytes(), &ev))
			if line := fmt.Sprint(" ", ev.Type, " ", ev.Object["kind"], " ", ev.Object["reason"]); !seen[line] {
				seen[line] = true
				out += line
			}
		}
		return out
	}
	var obj map[string]any
	if json.Unmarshal(body, &obj) != nil {
		return out + " no JSON"
	}
	out += fmt.Sprint(" ", obj["kind"])
	if res.StatusCode != http.StatusInternalServerError {
		out += fmt.Sprint(" ", obj["reason"])
	}
	if items, ok := obj["items"].([]any); ok {
		meta, _ := obj["metadata"].(map[string]any)
		_, more := meta["continue"]
		_, remaining := meta["remainingItemCount"]
		_, rv := meta["resourceVersion"]
		out += fmt.Sprint(" empty:", len(items) == 0, " more:", more, " remaining:", remaining, " version:", rv)
	}
	return out
}

// The fake API server answers as the real one does.
func TestFakeAnswersAsTheRealOneDoes(t *testing.T) {
	a := connected(t, realapi.Admin)
	ns := a.namespace()
	node := "node-of-" + ns
	a.node(node)
	for _, name := range []string{"one", "two"} {
		a.put("core.v1.pods", ns, pod(name, node, ""))
	}
	_, err := a.kube.CoreV1().Secrets(ns).Create(a.ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s"}}, metav1.CreateOptions{})
	must(t, err)
	_, err = a.kube.CoreV1().ConfigMaps(ns).Create(a.ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "c"}}, metav1.CreateOptions{})
	must(t, err)
	realClient, err := rest.HTTPClientFor(shared.Config(realapi.Admin))
	must(t, err)

	fake := synthetic.New(synthetic.Config{Count: map[string]int{synthetic.GVRPods: 20, synthetic.GVRNodes: 2, synthetic.GVRConfigMaps: 4, synthetic.GVREvents: 4, synthetic.GVRSecrets: 4, synthetic.GVRDeployments: 4}, Namespaces: 2})
	srv := httptest.NewServer(fake.Handler())
	defer srv.Close()

	realNames := strings.NewReplacer("{ns}", ns, "{pod}", "one", "{node}", node)
	fakeNames := strings.NewReplacer("{ns}", fake.Namespace(synthetic.GVRPods, 0), "{pod}", fake.Name(synthetic.GVRPods, 0), "{node}", fake.Name(synthetic.GVRNodes, 0))
	for i, q := range asked {
		want, got := answer(t, realClient, shared.URL(), realNames, i), answer(t, srv.Client(), srv.URL, fakeNames, i)
		if want != got && !q.lacks {
			t.Errorf("%s\n   real: %s\n   fake: %s", q.name, want, got)
		}
	}
}

func (a *app) node(name string) {
	a.t.Helper()
	a.put("core.v1.nodes", "", "apiVersion: v1\nkind: Node\nmetadata: {name: "+name+"}\n")
}

// pod is one on node; more goes into its spec.
func pod(name, node, more string) string {
	return "apiVersion: v1\nkind: Pod\nmetadata: {name: " + name + ", labels: {app: x}}\nspec: {nodeName: " + node + ", containers: [{name: a, image: b}]" + more + "}\n"
}
