package logview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/logview"
)

type rig struct {
	testing.TB
	*Log
	w      *gui.Window
	clip   string
	starts int
	lines  int
}

func open(t testing.TB, width, height, lines int) *rig {
	r := &rig{TB: t}
	r.w = gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height})
	r.w.SetClipboardFn(func(s string) { r.clip = s })
	v := core.NewView(core.NewStore(core.DefaultLimits), func(fn func()) { r.w.QueueCommand(func(*gui.Window) { fn() }) }, func() { r.Changed(r.w) })
	r.Log = New(v, Options{ID: "log", Label: "Log of web", OnStart: func() { r.starts++ }})
	r.add(lines)
	r.w.TestRender(func(w *gui.Window) gui.View { return r.View(w) })
	r.w.FrameFn()
	testza.AssertNoError(t, r.w.TestFocus("log"))
	return r
}

// add has the log grow, as a cluster would write it.
func (r *rig) add(n int) {
	for range n {
		at, text := podlogs.Line(r.lines)
		r.V.S.Append(core.Line{Time: at, Text: []byte(text)})
		r.lines++
	}
	r.Changed(r.w)
}

func (r *rig) key(k gui.KeyCode, mods gui.Modifier) {
	r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: k, Modifiers: mods})
	r.w.FrameFn()
}

// mouse is at a column and row of the text.
func (r *rig) mouse(kind gui.EventType, col, row float32) {
	r.w.EventFn(&gui.Event{Type: kind, MouseX: r.x + gutter() + (col+0.5)*r.p.CellW, MouseY: r.y + (row+0.5)*r.p.CellH, MouseButton: gui.MouseLeft})
}

func (r *rig) until(what string, done func() bool) {
	r.Helper()
	for late := time.Now().Add(30 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(late) {
			r.Fatalf("waited in vain for %s", what)
		}
		r.w.FrameFn()
	}
}

func (r *rig) selectedRows() (from, to int) {
	from = -1
	for i, row := range r.V.Rows() {
		if _, _, ok := r.V.SelectedCols(&row); ok {
			if from < 0 {
				from = i
			}
			to = i
		}
	}
	return from, to
}

// Every move of the pointer is drawn in the next frame, though nothing is
// written meanwhile: the spike drew it with the next line that came.
func TestDragIsDrawnAtOnce(t *testing.T) {
	r := open(t, 900, 600, 500)
	r.mouse(gui.EventMouseDown, 5, 10)
	r.w.FrameFn()
	for _, row := range []int{20, 3, 15, 10, 25} {
		was := r.Draws
		r.mouse(gui.EventMouseMove, 9, float32(row))
		r.w.FrameFn()
		testza.AssertEqual(t, was+1, r.Draws)
		from, to := r.selectedRows()
		testza.AssertEqual(t, [2]int{min(row, 10), max(row, 10)}, [2]int{from, to})
	}
	r.w.FrameFn()
	drawn := r.Draws
	r.Changed(r.w)
	r.w.FrameFn()
	testza.AssertEqual(t, drawn, r.Draws, "nothing changed, nothing is drawn")

	// Beyond the edge it scrolls on by itself, and ends with the button.
	r.mouse(gui.EventMouseMove, 9, -4)
	_, _, first := r.V.Place()
	r.until("the first line", func() bool {
		_, _, now := r.V.Place()
		return now < first-20
	})
	r.mouse(gui.EventMouseUp, 9, -4)
	r.key(gui.KeyC, gui.ModCtrl)
	testza.AssertTrue(t, strings.Count(r.clip, "\n") > 30)
}

