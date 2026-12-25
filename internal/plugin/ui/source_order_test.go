package ui

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func sourcesTab(t *testing.T, data string) *Set {
	t.Helper()
	return loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.1\nslot: detailTab\nid: t\nlabel: T\ngvr: apps.v1.deployments\ndata:\n" + data + "blocks:\n  - text: \"${string(data)}\"\n"}), manifest(t, evalManifest))
}

func TestSourcesThatReadOthers(t *testing.T) {
	set := sourcesTab(t, `  a: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: data.z.spec.secret}, when: "data.z != null"}
  b: {fn: stats, args: {n: "data.a.metadata.name"}}
  z: {lookup: {gvr: core.v1.pods, namespace: metadata.namespace, name: spec.pod}}
`)
	testza.AssertEqual(t, "", problemLines(set.Problems))
	tm := set.Templates[0]
	testza.AssertEqual(t, 3, tm.SourceLevels())
	b := &Bindings{Object: map[string]any{"metadata": map[string]any{"namespace": "shop"}, "spec": map[string]any{"pod": "web"}}, Host: Host{ClusterID: "k1"}}
	ask := func() map[string]SourceRequest {
		out := map[string]SourceRequest{}
		for _, r := range Sources(t.Context(), tm, b) {
			out[r.Name] = r
		}
		return out
	}
	waits := func(r SourceRequest) bool { return r.Failed != nil && r.Failed.State == DataPending }

	reqs := ask()
	testza.AssertEqual(t, "web", reqs["z"].Lookup.Name)
	testza.AssertTrue(t, waits(reqs["a"]) && waits(reqs["b"]), "nothing is asked for before what it reads is there")

	b.Data = map[string]DataResult{"z": {State: DataReady, Value: map[string]any{"spec": map[string]any{"secret": "tls"}}}}
	reqs = ask()
	testza.AssertEqual(t, "tls", reqs["a"].Lookup.Name)
	testza.AssertTrue(t, waits(reqs["b"]))

	b.Data["a"] = DataResult{State: DataReady, Value: map[string]any{"metadata": map[string]any{"name": "tls"}}}
	testza.AssertEqual(t, `{"n":"tls"}`, string(ask()["b"].Args))

	// A list that is still being read would give half an argument.
	b.Data["a"] = DataResult{State: DataReady, Value: map[string]any{"metadata": map[string]any{"name": "tls"}}, Incomplete: NotReadYet}
	testza.AssertTrue(t, waits(ask()["b"]))

	b.Data = map[string]DataResult{"z": {State: DataReady}}
	reqs = ask()
	testza.AssertTrue(t, reqs["a"].Skip, "its when is false")
	testza.AssertEqual(t, `{"n":null}`, string(reqs["b"].Args), "as null is everywhere")

	b.Data = map[string]DataResult{"z": {State: DataUnavailable, Error: "gone"}}
	testza.AssertEqual(t, DataUnavailable, ask()["a"].Failed.State)
}

func TestSourcesReadOthersInOrder(t *testing.T) {
	pod := func(name, reads string) string {
		return "  " + name + ": {lookup: {gvr: core.v1.pods, namespace: metadata.namespace, name: " + reads + "}}\n"
	}
	for data, want := range map[string]string{
		pod("a", "data.b.x") + pod("b", "data.a.x"): "these data sources wait for each other: a reads b reads a",
		pod("a", "data.a.x"):                        "a reads a",
		pod("a", "data.b.x") + pod("b", "data.c.x") + pod("c", "data.d.x") + pod("d", "spec.x"):        "more than 3 data sources in a row",
		pod("a", "\"data[spec.x]\"") + pod("b", "spec.x"):                                              "reads another one by its name",
		pod("a", "data.c.x") + pod("b", "spec.x"):                                                      "data.c is not a data source",
		"  a: {lookupAll: {gvr: core.v1.pods, filter: \"item.x == data.b.x\"}}\n" + pod("b", "spec.x"): "data is not bound in a lookupAll's filter",
	} {
		testza.AssertContains(t, problemLines(sourcesTab(t, data).Problems), want, data)
	}
	testza.AssertEqual(t, 1, sourcesTab(t, pod("a", "spec.x")).Templates[0].SourceLevels())
}

