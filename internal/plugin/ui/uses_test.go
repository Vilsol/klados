package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// patchFields writes the paths of a patch as the summary of permissions has them.
func patchFields(src string, jsonPatch bool) (fields []string, ok bool) {
	paths, ok := patchPaths(src, jsonPatch)
	for _, p := range paths {
		fields = append(fields, fieldPath(p))
	}
	slices.Sort(fields)
	return slices.Compact(fields), ok
}

func TestPatchFields(t *testing.T) {
	for src, want := range map[string]string{
		`{'spec': {'suspend': true}}`: "spec.suspend",
		`{'spec': {'suspend': !spec.suspend}, 'metadata': {'annotations': {'a.io/at': string(now)}}}`: `metadata.annotations["a.io/at"], spec.suspend`,
		`{'spec': spec.paused ? {'paused': null} : {'paused': true, 'replicas': 1}}`:                  "spec.paused, spec.replicas",
		`{'data': {input.key: input.value}}`:                                                          "data.*",
		`{'metadata': {'labels': input.labels}}`:                                                      "metadata.labels",
		`{'spec': {}}`:                                                                                "spec",
		`input.body`:                                                                                  "any",
		`{input.key: 1}`:                                                                              "any",
		`{'spec': input.a ? {'x': 1} : input.b}`:                                                      "spec, spec.x",
		`{"a\u202eb": 1}`:                                                                             `["a\u202eb"]`,
	} {
		fields, ok := patchFields(src, false)
		got := strings.Join(fields, ", ")
		if !ok {
			got = "any"
		}
		testza.AssertEqual(t, want, got, src)
	}
	for src, want := range map[string]string{
		`[{'op': 'test', 'path': '/spec/x', 'value': 1}, {'op': 'replace', 'path': '/spec/replicas', 'value': input.n}]`: "spec.replicas",
		`[{'op': 'add', 'path': '/metadata/annotations/a.io~1at', 'value': '1'}]`:                                        `metadata.annotations["a.io/at"]`,
		`[{'op': 'move', 'from': '/data/a', 'path': '/data/b'}]`:                                                         "data.a, data.b",
		`[{'op': 'move', 'path': '/data/b'}]`:                                                                            "any",
		`[{'op': 'remove', 'path': '/data/' + input.key}]`:                                                               "any",
		`[{'op': input.op, 'path': '/data/b', 'from': '/spec/template'}]`:                                                "any",
		`input.ops`: "any",
	} {
		fields, ok := patchFields(src, true)
		got := strings.Join(fields, ", ")
		if !ok {
			got = "any"
		}
		testza.AssertEqual(t, want, got, src)
	}
}

const usesManifest = `{"schemaVersion": 1, "name": "pp", "version": "1.0.0", "displayName": "P", "minHostVersion": "0.0.1", "permissions": {"logs": true, "resources": [
	{"group": "", "version": "v1", "resource": "nodes", "verbs": ["get", "patch"]},
	{"group": "", "version": "v1", "resource": "configmaps", "verbs": ["create", "delete"]}
]}, "extensions": {"ui": ["ui/"]}}`

func TestUsesOfATemplate(t *testing.T) {
	m := manifest(t, usesManifest)
	set := loadPlugin(t, plugin(t, map[string]string{"ui/a.yaml": `schema: ui/1.0
slot: detailTab
id: a
gvr: core.v1.nodes
label: A
data:
  other: {lookup: {gvr: core.v1.nodes, name: "'x'"}}
blocks:
  - actions:
        - {label: Cordon, patch: {body: "{'spec': {'unschedulable': true}}", undo: {body: "{'spec': {'unschedulable': null}, 'metadata': {'labels': {'x': null}}}"}}}
        - {label: Status, patch: {subresource: status, body: self.status}}
        - {label: Make, apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'a'}}"}}
        - {label: Drop, target: "ref('core.v1.configmaps', 'a', 'b')", delete: {}}
`}), m)
	testza.AssertEqual(t, "", problemLines(set.Problems))
	testza.AssertEqual(t, []Use{
		{GVR: "core.v1.nodes", Verb: "get", What: "a lookup"},
		{GVR: "core.v1.nodes", Verb: "patch", What: "a patch action", Fields: []string{"metadata.labels.x", "spec.unschedulable"}},
		{GVR: "core.v1.nodes", Verb: "patch", What: "a patch action", Fields: []string{"status"}},
		{GVR: "core.v1.configmaps", Verb: "create", What: "apply"},
		{GVR: "core.v1.configmaps", Verb: "delete", What: "a delete action"},
	}, set.Templates[0].Uses)
}

// The panel's own object may be looked at without a verb. A change needs one.
func TestTargetSelfNeedsTheVerb(t *testing.T) {
	m := manifest(t, `{"schemaVersion": 1, "name": "pp", "version": "1.0.0", "displayName": "P", "minHostVersion": "0.0.1", "extensions": {"ui": ["ui/"]}}`)
	for _, action := range []string{"patch: {body: \"{'spec': {}}\"}", "delete: {}"} {
		set := loadPlugin(t, plugin(t, map[string]string{"ui/a.yaml": "schema: ui/1.0\nslot: objectAction\nid: a\ngvr: core.v1.nodes\naction: {label: A, target: self, " + action + "}\n"}), m)
		testza.AssertEqual(t, 0, len(set.Templates), action)
		testza.AssertContains(t, problemLines(set.Problems), "core.v1.nodes is not in permissions.resources", action)
	}
}
