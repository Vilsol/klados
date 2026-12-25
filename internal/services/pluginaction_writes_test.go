package services

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// newWriter is a door whose patch, apply and delete are klados's own. The tab is
// about pods, or about secrets when they are the first of the kinds.
func newWriter(t *testing.T, kinds string, actions string) *door {
	t.Helper()
	files := tabWith(actions)
	if strings.HasPrefix(kinds, "secrets:") {
		files["tab"] = strings.Replace(files["tab"], podsGVR, secretsGVR, 1)
	}
	return newWriterWith(t, kinds, files)
}

func newWriterWith(t *testing.T, kinds string, files map[string]string) *door {
	t.Helper()
	was := maps.Clone(actionEffects)
	var resources []any
	for _, k := range strings.Fields(kinds) {
		name, verbs, _ := strings.Cut(k, ":")
		var list []any
		for _, v := range strings.Split(verbs, ",") {
			list = append(list, v)
		}
		group := ""
		if name == "clusterrolebindings" {
			group = "rbac.authorization.k8s.io"
		}
		if g, r, ok := strings.Cut(name, "|"); ok {
			group, name = g, r
		}
		resources = append(resources, map[string]any{"group": group, "version": "v1", "resource": name, "verbs": list})
	}
	d := newDoorWith(t, resources, files)
	for _, kind := range []string{"patch", "apply", "delete"} {
		actionEffects[kind] = was[kind]
	}
	return d
}

const allVerbs = "get,list,watch,create,patch,delete"

// click opens the tab for obj, clicks on the action and agrees to what is asked.
func (d *door) click(action string, obj map[string]any) ActionResult {
	d.t.Helper()
	res, _ := d.clicked(action, obj)
	return res
}

func (d *door) clicked(action string, obj map[string]any) (ActionResult, ActionRequest) {
	d.t.Helper()
	d.clock = d.clock.Add(time.Minute)
	req := d.open("detailTab", "tab", action, obj)
	res := d.run(req)
	if res.Status == ActionConfirm {
		res = d.confirm(req)
	}
	return res, req
}

// openBlank opens the tab as the panel manager does, with no value of a Secret.
func (d *door) openBlank(action string, obj map[string]any) ActionRequest {
	d.t.Helper()
	req := d.open("detailTab", "tab", action, obj)
	f := d.panels.shown[req.Revision]
	b := *f.then
	b.Object = ui.StripObject(secretsGVR, obj)
	f.then, f.now = &b, &b
	return req
}

func configMapPath(name string) string { return "/api/v1/namespaces/default/configmaps/" + name }

func configMap(name, uid string, data map[string]any) map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": "default", "uid": uid, "resourceVersion": "5"}, "data": data}
}

// Each action makes one call, which is all that the question said, held to the
// object the user saw, under the plugin's name, and never forced.
func TestWriteTarget_SendsWhatWasSaid(t *testing.T) {
	const cm = "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default', 'labels': {'a': 'b'}}, 'data': {'k': 'v'}}"
	for _, tc := range []struct {
		name, action string
		cm           bool // the ConfigMap exists
		want         string
	}{
		{"merge patch", `patch: {body: "{'spec': {'suspend': true}}"}`, false,
			`PATCH application/merge-patch+json /api/v1/namespaces/default/pods/web {"metadata":{"uid":"u1"},"spec":{"suspend":true}}`},
		{"unchanged", `patch: {body: "{'metadata': {'annotations': {'a/b': 'c'}}}", ifUnchanged: true}`, false,
			`PATCH application/merge-patch+json /api/v1/namespaces/default/pods/web {"metadata":{"annotations":{"a/b":"c"},"resourceVersion":"7","uid":"u1"}}`},
		{"JSON patch", `patch: {type: json, body: "[{'op': 'add', 'path': '/spec/x', 'value': 1}]"}`, false,
			`PATCH application/json-patch+json /api/v1/namespaces/default/pods/web [{"op":"test","path":"/metadata/uid","value":"u1"},{"op":"add","path":"/spec/x","value":1}]`},
		{"JSON patch, unchanged", `patch: {type: json, ifUnchanged: true, body: "[{'op': 'remove', 'path': '/spec/suspend'}]"}`, false,
			`PATCH application/json-patch+json /api/v1/namespaces/default/pods/web [{"op":"test","path":"/metadata/uid","value":"u1"},{"op":"test","path":"/metadata/resourceVersion","value":"7"},{"op":"remove","path":"/spec/suspend"}]`},
		{"status", `patch: {subresource: status, body: "{'status': {'abort': true}}"}`, false,
			`PATCH application/merge-patch+json /api/v1/namespaces/default/pods/web/status {"metadata":{"resourceVersion":"7","uid":"u1"},"status":{"abort":true}}`},
		{"scale", `patch: {subresource: scale, body: "{'spec': {'replicas': 3}}"}`, false,
			`PATCH application/merge-patch+json /api/v1/namespaces/default/pods/web/scale {"metadata":{"resourceVersion":"7","uid":"u1"},"spec":{"replicas":3}}`},
		{"delete", `delete: {}`, false,
			`DELETE application/json /api/v1/namespaces/default/pods/web {"apiVersion":"v1","kind":"DeleteOptions","preconditions":{"uid":"u1"},"propagationPolicy":"Background"}`},
		{"delete, orphan", `delete: {propagation: orphan}`, false,
			`DELETE application/json /api/v1/namespaces/default/pods/web {"apiVersion":"v1","kind":"DeleteOptions","preconditions":{"uid":"u1"},"propagationPolicy":"Orphan"}`},
		{"delete, foreground", `delete: {propagation: foreground}`, false,
			`DELETE application/json /api/v1/namespaces/default/pods/web {"apiVersion":"v1","kind":"DeleteOptions","preconditions":{"uid":"u1"},"propagationPolicy":"Foreground"}`},
		{"create", `apply: {object: "` + cm + `"}`, false,
			`POST application/json /api/v1/namespaces/default/configmaps {"apiVersion":"v1","data":{"k":"v"},"kind":"ConfigMap","metadata":{"labels":{"a":"b"},"name":"cm","namespace":"default"}}`},
		{"apply what does not exist", `apply: {mode: serverSide, object: "` + cm + `"}`, false,
			`PATCH application/apply-patch+yaml /api/v1/namespaces/default/configmaps/cm {"apiVersion":"v1","data":{"k":"v"},"kind":"ConfigMap","metadata":{"labels":{"a":"b"},"name":"cm","namespace":"default","resourceVersion":"1"}}`},
		{"apply what exists", `apply: {mode: serverSide, object: "` + cm + `"}`, true,
			`PATCH application/apply-patch+yaml /api/v1/namespaces/default/configmaps/cm {"apiVersion":"v1","data":{"k":"v"},"kind":"ConfigMap","metadata":{"labels":{"a":"b"},"name":"cm","namespace":"default","uid":"u-cm"}}`},
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, "+tc.action+"}")
		if tc.cm {
			d.api.put(configMapPath("cm"), configMap("cm", "u-cm", map[string]any{"old": "1"}))
		}
		res := d.click("0:a", pod("web", "u1", map[string]any{"suspend": false}))
		testza.AssertEqual(t, ActionDone, res.Status, "%s: %s", tc.name, res.Message)
		sent := d.api.allSent()
		testza.AssertEqual(t, 1, len(sent), tc.name)
		w := sent[0]
		testza.AssertEqual(t, tc.want, w.method+" "+string(w.kind)+" "+w.path+" "+w.json(), tc.name)
		testza.AssertFalse(t, w.force || w.dryRun, tc.name)
		if w.method != http.MethodDelete {
			testza.AssertEqual(t, "klados-plugin-pp", w.manager, tc.name)
		}
		testza.AssertEqual(t, 1, len(d.api.changed), tc.name)
	}
}

