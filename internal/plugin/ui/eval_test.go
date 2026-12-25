package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	k8syaml "sigs.k8s.io/yaml"
)

// evalManifest grants the kinds the unit tests read and change.
const evalManifest = `{"schemaVersion": 1, "name": "test-plugin", "version": "1.2.3", "displayName": "Test", "minHostVersion": "0.1.0",
	"permissions": {"logs": true, "exec": true, "metrics": true, "resources": [
		{"group": "", "version": "v1", "resource": "pods", "verbs": ["get", "list", "watch", "patch", "delete", "update"]},
		{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get", "list", "watch"]},
		{"group": "", "version": "v1", "resource": "events", "verbs": ["list", "watch"]},
		{"group": "apps", "version": "v1", "resource": "deployments", "verbs": ["get", "list", "watch", "patch"]}]},
	"extensions": {"ui": ["ui/"], "enrichers": {"wasm": "plugin.wasm", "gvrs": ["core.v1.pods"]}, "data": [{"name": "stats"}]}}`

// tmpl loads one template body (after schema, slot, id and gvr) and fails
// the test on any load problem.
func tmpl(t testing.TB, slot, gvr, body string) *Template {
	t.Helper()
	src := "schema: ui/1.1\nslot: " + slot + "\nid: t\n"
	if gvr != "" {
		src += "gvr: " + gvr + "\n"
	}
	src += body
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": src}), manifest(t, evalManifest))
	if len(set.Templates) != 1 {
		t.Fatalf("template does not load:\n%s\n%s", problemLines(set.Problems), src)
	}
	return set.Templates[0]
}

// podObject is the object most unit tests read.
func podObject() map[string]any {
	return map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "web-1", "namespace": "shop", "uid": "u1", "labels": map[string]any{"app": "web", "tier": "fe"}},
		"spec": map[string]any{"replicas": int64(3), "image": "nginx:1.27", "items": []any{"a", "b", "c"},
			"ratio": 0.4256, "memory": "1536Mi", "cpu": "250m", "url": "https://example.com/docs/", "bad": "javascript:alert(1)",
			"empty": "", "none": []any{}, "flag": true, "interval": "90m", "count": int64(12345)},
		"status": map[string]any{"phase": "Running", "startedAt": "2026-12-20T11:00:00Z",
			"conditions": []any{map[string]any{"type": "Ready", "status": "True"}, map[string]any{"type": "Stalled", "status": "True", "reason": "Oops"}}},
	}
}

func baseBindings() *Bindings {
	return &Bindings{Object: podObject(), Output: Output{State: OutputFresh, Value: map[string]any{"state": "Ready", "n": int64(2)}},
		Host: Host{ClusterID: "k1111111111", ClusterName: "dev", Now: fixedNow, Plugin: "test-plugin", PluginVersion: "1.2.3"}}
}

// eq compares strings and prints both plainly.
func eq(t testing.TB, want, got string) {
	t.Helper()
	if want != got {
		t.Errorf("\nwant %s\ngot  %s", want, got)
	}
}

func jsonOf(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	testza.AssertNoError(t, err)
	return string(b)
}

// evalValue evaluates one value in a fields block and returns its JSON.
func evalValue(t *testing.T, value string, b *Bindings) string {
	t.Helper()
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - stats:\n      items:\n        - label: V\n          value: "+value+"\n")
	r := Evaluate(context.Background(), tm, b)
	if r.Model == nil {
		t.Fatalf("no model: %s", r.Message)
	}
	assertValidModel(t, []byte(jsonOf(t, r.Model)))
	if len(r.Model.Blocks) == 0 {
		return "absent"
	}
	return jsonOf(t, r.Model.Blocks[0].Items.([]StatItem)[0].Value)
}

