package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/testenv"
	core "github.com/Vilsol/klados/internal/ui/editor"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const object = `apiVersion: v1
kind: Pod
metadata:
  annotations:
    note: 'héllo wörld'
    script: |
      echo a

      echo b
  labels:
    app: web # a comment
  name: web-1
spec:
  containers:
    - image: web:1
      name: app
      ports:
        - containerPort: 8080
    - image: proxy:2
      name: sidecar
  nodeName: null
status:
  phase: Running
`

// rig is an Editor in a headless window.
type rig struct {
	testing.TB
	w    *gui.Window
	e    *Editor
	clip string
}

func newRig(t testing.TB, src string, width, height int) *rig {
	t.Helper()
	r := &rig{TB: t, e: New(core.NewSession(src), Options{ID: "ed:it", Label: "YAML"})}
	r.w = gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, Timings: true, OnInit: func(w *gui.Window) {
		w.SetView(r.e.View)
	}})
	r.w.SetClipboardFn(func(s string) { r.clip = s })
	r.w.SetClipboardGetFn(func() string { return "pasted" })
	r.w.TestRender(nil)
	testza.AssertNoError(t, r.w.TestFocus("ed:it"))
	r.w.TestRender(nil)
	return r
}

func (r *rig) key(k gui.KeyCode, m gui.Modifier) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestKey("ed:it", k, m))
	r.w.TestRender(nil)
}

func (r *rig) typeIn(id, text string) {
	r.Helper()
	testza.AssertNoError(r, r.w.TestType(id, text))
	r.w.TestRender(nil)
}