// The status of a kind that the cluster has without a status subresource is written
// with the object, and nothing else is: Argo CD's Applications are such a kind.
func TestWriteTarget_StatusOfAKindWithoutTheSubresource(t *testing.T) {
	served := func(names ...string) map[string]any {
		var list []any
		for _, name := range names {
			list = append(list, map[string]any{"name": name, "kind": "Pod", "namespaced": true})
		}
		return map[string]any{"kind": "APIResourceList", "apiVersion": "v1", "groupVersion": "v1", "resources": list}
	}
	const sent = `{"metadata":{"resourceVersion":"7","uid":"u1"},"status":{"abort":true}}`
	for _, tc := range []struct {
		name  string
		api   map[string]any
		empty bool // the object has no status
		want  string
	}{
		{"none", served("pods", "pods/log"), false, podPath("web")},
		{"one", served("pods", "pods/status"), false, podPath("web") + "/status"},
		{"not known", nil, false, podPath("web") + "/status"},
		{"another kind", served("nodes"), false, podPath("web") + "/status"},
		{"no status yet", served("pods"), true, podPath("web") + "/status"},
	} {
		d := newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {subresource: status, body: "{'status': {'abort': true}}"}}`)
		d.api.put("/api/v1", tc.api)
		obj := pod("web", "u1", map[string]any{"a": 1})
		if !tc.empty {
			obj["status"] = map[string]any{"phase": "Running"}
		}
		res := d.click("0:a", obj)
		testza.AssertEqual(t, ActionDone, res.Status, "%s: %s", tc.name, res.Message)
		all := d.api.allSent()
		testza.AssertEqual(t, 1, len(all), tc.name)
		testza.AssertEqual(t, tc.want, all[0].path, tc.name)
		testza.AssertEqual(t, sent, all[0].json(), tc.name)
	}
}

// The toast of what changed the cluster begins with klados' own words, whatever
// the plugin says of it.
func TestWriteTarget_ToastSaysWhatWasDone(t *testing.T) {
	const cm = "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"
	for action, want := range map[string]string{
		`patch: {body: "{'spec': {'a': 1}}"}`: "Changed web (pods)",
		`delete: {}`:                          "Deleted web (pods)",
		`apply: {object: "` + cm + `"}`:       "Created cm (configmaps)",
		`onSuccess: {toast: "Refreshed\n${self.metadata.name}"}, patch: {body: "{'spec': {'a': 1}}"}`: "Changed web (pods). The plugin says: Refreshed web",
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: Refresh, "+action+"}")
		res := d.click("0:refresh", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionDone, res.Status, res.Message)
		testza.AssertEqual(t, want, res.Success.Toast)
	}
}

// What a plugin may not write is refused before anybody is asked, and nothing
// is sent. The undo of a patch is held to the same.
func TestWriteTarget_WhatAPluginMayNotWrite(t *testing.T) {
	object := func(more string) string {
		return `apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', ` + more + `}"}`
	}
	jsonPatch := func(op string) string { return `patch: {type: json, body: "[` + op + `]"}` }
	merge := func(body string) string { return `patch: {body: "` + body + `"}` }
	for name, tc := range map[string]struct{ action, says string }{
		"finalizers":                 {merge("{'metadata': {'finalizers': []}}"), "metadata.finalizers"},
		"no finalizers":              {merge("{'metadata': {'finalizers': null}}"), "metadata.finalizers"},
		"owners":                     {merge("{'metadata': {'ownerReferences': [{'uid': 'x'}]}}"), "metadata.ownerReferences"},
		"managed fields":             {merge("{'metadata': {'managedFields': [{}]}}"), "metadata.managedFields"},
		"a UID of its own":           {merge("{'metadata': {'uid': 'x'}}"), "metadata.uid"},
		"a version of its own":       {merge("{'metadata': {'resourceVersion': '9'}}"), "metadata.resourceVersion"},
		"no metadata":                {merge("{'metadata': null}"), "metadata"},
		"another name":               {merge("{'metadata': {'name': 'other'}}"), "metadata.name"},
		"another kind":               {merge("{'kind': 'Other'}"), "kind"},
		"status unasked":             {merge("{'spec': {'a': 1}, 'status': {'phase': 'x'}}"), "status.phase"},
		"spec through the status":    {`patch: {subresource: status, body: "{'status': {}, 'spec': {'a': 1}}"}`, "spec.a through the status"},
		"labels through the status":  {`patch: {subresource: status, body: "{'metadata': {'labels': {'a': 'b'}}}"}`, "through the status"},
		"more through the scale":     {`patch: {subresource: scale, body: "{'spec': {'replicas': 1, 'paused': true}}"}`, "spec.paused through the scale"},
		"JSON: finalizers":           {jsonPatch("{'op': 'remove', 'path': '/metadata/finalizers/0'}"), "metadata.finalizers[0]"},
		"JSON: escaped":              {jsonPatch("{'op': 'add', 'path': '/metadata/final~0izers', 'value': []}"), `metadata["final~izers"]`},
		"JSON: metadata":             {jsonPatch("{'op': 'replace', 'path': '/metadata', 'value': {}}"), "metadata"},
		"JSON: everything":           {jsonPatch("{'op': 'replace', 'path': '', 'value': {}}"), "slash"},
		"JSON: no slash":             {jsonPatch("{'op': 'remove', 'path': 'x/metadata/finalizers'}"), "slash"},
		"JSON: status":               {jsonPatch("{'op': 'add', 'path': '/status/x', 'value': 1}"), "status.x"},
		"JSON: moved away":           {jsonPatch("{'op': 'move', 'from': '/metadata/ownerReferences', 'path': '/spec/x'}"), "metadata.ownerReferences"},
		"JSON: another operation":    {jsonPatch("{'op': 'Remove', 'path': '/spec'}"), "is none"},
		"JSON: no list":              {`patch: {type: json, body: "{'a': 1}"}`, "not a list"},
		"merge: no object":           {merge("[1]"), "not an object"},
		"undo: finalizers":           {`patch: {body: "{'spec': {'a': 1}}", undo: {body: "{'metadata': {'finalizers': []}}"}}`, "metadata.finalizers"},
		"last applied":               {merge("{'metadata': {'annotations': {'" + lastApplied + "': '{}'}}}"), "last-applied"},
		"last applied, removed":      {merge("{'metadata': {'annotations': {'" + lastApplied + "': null}}}"), "last-applied"},
		"JSON: last applied":         {jsonPatch("{'op': 'add', 'path': '/metadata/annotations/kubectl.kubernetes.io~1last-applied-configuration', 'value': '{}'}"), "last-applied"},
		"JSON: last applied, in all": {jsonPatch("{'op': 'add', 'path': '/metadata/annotations', 'value': {'" + lastApplied + "': '{}'}}"), "kubectl applied last"},
		"JSON: last applied, copied": {jsonPatch("{'op': 'add', 'path': '/spec/x', 'value': {'" + lastApplied + "': '{}'}}, {'op': 'copy', 'from': '/spec/x', 'path': '/metadata/annotations'}"), "kubectl applied last"},
		"undo: last applied":         {`patch: {body: "{'spec': {'a': 1}}", undo: {body: "{'metadata': {'annotations': {'` + lastApplied + `': '{}'}}}"}}`, "last-applied"},
		"apply: last applied":        {object("'metadata': {'name': 'cm', 'namespace': 'default', 'annotations': {'" + lastApplied + "': '{}'}}"), "kubectl applied last"},
		"apply: finalizers":          {object("'metadata': {'name': 'cm', 'namespace': 'default', 'finalizers': ['x']}"), "metadata.finalizers"},
		"apply: owners":              {object("'metadata': {'name': 'cm', 'namespace': 'default', 'ownerReferences': []}"), "metadata.ownerReferences"},
		"apply: a name to be made":   {object("'metadata': {'name': 'cm', 'namespace': 'default', 'generateName': 'x'}"), "metadata.generateName"},
		"apply: status":              {object("'metadata': {'name': 'cm', 'namespace': 'default'}, 'status': {}"), "status"},
		"apply: blanks of a Secret":  {`apply: {object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 'x', 'namespace': 'default'}, 'data': {'password': ''}}"}`, "hides from plugins"},
		"JSON: blanks of a file map": {`target: "ref('core.v1.configmaps', 'default', 'cm')", ` + jsonPatch("{'op': 'add', 'path': '/binaryData', 'value': {'f': ''}}"), "hides from plugins"},
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs+" secrets:"+allVerbs, "- {label: A, "+tc.action+"}")
		if strings.Contains(tc.action, "target:") {
			d.api.put(configMapPath("cm"), configMap("cm", "u-cm", nil))
		}
		res := d.run(d.open("detailTab", "tab", "0:a", pod("web", "u1", map[string]any{"suspend": false})))
		testza.AssertEqual(t, ActionRefused, res.Status, name)
		testza.AssertContains(t, res.Message, tc.says, name)
		testza.AssertEqual(t, 0, len(d.api.allSent()), name)
	}
}

