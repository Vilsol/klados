package ui

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

const (
	gvrDeploy = "apps.v1.deployments"
	gvrPods   = "core.v1.pods"
)

var served = kinds{gvrDeploy: {"Deployment", true}, gvrPods: {"Pod", true}, "core.v1.secrets": {"Secret", true}, "example.com.v1.pods": {"Pod", true}}

// A template for several kinds is one of each: it needs the verbs on each, and
// what is wrong with it is said once.
func TestKinds_OfATemplate(t *testing.T) {
	const body = "action:\n  label: Suspend\n  patch: {body: \"{'spec': {'suspend': true}}\"}\n"
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.1\nslot: objectAction\nid: suspend\nkinds: [" + gvrDeploy + ", " + gvrPods + "]\n" + body}), manifest(t, evalManifest))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	testza.AssertLen(t, set.Templates, 2)
	testza.AssertLen(t, set.Slots, 2)
	testza.AssertEqual(t, 1, len(set.Files))
	testza.AssertTrue(t, set.Files[0].Loaded)
	for i, gvr := range []string{gvrDeploy, gvrPods} {
		testza.AssertEqual(t, gvr, set.Slots[i].GVR)
		tm := set.TemplateFor("objectAction", "suspend", gvr)
		testza.AssertEqual(t, gvr, tm.GVR)
		a := Evaluate(t.Context(), tm, &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "web", "namespace": "shop"}}}).Model.Action
		testza.AssertEqual(t, gvr, a.Target.GVR)
		testza.AssertEqual(t, gvr, tm.Uses[0].GVR)
	}
	testza.AssertEqual(t, gvrDeploy, set.Template("objectAction", "suspend").GVR)
	testza.AssertEqual(t, gvrDeploy, set.TemplateFor("objectAction", "suspend", "batch.v1.jobs").GVR)

	set = loadPlugin(t, plugin(t, map[string]string{
		"ui/a.yaml": "schema: ui/1.1\nslot: objectAction\nid: a\nkinds: [" + gvrDeploy + ", core.v1.secrets, batch.v1.jobs]\n" + body,
		"ui/b.yaml": "schema: ui/1.1\nslot: detailTab\nid: b\nkinds: [" + gvrDeploy + ", " + gvrPods + "]\nblocks:\n  - text: \"${nope(spec)}\"\n",
		"ui/c.yaml": "schema: ui/1.1\nslot: detailTab\nid: c\ngvr: " + gvrPods + "\nkinds: [" + gvrDeploy + "]\nblocks: [{text: x}]\n",
		"ui/d.yaml": "schema: ui/1.1\nslot: page\nid: d\nkinds: [" + gvrDeploy + "]\nblocks: [{text: x}]\n",
		"ui/e.yaml": "schema: ui/1.1\nslot: detailTab\nid: e\nblocks: [{text: x}]\n",
	}), manifest(t, evalManifest))
	testza.AssertLen(t, set.Templates, 0, "one that is refused for a kind is refused")
	said := map[string]int{}
	for _, p := range set.Problems {
		said[p.File]++
	}
	testza.AssertEqual(t, map[string]int{"ui/a.yaml": 2, "ui/b.yaml": 1, "ui/c.yaml": 1, "ui/d.yaml": 1, "ui/e.yaml": 1}, said, problemLines(set.Problems))
}