// Each value type (4.3): its resolved fields, its defaults, its empty and
// error states.
func TestValueTypes(t *testing.T) {
	cases := []struct{ name, value, want string }{
		{"text", "{text: spec.image, mono: true}", `{"t":"text","text":"nginx:1.27","mono":true}`},
		{"text number by locale", "{text: spec.count}", `{"t":"text","text":"12,345"}`},
		{"text list joined", "{text: spec.items}", `{"t":"text","text":"a, b, c"}`},
		{"text map as JSON", "{text: metadata.labels}", `{"t":"text","text":"{\"app\":\"web\",\"tier\":\"fe\"}"}`},
		{"text shorthand", "spec.image", `{"t":"text","text":"nginx:1.27"}`},
		{"text empty", "{text: spec.empty, empty: none}", `{"t":"text","state":"empty","empty":"none"}`},
		{"text missing field is empty", "{text: spec.nothing.deeper}", `{"t":"text","state":"empty","empty":"—"}`},
		{"badge toneOf", "{badge: status.phase}", `{"t":"badge","text":"Running","tone":"ok"}`},
		{"badge tone word", "{badge: status.phase, tone: warn, variant: dot}", `{"t":"badge","text":"Running","variant":"dot","tone":"warn"}`},
		{"badge tone CEL", "{badge: status.phase, tone: \"spec.flag ? 'info' : 'error'\"}", `{"t":"badge","text":"Running","tone":"info"}`},
		{"badge tone not a tone", "{badge: status.phase, tone: \"'okay'\"}", `{"t":"badge","state":"error","error":"ui/t.yaml:9:47: tone: \"okay\" is not one of neutral, ok, warn, error, info"}`},
		{"time", "{time: status.startedAt}", `{"t":"time","at":"2026-12-20T11:00:00Z","format":"relative"}`},
		{"time format CEL", "{time: status.startedAt, format: \"'date'\"}", `{"t":"time","at":"2026-12-20T11:00:00Z","format":"date"}`},
		{"time junk", "{time: spec.image}", `{"t":"time","state":"error","error":"ui/t.yaml:9:25: \"nginx:1.27\" is not a time"}`},
		{"duration", "{duration: spec.interval}", `{"t":"duration","text":"1h30m","seconds":5400}`},
		{"duration precision", "{duration: \"duration('93784s')\", precision: 3}", `{"t":"duration","text":"1d2h3m","seconds":93784}`},
		{"duration since", "{since: status.startedAt}", `{"t":"duration","since":"2026-12-20T11:00:00Z","precision":2}`},
		{"number int", "{number: spec.replicas, unit: pods}", `{"t":"number","text":"3\u2009pods","value":3}`},
		{"number percent", "{number: spec.ratio, format: percent}", `{"t":"number","text":"43%","value":0.4256}`},
		{"number decimal", "{number: spec.ratio}", `{"t":"number","text":"0.43","value":0.4256}`},
		{"number compact", "{number: spec.count, format: compact}", `{"t":"number","text":"12.3k","value":12345}`},
		{"number not a number", "{number: spec.image}", `{"t":"number","state":"error","error":"ui/t.yaml:9:27: \"nginx:1.27\" is not a number"}`},
		{"quantity bytes", "{quantity: spec.memory}", `{"t":"quantity","text":"1.5 GiB","value":1610612736,"raw":"1536Mi"}`},
		{"quantity cpu", "{quantity: spec.cpu}", `{"t":"quantity","text":"250m","value":0.25,"raw":"250m"}`},
		{"quantity cores", "{quantity: \"'1500m'\"}", `{"t":"quantity","text":"1.5 cores","value":1.5,"raw":"1500m"}`},
		{"quantity of", "{quantity: spec.memory, of: \"'4Gi'\"}", `{"t":"quantity","text":"1.5 / 4 GiB","value":1610612736,"raw":"1536Mi","of":"4Gi"}`},
		{"bool", "{bool: spec.flag}", `{"t":"bool","text":"Yes","value":true}`},
		{"bool labels", "{bool: \"!spec.flag\", labels: [\"On\", \"Off ${status.phase}\"]}", `{"t":"bool","text":"Off Running","value":false}`},
		{"bool null", "{bool: spec.nothing}", `{"t":"bool","state":"empty","empty":"—"}`},
		{"progress fraction", "{progress: \"1.5\"}", `{"t":"progress","fraction":1}`},
		{"progress value max", "{value: \"spec.replicas\", max: \"4\", label: \"${spec.replicas} of 4\"}", `{"t":"progress","fraction":0.75,"label":"3 of 4"}`},
		{"progress time range", "{timeRange: {start: status.startedAt, end: \"'2026-12-21T00:00:00Z'\"}}", `{"t":"progress","timeRange":{"start":"2026-12-20T11:00:00Z","end":"2026-12-21T00:00:00Z"}}`},
		{"meter", "{meter: {value: \"9\", max: \"10\"}}", `{"t":"meter","value":9,"fraction":0.9,"max":10,"label":"9 / 10","thresholds":[{"at":0.7,"tone":"warn"},{"at":0.9,"tone":"error"}],"tone":"error"}`},
		{"meter quantities", "{meter: {value: spec.memory, max: \"'4Gi'\"}, unit: bytes}", `{"t":"meter","value":1610612736,"fraction":0.375,"max":4294967296,"label":"1.5 / 4 GiB","thresholds":[{"at":0.7,"tone":"warn"},{"at":0.9,"tone":"error"}]}`},
		{"ref", "{ref: \"ref('core.v1.secrets', metadata.namespace, 'tls')\", showKind: true}", `{"t":"ref","text":"tls","ref":{"gvr":"core.v1.secrets","namespace":"shop","name":"tls","text":"tls"},"showKind":true}`},
		{"ref apiVersion", "{ref: \"{'apiVersion': 'apps/v1', 'kind': 'Deployment', 'name': 'web'}\"}", `{"t":"ref","text":"web","ref":{"group":"apps","kind":"Deployment","name":"web","text":"web"}}`},
		{"ref without name", "{ref: \"{'gvr': 'core.v1.pods'}\"}", `{"t":"ref","state":"error","error":"ui/t.yaml:9:25: a ref needs a name"}`},
		{"link", "{link: spec.url}", `{"t":"link","text":"example.com/docs","url":"https://example.com/docs/","safe":true}`},
		{"link unsafe scheme", "{link: spec.bad}", `{"t":"link","text":"javascript:alert(1)","url":"javascript:alert(1)","safe":false}`},
		{"chips", "{chips: spec.items, max: 2}", `{"t":"chips","k":"0.0","items":[{"text":"a"},{"text":"b"}],"more":1,"next":3}`},
		{"chips item", "{chips: spec.items, item: {text: \"item + string(index)\", tone: \"index == 0 ? 'ok' : 'neutral'\"}}", `{"t":"chips","items":[{"text":"a0","tone":"ok"},{"text":"b1","tone":"neutral"},{"text":"c2","tone":"neutral"}]}`},
		{"chips empty", "{chips: spec.none}", `{"t":"chips","state":"empty","empty":"—"}`},
		{"labels", "{labels: metadata.labels, max: 1}", `{"t":"labels","k":"0.0","items":[{"key":"app","value":"web"}],"more":1,"next":2,"filterLink":true,"gvr":"core.v1.pods"}`},
		{"icon", "{icon: lock, label: \"Locked ${metadata.name}\"}", `{"t":"icon","label":"Locked web-1","icon":"lock"}`},
		{"secret", "{secret: {key: \"'tls.crt'\", name: \"'web-tls'\", namespace: metadata.namespace}}", `{"t":"secret","key":"tls.crt","name":"web-tls","namespace":"shop","decode":"auto"}`},
		{"sparkline series", "{sparkline: {series: \"[1, 2.5, 3]\"}, unit: count}", `{"t":"sparkline","points":[1,2.5,3],"unit":"count"}`},
		{"sparkline usage", "{sparkline: {usage: cpu}}", `{"t":"sparkline","state":"pending"}`},
		{"value when false", "{text: spec.image, when: \"!spec.flag\"}", `absent`},
		{"value when error", "{text: spec.image, when: \"int(spec.image) > 0\"}", `{"t":"text","state":"error","error":"ui/t.yaml:9:44: type conversion error from 'string' to 'int'"}`},
		{"tooltip", "{text: spec.image, tooltip: \"'image ' + spec.image\"}", `{"t":"text","text":"nginx:1.27","tooltip":"image nginx:1.27"}`},
		{"copy expression", "{text: spec.image, copy: \"'docker pull ' + spec.image\"}", `{"t":"text","text":"nginx:1.27","copy":"docker pull nginx:1.27"}`},
		{"onClick", "{text: metadata.name, onClick: {label: Open, open: self}}", `{"t":"text","text":"web-1","onClick":{"t":"action","k":"0.0:open","id":"open","label":"Open","kind":"open","intent":"default","mutates":false,"ref":{"gvr":"core.v1.pods","kind":"Pod","namespace":"shop","name":"web-1","text":"web-1"},"in":"drawer"}}`},
		{"plugin output", "{badge: plugins.testPlugin.state}", `{"t":"badge","text":"Ready","tone":"ok"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			eq(t, strings.ReplaceAll(c.want, `\u2009`, "\u2009"), evalValue(t, c.value, baseBindings()))
		})
	}
}

// Values in a fields block copy their displayed text by default (4.2).
func TestFieldsCopyByDefault(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - fields:\n      items:\n        - {label: Image, value: {text: spec.image}}\n        - {label: Phase, value: {badge: status.phase, copy: false}}\n        - {label: Hidden, when: \"!spec.flag\", value: {text: spec.image}}\n")
	r := Evaluate(context.Background(), tm, baseBindings())
	eq(t, `[{"label":"Image","value":{"t":"text","text":"nginx:1.27","copy":"nginx:1.27"}},{"label":"Phase","value":{"t":"badge","text":"Running","tone":"ok"}}]`, jsonOf(t, r.Model.Blocks[0].Items))
}

// A failing expression puts its own element in the error state, positioned
// in the author's file; its siblings draw; it is listed once.
func TestErrorsAreLocal(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - fields:
      items:
        - {label: A, value: {text: metadata.name}}
        - {label: B, value: {number: "int(spec.image)"}}
        - {label: C, value: {badge: status.phase}}
  - text: "Phase ${status.phase}"
  - repeat: spec.items
    blocks:
      - text: "${int(item)}"
`)
	r := Evaluate(context.Background(), tm, baseBindings())
	testza.AssertEqual(t, StatusOK, r.Status)
	items := r.Model.Blocks[0].Items.([]FieldItem)
	testza.AssertEqual(t, "web-1", items[0].Value.Text)
	testza.AssertEqual(t, "error", items[1].Value.State)
	eq(t, `ui/t.yaml:9:39: type conversion error from 'string' to 'int'`, items[1].Value.Error)
	testza.AssertEqual(t, "Running", items[2].Value.Text)
	testza.AssertEqual(t, "Phase Running", r.Model.Blocks[1].Text)
	rep := r.Model.Blocks[2].Items.([]RepeatItem)
	testza.AssertEqual(t, 3, len(rep))
	testza.AssertEqual(t, "error", rep[0].Blocks[0].State)
	// One diagnostic per place and kind, however many items failed there.
	testza.AssertEqual(t, 2, len(r.Diagnostics))
	testza.AssertEqual(t, Diagnostic{File: "ui/t.yaml", Line: 9, Column: 39, Expr: "int(spec.image)", Kind: "error", Message: "type conversion error from 'string' to 'int'"}, r.Diagnostics[0])
}

// when hides a block, and folds into what it guards: nothing inside a
// false when runs, so a guarded expression never fails (3.10). A failing
// when puts the block in its error state.
func TestWhenGuards(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - when: "has(spec.extra)"
    text: "${spec.extra.size() + int(spec.extra.n)}"
  - when: "spec.missing.deep"
    text: hidden, a missing field is false
  - when: "int(spec.image) > 0"
    text: never
  - fields:
      items:
        - {label: A, when: "has(spec.extra)", value: {text: "spec.extra.n + 1"}}
        - {label: B, value: {text: "'b'"}}
`)
	r := Evaluate(context.Background(), tm, baseBindings())
	testza.AssertEqual(t, 1, len(r.Diagnostics))
	eq(t, `[{"t":"text","k":"2","state":"error","error":"ui/t.yaml:10:12: type conversion error from 'string' to 'int'"},{"t":"fields","k":"3","layout":"grid","items":[{"label":"B","value":{"t":"text","text":"b","copy":"b"}}]}]`, jsonOf(t, r.Model.Blocks))
}

// let binds names in order; a failing name fails what reads it, naming the
// name, and nothing else.
func TestLet(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `let:
  a: "spec.replicas * 2"
  b: "let.a + 1"
  bad: "int(spec.image)"
blocks:
  - text: "${let.b}"
  - text: "${let.bad}"
  - let: {c: "let.b * 10"}
    text: "${let.c}"
`)
	r := Evaluate(context.Background(), tm, baseBindings())
	testza.AssertEqual(t, "7", r.Model.Blocks[0].Text)
	testza.AssertEqual(t, "error", r.Model.Blocks[1].State)
	testza.AssertContains(t, r.Model.Blocks[1].Error, "let.bad: ui/t.yaml:8:9: type conversion error")
	testza.AssertEqual(t, "70", r.Model.Blocks[2].Text)
}

// The template's when hides the contribution; pending or failing, the
// panel says so.
func TestTemplateWhen(t *testing.T) {
	hidden := Evaluate(context.Background(), tmpl(t, "detailTab", "core.v1.pods", "when: \"status.phase == 'Failed'\"\nblocks: [{text: x}]\n"), baseBindings())
	testza.AssertTrue(t, hidden.Hidden)
	testza.AssertNil(t, hidden.Model)
	pending := baseBindings()
	pending.Output = Output{State: OutputPending}
	r := Evaluate(context.Background(), tmpl(t, "detailTab", "core.v1.pods", "when: \"plugins.testPlugin.n > 1\"\nblocks: [{text: x}]\n"), pending)
	testza.AssertEqual(t, StatusPending, r.Status)
	r = Evaluate(context.Background(), tmpl(t, "detailTab", "core.v1.pods", "when: \"int(spec.image) > 1\"\nblocks: [{text: x}]\n"), baseBindings())
	testza.AssertEqual(t, StatusError, r.Status)
	testza.AssertContains(t, r.Message, "ui/t.yaml:5:8")
}

// Plugin output: pending, failed and unavailable output gives the values
// that read it that state; outdated output is stale after 2 s, not before.
func TestPluginOutputStates(t *testing.T) {
	value := "{badge: plugins.testPlugin.state}"
	b := baseBindings()
	b.Output = Output{State: OutputPending}
	eq(t, `{"t":"badge","state":"pending"}`, evalValue(t, value, b))
	b.Output = Output{State: OutputError, Reason: "trap"}
	eq(t, `{"t":"badge","state":"error","error":"the plugin's output for this object failed: trap"}`, evalValue(t, value, b))
	b.Output = Output{State: OutputUnavailable}
	eq(t, `{"t":"badge","state":"unavailable","error":"plugin test-plugin is unavailable for this kind"}`, evalValue(t, value, b))
	b.Output = Output{State: OutputStale, Value: map[string]any{"state": "Ready"}, StaleSince: fixedNow.Add(-time.Second)}
	eq(t, `{"t":"badge","text":"Ready","tone":"ok"}`, evalValue(t, value, b))
	b.Output.StaleSince = fixedNow.Add(-2 * time.Second)
	eq(t, `{"t":"badge","state":"stale","text":"Ready","tone":"ok"}`, evalValue(t, value, b))
	// A value that does not read the output is not stale.
	eq(t, `{"t":"badge","text":"Running","tone":"ok"}`, evalValue(t, "{badge: status.phase}", b))
}

// Data source results as given: pending and failed sources reach only the
// values that read them; an outdated result is stale after 2 s.
func TestDataResults(t *testing.T) {
	tm := tmpl(t, "page", "", `data:
  s: {fn: stats}
blocks:
  - stats:
      items:
        - {label: A, value: {number: data.s.n}}
        - {label: B, value: {text: "'fixed'"}}
`)
	run := func(d map[string]DataResult) string {
		b := baseBindings()
		b.Object, b.Data = nil, d
		r := Evaluate(context.Background(), tm, b)
		return jsonOf(t, r.Model.Blocks[0].Items)
	}
	eq(t, `[{"label":"A","value":{"t":"number","state":"pending"}},{"label":"B","value":{"t":"text","text":"fixed"}}]`, run(nil))
	eq(t, `[{"label":"A","value":{"t":"number","state":"error","error":"data source s failed: boom"}},{"label":"B","value":{"t":"text","text":"fixed"}}]`, run(map[string]DataResult{"s": {State: DataError, Error: "boom"}}))
	eq(t, `[{"label":"A","value":{"t":"number","text":"4","value":4}},{"label":"B","value":{"t":"text","text":"fixed"}}]`, run(map[string]DataResult{"s": {State: DataReady, Value: map[string]any{"n": int64(4)}}}))
	eq(t, `[{"label":"A","value":{"t":"number","state":"stale","text":"4","value":4}},{"label":"B","value":{"t":"text","text":"fixed"}}]`, run(map[string]DataResult{"s": {State: DataReady, Value: map[string]any{"n": int64(4)}, Since: fixedNow.Add(-3 * time.Second)}}))
}

// Read-only mode (4.2): mutating actions are disabled with the reason, a
// form whose submit mutates is read-only, an editable YAML view too.
func TestReadOnly(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - actions:
      - {label: Delete, delete: {}}
      - {label: Copy, copy: metadata.name}
  - yaml: {editable: true}
  - form:
      id: f
      inputs: [{id: name, label: Name, type: text}]
      submit: {label: Save, patch: {body: "{'metadata': {'labels': {'n': input.name}}}"}}
`)
	b := baseBindings()
	b.Host.ReadOnly = true
	r := Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, &ReadOnly{Cluster: "dev", Reason: "Read-only mode is on for dev"}, r.Model.ReadOnly)
	acts := r.Model.Blocks[0].Actions
	testza.AssertTrue(t, acts[0].Disabled && acts[0].ReadOnly)
	testza.AssertEqual(t, "Read-only mode is on for dev", acts[0].DisabledReason)
	testza.AssertEqual(t, "Delete web-1?", acts[0].Confirm.Title)
	testza.AssertEqual(t, "danger", acts[0].Intent)
	testza.AssertFalse(t, acts[1].Disabled)
	testza.AssertNotNil(t, r.Model.Blocks[1].ReadOnly)
	testza.AssertNotNil(t, r.Model.Blocks[2].ReadOnly)
	testza.AssertTrue(t, r.Model.Blocks[2].Inputs[0].Disabled)
}

