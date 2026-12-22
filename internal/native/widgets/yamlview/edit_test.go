package yamlview

import (
	"errors"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/ui/backend"
)

// editing is a rig in which the text is being edited, the caret after the 3 of
// "replicas: 3".
func editing(t testing.TB) *rig {
	r := newRig(t, 1000, 600)
	r.b.answer(deployment, "10", nil)
	r.b.sees("10")
	r.w.TestRender(nil)
	r.click("yaml::edit")
	testza.AssertTrue(t, r.v.Types(r.w), "the keyboard is in the text")
	r.v.Model.Session.Doc.SetCursor(strings.Index(deployment, "replicas: 3")+len("replicas: 3"), false)
	return r
}

func (r *rig) types(text string) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestType("yaml::text", text))
	r.w.TestRender(nil)
}

func (r *rig) text() string { return r.v.Model.Session.Doc.Text().String() }

func (r *rig) shortcut(k gui.KeyCode, m gui.Modifier) {
	r.Helper()
	testza.AssertTrue(r, r.v.Shortcut(&gui.Event{Type: gui.EventKeyDown, KeyCode: k, Modifiers: m}, r.w))
	r.w.FrameFn()
	r.w.TestRender(nil)
}

func TestLocked(t *testing.T) {
	r := newRig(t, 1000, 600)
	r.locked = "this preview was started without --allow-writes"
	r.b.answer(deployment, "10", nil)
	testza.AssertTrue(t, r.shows("Read-only: this preview was started without --allow-writes"))
	r.shortcut(gui.KeyE, gui.ModCtrl)
	r.v.Focus(r.w)
	r.types("x")
	testza.AssertEqual(t, deployment, r.text())
	r.shortcut(gui.KeyS, gui.ModCtrl)
	testza.AssertLen(t, r.b.saves, 0)
}

func TestEdit_SavesOnce(t *testing.T) {
	r := editing(t)
	r.types("0")
	r.shortcut(gui.KeyS, gui.ModCtrl)
	r.shortcut(gui.KeyS, gui.ModCtrl)
	testza.AssertLen(t, r.b.saves, 1)
	want := strings.Replace(deployment, "replicas: 3", "replicas: 30", 1)
	testza.AssertEqual(t, want, r.b.saves[0].text)
	testza.AssertEqual(t, "10", r.b.saves[0].base.ResourceVersion)
	testza.AssertTrue(t, r.shows("Saving…"))
	r.b.saves[0].answer(backend.YAML{Text: want, UID: "u", ResourceVersion: "11"}, nil)
	testza.AssertTrue(t, r.shows("Saved at "))
	testza.AssertFalse(t, r.v.Types(r.w))
	r.types("x")
	testza.AssertEqual(t, want, r.text())
}

func TestEdit_Conflict(t *testing.T) {
	r := editing(t)
	r.types("0")
	r.b.sees("11")
	theirs := strings.Replace(deployment, "readyReplicas: 3", "readyReplicas: 2", 1)
	r.b.answer(theirs, "11", nil)
	testza.AssertTrue(t, r.shows("Changed in the cluster while you edited it: status.readyReplicas"))
	r.click("yaml::theirs")
	testza.AssertTrue(t, r.shows("What changed in the cluster since"))
	testza.AssertContains(t, r.v.changes.text.S.Doc.Text().String(), "  readyReplicas: 3\n  readyReplicas: 2")
	r.w.FrameFn()
	testza.AssertEqual(t, "yaml::changes", r.w.FocusID())
	testza.AssertTrue(t, r.v.Escape(r.w))
	r.w.FrameFn()
	testza.AssertEqual(t, "yaml::text", r.w.FocusID())
	r.w.TestRender(nil)

	r.click("yaml::rebase")
	testza.AssertTrue(t, r.shows("What you changed."))
	testza.AssertEqual(t, strings.Replace(theirs, "replicas: 3", "replicas: 30", 1), r.text())
	r.click("yaml::back")
	r.shortcut(gui.KeyS, gui.ModCtrl)
	testza.AssertEqual(t, "11", r.b.saves[0].base.ResourceVersion)

	conflict := apierrors.NewConflict(schema.GroupResource{Resource: "deployments"}, "checkout", errors.New("modified"))
	r.b.saves[0].answer(backend.YAML{}, conflict)
	r.b.answer(strings.Replace(theirs, "maxSurge: 25%", "maxSurge: 50%", 1), "12", nil)
	testza.AssertTrue(t, r.shows("Not saved. Changed in the cluster while you edited it: spec.strategy"))
	mine := r.text()
	r.click("yaml::take")
	testza.AssertNotContains(t, r.text(), "replicas: 30")
	r.v.Focus(r.w)
	testza.AssertNoError(t, r.w.TestKey("yaml::text", gui.KeyZ, gui.ModCtrl))
	testza.AssertEqual(t, mine, r.text())
}

func TestEdit_Stops(t *testing.T) {
	r := editing(t)
	r.click("yaml::cancel")
	testza.AssertNil(t, r.discard, "there is nothing to lose")
	testza.AssertFalse(t, r.v.Model.Editing())
	r.shortcut(gui.KeyE, gui.ModCtrl)
	r.types("0")
	r.shortcut(gui.KeyE, gui.ModCtrl)
	testza.AssertTrue(t, r.v.Model.Editing(), "it asks")
	r.discard()
	r.w.TestRender(nil)
	testza.AssertFalse(t, r.v.Model.Editing())
	testza.AssertEqual(t, deployment, r.text())
}