// The object of a reference is read when it is of one of the kinds, whichever way
// the reference names its kind.
func TestKinds_OfALookup(t *testing.T) {
	tm := tmpl(t, "detailTab", gvrDeploy, `label: T
data:
  source: {lookup: {ref: "refOf(spec.ref, metadata.namespace)", kinds: [core.v1.secrets, core.v1.pods]}}
blocks:
  - text: "${data.source.metadata.name}"
`)
	ask := func(ref any, k Kinds) SourceRequest {
		b := &Bindings{Object: map[string]any{"metadata": map[string]any{"namespace": "shop"}, "spec": map[string]any{"ref": ref}}, Host: Host{ClusterID: "k1"}, Kinds: k}
		return Sources(t.Context(), tm, b)[0]
	}
	want := ObjectRef{Context: "k1", GVR: gvrPods, Namespace: "shop", Name: "web"}
	for _, k := range []Kinds{served, nil} {
		testza.AssertEqual(t, want, ask(map[string]any{"kind": "Pod", "name": "web"}, k).Lookup, "without a group")
		testza.AssertEqual(t, want, ask(map[string]any{"kind": "Pod", "apiVersion": "v1", "name": "web"}, k).Lookup)
		for _, other := range []map[string]any{{"kind": "Deployment", "name": "web"}, {"kind": "Pod", "apiVersion": "example.com/v1", "name": "web"}} {
			r := ask(other, k)
			testza.AssertNotNil(t, r.Failed)
			testza.AssertEqual(t, DataUnavailable, r.Failed.State)
			testza.AssertContains(t, r.Failed.Error, "is not one of the kinds")
		}
	}

	for expr, want := range map[string]string{
		"ref: spec.ref, kinds: [batch.v1.jobs]":            "batch.v1.jobs is not in permissions.resources",
		"ref: spec.ref":                                    "/data/source/lookup",
		"ref: spec.ref, kinds: [core.v1.pods], name: spec": "/data/source/lookup",
	} {
		set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.1\nslot: detailTab\nid: t\ngvr: apps.v1.deployments\ndata:\n  source: {lookup: {" + expr + "}}\nblocks: [{text: x}]\n"}), manifest(t, evalManifest))
		testza.AssertContains(t, problemLines(set.Problems), want, expr)
		testza.AssertLen(t, set.Templates, 0)
	}
}

// An empty reference is to no object, which is no failure.
func TestKinds_OfNoReference(t *testing.T) {
	tm := tmpl(t, "detailTab", gvrDeploy, "label: T\ndata:\n  source: {lookup: {ref: \"spec.?ref.orValue({})\", kinds: [core.v1.pods]}}\nblocks:\n  - text: \"${data.source == null}\"\n")
	b := &Bindings{Object: map[string]any{"metadata": map[string]any{"namespace": "shop"}, "spec": map[string]any{}}}
	r := Sources(t.Context(), tm, b)
	testza.AssertTrue(t, r[0].Skip)
}

// The kind that showKind puts before a name is that of the cluster when the
// reference has only its GVR.
func TestShowKind_OfAGVR(t *testing.T) {
	tm := tmpl(t, "overviewField", gvrDeploy, "label: T\nvalue: {ref: \"ref('core.v1.pods', 'shop', 'web-0')\", showKind: true}\n")
	v := Evaluate(t.Context(), tm, &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "web"}}, Kinds: served}).Model.Value
	testza.AssertEqual(t, "Pod", v.Ref.Kind)
	testza.AssertTrue(t, v.ShowKind)
}

func TestKinds_OfATarget(t *testing.T) {
	tm := tmpl(t, "detailTab", gvrDeploy, `label: T
blocks:
  - actions:
      - label: Go
        target: spec.ref
        kinds: [core.v1.pods, apps.v1.deployments]
        patch: {body: "{'spec': {'suspend': true}}"}
`)
	act := func(ref map[string]any) *Action {
		b := &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "web", "namespace": "shop", "uid": "u"}, "spec": map[string]any{"ref": ref}}, Kinds: served}
		return Evaluate(t.Context(), tm, b).Model.Blocks[0].Actions[0]
	}
	a := act(map[string]any{"kind": "Pod", "namespace": "shop", "name": "web-0"})
	testza.AssertEqual(t, gvrPods, a.Target.GVR)
	testza.AssertFalse(t, a.Disabled)
	// An object is of the group that it says.
	a = act(map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "web-0", "namespace": "shop"}})
	testza.AssertEqual(t, gvrPods, a.Target.GVR)
	for _, other := range []map[string]any{
		{"kind": "Secret", "namespace": "shop", "name": "s"},
		{"apiVersion": "example.com/v1", "kind": "Pod", "metadata": map[string]any{"name": "web-0", "namespace": "shop"}},
		{"gvr": "core.v1.secrets", "namespace": "shop", "name": "s"},
	} {
		a = act(other)
		testza.AssertTrue(t, a.Disabled)
		testza.AssertNil(t, a.Target)
		testza.AssertContains(t, a.DisabledReason, "is not one of the kinds that this is for")
	}
	fields := map[string][]string{}
	for _, u := range tm.Uses {
		fields[u.GVR+":"+u.Verb] = u.Fields
	}
	testza.AssertEqual(t, map[string][]string{gvrPods + ":patch": {"spec.suspend"}, gvrDeploy + ":patch": {"spec.suspend"}}, fields)
}