// Containers: tabs evaluate the selected tab only; repeat keys its items,
// keeps keys unique and stops at max.
func TestContainers(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - tabs:
      - {id: one, label: One, blocks: [{text: "first ${int(host.cluster.name)}"}]}
      - {id: two, label: Two, blocks: [{text: second}]}
      - {id: three, label: Three, when: "false", blocks: [{text: third}]}
  - repeat: "['a', 'b', 'a', 'c']"
    key: item
    max: 3
    blocks: [{text: "${index}: ${item}"}]
  - columns:
      - {width: 2, blocks: [{text: left}]}
      - {blocks: [{text: right}]}
  - group: {blocks: [{text: grouped}]}
  - section: {title: S, collapsible: true, collapsed: "true", blocks: [{text: inside}]}
  - card: {title: C, subtitle: sub, blocks: [{text: in card}]}
  - card: {title: D, collapsible: true, collapsed: "size(['x']) == 1", blocks: [{text: in card}]}
`)
	b := baseBindings()
	b.Object = nil
	b.Tabs = map[string]string{"0": "two"}
	r := Evaluate(context.Background(), tm, b)
	eq(t, `[{"id":"one","label":"One","state":"pending"},{"id":"two","label":"Two","blocks":[{"t":"text","k":"0/two.0","text":"second"}]}]`, jsonOf(t, r.Model.Blocks[0].Tabs))
	testza.AssertEqual(t, 0, len(r.Diagnostics))
	rep := r.Model.Blocks[1]
	eq(t, `{"t":"repeat","k":"1","total":4,"items":[{"k":"a","blocks":[{"t":"text","k":"1[a].0","text":"0: a"}]},{"k":"b","blocks":[{"t":"text","k":"1[b].0","text":"1: b"}]},{"k":"a~2","blocks":[{"t":"text","k":"1[a~2].0","text":"2: a"}]}],"more":1,"next":4}`, jsonOf(t, rep))
	eq(t, `[{"width":2,"blocks":[{"t":"text","k":"2.c0.0","text":"left"}]},{"width":1,"blocks":[{"t":"text","k":"2.c1.0","text":"right"}]}]`, jsonOf(t, r.Model.Blocks[2].Columns))
	testza.AssertEqual(t, "group", r.Model.Blocks[3].T)
	testza.AssertTrue(t, r.Model.Blocks[4].Collapsed)
	testza.AssertEqual(t, "sub", r.Model.Blocks[5].Subtitle)
	testza.AssertFalse(t, r.Model.Blocks[5].Collapsible)
	eq(t, `{"t":"card","k":"6","title":"D","collapsible":true,"collapsed":true,"blocks":[{"t":"text","k":"6.0","text":"in card"}]}`, jsonOf(t, r.Model.Blocks[6]))
}

// A rows table: typed sort keys, sortBy, a per-row let, row actions with
// row bound, the 200-row cap with the source's total.
func TestRowsTable(t *testing.T) {
	tm := tmpl(t, "page", "", `blocks:
  - table:
      rows: "lists.range(260).map(i, {'n': i, 'name': 'r' + string(i)})"
      let: {double: "row.n * 2"}
      rowKey: row.name
      title: "${total} rows"
      columns:
        - {label: Name, value: {text: row.name}, sortBy: "row.n"}
        - {label: Double, value: {number: "let.double"}}
      rowActions:
        - {label: Copy, copy: row.name, when: "row.n % 2 == 0"}
`)
	b := baseBindings()
	b.Object = nil
	r := Evaluate(context.Background(), tm, b)
	tb := r.Model.Blocks[0]
	rows := tb.Rows.([]TableRow)
	testza.AssertEqual(t, MaxRows, len(rows))
	testza.AssertEqual(t, 260, *tb.Total)
	testza.AssertEqual(t, "260 rows", tb.Title)
	eq(t, `{"k":"r1","cells":[{"t":"text","text":"r1","sort":1},{"t":"number","text":"2","value":2,"sort":2}]}`, jsonOf(t, rows[1]))
	testza.AssertTrue(t, strings.HasSuffix(rows[0].Actions[0].K, "[r0]:copy"), rows[0].Actions[0].K)
	testza.AssertEqual(t, []int{60, 260}, []int{tb.More, tb.Next})
}

// A renderer that lacks a block gets its fallback (9.2).
func TestFallbackForMissingElements(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - chart: {series: [{label: CPU, usage: cpu}]}\n    fallback: {text: \"no chart for ${metadata.name}\"}\n")
	b := baseBindings()
	b.Missing = []string{"chart"}
	r := Evaluate(context.Background(), tm, b)
	eq(t, `[{"t":"text","k":"0","text":"no chart for web-1"}]`, jsonOf(t, r.Model.Blocks))
}

// detJob is one evaluation the determinism tests repeat.
type detJob struct {
	name string
	tm   *Template
	b    *Bindings
	d    string
}

// detJobs are every case of every conformance template and spec example,
// and the lookup template with a Secret of 20 keys.
func detJobs(t testing.TB) []detJob {
	var jobs []detJob
	add := func(dir, name string, tm *Template, plugin, version string) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			src, err := os.ReadFile(filepath.Join(dir, e.Name(), "inputs.yaml"))
			if err != nil {
				continue
			}
			var in caseInputs
			testza.AssertNoError(t, k8syaml.UnmarshalStrict(src, &in))
			b, d := caseBindings(t, tm, plugin, version, in)
			jobs = append(jobs, detJob{name + "/" + e.Name(), tm, b, d})
		}
	}
	for _, name := range sortedKeys(conformanceManifests) {
		m := manifest(t, conformanceManifests[name])
		for _, tm := range conformanceSet(t, name).Templates {
			add(conformanceDir(t, "models", name, tm.ID), name+"/"+tm.ID, tm, m.Name, m.Version)
		}
	}
	fences := map[string]fence{}
	for _, f := range specFences(t) {
		fences[f.Name] = f
	}
	for _, name := range sortedKeys(specSnippets) {
		sn := specSnippets[name]
		m := manifest(t, specSnippetManifest)
		if sn.name != "" {
			m.Name = sn.name
		}
		set := loadPlugin(t, plugin(t, map[string]string{"ui/example.yaml": snippetTemplate(sn.kind, sn.slot, sn.gvr, sn.extra, string(fences[name].Body))}), m)
		dir := strings.ReplaceAll(name, "#", "-")
		add(conformanceDir(t, "models", "spec", dir), "spec/"+dir, set.Templates[0], m.Name, m.Version)
	}
	tm := tmpl(t, "detailTab", "core.v1.pods", lookupTemplate)
	sec := secret("web-tls")
	keys := map[string]any{}
	for i := 0; i < 20; i++ {
		keys[fmt.Sprintf("key-%02d", (i*7)%20)] = ""
	}
	sec["data"] = keys
	r := &fakeResolver{objects: map[ObjectRef]map[string]any{{"k1111111111", "core.v1.secrets", "shop", "web-tls"}: sec}}
	b := lookupBindings("k1111111111")
	b.Data = ResolveSources(context.Background(), Sources(context.Background(), tm, b), r, ManifestPermissions(manifest(t, evalManifest)))
	jobs = append(jobs, detJob{"lookup", tm, b, ""})
	return jobs
}

func (j detJob) run(t testing.TB) string {
	var r *Result
	if j.d != "" {
		r = EvaluateDialog(context.Background(), j.tm, j.d, j.b)
	} else {
		r = Evaluate(context.Background(), j.tm, j.b)
	}
	return jsonOf(t, r)
}

// The same inputs give the same model, byte for byte: every case 200
// times (Go iterates maps in a new order each time, so a result that
// depends on map order shows), and concurrently (run under -race).
func TestDeterministic(t *testing.T) {
	jobs := detJobs(t)
	testza.AssertTrue(t, len(jobs) > 50)
	first := make([]string, len(jobs))
	for i, j := range jobs {
		first[i] = j.run(t)
		for n := 1; n < 200; n++ {
			if got := j.run(t); got != first[i] {
				t.Errorf("%s: run %d differs:\n%s\nrun 0:\n%s", j.name, n, got, first[i])
				break
			}
		}
	}
	var wg sync.WaitGroup
	errs := make(chan string, 8*len(jobs))
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i, j := range jobs {
				if got := j.run(t); got != first[i] {
					errs <- fmt.Sprintf("%s differs", j.name)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// Every expression of every template, evaluated on its own 200 times in
// each case's bindings: the same value or the same error each time, also
// for the expressions the model does not reach (a hidden branch).
func TestEveryExpressionDeterministic(t *testing.T) {
	n := 0
	for _, j := range detJobs(t) {
		ev := newEv(context.Background(), j.tm, j.b)
		s := &bind{ev: ev, self: j.b.Object, params: map[string]any{}, input: map[string]any{}, has: hasParams | hasInput}
		ev.bindData(ev.p.root, s)
		for _, key := range sortedKeys(j.tm.Exprs) {
			e := j.tm.Exprs[key]
			once := func() string {
				r := ev.eval(e, s)
				return fmt.Sprintf("%d %s %s", r.st, r.msg, jsonOf(t, jsonSafe(r.v, 0)))
			}
			first := once()
			for i := 1; i < 200; i++ {
				if got := once(); got != first {
					t.Errorf("%s %s (%s): run %d gave %s, run 0 %s", j.name, key, e.Source, i, got, first)
					break
				}
			}
			n++
		}
	}
	testza.AssertTrue(t, n > 500, fmt.Sprint(n))
}

// Display blocks: what each resolves.
func TestDisplayBlocks(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - markdown: "Hello *world*\n\nSecond ${metadata.name}"
  - callout: {title: "Not ready", body: "${status.phase}", tone: error, icon: triangle-alert, actions: [{label: Copy, copy: metadata.name}], live: true}
  - emptyState: {title: Nothing, body: here, icon: check}
  - code: metadata.labels
  - code: "'plain'"
    language: shell
    maxLines: 5
  - diff: {left: "{'a': 1}", right: "{'a': 2}"}
    leftLabel: Old
  - conditions: null
    show: problems
  - steps: "['a', 'b', 'c']"
    current: "1"
  - timeline:
      items: "[{'t': '2026-01-01T00:00:00Z', 'm': 'first'}, {'t': '2026-02-01T00:00:00Z', 'm': 'second'}]"
      item: {time: item.t, title: "${item.m}"}
  - list:
      items: spec.items
      item: {title: "${item}", accessories: ["index"]}
  - tree:
      roots: "[{'n': 'root', 'kids': [{'n': 'leaf', 'kids': []}]}]"
      children: item.kids
      node: {label: "${item.n}"}
`)
	r := Evaluate(context.Background(), tm, baseBindings())
	bs := r.Model.Blocks
	eq(t, `{"t":"markdown","k":"0","doc":{"blocks":[{"kind":"paragraph","inlines":[{"kind":"text","text":"Hello "},{"kind":"text","text":"world","em":true}]},{"kind":"paragraph","inlines":[{"kind":"text","text":"Second web-1"}]}]}}`, jsonOf(t, bs[0]))
	eq(t, `{"t":"callout","k":"1","title":"Not ready","body":"Running","icon":"triangle-alert","live":true,"tone":"error","actions":[{"t":"action","k":"1:copy","id":"copy","label":"Copy","kind":"copy","intent":"default","mutates":false,"text":"web-1"}]}`, jsonOf(t, bs[1]))
	eq(t, `{"t":"emptyState","k":"2","title":"Nothing","body":"here","icon":"check"}`, jsonOf(t, bs[2]))
	eq(t, `{"t":"code","k":"3","text":"app: web\ntier: fe\n","language":"yaml","maxLines":30}`, jsonOf(t, bs[3]))
	eq(t, `{"t":"code","k":"4","text":"plain","language":"shell","maxLines":5}`, jsonOf(t, bs[4]))
	eq(t, `{"t":"diff","k":"5","language":"yaml","left":"a: 1\n","right":"a: 2\n","leftLabel":"Old","rightLabel":"After","mode":"split"}`, jsonOf(t, bs[5]))
	eq(t, `{"t":"conditions","k":"6","columns":["type","status","reason"],"rows":[{"type":"Stalled","status":"True","reason":"Oops","tone":"error"}]}`, jsonOf(t, bs[6]))
	eq(t, `[{"label":"a","state":"done"},{"label":"b","state":"current"},{"label":"c","state":"pending"}]`, jsonOf(t, bs[7].Steps))
	eq(t, `[{"k":"1","time":"2026-02-01T00:00:00Z","title":"second"},{"k":"0","time":"2026-01-01T00:00:00Z","title":"first"}]`, jsonOf(t, bs[8].Items))
	eq(t, `{"k":"0","title":"a","accessories":[{"t":"text","text":"0"}]}`, jsonOf(t, bs[9].Items.([]ListItem)[0]))
	eq(t, `[{"k":"0","label":"root","children":[{"k":"0.0","label":"leaf"}]}]`, jsonOf(t, bs[10].Nodes))
}

