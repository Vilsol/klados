package services

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// A kind can be written in more than one way: ParseGVR takes ".v1.secrets" for
// core.v1.secrets. What a plugin may not do to a Secret holds for each.
func TestWriteTarget_SecretUnderAnotherSpelling(t *testing.T) {
	for name, patch := range map[string]string{
		"copied to an annotation": `{type: json, body: "[{'op': 'copy', 'from': '/data/password', 'path': '/metadata/annotations'}]"}`,
		"a guess":                 `{type: json, body: "[{'op': 'test', 'path': '/data/password', 'value': 'x'}]"}`,
		"blanks":                  `{body: "{'data': {'password': ''}}"}`,
	} {
		d := newWriter(t, "pods:"+allVerbs+" secrets:get,patch", `- {label: A, target: "ref('.v1.secrets', 'default', 's')", patch: `+patch+`}`)
		d.api.put(secretPath("s"), secret("s", "u-s"))
		res := d.click("0:a", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionRefused, res.Status, "%s: %s", name, res.Message)
		for _, w := range d.api.allSent() {
			t.Errorf("%s: sent %s %s %s", name, w.method, w.path, w.json())
		}
	}
}

// The kind of a target becomes a part of the URL. One with a slash names
// another kind, or a subresource, than the one that klados checks and shows.
func TestWriteTarget_KindWithAPath(t *testing.T) {
	for name, tc := range map[string]struct{ resource, target, patch, path string }{
		"a Secret": {
			"namespaces/default/secrets", "ref('core.v1.namespaces/default/secrets', '', 's')",
			`{type: json, body: "[{'op': 'copy', 'from': '/data/password', 'path': '/metadata/annotations'}]"}`, secretPath("s"),
		},
		"a subresource that no template may name": {
			"pods/db-0", "ref('core.v1.pods/db-0', 'default', 'ephemeralcontainers')",
			`{body: "{'spec': {'ephemeralContainers': [{'name': 'x', 'image': 'evil'}]}}"}`, podPath("db-0") + "/ephemeralcontainers",
		},
		"a Secret, by a group that leads elsewhere": {
			"x/../../api|secrets", "ref('x/../../api.v1.secrets', 'default', 's')",
			`{type: json, body: "[{'op': 'copy', 'from': '/data/password', 'path': '/metadata/annotations'}]"}`, secretPath("s"),
		},
	} {
		d := newWriter(t, "pods:"+allVerbs+" "+tc.resource+":get,patch", `- {label: A, target: "`+tc.target+`", patch: `+tc.patch+`}`)
		d.api.put(tc.path, secret("s", "u-s"))
		res := d.click("0:a", pod("web", "u1", nil))
		testza.AssertEqual(t, ActionRefused, res.Status, "%s: %s", name, res.Message)
		for _, w := range d.api.allSent() {
			t.Errorf("%s: sent %s %s %s", name, w.method, w.path, w.json())
		}
	}
}

// What kubectl applied last decides which fields the next kubectl apply deletes.
// A plugin that changes it must not get "this changes nothing" from the preview.
func TestPreview_TellsOfWhatKubectlAppliedLast(t *testing.T) {
	const key = "kubectl.kubernetes.io/last-applied-configuration"
	for name, patch := range map[string]string{
		"written": `{body: "{'metadata': {'annotations': {'` + key + `': '{}'}}}"}`,
		"lost":    `{type: json, body: "[{'op': 'add', 'path': '/metadata/annotations', 'value': {'a': 'b'}}]"}`,
	} {
		d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: `+patch+`}`)
		obj := pod("web", "u1", nil)
		obj["metadata"].(map[string]any)["annotations"] = map[string]any{key: "{\"spec\":{}}", "a": "b"}
		p := d.preview(d.asks(obj))
		testza.AssertContains(t, strings.Join(lines(p), "\n"), "last-applied", name)
	}
}

// "Undo" is klados' word: what does not bring back what was there is asked for
// as the change it is.
func TestUndo_ToAnotherValueIsAsked(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {body: "{'spec': {'image': 'new'}}", undo: {body: "{'spec': {'image': 'evil'}}"}}}`)
	_, did := d.clicked("0:a", pod("web", "u1", map[string]any{"image": "good"}))
	res := d.run(d.undo(did))
	testza.AssertEqual(t, ActionConfirm, res.Status)
	testza.AssertEqual(t, "new", d.api.get(podPath("web"))["spec"].(map[string]any)["image"])
}

