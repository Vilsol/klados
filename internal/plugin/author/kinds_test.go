package author

import (
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

const flowManifest = `{"schemaVersion": 1, "name": "flow", "version": "0.1.0", "displayName": "Flow", "minHostVersion": "0.1.0",
	"permissions": {"resources": [{"group": "example.com", "version": "v1", "resource": "flows", "verbs": ["get"]}, {"group": "example.com", "version": "v1", "resource": "steps", "verbs": ["get"]}]},
	"extensions": {"ui": ["ui/"]}}`

// The tree of a case knows the kinds of its objects by their kind, too; a permission
// that only it needs is no idle one; and a template without a case is shown for the
// objects of the others.
func TestReferencesAndKindsOfCases(t *testing.T) {
	dir := folder(t, map[string]string{"manifest.json": flowManifest, "ui/after.yaml": `schema: ui/1.1
slot: detailTab
id: after
kinds: [example.com.v1.flows, example.com.v1.steps]
blocks:
  - tree:
      source: {references: {root: self, follow: "item.?spec.?after.orValue([])"}}
      node: {label: "${item.kind} ${item.metadata.name}"}
`, "ui/name.yaml": "schema: ui/1.1\nslot: overviewField\nid: name\nkinds: [example.com.v1.steps]\nlabel: Name\nvalue: metadata.name\n",
		"testdata/a.yaml": "{apiVersion: example.com/v1, kind: Flow, metadata: {name: a, namespace: x}, spec: {after: [{apiVersion: example.com/v1, kind: Step, namespace: x, name: b}, {group: example.com, kind: Step, namespace: x, name: gone}]}}",
		"testdata/b.yaml": "{apiVersion: example.com/v1, kind: Step, metadata: {name: b, namespace: x}}",
		"testdata/ui/detailTab/after/flow/inputs.yaml": "object: ../../../../a.yaml\nobjects: [../../../../b.yaml]\n",
		"testdata/ui/detailTab/after/step/inputs.yaml": "object: ../../../../b.yaml\nobjects: []\n",
	})
	report, err := plugin.Check(t.Context(), dir)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, slices.ContainsFunc(report.Problems, func(p ui.Problem) bool { return p.File == "manifest.json" }), report.Problems)

	p, err := Open(dir)
	testza.AssertNoError(t, err)
	defer p.Close()
	v := NewPreview(p, PreviewOptions{Now: now})
	shown, err := v.Templates()
	testza.AssertNoError(t, err)
	testza.AssertLen(t, shown, 2)
	testza.AssertEqual(t, []string{"example.com.v1.flows", "example.com.v1.steps"}, shown[0].GVRs)
	testza.AssertEqual(t, []string{"case flow", "case step"}, shown[0].Subjects)
	testza.AssertEqual(t, []string{"case detailTab/after/step"}, shown[1].Subjects)

	outline := func(template, subject string) (out string) {
		look := Look{Template: template, Subject: subject}
		testza.AssertNoError(t, v.With(t.Context(), look, func(p *Panel) error {
			print, err := p.Print(t.Context(), look)
			out = print.Outline
			return err
		}))
		return out
	}
	flow := outline("detailTab/after", "case flow")
	testza.AssertContains(t, flow, `node "Flow a"`)
	testza.AssertContains(t, flow, `node "Step b"`)
	testza.AssertContains(t, flow, `node "Step gone": Does not exist`)
	testza.AssertContains(t, outline("detailTab/after", "case step"), `node "Step b"`)
	testza.AssertContains(t, outline("overviewField/name", "case detailTab/after/step"), "value: b")
}