// Host blocks are described for the renderer: their target, their
// options, read-only state.
func TestHostBlocks(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - events: {compact: true}
  - logs: {pod: self, container: "'web'"}
  - terminal: {pod: self}
  - related: {for: self}
  - metadata: {for: self}
  - chart: {series: [{label: CPU, usage: cpu}, {label: Points, data: "[{'t': '2026-12-20T11:00:00Z', 'v': 1}]"}], markers: [{value: "0.5", label: request}]}
`)
	r := Evaluate(context.Background(), tm, baseBindings())
	self := `{"gvr":"core.v1.pods","kind":"Pod","namespace":"shop","name":"web-1"}`
	eq(t, `{"t":"events","k":"0","for":`+self+`,"limit":5,"compact":true}`, jsonOf(t, r.Model.Blocks[0]))
	eq(t, `{"t":"logs","k":"1","pod":{"gvr":"core.v1.pods","kind":"Pod","namespace":"shop","name":"web-1","text":"web-1"},"container":"web","follow":true,"tail":500}`, jsonOf(t, r.Model.Blocks[1]))
	testza.AssertEqual(t, "terminal", r.Model.Blocks[2].T)
	eq(t, `{"t":"related","k":"3","for":`+self+`}`, jsonOf(t, r.Model.Blocks[3]))
	eq(t, `{"t":"chart","k":"5","kind":"line","unit":"auto","range":"1h","min":"zero","height":"m","series":[{"label":"CPU","unit":"cpu","state":"pending"},{"label":"Points","points":[{"t":"2026-12-20T11:00:00Z","v":1}]}],"markers":[{"value":0.5,"label":"request"}]}`, jsonOf(t, r.Model.Blocks[5]))
}

// Every slot's content resolves: values, actions, entries.
func TestSlots(t *testing.T) {
	b := baseBindings()
	r := Evaluate(context.Background(), tmpl(t, "statusBar", "", "label: S\nvalue: {text: \"'v' + host.plugin.version\"}\nonClick: {label: Go, navigate: {to: list, gvr: apps.v1.deployments}}\n"), b)
	eq(t, `{"t":"text","text":"v1.2.3"}`, jsonOf(t, r.Model.Value))
	testza.AssertEqual(t, "navigate", r.Model.OnClick.Kind)
	r = Evaluate(context.Background(), tmpl(t, "sidebarEntry", "", "entry: {category: Apps, label: \"Web ${host.cluster.name}\", icon: box, to: {gvr: apps.v1.deployments}}\n"), b)
	eq(t, `{"category":"Apps","label":"Web dev","icon":"box","to":{"gvr":"apps.v1.deployments"}}`, jsonOf(t, r.Model.Entry))
	r = Evaluate(context.Background(), tmpl(t, "contextMenu", "core.v1.pods", "actions:\n  - {label: One, copy: metadata.name}\n  - {label: Two, external: \"'https://example.com/' + metadata.name\"}\n"), b)
	testza.AssertEqual(t, 2, len(r.Model.Actions))
	testza.AssertEqual(t, "https://example.com/web-1", r.Model.Actions[1].URL)
	testza.AssertTrue(t, *r.Model.Actions[1].Safe)
}

// A model's strings and nodes stay within the limits of 5.6, with notices.
func TestModelLimits(t *testing.T) {
	tm := tmpl(t, "page", "", "blocks:\n  - text: \"${'x'.replace('x', 'yyyyyyyyyy').replace('y', 'zzzzzzzzzz').replace('z', 'xxxxxxxxxx').replace('x', 'yyyyyyyyyy').replace('y', 'abcdefg')}\"\n")
	b := baseBindings()
	b.Object = nil
	r := Evaluate(context.Background(), tm, b)
	testza.AssertEqual(t, MaxStringBytes+len("…"), len(r.Model.Blocks[0].Text))
	testza.AssertEqual(t, []string{"A text longer than 64 KiB was cut."}, r.Model.Notices)
}

// The text of a value is formatted as its type formats it (5.1), and the
// formatting follows the locale.
func TestLocale(t *testing.T) {
	b := baseBindings()
	b.Host.Locale = "de"
	eq(t, `{"t":"text","text":"12.345"}`, evalValue(t, "{text: spec.count}", b))
	eq(t, `{"t":"number","text":"0,43","value":0.4256}`, evalValue(t, "{number: spec.ratio}", b))
	testza.AssertTrue(t, strings.HasPrefix(evalValue(t, "{text: spec.flag}", b), `{"t":"text","text":"true"`))
}

// A kind without namespaces has none in a link, whatever the template wrote;
// one of which the scope is not known keeps what it wrote.
func TestClusterScopedRefs(t *testing.T) {
	const group = "rbac.authorization.k8s.io"
	served := kinds{
		group + ".v1.clusterroles": {Kind: "ClusterRole"},
		group + ".v1.roles":        {Kind: "Role", Namespaced: true},
	}
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - fields:
      items:
        - {label: A, value: {ref: "refOf({'apiGroup': '`+group+`', 'kind': 'ClusterRole', 'name': 'view'}, metadata.namespace)"}}
        - {label: B, value: {ref: "refOf({'apiGroup': '`+group+`', 'kind': 'Role', 'name': 'view'}, metadata.namespace)"}}
        - {label: C, value: {chips: "[ref('`+group+`.v1.clusterroles', metadata.namespace, 'view')]", item: {text: item.name, ref: item}}}
  - actions:
      - {label: D, open: "ref('`+group+`.v1.clusterroles', metadata.namespace, 'view')"}
      - {label: E, navigate: {to: list, gvr: `+group+`.v1.clusterroles, namespaces: "[metadata.namespace]"}}
      - {label: F, navigate: {to: list, gvr: `+group+`.v1.roles, namespaces: "[metadata.namespace]"}}
`)
	namespaces := func(k Kinds) (out []string) {
		b := baseBindings()
		b.Kinds = k
		blocks := Evaluate(context.Background(), tm, b).Model.Blocks
		items, actions := blocks[0].Items.([]FieldItem), blocks[1].Actions
		return []string{items[0].Value.Ref.Namespace, items[1].Value.Ref.Namespace, items[2].Value.d().Items.([]Chip)[0].Ref.Namespace,
			actions[0].Ref.Namespace, strings.Join(actions[1].Navigate.Namespaces, ","), strings.Join(actions[2].Navigate.Namespaces, ",")}
	}
	testza.AssertEqual(t, []string{"", "shop", "", "", "", "shop"}, namespaces(served))
	testza.AssertEqual(t, []string{"shop", "shop", "shop", "shop", "shop", "shop"}, namespaces(nil))
}

