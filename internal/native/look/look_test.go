package look

import (
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

func TestContrast(t *testing.T) {
	testza.AssertTrue(t, Contrast(gui.Hex(0x000000), gui.Hex(0xffffff)) > 20.9)
	all := map[string]*Colors{"dark": &Dark, "light": &Light}
	for _, accent := range []string{"#6366f1", "#ec4899", "#eab308", "#22c55e", "#06b6d4", "#000000", "#ffffff", "#ff0000", "#00ff00", "#0000ff", "#808080"} {
		all["dark, "+accent], all["light, "+accent] = Dark.with(Own{Accent: accent}), Light.with(Own{Accent: accent})
	}
	for name, c := range all {
		check := func(what string, text, under gui.Color) {
			if got := Contrast(text, under); got < 4.5 {
				t.Errorf("%s: %s has %.2f", name, what, got)
			}
		}
		bg := map[string]gui.Color{"bg": c.Bg, "surface": c.Surface}
		for on, under := range bg {
			for what, text := range map[string]gui.Color{"link": c.Link, "info": c.Info, "warn": c.Warn, "bad": c.Bad} {
				check(what+" on "+on, text, under)
			}
		}
		bg["hover"], bg["selected"], bg["selected, idle"] = c.Hover, c.Selected, c.SelectedIdle
		for on, under := range bg {
			check("fg on "+on, c.Fg, under)
			check("muted on "+on, c.Muted, under)
			for i, tone := range append(c.Tones[:], c.Violet, c.Teal) {
				check(fmt.Sprint("tone ", i, " on ", on), tone.Text, Over(tone.Fill, under))
			}
		}
		for i, color := range c.ANSI[1:] {
			check(fmt.Sprint("ANSI ", i+1, " on bg"), color, c.Bg)
		}
		for what, under := range map[string]gui.Color{"selected text": c.TextSelected, "match": c.Match, "match now": c.MatchNow} {
			check("fg on "+what, c.Fg, under)
		}
		for i, color := range c.Series {
			if got := min(Contrast(color, c.Bg), Contrast(color, c.Surface)); got < 3 {
				t.Errorf("%s: series %d has %.2f", name, i, got)
			}
		}
		check("white on fill", White, c.Fill)
		if got := Contrast(c.Accent, c.Bg); got < 3 {
			t.Errorf("%s: the accent has %.2f", name, got)
		}
		check("white on hot fill", White, c.FillHot)
	}
}

func TestCurrent(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(gui.ThemeDark) })
	gui.SetTheme(gui.ThemeLight)
	testza.AssertFalse(t, Current().Dark)
	gui.SetTheme(gui.ThemeDark)
	testza.AssertTrue(t, Current().Dark)
	gui.SetTheme(ThemeLight)
	testza.AssertEqual(t, &Light, Current())
	gui.SetTheme(ThemeDark)
	testza.AssertEqual(t, &Dark, Current())
}

func TestThumb(t *testing.T) {
	b := Bar{least: float64(BarThumb.Px())}
	_, _, ok := b.thumb(100, 50, 50, 0)
	testza.AssertFalse(t, ok, "all is in view")
	for _, c := range []struct{ track, size, content, pos, at, length float64 }{
		{100, 100, 200, 0, 0, 50},
		{100, 100, 200, 100, 50, 50},
		{100, 100, 200, 150, 50, 50}, // never off the track
		{100, 100, 1e7, 0, 0, b.least},
		{100, 100, 1e7, 1e7 - 100, 100 - b.least, b.least},
	} {
		at, length, ok := b.thumb(c.track, c.size, c.content, c.pos)
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, [2]float64{c.at, c.length}, [2]float64{at, length})
	}
}

// The thumb follows the pointer, and beside it a press turns a page.
func TestBar(t *testing.T) {
	for _, across := range []bool{false, true} {
		t.Run(fmt.Sprint("across ", across), func(t *testing.T) {
			pos, version := 0.0, uint64(0)
			b := Bar{
				ID: "bar", Across: across,
				Range: func() (float64, float64, float64) { return 100, 1000, pos },
			}
			b.Scroll = func(w *gui.Window, to float64) {
				pos = min(max(to, 0), 900)
				version++
				w.InvalidateLayout()
			}
			w := gui.NewTestWindow(t, gui.WindowCfg{Width: 300, Height: 300, OnInit: func(w *gui.Window) {
				w.SetView(func(*gui.Window) gui.View {
					return gui.Column(gui.ContainerCfg{
						Sizing: gui.FillFill, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
						Content: []gui.View{b.View(&Dark, func() uint64 { return version })},
					})
				})
			}})
			w.TestRender(nil)
			send := func(kind gui.EventType, along float32) {
				e := gui.Event{Type: kind, MouseX: 6, MouseY: along}
				if across {
					e.MouseX, e.MouseY = along, 6
				}
				w.EventFn(&e)
				w.FrameFn()
			}
			// A track of 300 with a thumb of 32: 268 to go for 900.
			send(gui.EventMouseDown, 16)
			send(gui.EventMouseMove, 16+134)
			testza.AssertEqual(t, 450.0, pos)
			send(gui.EventMouseMove, 5000)
			testza.AssertEqual(t, 900.0, pos)
			send(gui.EventMouseUp, 5000)
			send(gui.EventMouseMove, 10)
			testza.AssertEqual(t, 900.0, pos, "let go of")
			send(gui.EventMouseDown, 20)
			send(gui.EventMouseUp, 20)
			testza.AssertEqual(t, 800.0, pos)
			send(gui.EventMouseDown, 295)
			send(gui.EventMouseUp, 295)
			testza.AssertEqual(t, 900.0, pos)
		})
	}
}
