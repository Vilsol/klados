package editor

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/editor"
)

func newEdit(t testing.TB, src string) *rig {
	r := newRig(t, src, 700, 500)
	r.e.SetEditable(r.w, true)
	r.w.TestRender(nil)
	return r
}

func (r *rig) text() string { return r.e.S.Doc.Text().String() }

// put sets the caret before the first sub.
func (r *rig) put(sub string, plus int) {
	r.e.S.Doc.SetCursor(r.at(sub)+plus, false)
	r.w.TestRender(nil)
}

func TestEdit_Keys(t *testing.T) {
	const src = "a: 1\nb:\n  c: 2\n  d: 3\n"
	type press struct {
		key gui.KeyCode
		mod gui.Modifier
	}
	const both = gui.ModCtrl | gui.ModShift
	for _, c := range []struct {
		name string
		at   string
		keys []press
		want string
	}{
		{"Tab", "c: 2", []press{{gui.KeyTab, 0}}, "a: 1\nb:\n    c: 2\n  d: 3\n"},
		{"Shift+Tab", "c: 2", []press{{gui.KeyTab, gui.ModShift}}, "a: 1\nb:\nc: 2\n  d: 3\n"},
		{"Ctrl+]", "c: 2", []press{{gui.KeyRightBracket, gui.ModCtrl}}, "a: 1\nb:\n    c: 2\n  d: 3\n"},
		{"Enter", "\n  c", []press{{gui.KeyEnter, 0}}, "a: 1\nb:\n  \n  c: 2\n  d: 3\n"},
		{"Backspace", "1", []press{{gui.KeyBackspace, 0}}, "a:1\nb:\n  c: 2\n  d: 3\n"},
		{"Delete", "1", []press{{gui.KeyDelete, 0}}, "a: \nb:\n  c: 2\n  d: 3\n"},
		{"Ctrl+Shift+K", "c: 2", []press{{gui.KeyK, both}}, "a: 1\nb:\n  d: 3\n"},
		{"Alt+Down", "c: 2", []press{{gui.KeyDown, gui.ModAlt}}, "a: 1\nb:\n  d: 3\n  c: 2\n"},
		{"Alt+Up", "d: 3", []press{{gui.KeyUp, gui.ModAlt}}, "a: 1\nb:\n  d: 3\n  c: 2\n"},
		{"Ctrl+/", "c: 2", []press{{gui.KeySlash, gui.ModCtrl}}, "a: 1\nb:\n  # c: 2\n  d: 3\n"},
		{"Ctrl+V", "1", []press{{gui.KeyV, gui.ModCtrl}}, "a: pasted1\nb:\n  c: 2\n  d: 3\n"},
		{"Ctrl+X takes a line", "c: 2", []press{{gui.KeyX, gui.ModCtrl}}, "a: 1\nb:\n  d: 3\n"},
		{"Ctrl+Z", "c: 2", []press{{gui.KeyX, gui.ModCtrl}, {gui.KeyZ, gui.ModCtrl}}, src},
		{"Ctrl+Y", "c: 2", []press{{gui.KeyX, gui.ModCtrl}, {gui.KeyZ, gui.ModCtrl}, {gui.KeyY, gui.ModCtrl}}, "a: 1\nb:\n  d: 3\n"},
		{"Ctrl+Shift+Z", "c: 2", []press{{gui.KeyX, gui.ModCtrl}, {gui.KeyZ, gui.ModCtrl}, {gui.KeyZ, both}}, "a: 1\nb:\n  d: 3\n"},
	} {
		r := newEdit(t, src)
		edits := 0
		r.e.opt.OnEdit = func() { edits++ }
		r.put(c.at, 0)
		for _, k := range c.keys {
			r.key(k.key, k.mod)
		}
		testza.AssertEqual(t, c.want, r.text(), c.name)
		testza.AssertEqual(t, len(c.keys), edits, c.name)
	}
}

func TestEdit_Types(t *testing.T) {
	r := newEdit(t, "a: 1\nb: 2\n")
	r.put("1", 1)
	r.typeIn("ed:it", "0é")
	testza.AssertEqual(t, "a: 10é\nb: 2\n", r.text())
	testza.AssertEqual(t, "a: 10é", r.rows()[0])
	r.key(gui.KeyZ, gui.ModCtrl)
	testza.AssertEqual(t, "a: 1\nb: 2\n", r.text(), "what was typed at once goes at once")

	r.e.SetEditable(r.w, false)
	r.w.TestRender(nil)
	r.typeIn("ed:it", "x")
	r.key(gui.KeyDelete, 0)
	r.key(gui.KeyX, gui.ModCtrl)
	testza.AssertEqual(t, "a: 1\nb: 2\n", r.text())
}