// Verbs hold for the kind that is written, whatever offers it: here the
// manifest changes after the loader let the templates pass.
func TestWriteTarget_NeedsTheVerbOnTheKind(t *testing.T) {
	apply := func(mode, apiVersion, kind string) string {
		return `apply: {mode: ` + mode + `, object: "{'apiVersion': '` + apiVersion + `', 'kind': '` + kind + `', 'metadata': {'name': 'x'}}"}`
	}
	for _, tc := range []struct{ action, has string }{
		{apply("create", "rbac.authorization.k8s.io/v1", "ClusterRoleBinding"), "get,list,patch,delete"},
		{apply("serverSide", "rbac.authorization.k8s.io/v1", "ClusterRoleBinding"), "get,create"},
		{`target: "ref('rbac.authorization.k8s.io.v1.clusterrolebindings', '', 'x')", delete: {}`, "get,create,patch"},
		{`target: "ref('rbac.authorization.k8s.io.v1.clusterrolebindings', '', 'x')", patch: {body: "{'subjects': []}"}`, "get,create,delete"},
	} {
		d := newWriter(t, "pods:"+allVerbs+" clusterrolebindings:"+allVerbs, "- {label: A, "+tc.action+"}")
		perms := d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions
		perms.Resources[1].Verbs = nil
		for _, v := range strings.Split(tc.has, ",") {
			perms.Resources[1].Verbs = append(perms.Resources[1].Verbs, types.ResourcePermissionVerbsElem(v))
		}
		assertRefused(t, RefusedPermission, d.run(d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))), tc.action)
		testza.AssertEqual(t, 0, len(d.api.allSent()))
	}
}

