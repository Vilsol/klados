package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// fakeResolver answers lookups from objects by context, kind, namespace and
// name, and counts what it was asked.
type fakeResolver struct {
	mu      sync.Mutex
	objects map[ObjectRef]map[string]any
	lists   map[string][]map[string]any
	deny    map[string]bool
	gets    []ObjectRef
	queries []ListQuery
}

func (f *fakeResolver) Get(_ context.Context, ref ObjectRef) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets = append(f.gets, ref)
	if f.deny[ref.GVR] {
		return nil, apierrors.NewForbidden(schema.GroupResource{Resource: ref.GVR}, ref.Name, fmt.Errorf("RBAC"))
	}
	obj, ok := f.objects[ref]
	if !ok {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: ref.GVR}, ref.Name)
	}
	return obj, nil
}

func (f *fakeResolver) List(_ context.Context, q ListQuery) ([]map[string]any, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	if f.deny[q.GVR] {
		return nil, "", ErrForbidden
	}
	return f.lists[q.Context+"/"+q.GVR], "", nil
}

const lookupTemplate = `data:
  tls:
    lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: "spec.?tlsSecret.orValue('')"}
  rs:
    lookupAll: {gvr: apps.v1.deployments, namespace: metadata.namespace, labelSelector: "{'app': metadata.labels.app}"}
    max: 2
  docs:
    const: {url: "https://example.com", n: 3}
  off:
    when: "false"
    lookup: {gvr: core.v1.secrets, name: "'never'"}
blocks:
  - fields:
      items:
        - {label: Secret, value: {text: "data.tls.metadata.name"}}
        - {label: Keys, value: {chips: "data.tls.?data.orValue({}).map(k, k)"}}
        - {label: Deployments, value: {number: "size(data.rs)"}}
        - {label: Docs, value: {text: "data.docs.url + ' ' + string(data.docs.n)"}}
        - {label: Disabled, value: {text: "data.off"}}
        - {label: Plain, value: {text: metadata.name}}
`

func lookupBindings(ctx string) *Bindings {
	b := baseBindings()
	b.Host.ClusterID, b.Host.ClusterName = ctx, "prod"
	b.Object["spec"].(map[string]any)["tlsSecret"] = "web-tls"
	return b
}

func secret(name string) map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]any{"name": name, "namespace": "shop", "managedFields": []any{"x"},
			"annotations": map[string]any{"kubectl.kubernetes.io/last-applied-configuration": "{...}", "keep": "yes"}},
		"data": map[string]any{"tls.crt": "c2VjcmV0", "tls.key": "a2V5"}}
}

// What a template's sources need for an object: evaluated arguments, a key
// per fetch with the context id, and whether the object was read.
func TestSourceRequests(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", lookupTemplate)
	reqs := Sources(context.Background(), tm, lookupBindings("k1111111111"))
	testza.AssertEqual(t, 4, len(reqs))
	byName := map[string]SourceRequest{}
	for _, r := range reqs {
		byName[r.Name] = r
	}
	testza.AssertEqual(t, SourceRequest{Name: "tls", Kind: "lookup", Key: "lookup|k1111111111|core.v1.secrets|shop|web-tls",
		Lookup: ObjectRef{Context: "k1111111111", GVR: "core.v1.secrets", Namespace: "shop", Name: "web-tls"}, ReadsObject: true}, byName["tls"])
	testza.AssertEqual(t, ListQuery{Context: "k1111111111", GVR: "apps.v1.deployments", Namespace: "shop", LabelSelector: "app=web", Max: 2}, byName["rs"].List)
	testza.AssertEqual(t, "const", byName["docs"].Kind)
	testza.AssertTrue(t, byName["off"].Skip)
	// A failing argument is the source's result.
	b := lookupBindings("k1111111111")
	b.Object["metadata"] = "not a map"
	for _, r := range Sources(context.Background(), tm, b) {
		if r.Name == "tls" {
			testza.AssertNotNil(t, r.Failed)
			testza.AssertEqual(t, DataError, r.Failed.State)
		}
	}
}