// Navigate leads to the kind that an expression gives, or nowhere.
func TestNavigateGVR(t *testing.T) {
	for _, c := range []struct{ gvr, want, off, err string }{
		{"apps.v1.deployments", "apps.v1.deployments", "", ""},
		{"spec.group + '.v1beta1.' + 'widgets'", "example.com.v1beta1.widgets", "", ""},
		{"spec.?nothing", "", "Nothing to open", ""},
		{"spec.group", "", "", `"example.com" is no GVR`},
		{"spec.group + '/v1/widgets'", "", "", `"example.com/v1/widgets" is no GVR`},
		{"spec.group + '.v1.widgets/../secrets'", "", "", `"example.com.v1.widgets/../secrets" is no GVR`},
		{"spec", "", "", "a map is no GVR"},
	} {
		tm := tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - actions: [{label: Go, navigate: {to: list, gvr: \""+c.gvr+"\"}}]\n")
		b := baseBindings()
		b.Object["spec"] = map[string]any{"group": "example.com"}
		r := Evaluate(context.Background(), tm, b)
		assertValidModel(t, r.JSON)
		a := r.Model.Blocks[0].Actions[0]
		gvr := ""
		if a.Navigate != nil {
			gvr = a.Navigate.GVR
		}
		testza.AssertEqual(t, []any{c.want, c.off != "" || c.err != "", true, len(r.Diagnostics) > 0},
			[]any{gvr, a.Disabled, strings.Contains(a.DisabledReason, orText(c.off, c.err)), c.err != ""}, c.gvr, a.DisabledReason)
	}
}

// The click of a list's cell: the column only says that there is one, a panel of
// the template for the row's object what it does, and to which object.
func TestListColumnClick(t *testing.T) {
	tm := tmpl(t, "listColumn", "core.v1.pods", `value:
  text: metadata.name
  onClick: {label: "Scale ${metadata.name}", dialog: scale, params: {of: metadata.name}, when: metadata.name != 'other'}
dialogs:
  scale: {title: "Scale ${metadata.name} on ${host.cluster.name}", form: {inputs: [{id: to, type: text, label: To}]}, submit: {label: Scale, patch: {body: "{'metadata': {'annotations': {'to': input.to}}}"}}}
`)
	eq(t, `{"t":"action","k":"value:scale-metadata-name","id":"scale-metadata-name","label":"t","kind":"dialog","mutates":false}`, jsonOf(t, tm.slot().Column.OnClick))
	r := Evaluate(context.Background(), tm, baseBindings())
	assertValidModel(t, r.JSON)
	a := r.Model.Value.OnClick
	testza.AssertEqual(t, []any{"value:scale-metadata-name", "Scale web-1", "scale", map[string]any{"of": "web-1"}}, []any{a.K, a.Label, a.Dialog, a.Params})
	d := EvaluateDialog(context.Background(), tm, "scale", baseBindings())
	testza.AssertEqual(t, "web-1", d.Model.Dialog.Submit.Target.Name)

	tm = tmpl(t, "listColumn", "core.v1.pods", "value: {badge: status.phase, onClick: {label: Logs, openPanel: logs, container: \"spec.containers[0].name\"}}\n")
	a = Evaluate(context.Background(), tm, baseBindings()).Model.Value.OnClick
	testza.AssertEqual(t, []string{"openPanel", "logs", "web-1"}, []string{a.Kind, a.Panel, a.Target.Name})
}

// One mistake in a let is told once, where it is; the other elements say which let
// it was.
func TestLet_FailureIsToldOnce(t *testing.T) {
	tm := loadOne(t, map[string]string{"ui/t.yaml": podTab11 + `let:
  bad: "int(metadata.name)"
  worse: "let.bad + 1"
blocks:
  - text: "${let.worse}"
  - text: "${let.bad}"
  - fields: {items: [{label: A, value: {number: let.worse}}, {label: B, value: {text: metadata.name}}]}
`})
	r := Evaluate(t.Context(), tm, baseBindings())
	testza.AssertEqual(t, 1, len(r.Diagnostics))
	testza.AssertEqual(t, "int(metadata.name)", r.Diagnostics[0].Expr)
	testza.AssertTrue(t, strings.HasPrefix(r.Model.Blocks[0].Error, "let.bad: ui/t.yaml:6:9: type conversion error"), r.Model.Blocks[0].Error)
	testza.AssertEqual(t, "let.bad failed: ui/t.yaml:6:9", r.Model.Blocks[1].Error)
	testza.AssertEqual(t, 1, strings.Count(string(r.JSON), "type conversion error"))
}

// The model says of which actions the user is asked without a word of the template: those
// that run the plugin's code, or go to another object than the one on the screen.
func TestActionsThatKladosAsksAbout(t *testing.T) {
	tm := tmpl(t, "detailTab", "core.v1.pods", `blocks:
  - actions:
      - {id: own, label: a, patch: {body: "{'a': 1}"}}
      - {id: same, label: a, patch: {body: "{'a': 1}"}, target: "ref('core.v1.pods', metadata.namespace, metadata.name)"}
      - {id: other, label: a, patch: {body: "{'a': 1}"}, target: "ref('core.v1.pods', metadata.namespace, 'web-2')"}
      - {id: chain, label: a, patch: {body: "{'a': 1}"}, onSuccess: {run: {label: b, patch: {body: "{'a': 1}"}, target: "ref('core.v1.pods', 'far', metadata.name)"}}}
      - {id: asked, label: a, patch: {body: "{'a': 1}"}, target: "ref('core.v1.pods', metadata.namespace, 'web-2')", confirm: "Sure?"}
      - {id: runs, label: a, command: go, mutates: true}
      - {id: looks, label: a, command: go, mutates: false}
`)
	r := Evaluate(context.Background(), tm, baseBindings())
	testza.AssertEqual(t, StatusOK, r.Status)
	asks := map[string]bool{}
	for _, a := range r.Model.Blocks[0].Actions {
		asks[a.ID] = a.Asks
		if a.Then != nil {
			asks[a.ID+", then"] = a.Then.Asks
		}
	}
	testza.AssertEqual(t, map[string]bool{"own": false, "same": false, "other": true, "chain": false, "chain, then": true, "asked": false, "runs": true, "looks": false}, asks)

	tm = resolveTemplate(t, "blocks:\n  - actions:\n      - {label: A, apply: {object: \"{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'x', 'namespace': 'default'}}\"}}\n")
	testza.AssertTrue(t, Evaluate(context.Background(), tm, podInputs(nil)).Model.Blocks[0].Actions[0].Asks, "what it makes is known at the click")
}
