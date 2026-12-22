package services

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// What kubectl applied last decides which fields the next kubectl apply deletes.
// A plugin that changes it must not get "this changes nothing" from the preview.
func TestPreview_TellsOfWhatKubectlAppliedLast(t *testing.T) {
	const key = "kubectl.kubernetes.io/last-applied-configuration"
	for name, patch := range map[string]string{
		"lost": `{type: json, body: "[{'op': 'add', 'path': '/metadata/annotations', 'value': {'a': 'b'}}]"}`,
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