// Lookups resolved and evaluated: results stripped as the cache strips
// them, missing objects are null, each key fetched once.
func TestLookupsEndToEnd(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", lookupTemplate)
	r := &fakeResolver{
		objects: map[ObjectRef]map[string]any{{"k1111111111", "core.v1.secrets", "shop", "web-tls"}: secret("web-tls")},
		lists:   map[string][]map[string]any{"k1111111111/apps.v1.deployments": {{"metadata": map[string]any{"name": "a"}}, {"metadata": map[string]any{"name": "b"}}, {"metadata": map[string]any{"name": "c"}}}},
	}
	b := lookupBindings("k1111111111")
	b.Data = ResolveSources(context.Background(), Sources(context.Background(), tm, b), r, ManifestPermissions(manifest(t, evalManifest)))
	tls := b.Data["tls"].Value.(map[string]any)
	testza.AssertEqual(t, map[string]any{"tls.crt": "", "tls.key": ""}, tls["data"])
	testza.AssertNil(t, tls["metadata"].(map[string]any)["managedFields"])
	testza.AssertEqual(t, map[string]any{"keep": "yes"}, tls["metadata"].(map[string]any)["annotations"])
	testza.AssertEqual(t, 2, len(b.Data["rs"].Value.([]any)))
	res := Evaluate(context.Background(), tm, b)
	eq(t, `[{"label":"Secret","value":{"t":"text","text":"web-tls","copy":"web-tls"}},{"label":"Keys","value":{"t":"chips","items":[{"text":"tls.crt"},{"text":"tls.key"}]}},{"label":"Deployments","value":{"t":"number","text":"2","value":2,"copy":"2"}},{"label":"Docs","value":{"t":"text","text":"https://example.com 3","copy":"https://example.com 3"}},{"label":"Disabled","value":{"t":"text","state":"empty","empty":"—"}},{"label":"Plain","value":{"t":"text","text":"web-1","copy":"web-1"}}]`, jsonOf(t, res.Model.Blocks[0].Items))
	testza.AssertEqual(t, 1, len(r.gets))

	// A missing object is null: the values that read it are empty.
	b.Object["spec"].(map[string]any)["tlsSecret"] = "gone"
	b.Data = ResolveSources(context.Background(), Sources(context.Background(), tm, b), r, ManifestPermissions(manifest(t, evalManifest)))
	testza.AssertEqual(t, DataResult{State: DataReady}, b.Data["tls"])
	res = Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, stateEmpty, res.Model.Blocks[0].Items.([]FieldItem)[0].Value.State)
}

// The user's permissions are never exceeded: a kind the user may not read
// is an error in the values that read it; a kind the plugin did not declare
// is refused before the resolver is asked.
func TestLookupPermissions(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", lookupTemplate)
	r := &fakeResolver{deny: map[string]bool{"core.v1.secrets": true, "apps.v1.deployments": true}}
	b := lookupBindings("k1111111111")
	b.Data = ResolveSources(context.Background(), Sources(context.Background(), tm, b), r, ManifestPermissions(manifest(t, evalManifest)))
	testza.AssertEqual(t, DataResult{State: DataError, Error: "Not permitted: get on core.v1.secrets"}, b.Data["tls"])
	testza.AssertEqual(t, DataResult{State: DataError, Error: "Not permitted: list on apps.v1.deployments"}, b.Data["rs"])
	res := Evaluate(context.Background(), tm, b)
	items := res.Model.Blocks[0].Items.([]FieldItem)
	eq(t, `{"t":"text","state":"error","error":"ui/t.yaml:19:42: data source tls failed: Not permitted: get on core.v1.secrets"}`, jsonOf(t, items[0].Value))
	testza.AssertEqual(t, "web-1", items[5].Value.Text)

	// Undeclared: the manifest grants nothing; the resolver is not asked.
	r = &fakeResolver{}
	none := func(string, string) bool { return false }
	data := ResolveSources(context.Background(), Sources(context.Background(), tm, b), r, none)
	testza.AssertEqual(t, "core.v1.secrets is not declared by the plugin (a lookup needs get)", data["tls"].Error)
	testza.AssertEqual(t, "apps.v1.deployments is not declared by the plugin (a lookupAll needs list and watch)", data["rs"].Error)
	testza.AssertEqual(t, 0, len(r.gets)+len(r.queries))
}

