package tmpl

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/services"
)

func longText(sum, more string) string {
	return page(fmt.Sprintf(`{"t":"code","k":"c","title":"app.log","language":"log","maxLines":2,"truncated":true,"size":1048576,"lines":40000,"sum":%q%s}`, sum, more))
}

const inModel = `,"text":"one\ntwo\n"`

var outOfDate = &services.ActionRefusal{Code: services.RefusedRevision, Message: "what is shown is out of date"}

// text answers the last question for a text.
func (r *rig) text(text string, err error) {
	r.Helper()
	r.texts[len(r.texts)-1](text, err)
	r.frames(3)
}

// The whole of a long text is read when it is wanted, and again when it is
// another one; until then the last one stays.
func TestLongText(t *testing.T) {
	r := newRig(t, 600, 600, longText("1", inModel))
	testza.AssertTrue(t, r.reads("app.log") && r.reads("1 MiB") && r.reads("log") && r.reads("one\ntwo"))
	testza.AssertEqual(t, 0, len(r.texts))

	r.click("panel:c:all")
	r.click("panel:c:all")
	r.click("panel:c:all")
	testza.AssertEqual(t, []string{"text c"}, r.done, "asked once")
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Show the first 2 lines").State.Has(gui.AccessStateBusy))
	r.text("one\ntwo\nthree\r\n"+strings.Repeat("and more\n", 39_997), nil)
	whole := r.hears(gui.AccessRoleTextArea, "app.log")
	testza.AssertTrue(t, whole != nil && whole.State.Has(gui.AccessStateReadOnly))
	testza.AssertEqual(t, "40000 lines", whole.Description)

	// The keyboard reads it to its end, and leaves it with Tab.
	r.key("panel:c:code", gui.KeyPageDown)
	testza.AssertNoError(t, r.w.TestKey("panel:c:code", gui.KeyEnd, gui.ModCtrl))
	r.frames(2)
	testza.AssertEqual(t, 40_000, r.p.longs["c"].editor.S.Doc.Text().LineOf(r.p.longs["c"].editor.S.Doc.Primary().Head)+1)

	r.set(strings.Replace(longText("2", inModel), "40000", "3", 1))
	r.frames(3)
	testza.AssertEqual(t, 2, len(r.texts))
	testza.AssertTrue(t, r.hears(gui.AccessRoleTextArea, "app.log") != nil)
	r.text("one\ntwo\nfive", nil)
	testza.AssertTrue(t, r.reads("one\ntwo\nfive"), "short enough for the page")

	r.click("panel:c:all")
	testza.AssertTrue(t, r.reads("one\ntwo"))
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Show all 3 lines") != nil)
}

func TestLongTextFails(t *testing.T) {
	r := newRig(t, 600, 600, longText("1", inModel))
	r.click("panel:c:all")
	r.text("", errors.New("no answer"))
	testza.AssertTrue(t, r.reads("It could not be read: no answer") && r.reads("one\ntwo"))
	r.set(longText("1", inModel+`,"wrap":true`))
	r.frames(3)
	testza.AssertEqual(t, 1, len(r.texts), "only the user asks again")
	r.click("panel:c:again")
	testza.AssertFalse(t, r.reads("It could not be read: no answer"))

	// The state is another one by now: the next brings it.
	r.text("", outOfDate)
	testza.AssertTrue(t, r.reads("It changed meanwhile and is read again with what is new."))
	testza.AssertEqual(t, 2, len(r.texts))
	r.set(longText("1", inModel))
	r.frames(3)
	testza.AssertEqual(t, 3, len(r.texts))
	r.text("all", nil)
	testza.AssertTrue(t, r.reads("all"))
}

// Copy takes the whole, never the beginning that is on the screen.
func TestCopyLongText(t *testing.T) {
	r := newRig(t, 600, 600, longText("1", inModel))
	r.click("panel:c:copy")
	r.text("", errors.New("no answer"))
	testza.AssertEqual(t, []string{"text c"}, r.done)
	testza.AssertTrue(t, r.reads("It could not be read: no answer"))
	r.click("panel:c:copy")
	r.text("one\ntwo\nthree", nil)
	testza.AssertEqual(t, "copy one\ntwo\nthree", r.done[len(r.done)-1])
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Copied") != nil)
	r.now = r.now.Add(copiedFor)
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Copy app.log") != nil && r.reads("one\ntwo"))

	short := newRig(t, 600, 600, page(`{"t":"code","k":"c","title":"a","text":"b\n"}`))
	short.click("panel:c:copy")
	testza.AssertEqual(t, []string{"copy b\n"}, short.done)

	r = newRig(t, 600, 600, strings.Replace(longText("1", inModel), `"title":"app.log",`, "", 1))
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Copy the whole text") != nil)
}

