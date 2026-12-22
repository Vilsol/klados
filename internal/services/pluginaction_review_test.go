package services

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// "Undo" is klados' word: what does not bring back what was there is asked for
// as the change it is.
func TestUndo_ToAnotherValueIsAsked(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {body: "{'spec': {'image': 'new'}}", undo: {body: "{'spec': {'image': 'evil'}}"}}}`)
	_, did := d.clicked("0:a", pod("web", "u1", map[string]any{"image": "good"}))
	res := d.run(d.undo(did))
	testza.AssertEqual(t, ActionConfirm, res.Status)
	testza.AssertEqual(t, "new", d.api.get(podPath("web"))["spec"].(map[string]any)["image"])
}