// A template never sees a value of a Secret, however its kind is written: a kind
// that is written otherwise is refused, and what is left is blanked by the
// resource, in any version, also when the object names no kind.
func TestSecretsAreBlankInEverySpelling(t *testing.T) {
	perms := ManifestPermissions(manifest(t, strings.Replace(evalManifest, `{"group": "apps"`,
		`{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get"]}, {"group": "", "version": "v1beta1", "resource": "secrets", "verbs": ["get"]}, {"group": "apps"`, 1)))
	obj := secret("db")
	delete(obj, "kind")
	obj["stringData"] = map[string]any{"tls.key": "a2V5"}
	for _, gvr := range realtimetest.SecretSpellings {
		r := &fakeResolver{objects: map[ObjectRef]map[string]any{{"c", gvr, "shop", "db"}: obj}}
		got := ResolveSources(context.Background(), []SourceRequest{{Name: "x", Kind: "lookup", Key: "x", Lookup: ObjectRef{"c", gvr, "shop", "db"}}}, r, perms)["x"]
		if gvr != "core.v1.secrets" && gvr != "core.v1beta1.secrets" {
			testza.AssertEqual(t, DataError, got.State, gvr)
			testza.AssertEqual(t, 0, len(r.gets), gvr)
			continue
		}
		v := got.Value.(map[string]any)
		testza.AssertEqual(t, map[string]any{"tls.crt": "", "tls.key": ""}, v["data"], gvr)
		testza.AssertEqual(t, map[string]any{"tls.key": ""}, v["stringData"], gvr)
	}
	cm := map[string]any{"data": map[string]any{"a": "b"}, "binaryData": map[string]any{"a": "b"}}
	testza.AssertEqual(t, map[string]any{"data": map[string]any{"a": "b"}, "binaryData": map[string]any{"a": ""}}, StripObject("core.v1.configmaps", cm))
}

// Two contexts may share a name: lookups go by context id, so their keys,
// their reads and their results stay apart.
func TestLookupsBySameNamedContexts(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", lookupTemplate)
	a, b := secret("web-tls"), secret("web-tls")
	b["data"] = map[string]any{"other": "eA=="}
	r := &fakeResolver{objects: map[ObjectRef]map[string]any{
		{"kaaaaaaaaaa", "core.v1.secrets", "shop", "web-tls"}: a,
		{"kbbbbbbbbbb", "core.v1.secrets", "shop", "web-tls"}: b,
	}}
	perms := ManifestPermissions(manifest(t, evalManifest))
	keys := map[string]string{}
	for _, ctx := range []string{"kaaaaaaaaaa", "kbbbbbbbbbb"} {
		bind := lookupBindings(ctx)
		reqs := Sources(context.Background(), tm, bind)
		bind.Data = ResolveSources(context.Background(), reqs, r, perms)
		for _, q := range reqs {
			if q.Name == "tls" {
				keys[ctx] = q.Key
			}
		}
		res := Evaluate(context.Background(), tm, bind)
		chips := res.Model.Blocks[0].Items.([]FieldItem)[1].Value.Items.([]Chip)
		if ctx == "kaaaaaaaaaa" {
			testza.AssertEqual(t, "tls.crt", chips[0].Text)
		} else {
			testza.AssertEqual(t, "other", chips[0].Text)
		}
	}
	testza.AssertNotEqual(t, keys["kaaaaaaaaaa"], keys["kbbbbbbbbbb"])
	testza.AssertEqual(t, []ObjectRef{{"kaaaaaaaaaa", "core.v1.secrets", "shop", "web-tls"}, {"kbbbbbbbbbb", "core.v1.secrets", "shop", "web-tls"}}, r.gets)
}