func TestKeys(t *testing.T) {
	r := open(t, 900, 600, 500)
	page, lines, first := r.V.Place()
	testza.AssertTrue(t, page > 20 && lines == 500 && first == 500-page)
	says := func() string { return r.says() }
	testza.AssertTrue(t, strings.HasPrefix(says(), "500 lines, following. "), says())

	r.key(gui.KeyPageUp, 0)
	r.key(gui.KeyUp, 0)
	drawn := r.Draws
	r.add(3)
	r.w.FrameFn()
	testza.AssertEqual(t, drawn, r.Draws, "lines that are not in view are not drawn")
	testza.AssertTrue(t, strings.HasPrefix(says(), "503 lines, 3 new below. "), says())
	testza.AssertNoError(t, r.w.TestClick("log:end"))
	testza.AssertTrue(t, r.V.Follow() && r.w.IsFocus("log"))

	r.key(gui.KeyHome, 0)
	testza.AssertEqual(t, 0, r.starts)
	r.key(gui.KeyUp, 0)
	testza.AssertEqual(t, 1, r.starts, "the user wants what is before the first line")
	r.key(gui.KeyEnd, 0)
	testza.AssertTrue(t, r.V.Follow())
	r.key(gui.KeyUp, gui.ModShift)
	r.key(gui.KeyUp, gui.ModShift)
	r.key(gui.KeyC, gui.ModCtrl)
	testza.AssertEqual(t, 1, strings.Count(r.clip, "\n"))
	r.key(gui.KeyA, gui.ModCtrl)
	r.key(gui.KeyC, gui.ModCtrl)
	testza.AssertEqual(t, 502, strings.Count(r.clip, "\n"))
	r.key(gui.KeyEscape, 0)
	testza.AssertFalse(t, r.V.Selected())
}

func TestSearch(t *testing.T) {
	r := open(t, 900, 600, 500)
	r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyF, Modifiers: gui.ModCtrl})
	testza.AssertTrue(t, r.Shortcut(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyF, Modifiers: gui.ModCtrl}, r.w))
	r.w.FrameFn()
	r.w.FrameFn()
	testza.AssertTrue(t, r.Types(r.w))
	testza.AssertNoError(t, r.w.TestType("log:find", "error"))
	r.until("the lines", func() bool { _, n, busy := r.V.Found(); return n > 0 && !busy })
	r.key(gui.KeyEnter, 0)
	at, n, _ := r.V.Found()
	testza.AssertTrue(t, at > 0)
	testza.AssertTrue(t, strings.Contains(strings.ToLower(r.says()), "error"), r.says())
	r.key(gui.KeyEnter, gui.ModShift)
	before, _, _ := r.V.Found()
	testza.AssertEqual(t, (at-2+n)%n+1, before)
	testza.AssertNoError(t, r.w.TestClick("log:only"))
	r.w.FrameFn()
	testza.AssertEqual(t, n, r.V.Lines())
	testza.AssertNoError(t, r.w.TestFocus("log:find"))
	r.key(gui.KeyEscape, 0)
	r.w.FrameFn()
	testza.AssertTrue(t, r.w.IsFocus("log") && r.V.Lines() == 500)
}

func TestScreenshots(t *testing.T) {
	dir := os.Getenv("NATIVE_SCREENSHOTS")
	if dir == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	t.Cleanup(func() { gui.SetTheme(gui.ThemeDark) })
	for name, theme := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		gui.SetTheme(theme)
		r := open(t, 1280, 600, 300)
		r.V.SetWrap(true)
		r.V.SetTimestamps(true)
		r.V.S.Append(core.Line{Text: []byte("── The container was restarted ──"), Note: true})
		r.add(20)
		r.OpenFind(r.w)
		r.V.Search(core.Query{Text: "items/9"})
		r.until("the lines", func() bool { _, n, busy := r.V.Found(); return n > 0 && !busy })
		r.V.Step(true)
		r.mouse(gui.EventMouseDown, 40, 3)
		r.mouse(gui.EventMouseMove, 60, 6)
		r.mouse(gui.EventMouseUp, 60, 6)
		r.w.FrameFn()
		testza.AssertNoError(t, soft.RenderToPNG(r.w, 1, filepath.Join(dir, "log-"+name+".png")))
	}
}