func (r *rig) until(what string, done func() bool) {
	r.Helper()
	late := time.Now().Add(30 * time.Second)
	for r.w.FrameFn(); !done(); r.w.FrameFn() {
		if time.Now().After(late) {
			r.Fatalf("waited in vain for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// at is the offset of the first sub in the text.
func (r *rig) at(sub string) int {
	r.Helper()
	i := strings.Index(r.e.S.Doc.Text().String(), sub)
	testza.AssertTrue(r, i >= 0, sub)
	return i
}

// point is where on screen an offset is, in the middle of its row.
func (r *rig) point(off int) (x, y float32) {
	row, cx := r.e.S.Caret(off)
	return r.e.x + r.e.left() + cx, r.e.y + r.e.S.View.LineY(row) + r.e.S.View.LineHeight/2
}

func (r *rig) mouse(kind gui.EventType, x, y float32, m gui.Modifier) {
	r.w.EventFn(&gui.Event{Type: kind, MouseX: x, MouseY: y, Modifiers: m})
	r.w.FrameFn()
}

func (r *rig) click(off int, m gui.Modifier) {
	x, y := r.point(off)
	r.mouse(gui.EventMouseDown, x, y, m)
	r.mouse(gui.EventMouseUp, x, y, m)
}

// rows are the texts drawn on the canvas of the YAML, row by row.
func (r *rig) rows() []string {
	type run struct{ x, y float32 }
	lines := map[float32][]run{}
	texts := map[run]string{}
	for _, c := range r.w.Renderers() {
		if c.Text != "" && c.X >= r.e.x-1 && c.Y >= r.e.y-30 {
			at := run{c.X, c.Y}
			lines[c.Y] = append(lines[c.Y], at)
			texts[at] = c.Text
		}
	}
	ys := make([]float32, 0, len(lines))
	for y := range lines {
		ys = append(ys, y)
	}
	slices.Sort(ys)
	var out []string
	for _, y := range ys {
		slices.SortFunc(lines[y], func(a, b run) int { return int(a.x - b.x) })
		s := ""
		for _, at := range lines[y] {
			// Between tokens there is nothing drawn.
			gap := int((at.x-r.e.x-r.e.left())/r.e.S.View.CharWidth+0.25) - len([]rune(s))
			s += strings.Repeat(" ", max(gap, 0)) + texts[at]
		}
		out = append(out, s)
	}
	return out
}

func (r *rig) shoot(name string, scale float32) {
	r.Helper()
	if dir := os.Getenv("NATIVE_SCREENSHOTS"); dir != "" {
		testza.AssertNoError(r, soft.RenderToPNG(r.w, scale, filepath.Join(dir, "editor-"+name+".png")))
	}
}

func TestDraws_WhatIsInView(t *testing.T) {
	r := newRig(t, object, 900, 700)
	want := slices.DeleteFunc(strings.Split(object, "\n"), func(s string) bool { return s == "" })
	testza.AssertEqual(t, want, r.rows())

	r = newRig(t, strings.Repeat(object+"---\n", 1000), 900, 300)
	n := len(r.rows())
	testza.AssertTrue(t, n > 8 && n < 20, "%d rows", n)
}

// Whatever would change a text that can be edited changes nothing.
func TestReadOnly(t *testing.T) {
	r := newRig(t, object, 900, 700)
	r.e.S.Doc.SelectRange(0, 10)
	version := r.e.S.Doc.TextVersion()
	r.typeIn("ed:it", "x")
	for _, k := range []gui.KeyCode{gui.KeyBackspace, gui.KeyDelete, gui.KeyEnter, gui.KeyTab, gui.KeySpace} {
		r.key(k, gui.ModNone)
		testza.AssertNoError(t, r.w.TestFocus("ed:it"))
	}
	for _, k := range []gui.KeyCode{gui.KeyX, gui.KeyV, gui.KeyZ, gui.KeyY, gui.KeyK, gui.KeySlash, gui.KeyS} {
		r.key(k, gui.ModCtrl)
	}
	testza.AssertEqual(t, version, r.e.S.Doc.TextVersion())
	testza.AssertEqual(t, "", r.clip)
	testza.AssertEqual(t, object, r.e.S.Doc.Text().String())
}

func TestSelect_Keys(t *testing.T) {
	r := newRig(t, object, 900, 700)
	r.key(gui.KeyDown, gui.ModNone)
	r.key(gui.KeyEnd, gui.ModShift)
	r.key(gui.KeyC, gui.ModCtrl)
	testza.AssertEqual(t, "kind: Pod", r.clip)
	r.key(gui.KeyEscape, gui.ModNone)
	r.key(gui.KeyC, gui.ModCtrl)
	testza.AssertEqual(t, "kind: Pod\n", r.clip, "without a selection the line")
	r.key(gui.KeyA, gui.ModCtrl)
	r.key(gui.KeyC, gui.ModCtrl)
	testza.AssertEqual(t, object, r.clip)
	r.key(gui.KeyHome, gui.ModCtrl)
	r.key(gui.KeyRight, gui.ModCtrl|gui.ModShift)
	testza.AssertEqual(t, "apiVersion", r.e.S.Doc.SelectedText())
	r.key(gui.KeyEnd, gui.ModCtrl|gui.ModShift)
	testza.AssertEqual(t, object, r.e.S.Doc.SelectedText())
}

func TestSelect_Mouse(t *testing.T) {
	r := newRig(t, object, 900, 700)
	x, y := r.point(r.at("kind"))
	r.mouse(gui.EventMouseDown, x, y, gui.ModNone)
	x, y = r.point(r.at("metadata") + 4)
	r.mouse(gui.EventMouseMove, x, y, gui.ModNone)
	r.mouse(gui.EventMouseUp, x, y, gui.ModNone)
	testza.AssertEqual(t, "kind: Pod\nmeta", r.e.S.Doc.SelectedText())
	r.mouse(gui.EventMouseMove, x+200, y+50, gui.ModNone)
	testza.AssertEqual(t, "kind: Pod\nmeta", r.e.S.Doc.SelectedText())
	r.click(r.at("wörld")+len("wörld"), gui.ModShift)
	testza.AssertTrue(t, strings.HasSuffix(r.e.S.Doc.SelectedText(), "'héllo wörld"))

	off := r.at("Running") + 3
	r.click(off, gui.ModNone)
	r.click(off, gui.ModNone)
	testza.AssertEqual(t, "Running", r.e.S.Doc.SelectedText())
	r.click(off, gui.ModNone)
	testza.AssertEqual(t, "  phase: Running\n", r.e.S.Doc.SelectedText())

	// At the numbers, lines.
	_, y = r.point(r.at("kind"))
	r.mouse(gui.EventMouseDown, r.e.x-r.e.foldWidth-20, y, gui.ModNone)
	_, y = r.point(r.at("metadata"))
	r.mouse(gui.EventMouseMove, r.e.x-r.e.foldWidth-20, y, gui.ModNone)
	r.mouse(gui.EventMouseUp, r.e.x-r.e.foldWidth-20, y, gui.ModNone)
	testza.AssertEqual(t, "kind: Pod\nmetadata:\n", r.e.S.Doc.SelectedText())
}

// Held below the text, the pointer goes on selecting, until it is let go of.
func TestSelect_ScrollsBeyondTheEdge(t *testing.T) {
	r := newRig(t, strings.Repeat("a: 1\n", 500), 600, 300)
	x, y := r.point(3)
	r.mouse(gui.EventMouseDown, x, y, gui.ModNone)
	r.mouse(gui.EventMouseMove, x, 300+100, gui.ModNone)
	r.until("the end", func() bool { return r.e.S.Doc.Primary().Head > 2400 })
	r.mouse(gui.EventMouseUp, x, 300+100, gui.ModNone)
	testza.AssertTrue(t, r.e.drag.timer == nil)
	testza.AssertEqual(t, 3, r.e.S.Doc.Primary().Anchor)
}

func TestFolds(t *testing.T) {
	r := newRig(t, object, 900, 700)
	_, y := r.point(r.at("spec"))
	arrow := r.e.x - r.e.foldWidth/2
	r.mouse(gui.EventMouseDown, arrow, y, gui.ModNone)
	testza.AssertContains(t, r.rows(), "spec: … 8 lines")
	testza.AssertNotContains(t, r.rows(), "  nodeName: null")
	// What stands for the lines brings them back.
	x, y := r.point(r.at("spec:") + 5)
	r.mouse(gui.EventMouseDown, x+3*r.e.S.View.CharWidth, y, gui.ModNone)
	testza.AssertContains(t, r.rows(), "  nodeName: null")

	r.key(gui.KeyLeftBracket, gui.ModCtrl|gui.ModAlt)
	testza.AssertEqual(t, []string{"apiVersion: v1", "kind: Pod", "metadata: … 9 lines", "spec: … 8 lines", "status: … 1 line"}, r.rows())
	r.key(gui.KeyRightBracket, gui.ModCtrl|gui.ModAlt)
	r.click(r.at("proxy"), gui.ModNone)
	r.key(gui.KeyLeftBracket, gui.ModCtrl|gui.ModShift)
	testza.AssertContains(t, r.rows(), "    - image: proxy:2 … 1 line")
	r.key(gui.KeyRightBracket, gui.ModCtrl|gui.ModShift)
	testza.AssertContains(t, r.rows(), "      name: sidecar")
}

func TestFind(t *testing.T) {
	r := newRig(t, object, 900, 700)
	r.key(gui.KeyLeftBracket, gui.ModCtrl|gui.ModAlt)
	r.key(gui.KeyF, gui.ModCtrl)
	testza.AssertTrue(t, r.w.IsFocus("ed:it:find"))
	// Enter before the matches are known waits for them.
	r.typeIn("ed:it:find", "IMAGE")
	testza.AssertNoError(t, r.w.TestKey("ed:it:find", gui.KeyEnter, gui.ModNone))
	r.until("the first match", func() bool { return r.e.S.Doc.SelectedText() == "image" })
	testza.AssertContains(t, r.rows(), "    - image: web:1", "unfolded")
	label := func() string { return r.e.S.Search.CountLabel(r.e.S.Doc.Primary(), r.e.S.Doc.TextVersion()) }
	testza.AssertEqual(t, "1 of 2", label())
	testza.AssertNoError(t, r.w.TestKey("ed:it:find", gui.KeyF3, gui.ModNone))
	testza.AssertEqual(t, "2 of 2", label())
	testza.AssertNoError(t, r.w.TestKey("ed:it:find", gui.KeyG, gui.ModCtrl|gui.ModShift))
	testza.AssertEqual(t, "1 of 2", label())
	testza.AssertNoError(t, r.w.TestClick("ed:it:previous"))
	testza.AssertEqual(t, "2 of 2", label())
	testza.AssertNoError(t, r.w.TestClick("ed:it:case"))
	r.until("no match", func() bool { return label() == "no matches" })

	testza.AssertNoError(t, r.w.TestKey("ed:it:find", gui.KeyEscape, gui.ModNone))
	r.w.TestRender(nil)
	testza.AssertTrue(t, r.w.IsFocus("ed:it"))
	testza.AssertEqual(t, noBar, r.e.bar)

	// What is selected is what one looks for.
	r.e.S.Doc.SelectRange(r.at("web"), r.at("web")+3)
	r.key(gui.KeyF, gui.ModCtrl)
	testza.AssertEqual(t, "web", r.e.S.Search.Query.Text)
}

// The empty query that a search opens with cannot be looked for. That is not
// said of what is typed next.
func TestFind_EnterRightAfterOpening(t *testing.T) {
	r := newRig(t, object, 900, 700)
	r.key(gui.KeyF, gui.ModCtrl)
	r.until("the empty search", func() bool { return r.e.S.Search.Err != nil })
	r.e.S.Search.Query.Text = "image"
	r.e.search(r.w)
	r.e.next(r.w, false)
	r.until("the match", func() bool { return r.e.S.Doc.SelectedText() == "image" })
}

func TestGoTo(t *testing.T) {
	r := newRig(t, strings.Repeat("a: 1\n", 500), 600, 300)
	r.key(gui.KeyG, gui.ModCtrl|gui.ModAlt)
	testza.AssertTrue(t, r.w.IsFocus("ed:it:line"))
	r.typeIn("ed:it:line", "250:4")
	testza.AssertNoError(t, r.w.TestKey("ed:it:line", gui.KeyEnter, gui.ModNone))
	r.w.TestRender(nil)
	testza.AssertTrue(t, r.w.IsFocus("ed:it"))
	testza.AssertEqual(t, 249*5+3, r.e.S.Doc.Primary().Head)
	first, last := r.e.S.View.VisibleLines(r.e.S.Rows.Count())
	testza.AssertTrue(t, first < 245 && last > 253, "%d to %d", first, last)
	testza.AssertFalse(t, r.e.GoTo(r.w, "x"))
	testza.AssertTrue(t, r.e.GoTo(r.w, "9999"))
	testza.AssertEqual(t, 2500, r.e.S.Doc.Primary().Head)
}

func TestScroll(t *testing.T) {
	r := newRig(t, "long: "+strings.Repeat("0123456789", 100)+"\n"+strings.Repeat("a: 1\n", 500), 600, 300)
	v := &r.e.S.View
	wheel := func(dx, dy float32, m gui.Modifier) {
		r.w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: r.e.x + 50, MouseY: 100, ScrollX: dx, ScrollY: dy, Modifiers: m})
		r.w.FrameFn()
	}
	wheel(0, -2, gui.ModShift)
	testza.AssertEqual(t, 6*v.CharWidth, v.ScrollX)
	// Of a long line only what shows is drawn.
	testza.AssertTrue(t, strings.HasPrefix(r.rows()[0], "0123") && len(r.rows()[0]) < 90, r.rows()[0])
	wheel(0, -3, gui.ModNone)
	testza.AssertEqual(t, float64(3*v.LineHeight), v.ScrollY)
	r.key(gui.KeyDown, gui.ModCtrl)
	testza.AssertEqual(t, float64(4*v.LineHeight), v.ScrollY)
	r.key(gui.KeyPageDown, gui.ModNone)
	testza.AssertEqual(t, v.PageLines(), r.e.S.Doc.Text().LineOf(r.e.S.Doc.Primary().Head))

	// At its end the wheel is for the page around the text.
	r.key(gui.KeyEnd, gui.ModCtrl)
	down := gui.Event{Type: gui.EventMouseScroll, MouseX: r.e.x + 50, MouseY: 100, ScrollY: -3}
	r.w.EventFn(&down)
	r.w.FrameFn()
	down.IsHandled = false
	r.w.EventFn(&down)
	testza.AssertFalse(t, down.IsHandled)
}

// A text that is not YAML has no colours, and nothing to fold.
func TestPlain(t *testing.T) {
	r := newRig(t, "a:\n  b: 1\nc: [x]\n", 600, 300)
	testza.AssertTrue(t, r.e.hasBody(0) && len(r.e.tokensOf(r.e.S.Rows.At(0))) > 0)
	r.e = New(r.e.S, Options{ID: "ed:it", Plain: true})
	r.w.SetView(r.e.View)
	r.w.TestRender(nil)
	testza.AssertFalse(t, r.e.hasBody(0) || r.e.Guides())
	testza.AssertEqual(t, []string{"a:", "  b: 1", "c: [x]"}, r.rows()[:3])
	for _, c := range r.w.Renderers() {
		testza.AssertTrue(t, c.Text == "" || c.X < r.e.x || c.TextStylePtr.Color == r.e.c.Fg, c.Text)
	}
	r.key(gui.KeyLeftBracket, gui.ModCtrl|gui.ModAlt)
	testza.AssertEqual(t, 4, r.e.S.Rows.Count())
}

func TestWrap(t *testing.T) {
	words := strings.Repeat("word ", 60)
	r := newRig(t, strings.Repeat("a: 1\n", 100)+"long: "+words+"\n"+strings.Repeat("b: 2\n", 100), 600, 300)
	v := &r.e.S.View
	v.ScrollY = float64(100 * v.LineHeight)
	r.e.SetWrap(r.w, true)
	r.w.TestRender(nil)
	rows := r.rows()
	testza.AssertTrue(t, strings.HasPrefix(rows[0], "long: word"))
	testza.AssertTrue(t, strings.HasPrefix(rows[1], "word word"))
	testza.AssertEqual(t, "long: "+strings.TrimSpace(words), strings.TrimSpace(strings.Join(rows[:slices.Index(rows, "b: 2")], "")))
	r.e.SetWrap(r.w, false)
	r.w.TestRender(nil)
	testza.AssertEqual(t, float64(100*v.LineHeight), v.ScrollY)
}

// At rest nothing is drawn, focused or not, with the search open or not.
func TestRest(t *testing.T) {
	r := newRig(t, strings.Repeat(object+"---\n", 200), 900, 300)
	r.key(gui.KeyF, gui.ModCtrl)
	r.typeIn("ed:it:find", "web")
	r.until("the matches", func() bool { return r.e.S.Search.Ready(r.e.S.Doc.TextVersion()) })
	for _, focus := range []string{"ed:it", "ed:it:find"} {
		testza.AssertNoError(t, r.w.TestFocus(focus))
		r.w.TestRender(nil)
		r.w.FrameFn()
		draws := r.e.Draws
		frames := 0
		for range 40 {
			if r.w.FrameFn() {
				frames++
			}
			time.Sleep(5 * time.Millisecond)
		}
		testza.AssertEqual(t, draws, r.e.Draws)
		if focus == "ed:it" {
			testza.AssertEqual(t, 0, frames)
		}
	}
}

func TestContrast(t *testing.T) {
	for c, on := range map[*syntax]*look.Colors{&dark: &look.Dark, &light: &look.Light} {
		for i, ink := range []gui.Color{c.key, c.str, c.number, c.atom, c.comment, c.punct, c.meta, c.block} {
			if got := look.Contrast(ink, on.Bg); got < 4.5 {
				t.Errorf("dark %v: colour %d has %.2f", on.Dark, i, got)
			}
		}
	}
}

// The YAML of another object takes the place of the one before, under the same ID,
// and is drawn.
func TestAnotherTextInItsPlace(t *testing.T) {
	r := newRig(t, "kind: Pod\n", 900, 500)
	r.w.SetView(func(w *gui.Window) gui.View { return r.e.View(w) })
	r.w.TestRender(nil)
	for i := range 4 {
		e := New(core.NewSession(fmt.Sprintf("kind: Service %d\n", i)), Options{ID: "ed:it", Label: "YAML"})
		e.focused = r.e.focused
		r.e = e
		r.w.InvalidateLayout()
		r.w.FrameFn()
		testza.AssertTrue(t, r.e.Draws > 0, "the %d. text is not on screen", i+2)
	}
}