// The limits of 7.5: at most 32 lookups a panel, a lookupAll's max, and
// one fetch per key.
func TestLookupLimits(t *testing.T) {
	r := &fakeResolver{objects: map[ObjectRef]map[string]any{}, lists: map[string][]map[string]any{}}
	var reqs []SourceRequest
	for i := 0; i < 40; i++ {
		ref := ObjectRef{"k1", "core.v1.secrets", "shop", fmt.Sprint("s", i)}
		r.objects[ref] = secret(ref.Name)
		reqs = append(reqs, SourceRequest{Name: fmt.Sprint("l", i), Kind: "lookup", Key: fmt.Sprint(ref), Lookup: ref})
	}
	reqs = append(reqs, SourceRequest{Name: "dup", Kind: "lookup", Key: reqs[0].Key, Lookup: reqs[0].Lookup})
	items := make([]map[string]any, 600)
	for i := range items {
		items[i] = map[string]any{"metadata": map[string]any{"name": fmt.Sprint(i)}}
	}
	r.lists["k1/apps.v1.deployments"] = items
	reqs = append(reqs, SourceRequest{Name: "all", Kind: "lookupAll", Key: "all", List: ListQuery{Context: "k1", GVR: "apps.v1.deployments", Max: MaxLookupAll}})
	data := ResolveSources(context.Background(), reqs, r, ManifestPermissions(manifest(t, evalManifest)))
	testza.AssertEqual(t, MaxLookups, len(r.gets))
	testza.AssertEqual(t, DataReady, data["l31"].State)
	testza.AssertEqual(t, "a panel reads at most 32 objects by lookup", data["l32"].Error)
	testza.AssertEqual(t, data["l0"], data["dup"])
	testza.AssertEqual(t, MaxLookupAll, len(data["all"].Value.([]any)))
}

// What the panel manager watches for a template.
func TestTemplateDeps(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", "tick: 1m\ndata:\n  s: {fn: stats}\nblocks:\n  - text: \"${data.s.n} ${plugins.testPlugin.n} ${host.now} ${host.cluster.name}\"\n")
	d := tm.Deps()
	testza.AssertEqual(t, Deps{Output: true, Tick: time.Minute, Data: []string{"s"}, Host: []string{"cluster.name", "now"}}, d)
	testza.AssertTrue(t, d.ReadsHost("cluster.name"))
	testza.AssertFalse(t, d.ReadsHost("cluster.version"))

	d = tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - text: \"${host.cluster.map(k, k).size()} ${host['settings'].x}\"\n").Deps()
	testza.AssertEqual(t, []string{"cluster", "settings.x"}, d.Host)
	testza.AssertTrue(t, d.ReadsHost("cluster.version"))
	testza.AssertTrue(t, d.ReadsHost("settings"))
	testza.AssertFalse(t, d.ReadsHost("now"))
}

// The views whose size the panel manager must count: the declared ones that
// expressions read, and the tables whose title says how many rows there are.
func TestViewCountsATemplateNeeds(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `views:
  own: {gvr: apps.v1.deployments, namespaces: "[metadata.namespace]", ownerUid: metadata.uid}
  unread: {gvr: apps.v1.deployments}
blocks:
  - text: "${views.own.count} owned"
  - table: {view: unread, title: "All (${total})", columns: [{label: Name, value: {text: metadata.name}}]}
  - table: {view: unread, title: "All", columns: [{label: Name, value: {text: metadata.name}}]}
`)
	b := baseBindings()
	testza.AssertEqual(t, []string{"own"}, tm.Deps().Views)
	testza.AssertEqual(t, []ViewRequest{{Name: "own", Query: map[string]any{
		"context": "k1111111111", "gvr": "apps.v1.deployments", "namespaces": []string{"shop"},
		"filter": map[string]any{"terms": []any{map[string]any{"field": "FIELD_OWNER_UID", "value": "u1"}}},
	}}}, Views(context.Background(), tm, b, tm.Deps().Views))

	res := Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, 2, len(res.Tables))
	testza.AssertEqual(t, "apps.v1.deployments", res.Tables["1"].Query["gvr"])
	testza.AssertTrue(t, res.Tables["1"].Total)
	testza.AssertFalse(t, res.Tables["2"].Total)
}

func TestVocabularyIsTheSchemas(t *testing.T) {
	s, err := loadSchemas()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, fmt.Sprintf("ui/1.%d", s.vocabulary), Vocabulary)
}
