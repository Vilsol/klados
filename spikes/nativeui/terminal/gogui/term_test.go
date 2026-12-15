package gogui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
)

type app struct{ tw *Terminal }

type sink struct{ b strings.Builder }

func (s *sink) take() string { v := s.b.String(); s.b.Reset(); return v }

func newTestTerminal(t *testing.T, w, h int) (*gui.Window, *Terminal, *sink, *[2]int) {
	t.Helper()
	out := &sink{}
	size := &[2]int{}
	term := terminal.New(terminal.Options{Cols: 80, Rows: 24})
	tw := New(term, Options{ID: "term", Input: func(b []byte) { out.b.Write(b) }, OnResize: func(c, r int) { size[0], size[1] = c, r }})
	win := gui.NewTestWindow(t, gui.WindowCfg{State: &app{tw: tw}, Width: w, Height: h})
	win.TestRender(func(w *gui.Window) gui.View { return gui.State[app](w).tw.View(w) })
	win.TestRender(nil) // sizes are known after the first pass
	win.TestRender(nil) // the resize takes effect
	if err := win.TestFocus("term"); err != nil {
		t.Fatal(err)
	}
	win.TestRender(nil)
	out.take() // the focus report, if any
	return win, tw, out, size
}

func TestTypingAndKeysReachTheProgram(t *testing.T) {
	win, _, out, _ := newTestTerminal(t, 800, 500)
	if err := win.TestType("term", "ls -la"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []struct {
		k gui.KeyCode
		m gui.Modifier
	}{{gui.KeyEnter, 0}, {gui.KeyUp, 0}, {gui.KeyC, gui.ModCtrl}, {gui.KeyD, gui.ModCtrl}, {gui.KeyTab, gui.ModShift}, {gui.KeyF5, 0}, {gui.KeyLeft, gui.ModCtrl}} {
		if err := win.TestKey("term", k.k, k.m); err != nil {
			t.Fatal(err)
		}
	}
	if got := out.take(); got != "ls -la\r\x1b[A\x03\x04\x1b[Z\x1b[15~\x1b[1;5D" {
		t.Fatalf("sent %q", got)
	}
}

func TestResizeFollowsTheWidget(t *testing.T) {
	_, tw, _, size := newTestTerminal(t, 800, 500)
	cw, ch := tw.CellSize()
	cols, rows := tw.T.Size()
	if size[0] != cols || size[1] != rows {
		t.Fatalf("OnResize %v, terminal %dx%d", size, cols, rows)
	}
	if cols != int((tw.width-tw.sbW)/cw) || rows != int(tw.height/ch) || tw.width < 790 || tw.height < 490 {
		t.Fatalf("%dx%d does not fill %.0fx%.0f with %.1fx%.1f cells", cols, rows, tw.width, tw.height, cw, ch)
	}
}

func TestCopyPasteAndSelection(t *testing.T) {
	win, tw, out, _ := newTestTerminal(t, 800, 500)
	tw.T.WriteString("hello world\r\n")
	win.TestRender(nil)
	var clip string
	win.SetClipboardFn(func(s string) { clip = s })
	win.SetClipboardGetFn(func() string { return "pasted\ntext" })
	tw.T.Lock()
	top := tw.T.ScreenTop()
	tw.T.Unlock()
	tw.T.StartSelection(terminal.Pos{Row: top, Col: 6}, terminal.SelectWord)
	if err := win.TestKey("term", gui.KeyC, gui.ModCtrl|gui.ModShift); err != nil {
		t.Fatal(err)
	}
	if clip != "world" {
		t.Fatalf("copied %q", clip)
	}
	// Ctrl+C with a selection copies instead of sending ^C.
	if err := win.TestKey("term", gui.KeyC, gui.ModCtrl); err != nil {
		t.Fatal(err)
	}
	if got := out.take(); got != "" {
		t.Fatalf("ctrl+c with a selection sent %q", got)
	}
	if err := win.TestKey("term", gui.KeyC, gui.ModCtrl); err != nil {
		t.Fatal(err)
	}
	if got := out.take(); got != "\x03" {
		t.Fatalf("ctrl+c without a selection sent %q", got)
	}
	tw.T.WriteString("\x1b[?2004h")
	if err := win.TestKey("term", gui.KeyV, gui.ModCtrl|gui.ModShift); err != nil {
		t.Fatal(err)
	}
	if got := out.take(); got != "\x1b[200~pasted\rtext\x1b[201~" {
		t.Fatalf("paste sent %q", got)
	}
}

func TestScrollbackViewAndDamage(t *testing.T) {
	win, tw, _, _ := newTestTerminal(t, 800, 500)
	for i := range 300 {
		fmt.Fprintf(tw.T, "line %d\r\n", i)
	}
	win.TestRender(nil)
	if !tw.Following() {
		t.Fatal("follows output")
	}
	if err := win.TestKey("term", gui.KeyPageUp, gui.ModShift); err != nil {
		t.Fatal(err)
	}
	win.TestRender(nil)
	first, top, screen := tw.ScrollState()
	if tw.Following() || top >= screen || first != 0 {
		t.Fatalf("scrolled back: first %d top %d screen %d", first, top, screen)
	}
	// Output while scrolled back keeps the view where it is.
	tw.T.WriteString("more\r\n")
	win.TestRender(nil)
	if _, top2, _ := tw.ScrollState(); top2 != top {
		t.Fatalf("view moved from %d to %d", top, top2)
	}
	// Typing returns to the live screen.
	_ = win.TestType("term", "x")
	win.TestRender(nil)
	if !tw.Following() {
		t.Fatal("typing should follow again")
	}
	// One changed row redraws one band.
	tw.T.WriteString("y")
	win.TestRender(nil)
	if tw.LastBands != 1 {
		t.Fatalf("one row changed, %d rows copied", tw.LastBands)
	}
}

func TestMouseReportingAndWheel(t *testing.T) {
	win, tw, out, _ := newTestTerminal(t, 800, 500)
	tw.T.WriteString("\x1b[?1000h\x1b[?1006h")
	win.TestRender(nil)
	cw, ch := tw.CellSize()
	ctx := gui.EventCtx{Window: win, Event: &gui.Event{MouseX: cw*5 + 1, MouseY: ch*2 + 1, MouseButton: gui.MouseLeft}}
	tw.onPress(ctx)
	if got := out.take(); got != "\x1b[<0;6;3M" {
		t.Fatalf("press %q", got)
	}
	win.MouseUnlock()
	tw.onScroll(gui.EventCtx{Window: win, Event: &gui.Event{ScrollY: 3, MouseX: 1, MouseY: 1}})
	if got := out.take(); got != strings.Repeat("\x1b[<64;1;1M", 3) {
		t.Fatalf("wheel %q", got)
	}
	// less in the alternate screen: the wheel becomes arrow keys.
	tw.T.WriteString("\x1b[?1000l\x1b[?1049h\x1b[?1007h")
	win.TestRender(nil)
	tw.onScroll(gui.EventCtx{Window: win, Event: &gui.Event{ScrollY: -1}})
	if got := out.take(); got != "\x1b[B" {
		t.Fatalf("alt scroll %q", got)
	}
}

// TestDrawsCells renders a coloured screen with the CPU renderer and
// checks pixels where the cells are. It needs a font: run it in the
// spike's gogui shell (the spike:terminal:test task does), which puts
// DejaVu on XDG_DATA_DIRS.
func TestDrawsCells(t *testing.T) {
	win, tw, _, _ := newTestTerminal(t, 600, 300)
	tw.T.WriteString("\x1b[41m    \x1b[0m plain \x1b[1;32mbold green\x1b[0m 中文 👩‍💻\r\n\x1b[7minverse\x1b[0m")
	win.TestRender(nil)
	img, err := soft.RenderToImage(win, 1)
	if err != nil {
		t.Fatal(err)
	}
	cw, ch := tw.CellSize()
	at := func(col, row int) (uint32, uint32, uint32) {
		r, g, b, _ := img.At(int(cw*float32(col)+cw/2), int(ch*float32(row)+ch/2)).RGBA()
		return r >> 8, g >> 8, b >> 8
	}
	if r, g, b := at(1, 0); r < 200 || g > 100 || b > 100 {
		t.Fatalf("red background cell is %d,%d,%d", r, g, b)
	}
	if r, g, b := at(30, 5); r != 0x0f || g != 0x17 || b != 0x2a {
		t.Fatalf("empty cell is %d,%d,%d, want the theme background", r, g, b)
	}
	if !inkIn(img, int(cw*6), 0, int(cw*11), int(ch)) {
		t.Fatal("no text drawn for 'plain'")
	}
}

func inkIn(img image.Image, x0, y0, x1, y1 int) bool {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r>>8 > 0x80 && g>>8 > 0x80 && b>>8 > 0x80 {
				return true
			}
		}
	}
	return false
}