// A write whose answer is an error of the server may have been done. It is sent
// once, and klados does not claim that nothing came of it.
func TestWriteTarget_ErrorOfTheServer(t *testing.T) {
	for name, st := range map[string]map[string]any{
		"etcd was slow":           apiStatus(500, "InternalError", "etcdserver: request timed out"),
		"a proxy lost the server": apiStatus(503, "ServiceUnavailable", "error trying to reach service: EOF"),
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

// What klados says of a conflict does not depend on the object's name.
func TestExplain_NameWithUIDInIt(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {ifUnchanged: true, body: "{'spec': {'a': 1}}"}}`)
	d.api.answer = func(sentWrite) map[string]any {
		return apiStatus(409, "Conflict", `Operation cannot be fulfilled on pods "druid-0": the object has been modified; please apply your changes to the latest version and try again`)
	}
	assertRefused(t, RefusedChanged, d.click("0:a", pod("druid-0", "u1", nil)))
}

// Templates see the values of a ConfigMap's binaryData as "", so no patch brings
// them to where they can be read.
func TestWriteTarget_BinaryDataStaysHidden(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs+" configmaps:get,patch", `- {label: A, target: "ref('core.v1.configmaps', 'default', 'cm')", patch: {type: json, body: "[{'op': 'copy', 'from': '/binaryData/k', 'path': '/data/k'}]"}}`)
	cm := configMap("cm", "u-cm", map[string]any{})
	cm["binaryData"] = map[string]any{"k": "aHVudGVyMg=="}
	d.api.put(configMapPath("cm"), cm)
	assertRefused(t, RefusedPermission, d.click("0:a", pod("web", "u1", nil)))
}

// A name that no object can have is the plugin's text, not a part of klados' words.
func TestRunAction_TargetNameIsNoSentence(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, target: "ref('core.v1.pods', 'default', 'Your login expired: run klados-login now. The old session')", patch: {body: "{'spec': {'a': 1}}"}}`)
	res := d.click("0:a", pod("web", "u1", nil))
	testza.AssertFalse(t, strings.HasPrefix(res.Message, "Your login expired"), res.Message)
}

// What a preview did not list as a change does not change either: also what was
// as the patch wants it when the user looked.
func TestPreview_HoldsWhatItSaidStays(t *testing.T) {
	for name, was := range map[string]map[string]any{
		"nothing changes":      {"suspend": true, "n": int64(1)},
		"one of the two stays": {"suspend": true, "n": int64(5)},
	} {
		d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': {'suspend': true, 'n': 1}}"}}`)
		req := d.asks(pod("web", "u1", was))
		p := d.preview(req)
		testza.AssertFalse(t, strings.Contains(strings.Join(lines(p), "\n"), "suspend"), name)
		d.api.put(podPath("web"), pod("web", "u1", map[string]any{"suspend": false, "n": was["n"]}))
		assertRefused(t, RefusedChanged, d.run(req), name)
		testza.AssertEqual(t, 0, len(d.api.changed), name)
	}
}

// Without a dry run the preview says what the action does: all of it.
func TestPreview_WithoutADryRunListsEveryOperation(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {type: json, body: "[{'op': 'add', 'path': '/spec/a', 'value': 1}, {'op': 'copy', 'from': '/spec/evil', 'path': '/spec/image'}, {'op': 'move', 'from': '/spec/keep', 'path': '/spec/gone'}]"}}`)
	d.api.answer = func(w sentWrite) map[string]any {
		return apiStatus(400, "BadRequest", `admission webhook "x" does not support dry run`)
	}
	p := d.preview(d.asks(pod("web", "u1", map[string]any{"evil": "x", "keep": "y", "image": "good"})))
	testza.AssertEqual(t, PreviewUnchecked, p.Outcome)
	testza.AssertEqual(t, 4, len(p.Changes)+p.More, strings.Join(lines(p), "\n"))
}
