package editor

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
)

func field(typ, says string) map[string]any { return map[string]any{"type": typ, "description": says} }

// helped is an editor of a text whose fields are known.
func helped(t *testing.T, src string) *rig {
	r := newEdit(t, src)
	r.e.opt.Help = &schema.Completer{Default: schema.New(map[string]any{"type": "object", "properties": map[string]any{
		"replicas": field("integer", "How many there are to be."), "restartPolicy": map[string]any{"type": "string", "enum": []any{"Always", "Never"}},
		"name": field("string", "What it is called."),
	}, "required": []any{"name"}})}
	r.e.Focus(r.w)
	r.w.TestRender(nil)
	return r
}

// has says whether something is on screen.
func (r *rig) has(id string) bool {
	var in func(l *gui.Layout) bool
	in = func(l *gui.Layout) bool {
		if l.Shape != nil && l.Shape.ID == id {
			return true
		}
		for i := range l.Children {
			if in(&l.Children[i]) {
				return true
			}
		}
		return false
	}
	return in(r.w.TestRender(nil))
}

func (r *rig) offers() (out []string) {
	if r.e.popup != nil {
		for _, c := range r.e.popup.Filtered {
			out = append(out, c.Label)
		}
	}
	return out
}

func TestHelp_Completes(t *testing.T) {
	r := helped(t, "")
	r.typeIn("ed:it", "re")
	testza.AssertEqual(t, []string{"replicas", "restartPolicy"}, r.offers())
	r.w.TestRender(nil)
	testza.AssertTrue(t, r.has("ed:it:offer-replicas"))
	r.typeIn("ed:it", "s")
	testza.AssertEqual(t, "restartPolicy", r.offers()[0])
	r.key(gui.KeyTab, 0)
	testza.AssertEqual(t, "restartPolicy: ", r.text())
	testza.AssertLen(t, r.offers(), 0)
	r.typeIn("ed:it", "N")
	testza.AssertEqual(t, "Never", r.offers()[0])
	r.key(gui.KeyEnter, 0)
	testza.AssertEqual(t, "restartPolicy: Never", r.text())

	// Asked for, all that is not there yet are offered, what has to be there first.
	r.key(gui.KeyEnter, 0)
	testza.AssertLen(t, r.offers(), 0)
	r.key(gui.KeySpace, gui.ModCtrl)
	testza.AssertEqual(t, []string{"name", "replicas"}, r.offers())
	r.key(gui.KeyDown, 0)
	r.key(gui.KeyEscape, 0)
	testza.AssertLen(t, r.offers(), 0)
	testza.AssertFalse(t, r.e.leaves, "the Escape was for the completions")
	r.key(gui.KeySpace, gui.ModCtrl)
	testza.AssertNoError(t, r.w.TestClick("ed:it:offer-replicas"))
	testza.AssertEqual(t, "restartPolicy: Never\nreplicas: ", r.text())
	testza.AssertTrue(t, r.w.IsFocus("ed:it"))

	r.key(gui.KeyZ, gui.ModCtrl)
	r.e.SetEditable(r.w, false)
	r.key(gui.KeySpace, gui.ModCtrl)
	testza.AssertLen(t, r.offers(), 0)
}

func TestHelp_Explains(t *testing.T) {
	r := helped(t, "replicas: many\nother: 1\n")
	r.e.S.Diags = []core.Diagnostic{{From: 10, To: 14, Message: "not a number"}}
	r.w.TestRender(nil)
	testza.AssertContains(t, r.e.about(3), "How many there are to be.")
	testza.AssertEqual(t, "not a number", r.e.about(12))
	testza.AssertEqual(t, "", r.e.about(strings.Index(r.text(), "other")))

	cw := r.e.S.View.CharWidth
	r.e.pointAt(r.w, 3*cw, 4)
	testza.AssertFalse(t, r.e.hint.shown)
	r.e.hint.shown = true
	r.w.TestRender(nil)
	testza.AssertTrue(t, r.has("ed:it:hint"))
	r.e.pointAt(r.w, 3*cw, 200)
	r.w.TestRender(nil)
	testza.AssertFalse(t, r.e.hint.shown, "below the text")
}

// The pointer can go from a word to the links of what is said about it.
func TestHelp_Links(t *testing.T) {
	const docs = "https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names"
	var opened []string
	r := helped(t, "a: 1\nreplicas: 2\nother: 1\nname: x\n")
	r.e.opt.Open = func(_ *gui.Window, url string) { opened = append(opened, url) }
	r.e.opt.Help = &schema.Completer{Default: schema.New(map[string]any{"type": "object", "properties": map[string]any{
		"replicas": field("integer", "How many there are to be (see "+docs+"). More info: "+docs+"."),
	}})}
	x, y := r.point(r.at("plicas"))
	r.mouse(gui.EventMouseMove, x, y, gui.ModNone)
	r.until("the hint", func() bool { return r.has("ed:it:hint") })
	testza.AssertEqual(t, []string{docs}, r.e.links())
	for range 12 { // down over the next lines, that are below the hint
		y += 4
		r.mouse(gui.EventMouseMove, x, y, gui.ModNone)
		testza.AssertTrue(t, r.has("ed:it:hint"), "%v", y)
	}
	testza.AssertNoError(t, r.w.TestClick("ed:it:link-0"))
	testza.AssertEqual(t, []string{docs}, opened)
	testza.AssertFalse(t, r.has("ed:it:hint"))

	x, y = r.point(r.at("plicas"))
	r.mouse(gui.EventMouseMove, x, y, gui.ModNone)
	r.until("the hint", func() bool { return r.has("ed:it:hint") })
	r.mouse(gui.EventMouseMove, x, y-20, gui.ModNone)
	testza.AssertFalse(t, r.has("ed:it:hint"), "the pointer went away from it")
	r.mouse(gui.EventMouseMove, x, y, gui.ModNone)
	r.until("the hint", func() bool { return r.has("ed:it:hint") })
	r.shoot("hover-link", 1)
}