// TestFullScreenRedrawCost draws a 4K-sized screen (480x135 cells) whose
// every cell changes, as a full-screen program's redraw, and reports the
// widget's share of a frame (the bands' OnDraw).
func TestFullScreenRedrawCost(t *testing.T) {
	win, tw, _, _ := newTestTerminal(t, 3840, 2160)
	cols, rows := tw.T.Size()
	var worst time.Duration
	for f := range 10 {
		var b strings.Builder
		b.WriteString("\x1b[H")
		for y := range rows {
			fmt.Fprintf(&b, "\x1b[%d;1H\x1b[38;5;%dm", y+1, (f+y)%256)
			for x := range cols {
				b.WriteByte(byte('a' + (x+y+f)%26))
			}
		}
		tw.T.WriteString(b.String())
		start := time.Now()
		win.TestRender(nil)
		worst = max(worst, time.Since(start))
	}
	t.Logf("%dx%d cells, every cell new: worst frame (view, layout, all bands' OnDraw) %v", cols, rows, worst)
	if cols < 400 || rows < 100 {
		t.Fatalf("grid %dx%d is not 4K-sized", cols, rows)
	}
}

func TestFontSizeResizesTheGrid(t *testing.T) {
	win, tw, _, size := newTestTerminal(t, 800, 500)
	cols, rows := tw.T.Size()
	tw.SetFontSize(20)
	win.TestRender(nil)
	win.TestRender(nil)
	win.TestRender(nil)
	c2, r2 := tw.T.Size()
	if c2 >= cols || r2 >= rows || size[0] != c2 || size[1] != r2 {
		t.Fatalf("13 px %dx%d, 20 px %dx%d, told %v", cols, rows, c2, r2, *size)
	}
}