// sources.x.failed is not known before there is an answer, so that an expression
// with its own word for a failure still loads.
func TestFailedWaitsForAnAnswer(t *testing.T) {
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": `schema: ui/1.1
slot: detailTab
id: t
label: T
gvr: apps.v1.deployments
data:
  a: {fn: stats, when: "spec.?ask.orValue(true)"}
blocks:
  - text: "${sources.a.failed ? 'Unknown' : string(data.a)}"
`}), manifest(t, evalManifest))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	text := func(spec map[string]any, r DataResult) string {
		return jsonOf(t, Evaluate(t.Context(), set.Templates[0], &Bindings{Object: map[string]any{"spec": spec}, Data: map[string]DataResult{"a": r}}).Model.Blocks[0])
	}
	testza.AssertContains(t, text(nil, DataResult{State: DataPending}), `"state":"pending"`)
	testza.AssertContains(t, text(nil, DataResult{State: DataReady, Value: "up"}), `"up"`)
	testza.AssertContains(t, text(nil, DataResult{State: DataError, Error: "no"}), `"Unknown"`)
	testza.AssertContains(t, text(nil, DataResult{State: DataUnavailable, Error: "no"}), `"Unknown"`)
	testza.AssertNotContains(t, text(map[string]any{"ask": false}, DataResult{}), `"state":"pending"`)
}

// A source for a dialog reads what the dialog was opened with, which the panel
// itself has not.
func TestSourcesReadTheParamsOfADialog(t *testing.T) {
	load := func(schema, dialogs string) *Set {
		return loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: " + schema + `
slot: detailTab
id: t
label: T
gvr: apps.v1.deployments
data:
  one: {fn: stats, when: "params.?n.orValue('') != ''", args: {n: params.n}}
blocks:
  - text: A
` + dialogs}), manifest(t, evalManifest))
	}
	const dialogs = "dialogs:\n  d:\n    title: D\n    blocks:\n      - text: \"${string(data.one)}\"\n"
	testza.AssertContains(t, problemLines(load("ui/1.1", "").Problems), "params is only bound in")
	testza.AssertContains(t, problemLines(load("ui/1.0", dialogs).Problems), "ui/1.1")
	set := load("ui/1.1", dialogs)
	testza.AssertEqual(t, "", problemLines(set.Problems))
	testza.AssertTrue(t, Sources(t.Context(), set.Templates[0], &Bindings{Object: map[string]any{}})[0].Skip)
	testza.AssertEqual(t, `{"n":"7"}`, string(Sources(t.Context(), set.Templates[0], &Bindings{Object: map[string]any{}, Params: map[string]any{"n": "7"}})[0].Args))
}

// The when of a source is asked once what it reads is bound, whatever their names are.
func TestTheWhenOfASourceReadsAnotherOne(t *testing.T) {
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": `schema: ui/1.1
slot: detailTab
id: t
label: T
gvr: apps.v1.deployments
data:
  a: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: "'tls'"}, when: "data.z != null"}
  z: {lookup: {gvr: core.v1.pods, namespace: metadata.namespace, name: "'web'"}}
blocks:
  - text: "${data.a.metadata.name}"
`}), manifest(t, evalManifest))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	named := func(name string) DataResult {
		return DataResult{State: DataReady, Value: map[string]any{"metadata": map[string]any{"name": name}}}
	}
	r := Evaluate(t.Context(), set.Templates[0], &Bindings{Object: map[string]any{"metadata": map[string]any{"namespace": "shop"}}, Data: map[string]DataResult{"a": named("tls"), "z": named("web")}})
	testza.AssertEqual(t, "tls", r.Model.Blocks[0].Text)
}