// Tab indents, and leaves the text right after an Escape that had nothing else
// to do.
func TestEdit_TabLeavesAfterEscape(t *testing.T) {
	r := newRig(t, "a: 1", 700, 500)
	r.w.SetView(func(w *gui.Window) gui.View {
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Content: []gui.View{
			r.e.View(w), gui.Button(gui.ButtonCfg{ID: "after", Content: []gui.View{gui.Text(gui.TextCfg{Text: "after"})}}),
		}})
	})
	r.e.SetEditable(r.w, true)
	r.w.TestRender(nil)
	key := func(k gui.KeyCode, m gui.Modifier) {
		r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: k, Modifiers: m})
		r.w.FrameFn()
	}
	stays := func(why string, want string) {
		t.Helper()
		key(gui.KeyTab, 0)
		testza.AssertEqual(t, "ed:it", r.w.FocusID(), why)
		testza.AssertEqual(t, want, r.text(), why)
	}
	stays("no Escape", "  a: 1")
	key(gui.KeyEscape, 0)
	key(gui.KeyRight, 0)
	stays("a key in between", "    a: 1")
	key(gui.KeyA, gui.ModCtrl)
	key(gui.KeyEscape, 0)
	stays("the Escape took the selection away", "      a: 1")
	key(gui.KeyF, gui.ModCtrl)
	r.w.FrameFn()
	key(gui.KeyEscape, 0)
	stays("it closed the search", "        a: 1")
	key(gui.KeyEscape, 0)
	r.typeIn("ed:it", "x")
	stays("something typed", "          a: 1x")

	key(gui.KeyEscape, 0)
	key(gui.KeyLeftShift, 0)
	key(gui.KeyTab, 0)
	testza.AssertNotEqual(t, "ed:it", r.w.FocusID())
	testza.AssertEqual(t, "          a: 1x", r.text())
}

func TestEdit_Folds(t *testing.T) {
	r := newEdit(t, object)
	r.e.S.Fold(r.lineOf("  labels"), true)
	r.e.S.Fold(r.lineOf("spec"), true)
	hidden := r.e.S.Rows.Count()
	r.put("kind: Pod", 0)
	r.typeIn("ed:it", "# ")
	r.key(gui.KeyEnter, 0)
	testza.AssertEqual(t, hidden+1, r.e.S.Rows.Count())
	r.key(gui.KeyZ, gui.ModCtrl)
	r.key(gui.KeyZ, gui.ModCtrl)
	testza.AssertEqual(t, hidden, r.e.S.Rows.Count())
	testza.AssertEqual(t, object, r.text())
}

func (r *rig) lineOf(sub string) int { return r.e.S.Doc.Text().LineOf(r.at(sub)) }

func TestEdit_Problems(t *testing.T) {
	r := newEdit(t, "a: 1\nb: 2\nc: 3\n")
	r.e.S.SetLinter(func(text string) ([]core.Diagnostic, error) {
		if i := strings.Index(text, "x"); i >= 0 {
			return []core.Diagnostic{{From: i, To: i + 1, Message: "an x"}}, nil
		}
		return nil, errors.New("not looked at")
	})
	says := func(text string) {
		t.Helper()
		testza.AssertTrue(t, slices.ContainsFunc(r.w.Renderers(), func(c gui.RenderCmd) bool { return c.Text == text }), text)
	}
	r.put("2", 0)
	r.typeIn("ed:it", "x")
	r.w.TestStep(lintAfter / 2)
	r.typeIn("ed:it", "y")
	r.w.TestStep(lintAfter - time.Millisecond)
	testza.AssertLen(t, r.e.S.Diags, 0, "not while it is typed")
	r.w.TestStep(10 * time.Millisecond)
	r.until("the check", func() bool { return len(r.e.S.Diags) == 1 })
	r.w.TestRender(nil)
	says("Line 2: an x")
	r.e.S.Refused = []core.Diagnostic{core.LineProblem(r.e.S.Doc.Text(), 3, "refused"), core.LineProblem(r.e.S.Doc.Text(), 0, "all of it")}
	r.e.Changed(r.w)
	r.key(gui.KeyF8, 0)
	testza.AssertEqual(t, r.at("c: 3"), r.e.S.Doc.Primary().Head)
	says("Line 3: refused")
	r.key(gui.KeyF8, gui.ModShift)
	testza.AssertEqual(t, r.at("xy2"), r.e.S.Doc.Primary().Head)
	r.key(gui.KeyDelete, 0)
	r.w.TestStep(2 * lintAfter)
	r.until("the check", func() bool { return len(r.e.S.Diags) == 0 })
	testza.AssertLen(t, r.e.S.Problems(), 2, "what the cluster said stays")
}