// A template sees the values of a Secret as "". An action that writes back what
// it sees would wipe them, and none tells a plugin what they are.
func TestWriteTarget_SecretValuesStayWhatTheyAre(t *testing.T) {
	for name, action := range map[string]string{
		"merge":              `patch: {body: "{'data': self.data}"}`,
		"merge, one":         `patch: {body: "{'data': {'password': self.data.password}}"}`,
		"in words":           `patch: {body: "{'stringData': {'password': ''}}"}`,
		"JSON":               `patch: {type: json, body: "[{'op': 'replace', 'path': '/data', 'value': self.data}]"}`,
		"JSON, one":          `patch: {type: json, body: "[{'op': 'replace', 'path': '/data/password', 'value': self.data.password}]"}`,
		"undo":               `patch: {body: "{'metadata': {'labels': {'a': 'b'}}}", undo: {body: "{'data': self.data}"}}`,
		"apply":              `apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': metadata.name, 'namespace': metadata.namespace}, 'data': self.data}"}`,
		"a copy":             `apply: {object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 'copy', 'namespace': metadata.namespace}, 'data': self.data}"}`,
		"copied to a label":  `patch: {type: json, body: "[{'op': 'copy', 'from': '/data/password', 'path': '/metadata/labels/a'}]"}`,
		"moved to a label":   `patch: {type: json, body: "[{'op': 'move', 'from': '/data/password', 'path': '/metadata/labels/a'}]"}`,
		"a guess at a value": `patch: {type: json, body: "[{'op': 'test', 'path': '/data/password', 'value': 'aHVudGVyMg=='}]"}`,
	} {
		d := newWriter(t, "secrets:"+allVerbs, "- {label: A, "+action+"}")
		assertRefused(t, RefusedPermission, d.run(d.openBlank("0:a", secret("s", "u-s"))), name)
		testza.AssertEqual(t, 0, len(d.api.allSent()), name)
	}

	// What does not touch them leaves them, also with a panel that has blanks.
	d := newWriter(t, "secrets:"+allVerbs, `- {label: A, patch: {body: "{'metadata': {'labels': {'a': 'b'}}, 'data': {'other': 'eA=='}}"}}`)
	res := d.run(d.openBlank("0:a", secret("s", "u-s")))
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, map[string]any{"password": secretValue, "other": "eA=="}, d.api.get(secretPath("s"))["data"])

	// What a template sees as blank, or not at all, of another kind.
	for _, op := range []string{
		"{'op': 'copy', 'from': '/binaryData/k', 'path': '/data/k'}", "{'op': 'move', 'from': '/binaryData', 'path': '/data/k'}", "{'op': 'test', 'path': '/binaryData/k', 'value': 'x'}",
		"{'op': 'copy', 'from': '/metadata', 'path': '/data/k'}", "{'op': 'copy', 'from': '/metadata/managedFields/0/manager', 'path': '/data/k'}",
		"{'op': 'copy', 'from': '/metadata/annotations/kubectl.kubernetes.io~1last-applied-configuration', 'path': '/data/k'}", "{'op': 'copy', 'from': '/metadata/annotations', 'path': '/data/k'}",
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:get,patch", `- {label: A, target: "ref('core.v1.configmaps', 'default', 'cm')", patch: {type: json, body: "[`+op+`]"}}`)
		cm := configMap("cm", "u-cm", map[string]any{})
		cm["binaryData"] = map[string]any{"k": "aHVudGVyMg=="}
		d.api.put(configMapPath("cm"), cm)
		assertRefused(t, RefusedPermission, d.run(d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))), op)
	}

	// Of another kind, a value may be tested only by who may read it.
	test := `- {label: A, target: "ref('core.v1.configmaps', 'default', 'cm')", patch: {type: json, body: "[{'op': 'test', 'path': '/data/k', 'value': 'v'}, {'op': 'add', 'path': '/data/x', 'value': 'y'}]"}}`
	for verbs, want := range map[string]ActionStatus{"get,patch": ActionDone, "patch": ActionRefused} {
		d := newWriter(t, "pods:get configmaps:"+verbs, test)
		d.api.put(configMapPath("cm"), configMap("cm", "u-cm", map[string]any{"k": "v"}))
		testza.AssertEqual(t, want, d.click("0:a", pod("web", "u1", nil)).Status, verbs)
	}
}

