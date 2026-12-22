package services

import (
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
