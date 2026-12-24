package app

import (
	"os"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const yamlOfPod = "YAML of Pod pod-0000029"

// editorBelow is a user who made the grace period of a pod a minute, in the
// bottom panel.
func editorBelow(t *testing.T) (*user, *uitest.Cluster, *puts) {
	t.Helper()
	u, prod := writer(t, two())
	sent := keepPuts(prod)
	u.clickWith(gui.MouseRight, "item", pod(edited))
	u.click("menuitem", "View YAML in the bottom panel")
	u.isAt("textarea", yamlOfPod)
	u.press("Ctrl+E")
	u.sees("text", "Editing the version of…")
	u.replacesIn(u.below(), thirty, sixty)
	return u, prod, sent
}

func (u *user) below() *yamlview.View { return u.client.allBelow()[0].tab.(*yamlview.View) }

// The YAML in the bottom panel is edited while the user goes elsewhere, and is
// lost only after a question.
func TestEditInTheBottomPanel(t *testing.T) {
	u, prod, sent := editorBelow(t)

	u.client.sh.OpenKind(synthetic.GVRDeployments)
	u.sees("grid", "Deployments")
	u.click("textarea", yamlOfPod)
	u.press("Ctrl+W")
	u.sees("dialog", "Close YAML of pod-0000029, Pod, prod?")
	u.sees("text", "Pod pod-0000029 has changes that are not saved.")
	u.press("Escape")
	u.isAt("textarea", yamlOfPod)
	u.press("Ctrl+E")
	u.sees("dialog", "Discard your changes?")
	u.click("button", "Keep editing")
	u.isAt("textarea", yamlOfPod)

	u.press("Ctrl+Q")
	u.sees("dialog", "Discard your changes?")
	u.click("button", "Keep editing")
	u.isAt("textarea", yamlOfPod)
	testza.AssertFalse(t, u.w.CloseRequested())
	testza.AssertContains(t, u.below().Model.Session.Doc.Text().String(), sixty)

	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertEqual(t, []string{"PUT /api/v1/namespaces/" + prod.API.Namespace(pods, edited) + "/pods/" + pod(edited)}, prod.Writes())
	testza.AssertContains(t, sent.all()[0], `"terminationGracePeriodSeconds":60`)
	u.press("Ctrl+W")
	u.misses("group", "Bottom panel")
}

// One text of an object is changed at a time, wherever it is open.
func TestEditInOnePlace(t *testing.T) {
	u, _, sent := editorBelow(t)
	u.click("item", pod(edited))
	u.click("tab", "YAML")
	u.off("button", "Edit: it is being edited in the bottom panel")
	u.click("button", "Stop editing")
	u.click("button", "Discard")

	u.client.sh.SetFull(true)
	u.client.goBelow(u.w, u.client.allBelow()[0])
	u.isAt("textarea", yamlOfPod)
	u.press("Escape")
	u.w.SetFocus(yamlText)
	u.press("Ctrl+E")
	testza.AssertTrue(t, u.client.yaml.Model.Editing())
	u.off("button", "Edit: it is being edited on the page of the object")
	u.replaces(thirty, sixty)
	u.press("Ctrl+S")
	u.until("the new version in the panel", func() bool { return u.below().Model.Body() != 0 && !u.client.yaml.Model.Editing() })
	testza.AssertLen(t, sent.all(), 1)
	u.sees("text", "Changed since it was read at…")
}

// The same in a window of its own: the question is asked there, and closing the
// window puts the text back as it is.
func TestEditInAWindow(t *testing.T) {
	u, _, sent := editorBelow(t)
	u.press("Alt+W")
	u.misses("group", "Bottom panel")
	p := u.opened()
	p.isAt("textarea", yamlOfPod)
	p.sees("text", "Editing the version of…")
	p.press("Ctrl+End")
	p.types("# mine")
	p.press("Ctrl+E")
	p.sees("dialog", "Discard your changes?")
	p.press("Escape")
	p.isAt("textarea", yamlOfPod)
	p.press("Ctrl+W")
	p.sees("dialog", "Close YAML of pod-0000029, Pod, prod?")
	p.click("button", "Keep it")
	p.isAt("textarea", yamlOfPod)
	p.click("button", "Put it back into the bottom panel")
	p.shut()

	u.isAt("textarea", yamlOfPod)
	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertContains(t, sent.all()[0], `"terminationGracePeriodSeconds":60`)
	u.press("Ctrl+E")
	u.sees("text", "Editing the version of…")
	u.types("# more")
	u.press("Alt+W")
	p = u.opened()
	p.sees("text", "Editing the version of…")
	u.press("Ctrl+Q")
	u.sees("dialog", "Discard your changes?")
	u.click("button", "Discard")
	u.until("the client to end", u.w.CloseRequested)
}

// The cluster goes away: the text stays, and can be saved once it is back.
func TestEditBelowOfAClusterThatGoes(t *testing.T) {
	u, prod, sent := editorBelow(t)
	u.client.sh.Store.Disconnect(prod.ID)
	u.sees("textbox", "Filter: name, cluster, user or file")
	u.sees("text", "Cluster unreachable. What you typed stays here…")
	testza.AssertContains(t, u.below().Model.Session.Doc.Text().String(), sixty)
	u.click("textarea", yamlOfPod)
	u.press("Ctrl+S")
	testza.AssertLen(t, sent.all(), 0)
	u.click("item", "prod")
	u.sees("item", pod(other))
	u.click("textarea", yamlOfPod)
	u.click("button", "Save")
	u.sees("text", "Saved at…")
	testza.AssertLen(t, sent.all(), 1)
}

// How it looks (NATIVE_SCREENSHOTS).
func TestScreensOfYAMLBelow(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			u, _, _ := editorBelow(t)
			u.client.setTheme(u.w, theme)
			u.click("item", pod(edited))
			u.click("tab", "YAML")
			u.off("button", "Edit: it is being edited in the bottom panel")
			u.client.shot("yaml-two-places-"+theme, 1)
		})
	}
}