// ifUnchanged is about what the user saw, not about what klados read just
// before the write.
func TestWriteTarget_IfUnchanged(t *testing.T) {
	for _, held := range []bool{true, false} {
		action := "- {label: A, confirm: Sure, patch: {body: \"{'spec': {'suspend': true}}\"}}"
		if held {
			action = strings.Replace(action, "patch: {", "patch: {ifUnchanged: true, ", 1)
		}
		change := func(d *door) {
			now := pod("web", "u1", map[string]any{"suspend": false})
			now["metadata"].(map[string]any)["resourceVersion"] = "8"
			d.api.put(podPath("web"), now)
			d.update(func(b *ui.Bindings) { b.Object = now })
		}
		check := func(d *door, res ActionResult) {
			t.Helper()
			if held {
				assertRefused(t, RefusedChanged, res)
				testza.AssertEqual(t, 0, len(d.api.allSent()))
				return
			}
			testza.AssertEqual(t, ActionDone, res.Status, res.Message)
		}
		d := newWriter(t, "pods:"+allVerbs, action)
		req := d.open("detailTab", "tab", "0:a", pod("web", "u1", map[string]any{"suspend": false}))
		d.run(req)
		change(d)
		check(d, d.confirm(req))

		d = newWriter(t, "pods:"+allVerbs, action)
		req = d.open("detailTab", "tab", "0:a", pod("web", "u1", map[string]any{"suspend": false}))
		change(d)
		if held {
			check(d, d.run(req))
		} else {
			d.run(req)
			check(d, d.confirm(req))
		}
	}
}

// The loader refuses a constant kind that is not written as kinds are. RunAction
// does not rely on it, nor on the manifest: a kind that could lead somewhere
// else, a subresource included, is refused, and a Secret is one in any version.
func TestRunAction_KindInAnotherSpelling(t *testing.T) {
	copies := []any{map[string]any{"op": "copy", "from": "/data/password", "path": "/metadata/annotations"}}
	for _, gvr := range append(realtimetest.SecretSpellings, "core.v1.namespaces/default/secrets", "x/../../api.v1.secrets", "core.v1.pods/db-0", "core.v1.pods/status") {
		c := &checkedAction{
			plugin: "pp", effect: actionEffects["patch"], allowed: func(string, string) bool { return true },
			act: &ui.ResolvedAction{Action: &ui.Action{Target: &ui.Ref{GVR: gvr, Namespace: "default", Name: "s"}}, Effect: ui.Effect{Patch: &ui.PatchEffect{Type: "json", Body: copies}}},
		}
		err := c.checkVerbs()
		switch gvr {
		case "core.v1.secret":
			// Another resource, which no cluster has.
			testza.AssertNoError(t, err)
			continue
		case "core.v1.secrets", "core.v1beta1.secrets":
			testza.AssertNoError(t, err, gvr)
			err = patchLimits(c)
		default:
			testza.AssertContains(t, err.Error(), "which is no kind")
		}
		refused, ok := errors.AsType[*ActionRefusal](err)
		testza.AssertTrue(t, ok, gvr)
		testza.AssertEqual(t, RefusedPermission, refused.Code, gvr)
	}
}

// A scale is an object of its own: what a JSON patch tests there need not be in
// the object that is scaled.
func TestWriteTarget_ScaleIsNotTheObject(t *testing.T) {
	c := &checkedAction{
		allowed: func(string, string) bool { return true }, current: map[string]any{"spec": map[string]any{"size": int64(3)}},
		act: &ui.ResolvedAction{Action: &ui.Action{Target: &ui.Ref{GVR: podsGVR, Name: "web"}}, Effect: ui.Effect{Patch: &ui.PatchEffect{
			Type: "json", Subresource: "scale", Body: []any{map[string]any{"op": "test", "path": "/spec/replicas", "value": int64(3)}, map[string]any{"op": "replace", "path": "/spec/replicas", "value": int64(4)}},
		}}},
	}
	testza.AssertNoError(t, patchLimits(c))
	c.act.Effect.Patch.Subresource = ""
	testza.AssertNotNil(t, patchLimits(c))
}

// Of a row it is about what the window showed of it, and of an object that the
// view does not show, about what it was when the user was asked.
func TestWriteTarget_IfUnchangedElsewhere(t *testing.T) {
	version := func(obj map[string]any, v string) map[string]any {
		obj["metadata"].(map[string]any)["resourceVersion"] = v
		return obj
	}
	files := map[string]string{"tab": tab + `views:
  pods: {gvr: core.v1.pods}
blocks:
  - table:
      view: pods
      columns: [{label: Name, value: metadata.name}]
      rowActions: [{label: A, patch: {ifUnchanged: true, body: "{'spec': {'suspend': true}}"}}]
`}
	db := func() map[string]any { return pod("db", "u-db", nil) }
	for name, tc := range map[string]struct {
		view    ui.Row
		cluster map[string]any
		want    ActionStatus
	}{
		"as it was":                  {ui.Row{Object: db(), Version: 7}, db(), ActionDone},
		"the view moved on":          {ui.Row{Object: version(db(), "8"), Version: 8}, version(db(), "8"), ActionRefused},
		"the view did not notice it": {ui.Row{Object: db(), Version: 7}, version(db(), "8"), ActionRefused},
	} {
		d := newWriterWith(t, "pods:"+allVerbs, files)
		d.panels.rows["0 db"] = tc.view
		d.api.put(podPath("db"), tc.cluster)
		req := d.open("detailTab", "tab", "0:row:a", pod("web", "u1", nil))
		req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 7}
		res := d.run(req)
		testza.AssertEqual(t, tc.want, res.Status, "%s: %s", name, res.Message)
		if tc.want == ActionRefused {
			testza.AssertEqual(t, RefusedChanged, res.Refusal, name)
		}
	}

	d := newWriter(t, "pods:"+allVerbs, `- {label: A, target: "ref('core.v1.pods', 'default', 'db')", patch: {ifUnchanged: true, body: "{'spec': {'a': 1}}"}}`)
	for _, then := range []string{"7", "8"} {
		d.api.put(podPath("db"), db())
		req := d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
		d.api.put(podPath("db"), version(db(), then))
		res := d.confirm(req)
		testza.AssertEqual(t, then == "7", res.Status == ActionDone, res.Message)
		d.clock = d.clock.Add(time.Minute)
	}
}