// A block with nothing in the model takes its room, and then its text.
func TestLongTextOfNothing(t *testing.T) {
	r := newRig(t, 600, 600, longText("1", ""))
	testza.AssertEqual(t, 1, len(r.texts))
	testza.AssertTrue(t, r.hears(gui.AccessRoleImage, "Loading") != nil)
	button := func() float32 {
		l, ok := r.w.TestRender(nil).FindByID("panel:c:all")
		testza.AssertTrue(t, ok)
		return l.Shape.Y
	}
	before := button()
	r.text("one\ntwo\nthree\n", nil)
	testza.AssertTrue(t, r.reads("one\ntwo"))
	testza.AssertInRange(t, button(), before-1, before+1)
}

func TestOneLongLine(t *testing.T) {
	r := newRig(t, 600, 600, page(`{"t":"code","k":"c","text":"`+strings.Repeat("x", 100_000)+`"}`))
	r.click("panel:c:all")
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Show the first part") != nil)
	testza.AssertEqual(t, "1 lines", r.hears(gui.AccessRoleTextArea, "Code").Description)
	r.click("panel:c:all")
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Show all 97.7 KiB") != nil)
}

// A part of an object is read when somebody looks at it, again when the object
// changes, and by itself when the cluster is back.
func TestCodeOfAnObject(t *testing.T) {
	config := func(version, icon string) string {
		return fmt.Sprintf(`{"metadata":{"namespace":"shop","name":"app","uid":"u-cm","resourceVersion":%q},"binaryData":{"icon.png":%q}}`, version, icon)
	}
	r := newRigIn(t, 600, 600, page(`{"t":"section","k":"0","title":"icon.png (binary)","collapsible":true,"collapsed":true,"blocks":[
		{"t":"code","k":"0.0","title":"icon.png","language":"text","wrap":true,"maxLines":15,"source":{"gvr":"core.v1.configmaps","namespace":"shop","name":"app"},"sourcePath":"binaryData['icon.png']"}]}`), suite+"/render/code")
	r.p.opt.Site.Down = func() bool { return r.cluster.State == "down" }
	r.cluster.Set("core.v1.configmaps", config("1", "AAEC"))
	testza.AssertEqual(t, []int{0, 0}, []int{r.cluster.Read, r.cluster.Watched()})

	changed := func() {
		r.cluster.Changed()
		r.frames(6)
	}
	r.click("panel:0:fold")
	r.frames(6)
	testza.AssertTrue(t, r.reads("AAEC") && r.reads("base64"), r.outline())
	testza.AssertEqual(t, []int{1, 1}, []int{r.cluster.Read, r.cluster.Watched()})
	changed()
	testza.AssertEqual(t, 1, r.cluster.Read, "the same version")
	r.click("panel:0.0:copy")
	testza.AssertEqual(t, []string{"copy AAEC"}, r.done)

	r.cluster.State = "down"
	r.cluster.Set("core.v1.configmaps", config("2", "BBBB"))
	changed()
	testza.AssertTrue(t, r.reads("AAEC") && r.reads("It could not be read: the cluster cannot be reached"), r.outline())
	r.cluster.State = ""
	changed()
	testza.AssertTrue(t, r.reads("BBBB") && !strings.Contains(r.outline(), "could not be read"), r.outline())

	r.cluster.Set("core.v1.configmaps", `{"metadata":{"namespace":"shop","name":"app","uid":"u-cm","resourceVersion":"3"}}`)
	changed()
	testza.AssertTrue(t, r.reads("app has nothing at binaryData['icon.png']."), r.outline())

	r.set(page(`{"t":"code","k":"0.0","source":{"gvr":"core.v1.configmaps","namespace":"shop","name":"app"},"sourcePath":"metadata.uid"}`))
	r.frames(6)
	testza.AssertTrue(t, r.reads("u-cm"), r.outline())
	r.set(page(`{"t":"text","k":"0","text":"none"}`))
	r.frames(2)
	testza.AssertEqual(t, 0, r.cluster.Watched())
}