// BenchmarkLog has the frames of a 4K window: a drag up and down as fast as the
// pointer goes, and an end that is followed while 10,000 lines a second come.
// late is how many moves were not drawn in the next frame.
func BenchmarkLog(b *testing.B) {
	for _, wrap := range []bool{false, true} {
		r := open(b, 3840, 2160, 100_000)
		r.V.SetWrap(wrap)
		b.Run(fmt.Sprintf("drag/wrap=%v", wrap), func(b *testing.B) {
			b.ReportAllocs()
			r.mouse(gui.EventMouseDown, 30, 60)
			late := 0
			for i := 0; b.Loop(); i++ {
				was := r.Draws
				r.mouse(gui.EventMouseMove, 30, float32((i*37)%110))
				r.w.FrameFn()
				if r.Draws == was {
					late++
				}
			}
			r.mouse(gui.EventMouseUp, 30, 60)
			b.ReportMetric(float64(late)/float64(b.N), "late")
		})
		b.Run(fmt.Sprintf("follow/wrap=%v", wrap), func(b *testing.B) {
			b.ReportAllocs()
			r.V.ToEnd()
			for b.Loop() {
				r.add(167)
				r.w.FrameFn()
			}
			b.ReportMetric(float64(r.V.S.Bytes())/1e6, "MB")
		})
	}
}

// TestAJSONLineOpens with the keyboard and with the mouse, and says so.
func TestAJSONLineOpens(t *testing.T) {
	r := open(t, 800, 300, 0)
	for _, text := range []string{"plain", `{"level":"warn","msg":"slow","took_ms":812}`, "after it"} {
		r.V.S.Append(core.Line{Text: []byte(text)})
	}
	r.Changed(r.w)
	r.w.FrameFn()
	testza.AssertFalse(t, strings.Contains(r.says(), "Enter"), r.says())
	r.key(gui.KeyUp, gui.ModCtrl) // selects the last line
	r.key(gui.KeyUp, gui.ModCtrl)
	testza.AssertEqual(t, `3 lines, following. Enter opens its fields. {"level":"warn","msg":"slow","took_ms":812}`, r.says())
	r.key(gui.KeyEnter, 0)
	testza.AssertTrue(t, strings.Contains(r.says(), "Its fields are open"), r.says())
	testza.AssertEqual(t, 3, r.V.Rows()[4].Sub, "took_ms is the fourth row of the line")
	r.key(gui.KeyC, gui.ModCtrl)
	testza.AssertEqual(t, `{"level":"warn","msg":"slow","took_ms":812}`, r.clip)
	r.key(gui.KeyEnter, 0)
	testza.AssertFalse(t, r.V.Opened())

	click := func(col, row float32) {
		r.mouse(gui.EventMouseDown, col, row)
		r.mouse(gui.EventMouseUp, col, row)
		r.w.FrameFn()
	}
	click(-1.5, 1)
	testza.AssertTrue(t, r.V.Opened())
	click(-1.5, 2) // beside a field
	testza.AssertTrue(t, r.V.Opened())
	click(-1.5, 1)
	testza.AssertFalse(t, r.V.Opened())
}

// The log of another pod takes the place of the one before, under the same ID, and
// is drawn, however often either was drawn already.
func TestAnotherLogInItsPlace(t *testing.T) {
	r := open(t, 900, 500, 20)
	first := r.Log
	for i := range 4 {
		v := core.NewView(core.NewStore(core.DefaultLimits), func(func()) {}, func() {})
		v.S.Append(core.Line{Text: []byte("of another pod")})
		r.Log = New(v, Options{ID: "log", Label: "Log of db"})
		r.Log.focused = first.focused
		r.Changed(r.w)
		r.w.FrameFn()
		testza.AssertEqual(t, 1, r.Draws, "the %d. log is not on screen", i+2)
	}
}