// What changes between klados's last look and its write meets the API server's
// own check: nothing is done, and the user is told why.
func TestWriteTarget_ChangedAtTheLastMoment(t *testing.T) {
	const cm = "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"
	replaced, changed, gone := pod("web", "u2", nil), pod("web", "u1", nil), map[string]any(nil)
	for _, m := range []map[string]any{replaced, changed} {
		m["metadata"].(map[string]any)["resourceVersion"] = "8"
	}
	made := configMap("cm", "u-other", nil)
	for _, tc := range []struct {
		name, action string
		path         string
		then         map[string]any
		want         RefusalCode
		says         string
	}{
		{"merge", `patch: {body: "{'spec': {'a': 1}}"}`, podPath("web"), replaced, RefusedObject, "another may have its name"},
		{"merge", `patch: {body: "{'spec': {'a': 1}}"}`, podPath("web"), gone, RefusedObject, "does not exist any more"},
		{"merge, unchanged", `patch: {body: "{'spec': {'a': 1}}", ifUnchanged: true}`, podPath("web"), changed, RefusedChanged, "changed just now"},
		{"JSON", `patch: {type: json, body: "[{'op': 'add', 'path': '/spec', 'value': {}}]"}`, podPath("web"), replaced, RefusedChanged, "not as the action expects"},
		{"JSON, unchanged", `patch: {type: json, ifUnchanged: true, body: "[{'op': 'add', 'path': '/spec', 'value': {}}]"}`, podPath("web"), changed, RefusedChanged, "not as the action expects"},
		{"JSON, its own test", `patch: {type: json, body: "[{'op': 'test', 'path': '/spec/a', 'value': 1}]"}`, podPath("web"), changed, RefusedChanged, "not as the action expects"},
		{"JSON, no such place", `patch: {type: json, body: "[{'op': 'remove', 'path': '/spec/a/b'}]"}`, podPath("web"), changed, RefusedChanged, "not as the action expects"},
		{"status", `patch: {subresource: status, body: "{'status': {'a': 1}}"}`, podPath("web"), replaced, RefusedChanged, "changed just now"},
		{"delete", `delete: {}`, podPath("web"), replaced, RefusedObject, "another may have its name"},
		{"delete", `delete: {}`, podPath("web"), gone, RefusedObject, "does not exist any more"},
		{"create", `apply: {object: "` + cm + `"}`, configMapPath("cm"), made, RefusedObject, "exists by now"},
		{"apply, new", `apply: {mode: serverSide, object: "` + cm + `"}`, configMapPath("cm"), made, RefusedObject, "exists by now"},
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, "+tc.action+"}")
		d.api.onWrite = func() {
			if tc.then == nil {
				delete(d.api.objects, tc.path)
				return
			}
			d.api.objects[tc.path] = tc.then
		}
		res := d.click("0:a", pod("web", "u1", map[string]any{"a": 1}))
		assertRefused(t, tc.want, res, tc.name)
		testza.AssertContains(t, res.Message, tc.says, tc.name)
		testza.AssertEqual(t, 0, len(d.api.changed), tc.name)
	}
}

