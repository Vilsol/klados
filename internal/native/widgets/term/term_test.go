package term

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/term"
)

type app struct{ tw *Terminal }

type sink struct{ b strings.Builder }

func (s *sink) take() string { v := s.b.String(); s.b.Reset(); return v }

func newTestTerminal(t testing.TB, w, h int) (*gui.Window, *Terminal, *sink, *[2]int) {
	t.Helper()
	out := &sink{}
	size := &[2]int{}
	term := core.New(core.Options{Cols: 80, Rows: 24})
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
	if cols != int(tw.width/cw) || rows != int(tw.height/ch) || tw.width < 780 || tw.height < 490 {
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
	tw.T.StartSelection(core.Pos{Row: top, Col: 6}, core.SelectWord)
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
	if tw.Bands != 1 {
		t.Fatalf("one row changed, %d bands drawn", tw.Bands)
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

// Every move of the pointer shows in the next frame, though the program says
// nothing, and above the grid the selection goes on into the scrollback.
func TestDragShowsAtOnce(t *testing.T) {
	win, tw, _, _ := newTestTerminal(t, 800, 500)
	for i := range 300 {
		fmt.Fprintf(tw.T, "line %d\r\n", i)
	}
	win.TestRender(nil)
	cw, ch := tw.CellSize()
	send := func(kind gui.EventType, col, row float32) {
		win.EventFn(&gui.Event{Type: kind, MouseX: tw.originX + (col+0.5)*cw, MouseY: tw.originY + (row+0.5)*ch, MouseButton: gui.MouseLeft})
		win.FrameFn()
	}
	send(gui.EventMouseDown, 2, 10)
	for _, row := range []int{4, 12, 7} {
		send(gui.EventMouseMove, 3, float32(row))
		for i, sel := range tw.selRows {
			if got, want := sel[1] > sel[0], i >= min(row, 10) && i <= max(row, 10); got != want {
				t.Fatalf("the pointer is in row %d, and row %d is selected: %v", row, i, got)
			}
		}
	}
	_, top, _ := tw.ScrollState()
	send(gui.EventMouseMove, 3, -2)
	if _, now, _ := tw.ScrollState(); now >= top {
		t.Fatalf("still at row %d of %d", now, top)
	}
	send(gui.EventMouseUp, 3, -2)
	if s := tw.T.SelectedText(); !strings.HasPrefix(s, "e 2") || !strings.Contains(s, "\nline 2") {
		t.Fatalf("selected %q", s)
	}
}

// Another theme: its colours, and what the program is told of them.
func TestTheme(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(gui.ThemeDark) })
	win, tw, _, _ := newTestTerminal(t, 600, 300)
	win.SetTheme(look.ThemeLight)
	win.TestRender(nil)
	if got := tw.T.Palette()[1]; got != hex(look.Light.ANSI[1]) {
		t.Fatalf("red is %06x", got)
	}
}

// TestScreenshot keeps a picture in NATIVE_SCREENSHOTS, and looks at pixels
// where the cells are. It needs fonts, as the client does.
func TestScreenshot(t *testing.T) {
	dir := os.Getenv("NATIVE_SCREENSHOTS")
	if dir == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	win, tw, _, _ := newTestTerminal(t, 600, 300)
	tw.T.WriteString("\x1b[41m    \x1b[0m plain \x1b[1;32mbold green\x1b[0m 中文 👩‍💻\r\n\x1b[7minverse\x1b[0m")
	win.TestRender(nil)
	if err := soft.RenderToPNG(win, 2, filepath.Join(dir, "terminal.png")); err != nil {
		t.Fatal(err)
	}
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
	if r, g, b := at(30, 5); gui.RGB(uint8(r), uint8(g), uint8(b)) != look.Current().Bg {
		t.Fatalf("empty cell is %d,%d,%d, want the theme background", r, g, b)
	}
}

// BenchmarkRedraw is a full-screen program at 4K that changes every cell.
func BenchmarkRedraw(b *testing.B) {
	win, tw, _, _ := newTestTerminal(b, 3840, 2160)
	cols, rows := tw.T.Size()
	frames := make([]string, 8)
	for f := range frames {
		var out strings.Builder
		for y := range rows {
			fmt.Fprintf(&out, "\x1b[%d;1H\x1b[38;5;%dm", y+1, (f+y)%256)
			for x := range cols {
				out.WriteByte(byte('a' + (x+y+f)%26))
			}
		}
		frames[f] = out.String()
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		tw.T.WriteString(frames[i%len(frames)])
		tw.Wake()
		win.FrameFn()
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

// All keys are the program's, also those that go elsewhere in the rest of the
// client, until Ctrl+Shift+M.
func TestTheWayOut(t *testing.T) {
	win, tw, out, _ := newTestTerminal(t, 800, 500)
	key := func(k gui.KeyCode, m gui.Modifier) {
		t.Helper()
		if err := win.TestKey("term", k, m); err != nil {
			t.Fatal(err)
		}
		win.TestRender(nil)
	}
	key(gui.KeyTab, 0)
	key(gui.KeyEscape, 0)
	key(gui.KeyPageDown, gui.ModCtrl)
	key(gui.KeyK, gui.ModCtrl)
	if got := out.take(); got != "\t\x1b\x1b[6;5~\x0b" || !tw.Grabs(win) {
		t.Fatalf("sent %q, grabs %v", got, tw.Grabs(win))
	}
	key(gui.KeyM, gui.ModCtrl|gui.ModShift)
	if tw.Grabs(win) || !tw.Leaves() {
		t.Fatal("no way out")
	}
	key(gui.KeyTab, 0)
	if got := out.take(); got != "" {
		t.Fatalf("sent %q on the way out", got)
	}
	key(gui.KeyM, gui.ModCtrl|gui.ModShift)
	key(gui.KeyTab, 0)
	if got := out.take(); got != "\t" || !tw.Grabs(win) {
		t.Fatalf("sent %q once it stays", got)
	}
	tw.Over = true
	key(gui.KeyA, gui.ModCtrl)
	if got := out.take(); got != "" || tw.Grabs(win) {
		t.Fatalf("sent %q to a program that is over", got)
	}
}

// Only places of the web are opened, only by Ctrl+click, and the user sees which:
// the text of a link may say another one.
func TestLinks(t *testing.T) {
	win, tw, _, _ := newTestTerminal(t, 800, 500)
	var opened []string
	tw.opt.OnOpenLink = func(_ *gui.Window, uri string) { opened = append(opened, uri) }
	tw.T.WriteString("\x1b]8;;https://evil.example/x\x07https://good.example\x1b]8;;\x07\r\n" +
		"\x1b]8;;file:///etc/passwd\x07file\x1b]8;;\x07\r\nsee (https://plain.example/a), or\r\n")
	win.TestRender(nil)
	w, h := tw.CellSize()
	at := func(row, col int, mods gui.Modifier) string {
		x, y := tw.originX+(float32(col)+0.5)*w, tw.originY+(float32(row)+0.5)*h
		win.EventFn(&gui.Event{Type: gui.EventMouseMove, MouseButton: gui.MouseInvalid, MouseX: x, MouseY: y, Modifiers: mods})
		shown := tw.hoverURI
		win.EventFn(&gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseLeft, MouseX: x, MouseY: y, Modifiers: mods})
		win.EventFn(&gui.Event{Type: gui.EventMouseUp, MouseButton: gui.MouseLeft, MouseX: x, MouseY: y, Modifiers: mods})
		return shown
	}
	for _, c := range []struct {
		row, col int
		mods     gui.Modifier
		want     string
	}{{0, 3, 0, ""}, {0, 3, gui.ModCtrl, "https://evil.example/x"}, {1, 1, gui.ModCtrl, ""}, {2, 10, gui.ModCtrl, "https://plain.example/a"}} {
		opened = nil
		win.TestRender(nil)
		shown := at(c.row, c.col, c.mods)
		if shown != c.want || strings.Join(opened, " ") != c.want {
			t.Errorf("row %d: shows %q, opens %q, want %q", c.row, shown, opened, c.want)
		}
	}
}

// A hidden terminal asks for no frames.
func TestHidden(t *testing.T) {
	win, tw, _, _ := newTestTerminal(t, 800, 500)
	tw.Hide(win)
	tw.T.WriteString("news\r\n")
	tw.Wake()
	if tw.wake.Load() {
		t.Fatal("asked for a frame")
	}
	win.TestRender(nil)
	if !strings.HasPrefix(tw.snap[0].Text(0), "n") {
		t.Fatal("not there when it is shown again")
	}
}

// The text of terminals and logs is as large as the size of the window's text says.
func TestTextSize(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(gui.ThemeDark) })
	win, _, _, _ := newTestTerminal(t, 600, 300)
	var p Painter
	height := func(size int) float32 {
		win.SetTheme(look.Theme(true, size, look.Own{}))
		p.Setup(win, FontSize)
		return p.CellH
	}
	usual := height(look.UsualSize)
	if large := height(2 * look.UsualSize); large < 1.8*usual || large > 2.2*usual {
		t.Fatalf("a row is %.0f high, and %.0f with text twice as large", usual, large)
	}
}
