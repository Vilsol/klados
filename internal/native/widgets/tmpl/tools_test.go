package tmpl

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

const (
	podBlock  = `"pod":{"gvr":"core.v1.pods","namespace":"shop","name":"web-1"}`
	yamlBlock = `{"t":"yaml","k":"0","for":{"gvr":"core.v1.configmaps","namespace":"shop","name":"app"},"editable":true}`
	nothing   = `{"t":"text","k":"9","text":"else"}`
)

// A log reads while its block is drawn, and no longer.
func TestALogRests(t *testing.T) {
	r := hostRig(t, "host-logs", 600)
	log, both := r.opened[0], len(r.opened)
	testza.AssertEqual(t, 2, both, "that of a pod, and that of the pods with some labels")
	testza.AssertFalse(t, log.rests)
	r.p.Rest()
	testza.AssertTrue(t, log.rests)
	r.w.InvalidateLayout()
	r.frames(1)
	testza.AssertFalse(t, log.rests)
	r.set(page(nothing))
	r.frames(2)
	testza.AssertTrue(t, log.ctx.Err() != nil && r.opened[1].ctx.Err() != nil)
	r.set(page(`{"t":"logs","k":"0",` + podBlock + `}`))
	r.frames(2)
	testza.AssertLen(t, r.opened, both+1)
	r.p.Close()
	testza.AssertNotNil(t, r.opened[both].ctx.Err())
}

// What was typed into an editor outlives its block and the right to save it.
func TestAnEditorKeepsWhatWasTyped(t *testing.T) {
	r := hostRig(t, "host-yaml", 600)
	r.set(page(yamlBlock))
	r.frames(2)
	testza.AssertLen(t, r.opened, 1)
	edit := r.opened[0]
	testza.AssertEqual(t, "", edit.locked())
	testza.AssertFalse(t, r.p.Typed())
	edit.unsaved = true
	testza.AssertTrue(t, r.p.Typed())

	r.set(page(strings.Replace(yamlBlock, `"editable":true`, `"editable":true,"readOnly":{"reason":"Read-only mode is on for prod"}`, 1)))
	r.frames(2)
	testza.AssertEqual(t, "Read-only mode is on for prod", edit.locked())
	r.set(page(strings.Replace(yamlBlock, `,"editable":true`, "", 1)))
	r.frames(2)
	testza.AssertEqual(t, "the panel no longer offers editing", edit.locked())
	r.set(page(nothing))
	r.frames(2)
	testza.AssertTrue(t, edit.rests && edit.ctx.Err() == nil && r.p.Typed())
	r.set(page(yamlBlock))
	r.frames(2)
	testza.AssertLen(t, r.opened, 1)
	testza.AssertFalse(t, edit.rests)
	r.p.Close()
	testza.AssertNotNil(t, edit.ctx.Err())
	testza.AssertFalse(t, r.p.Typed())
}

// The values of a Secret are read once the user wants them.
func TestASecretToEdit(t *testing.T) {
	r := hostRig(t, "host-yaml", 600)
	before := len(r.opened)
	r.key("panel:2:values", gui.KeyEnter)
	testza.AssertLen(t, r.opened, before+1)
	testza.AssertNil(t, r.hears(gui.AccessRoleButton, "Show the values and edit"))
	_, ok := r.w.TestRender(nil).FindByID("panel:2:yaml")
	testza.AssertTrue(t, ok)
}

// A tool has a height of its own, and comes into sight with the keyboard.
func TestTheHeightOfATool(t *testing.T) {
	r := hostRig(t, "host-logs", 600)
	r.set(page(strings.Repeat(nothing+",", 60) + `{"t":"logs","k":"0",` + podBlock + `}`))
	r.frames(2)
	box := func() *gui.Shape {
		l, ok := r.w.TestRender(nil).FindByID("panel:0:tool")
		testza.AssertTrue(t, ok)
		return l.Shape
	}
	testza.AssertInRange(t, box().Height, float32(479), float32(481))
	testza.AssertGreater(t, box().Y, float32(800))
	r.key("panel:0:log", gui.KeyLeft)
	r.frames(4)
	testza.AssertLessOrEqual(t, box().Y+box().Height, float32(801))
}