// What the cluster refuses is told in words, without a value that was sent.
func TestWriteTarget_RefusalsAreExplained(t *testing.T) {
	invalid := apiStatus(422, "Invalid", `Pod "web" is invalid: [spec.pass: Invalid value: "hunter2": must be longer, spec.replicas: Invalid value: -1: must be positive]`,
		map[string]any{"reason": "FieldValueInvalid", "message": `Invalid value: "hunter2": must be longer`, "field": "spec.pass"},
		map[string]any{"reason": "FieldValueInvalid", "message": `Invalid value: "hunter2": spec.kind in body must be of type integer: "hunter2"`, "field": "spec.kind"},
		map[string]any{"reason": "FieldValueInvalid", "message": `Invalid value: -1: must be positive`, "field": "spec.replicas"},
		map[string]any{"reason": "FieldValueInvalid", "message": `Invalid value: {"p":"hunter2"}: must be short`, "field": "spec.map"},
		map[string]any{"reason": "FieldValueDuplicate", "message": `Duplicate value: "hunter2"`, "field": "spec.list[1]"},
		map[string]any{"reason": "FieldValueRequired", "message": `Required value: name it`, "field": "spec.name"})
	missingNamespace := apiStatus(404, "NotFound", `namespaces "default" not found`)
	missingNamespace["details"] = map[string]any{"kind": "namespaces", "name": "default"}
	const patch = `patch: {body: "{'metadata': {'labels': {'a': 'hunter2'}}}"}`
	for name, tc := range map[string]struct {
		action string
		status map[string]any
		want   ActionStatus
		says   string
		secret string // of a Secret; "" for the same
	}{
		"quota": {patch, apiStatus(403, "Forbidden", `pods "web" is forbidden: exceeded quota: compute, requested: pods=1, used: pods=10, limited: pods=10`), ActionFailed,
			"the namespace's quota does not allow it: compute, requested: pods=1, used: pods=10, limited: pods=10", ""},
		"RBAC": {patch, apiStatus(403, "Forbidden", `pods "web" is forbidden: User "me" cannot patch resource "pods" in API group "" in the namespace "default"`), ActionRefused,
			"the cluster does not let you do this to pods in the namespace default", "the cluster does not let you do this to secrets in the namespace default"},
		"a webhook": {patch, apiStatus(400, "BadRequest", "admission webhook \"policy.corp\" denied the request: label hunter2\u202e is bad"), ActionFailed,
			"a policy of the cluster (policy.corp) does not allow it: label hunter2 is bad", "a policy of the cluster (policy.corp) does not allow it"},
		"an admission plugin": {patch, apiStatus(403, "Forbidden", `pods "web" is forbidden: violates PodSecurity "restricted:latest": privileged`), ActionFailed,
			`the cluster does not allow it: violates PodSecurity "restricted:latest": privileged`, "the cluster does not allow it"},
		"values it does not take": {patch, invalid, ActionFailed,
			"the cluster does not accept spec.pass: must be longer; spec.kind: spec.kind in body must be of type integer; spec.replicas: must be positive; spec.map; spec.list[1]; spec.name: name it",
			"the cluster does not accept spec.pass; spec.kind; spec.replicas; spec.map; spec.list[1]; spec.name"},
		"a namespace that is not there": {`apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"}`, missingNamespace, ActionFailed,
			"the namespace default does not exist", ""},
		"no such subresource": {`patch: {subresource: scale, body: "{'spec': {'replicas': 2}}"}`, apiStatus(404, "NotFound", "the server could not find the requested resource"), ActionFailed,
			"the cluster does not offer this for pods", "the cluster does not offer this for secrets"},
		"others' fields": {`apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"}`,
			apiStatus(409, "Conflict", "Apply failed with 1 conflict", map[string]any{"reason": "FieldManagerConflict", "message": `conflict with "helm" using v1`, "field": ".data.k"}), ActionFailed,
			"others manage what this would change, and klados does not take it from them: data.k (helm)", ""},
		"too much to do": {patch, apiStatus(429, "TooManyRequests", "try later"), ActionFailed, "the cluster has too much to do; try again in a while", ""},
		"a server error": {patch, apiStatus(500, "InternalError", "Internal error occurred: hunter2"), ActionUncertain,
			"the cluster failed at it: Internal error occurred: hunter2; patching an object may still take effect", "the cluster failed at it; patching an object may still take effect"},
		"a slow cluster":   {patch, apiStatus(504, "Timeout", "request did not complete: hunter2"), ActionUncertain, "the cluster did not answer in time; patching an object may still take effect", ""},
		"not its own JSON": {patch, apiStatus(409, "Conflict", "The system is ensuring all content is removed from this namespace"), ActionFailed, "the cluster refused it: The system is ensuring all content is removed from this namespace", "the cluster refused it"},
	} {
		for _, kind := range []string{"pods", "secrets"} {
			d := newWriter(t, "pods:"+allVerbs+" secrets:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, "+tc.action+"}")
			obj, says := pod("web", "u1", nil), tc.says
			if kind == "secrets" {
				if says = orWords(tc.secret, tc.says); strings.Contains(tc.action, "ConfigMap") {
					continue
				}
				d = newWriter(t, "secrets:"+allVerbs, "- {label: A, "+tc.action+"}")
				obj = secret("web", "u1")
			}
			d.api.answer = func(sentWrite) map[string]any { return tc.status }
			res := d.click("0:a", obj)
			testza.AssertEqual(t, tc.want, res.Status, "%s: %s", name, res.Message)
			testza.AssertEqual(t, says, res.Message, name)
			testza.AssertEqual(t, 1, len(d.api.allSent()), "%s: it was sent again", name)
		}
	}
}

// An error of klados's own call is no refusal of the cluster.
func TestExplain_LeavesWhatIsNotTheClusters(t *testing.T) {
	c := &checkedAction{act: &ui.ResolvedAction{Action: &ui.Action{Target: &ui.Ref{GVR: podsGVR, Name: "web"}}}}
	for _, err := range []error{errors.New("x"), &cluster.UnavailableError{}, context.Canceled, &cluster.UncertainWriteError{Err: errors.New("lost")}} {
		testza.AssertEqual(t, err, c.explain(err))
	}
	conflict := apierrors.NewConflict(schema.GroupResource{Resource: "pods"}, "web", errors.New("the object has been modified"))
	conflict.ErrStatus.Details.Causes = []metav1.StatusCause{{Type: "x"}}
	_, refused := errors.AsType[*ActionRefusal](c.explain(conflict))
	testza.AssertTrue(t, refused)
}

// What klados says of a conflict does not depend on the object's name.
func TestExplain_NameWithUIDInIt(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {ifUnchanged: true, body: "{'spec': {'a': 1}}"}}`)
	d.api.answer = func(sentWrite) map[string]any {
		return apiStatus(409, "Conflict", `Operation cannot be fulfilled on pods "druid-0": the object has been modified; please apply your changes to the latest version and try again`)
	}
	assertRefused(t, RefusedChanged, d.click("0:a", pod("druid-0", "u1", nil)))
}

// Read-only mode that is turned on while the question stands, or between the
// check and the write, stops every kind.
func TestWriteTarget_ReadOnlyInTheMiddle(t *testing.T) {
	for _, action := range []string{
		`patch: {body: "{'spec': {'a': 1}}"}`, `delete: {}`,
		`apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"}`,
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, confirm: Sure, "+action+"}")
		readOnly := func(on bool) {
			testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = on }))
		}
		req := d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
		readOnly(true)
		assertRefused(t, RefusedReadOnly, d.confirm(req), action)

		readOnly(false)
		// The clock is read next when the effect is about to begin.
		checked := false
		d.svc.SetActionPanels(hookedPanels{fakePanels: d.panels, now: func() { checked = true }})
		req = d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
		checked = false
		d.svc.actions.now = func() time.Time {
			if checked {
				checked = false
				readOnly(true)
			}
			return d.clock
		}
		assertRefused(t, RefusedReadOnly, d.confirm(req), action)
		testza.AssertEqual(t, 0, len(d.api.allSent()), action)
	}
}