// A list of several kinds is a list of each, together: what is not on the cluster
// is nothing, and what cannot be read is said to be missing.
func TestKinds_OfALookupAll(t *testing.T) {
	tm := tmpl(t, "detailTab", gvrDeploy, `label: T
data:
  all: {lookupAll: {kinds: [core.v1.secrets, core.v1.pods, apps.v1.deployments], filter: "item.metadata.name != args.not"}, args: {not: metadata.name}, max: 3}
blocks:
  - text: "${data.all.map(o, o.metadata.name).join(',')} ${sources.all.complete}"
`)
	b := &Bindings{Object: map[string]any{"metadata": map[string]any{"name": "web", "namespace": "shop"}}, Kinds: served}
	reqs := Sources(t.Context(), tm, b)
	testza.AssertLen(t, reqs, 3)
	keys := map[string]bool{}
	for i, gvr := range []string{"core.v1.secrets", gvrPods, gvrDeploy} {
		testza.AssertEqual(t, "all", SourceOf(reqs[i].Name))
		testza.AssertEqual(t, gvr, reqs[i].List.GVR)
		testza.AssertEqual(t, gvr, reqs[i].List.Filter.gvr)
		keys[reqs[i].Key] = true
	}
	testza.AssertLen(t, keys, 3)

	list := func(names ...string) DataResult {
		out := []any{}
		for _, n := range names {
			out = append(out, map[string]any{"metadata": map[string]any{"name": n}})
		}
		return DataResult{State: DataReady, Value: out}
	}
	text := func(parts ...DataResult) string {
		b.Data = map[string]DataResult{}
		for i, p := range parts {
			b.Data[partName("all", i)] = p
		}
		r := Evaluate(t.Context(), tm, b)
		return jsonOf(t, r.Model.Blocks[0]) + jsonOf(t, r.Model.Notices)
	}
	gone, denied := DataResult{State: DataUnavailable, Error: "not served"}, DataResult{State: DataError, Error: "forbidden"}
	testza.AssertContains(t, text(list("a"), list("b"), list()), `"a,b true"`)
	testza.AssertContains(t, text(list("a"), gone, list("c")), `"a,c true"`)
	out := text(list("a"), denied, list("c"))
	testza.AssertContains(t, out, `"a,c false"`)
	testza.AssertContains(t, out, "pods are missing: forbidden")
	out = text(denied, denied, list("a", "b", "c", "d"))
	testza.AssertContains(t, out, "secrets are missing: forbidden; pods are missing: forbidden; only the first 3 are shown", "all that it lacks")
	testza.AssertContains(t, text(list("a", "b"), list("c", "d"), list()), `"a,b,c false"`)
	testza.AssertContains(t, text(list("a", "b"), list("c", "d"), list()), "Only the first 3 are shown")
	testza.AssertContains(t, text(list("a"), list("b"), DataResult{}), `"state":"pending"`)
	testza.AssertContains(t, text(gone, gone, gone), `"state":"unavailable"`)
}