func TestEdit_Menu(t *testing.T) {
	r := newEdit(t, "a: 1\nb: 2\n")
	choose := func(at int, item string) {
		t.Helper()
		x, y := r.point(at)
		r.w.EventFn(&gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseRight, MouseX: x, MouseY: y})
		r.w.EventFn(&gui.Event{Type: gui.EventMouseUp, MouseButton: gui.MouseRight, MouseX: x, MouseY: y})
		r.w.FrameFn()
		testza.AssertNoError(t, r.w.TestClick(gui.ScopeID(gui.ScopeID("ed:it:menu", "popup"), item)))
		r.w.TestRender(nil)
	}
	choose(r.at("b: 2")+4, "paste")
	testza.AssertEqual(t, "a: 1\nb: 2pasted\n", r.text(), "where it was opened")
	testza.AssertEqual(t, "ed:it", r.w.FocusID())
	r.e.S.Doc.SelectRange(0, 4)
	choose(1, "cut")
	testza.AssertEqual(t, "\nb: 2pasted\n", r.text(), "the selection stays")
	testza.AssertEqual(t, "a: 1", r.clip)
	choose(0, "undo")
	testza.AssertEqual(t, "a: 1\nb: 2pasted\n", r.text())
	r.key(gui.KeyF10, gui.ModShift)
	r.w.FrameFn()
	testza.AssertNoError(t, r.w.TestClick(gui.ScopeID(gui.ScopeID("ed:it:menu", "popup"), "all")))
	testza.AssertEqual(t, r.text(), r.e.S.Doc.SelectedText())
}

func TestEdit_CaretBlinks(t *testing.T) {
	r := newEdit(t, "a: 1\n")
	r.w.TestStep(blinkEvery / 2)
	testza.AssertTrue(t, r.e.caretShows())
	r.w.TestStep(blinkEvery)
	testza.AssertFalse(t, r.e.caretShows())
	r.typeIn("ed:it", "x")
	testza.AssertTrue(t, r.e.caretShows(), "typing shows it")
	r.w.TestStep(blinkEvery + time.Millisecond)
	testza.AssertFalse(t, r.e.caretShows())
	for range blinks {
		r.w.TestStep(blinkEvery)
	}
	drawn := r.e.Draws
	for range 5 {
		r.w.TestStep(blinkEvery)
	}
	testza.AssertTrue(t, r.e.caretShows(), "it stays on after a while")
	testza.AssertEqual(t, drawn, r.e.Draws)
}

func TestEdit_FindAndReplace(t *testing.T) {
	r := newEdit(t, object)
	r.key(gui.KeyF, gui.ModCtrl)
	r.w.FrameFn()
	r.typeIn("ed:it:find", "containerPort: 8080")
	testza.AssertNoError(t, r.w.TestKey("ed:it:find", gui.KeyEnter, 0))
	r.until("the match", func() bool { return r.e.S.Doc.SelectedText() == "containerPort: 8080" })
	testza.AssertEqual(t, object, r.text())
	r.key(gui.KeyEscape, 0)
	testza.AssertEqual(t, "ed:it", r.w.FocusID())
	r.typeIn("ed:it", "x")
	testza.AssertEqual(t, strings.Replace(object, "containerPort: 8080", "x", 1), r.text())
}

// What opens beside the text does not hide the line that is typed.
func TestEdit_CaretStaysInView(t *testing.T) {
	r := newEdit(t, strings.Repeat("a: 1\n", 100))
	v := &r.e.S.View
	r.e.S.Doc.SetCursor(r.e.S.Doc.Text().LineEnd(int(v.Height/v.LineHeight)-1), false)
	r.e.S.RevealPrimary()
	r.w.EventFn(&gui.Event{Type: gui.EventResized, WindowWidth: 700, WindowHeight: 400})
	r.w.FrameFn()
	r.w.TestRender(nil)
	row, _ := r.e.S.Caret(r.e.S.Doc.Primary().Head)
	testza.AssertTrue(t, v.LineY(row) >= 0 && v.LineY(row)+v.LineHeight <= v.Height+0.5, "%v of %v", v.LineY(row), v.Height)
}

// What an input method composes shows in the text, and is in it once it is
// done. Until then the keys are the input method's.
func TestEdit_InputMethod(t *testing.T) {
	r := newEdit(t, "a: xy\n")
	r.put("y", 0)
	compose := func(text string) {
		r.w.EventFn(&gui.Event{Type: gui.EventIMEComposition, IMEText: text})
		r.w.FrameFn()
		r.w.TestRender(nil)
	}
	compose("にほ")
	testza.AssertEqual(t, "a: xにほ  y", r.rows()[0], "each of them two columns wide")
	testza.AssertEqual(t, "a: xy\n", r.text())
	r.key(gui.KeyBackspace, 0)
	testza.AssertEqual(t, "a: xy\n", r.text())
	compose("")
	r.w.EventFn(&gui.Event{Type: gui.EventChar, CharCode: 'に', IMEText: "にほん"})
	r.w.FrameFn()
	testza.AssertEqual(t, "a: xにほんy\n", r.text())
}