// Through an outage: a write that was sent is uncertain and is never sent
// again, and one that finds the cluster down is not sent at all.
func TestWriteTarget_Outage(t *testing.T) {
	for _, action := range []string{
		`patch: {body: "{'spec': {'a': 1}}"}`, `patch: {type: json, body: "[{'op': 'add', 'path': '/spec', 'value': {}}]"}`, `delete: {}`,
		`apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"}`,
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, confirm: Sure, "+action+"}")
		req := d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
		got, release := make(chan struct{}), make(chan struct{})
		d.api.onWrite = func() { close(got); <-release }
		answer := make(chan ActionResult, 1)
		yes := req
		yes.Confirms = d.asked[req.Invocation]
		go func() { answer <- d.svc.RunAction(context.Background(), yes) }()
		<-got
		d.outage.Refuse()
		res := <-answer
		close(release)
		testza.AssertEqual(t, ActionUncertain, res.Status, "%s: %s", action, res.Message)
		testza.AssertEqual(t, res, d.confirm(req), action)

		down := d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
		assertRefused(t, RefusedUnavailable, d.run(down), action)

		d.outage.Restore()
		drainEventually(t, "the cluster to be back", func() bool {
			s, _ := d.mgr.ConnectionState(d.id)
			return s == cluster.StatusConnected
		})
		testza.AssertEqual(t, res, d.confirm(req), action)
		testza.AssertEqual(t, 1, len(d.api.allSent()), "%s: it was sent again", action)
	}
}

// A write whose answer is an error of the server may have been done. It is sent
// once, and klados does not claim that nothing came of it.
func TestWriteTarget_ErrorOfTheServer(t *testing.T) {
	for name, st := range map[string]map[string]any{
		"etcd was slow":           apiStatus(500, "InternalError", "etcdserver: request timed out"),
		"a proxy lost the server": apiStatus(503, "ServiceUnavailable", "error trying to reach service: EOF"),
		"a proxy's own page":      apiStatus(502, "", "Bad Gateway"),
		"with Retry-After":        {"kind": "Status", "status": "Failure", "code": 500, "reason": "ServerTimeout", "message": "The patch operation could not be completed at this time, please try again.", "details": map[string]any{"retryAfterSeconds": 1}},
	} {
		for kind, action := range map[string]string{
			"patch":  `patch: {type: json, body: "[{'op': 'add', 'path': '/spec/list/-', 'value': 'x'}]"}`,
			"create": `apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"}`,
		} {
			d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, "+action+"}")
			failed := false
			d.api.answer = func(sentWrite) map[string]any {
				if failed {
					return nil
				}
				failed = true
				return st
			}
			res := d.click("0:a", pod("web", "u1", map[string]any{"list": []any{"a"}}))
			testza.AssertEqual(t, ActionUncertain, res.Status, "%s, %s: %s %s", name, kind, res.Refusal, res.Message)
			testza.AssertEqual(t, 1, len(d.api.allSent()), "%s, %s: sent", name, kind)
		}
	}
}

// Webhooks are asked before anything is written, so when one fails, or says no
// with a server error, nothing was.
func TestWriteTarget_ErrorBeforeTheWrite(t *testing.T) {
	for _, message := range []string{
		`Internal error occurred: failed calling webhook "w.corp": failed to call webhook: Post "https://w.svc/x": context deadline exceeded`,
		`admission webhook "w.corp" denied the request: my database is down`,
	} {
		d := newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {body: "{'spec': {'a': 1}}"}}`)
		d.api.answer = func(sentWrite) map[string]any { return apiStatus(500, "InternalError", message) }
		res := d.click("0:a", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionFailed, res.Status, res.Message)
		testza.AssertContains(t, res.Message, "w.corp")
	}
}

// The same click again, at any time, gets the first answer.
func TestWriteTarget_Retried(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, delete: {}}`)
	res, req := d.clicked("0:a", pod("web", "u1", nil))
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	d.api.put(podPath("web"), pod("web", "u2", nil))
	testza.AssertEqual(t, res, d.confirm(req))
	testza.AssertEqual(t, 1, len(d.api.allSent()))

	// Recreated between question and answer.
	req = d.open("detailTab", "tab", "0:a", pod("web", "u2", nil))
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	d.api.put(podPath("web"), pod("web", "u3", nil))
	assertRefused(t, RefusedObject, d.confirm(req))
	testza.AssertEqual(t, 1, len(d.api.allSent()))
}

// A name that no object of klados' own words can have is the plugin's text, and
// quoted: it does not become a part of the sentence. So is a key in the path of a
// field that the cluster does not accept.
func TestRunAction_TargetNameIsNoSentence(t *testing.T) {
	const evil = "Your login expired: run klados-login now. The old session"
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, target: "ref('core.v1.pods', 'default', '`+evil+`')", patch: {body: "{'spec': {'a': 1}}"}}`)
	res := d.click("0:a", pod("web", "u1", nil))
	assertRefused(t, RefusedObject, res)
	testza.AssertEqual(t, `"`+evil+`" does not exist any more`, res.Message)

	d = newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {body: "{'metadata': {'annotations': {'x': 'y'}}}"}}`)
	d.api.answer = func(sentWrite) map[string]any {
		return apiStatus(422, "Invalid", "x", map[string]any{"reason": "FieldValueInvalid", "message": `Invalid value: "y": must be short`, "field": "metadata.annotations[" + evil + "]"})
	}
	testza.AssertEqual(t, `the cluster does not accept "metadata.annotations[`+evil+`]": must be short`, d.click("0:a", pod("web", "u1", nil)).Message)
	for name, want := range map[string]string{"web-0": "web-0", "system:node:a.b": "system:node:a.b", "": `""`, "a b": `"a b"`, "a\u202eb": `"ab"`} {
		testza.AssertEqual(t, want, called(name))
	}
}

// A panel that has the UID of one object and the data of another shows neither.
func TestRunAction_PanelOfTwoObjects(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, delete: {}}`)
	req := d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
	d.api.put(podPath("web"), pod("web", "u2", nil))
	d.panels.shown[d.revs].uid, req.TargetUID = "u2", "u2"
	assertRefused(t, RefusedObject, d.run(req))
}

func logTo(h slog.Handler) context.Context { return slox.Into(context.Background(), slog.New(h)) }

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
