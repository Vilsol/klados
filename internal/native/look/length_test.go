package look

import (
	"flag"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

func TestSizes_Table(t *testing.T) {
	id := regexp.MustCompile(`^[a-z]+(-[a-z]+)*\.[a-z]+(-[a-z]+)*$`)
	names, seen := map[string]bool{}, map[string]bool{}
	for _, c := range Components() {
		testza.AssertFalse(t, names[c.Name], c.Name)
		names[c.Name] = true
		of := map[string]bool{}
		for _, l := range c.Sizes {
			testza.AssertTrue(t, id.MatchString(l.ID), l.ID)
			testza.AssertFalse(t, seen[l.ID], l.ID)
			testza.AssertFalse(t, of[l.Name], l.ID+": "+l.Name)
			seen[l.ID], of[l.Name] = true, true
			testza.AssertEqual(t, l, Sized(l.ID))
			testza.AssertLen(t, l.Also(), len(l.also), l.ID)
			testza.AssertNil(t, l.Fits(float64(l.Default)), l.ID)
			testza.AssertTrue(t, l.Least < l.Most && l.Step > 0 && l.Name != "", l.ID)
			testza.AssertTrue(t, math.Mod(float64(l.Default-l.Least), float64(l.Step)) == 0, l.ID)
		}
	}
	testza.AssertNil(t, Sized("button.color"))
}

func TestSizes_OfTheUser(t *testing.T) {
	t.Cleanup(func() {
		SetSizes(nil)
		gui.SetTheme(ThemeDark)
	})
	klados := Theme(true, 16, Own{}).Name
	SetSizes(map[string]float64{"button.pad-x": 20, "button.pad-y": 1000, "badge.radius": math.NaN(), "badge.text": 12, "no.such": 7})
	testza.AssertEqual(t, float32(20), ButtonPadX.Set())
	testza.AssertEqual(t, ButtonPadY.Default, ButtonPadY.Set())
	testza.AssertEqual(t, BadgeRadius.Default, BadgeRadius.Set())
	theirs := Theme(true, 24, Own{})
	testza.AssertNotEqual(t, Theme(true, 24, Own{Accent: "#ec4899"}).Name, theirs.Name)
	gui.SetTheme(theirs)
	testza.AssertEqual(t, float32(30), ButtonPadX.Px(), "it grows with the text")
	testza.AssertTrue(t, Current().Dark)
	SetSizes(map[string]float64{"button.pad-x": 21})
	testza.AssertNotEqual(t, theirs.Name, Theme(true, 24, Own{}).Name, "what is kept of a theme is not right for other sizes")
	SetSizes(map[string]float64{"badge.text": 12})
	testza.AssertEqual(t, klados, Theme(true, 16, Own{}).Name)
}

func TestPx(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(ThemeDark) })
	for size, want := range map[int][4]float32{10: {0, 1, 3, 8}, 16: {0, 1, 5, 12}, 24: {0, 2, 8, 18}} {
		gui.SetTheme(Theme(false, size, Own{}))
		testza.AssertEqual(t, want, [4]float32{Px(0), Px(1), Px(5), Px(12)}, size)
	}
}

var update = flag.Bool("update", false, "write the list of the ids into docs/NATIVE_SIZES.md")

func TestSizes_Doc(t *testing.T) {
	const path, from, to = "../../../docs/NATIVE_SIZES.md", "<!-- ids -->\n", "<!-- /ids -->"
	doc, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	before, rest, _ := strings.Cut(string(doc), from)
	_, after, ok := strings.Cut(rest, to)
	testza.AssertTrue(t, ok)
	var list strings.Builder
	for _, c := range Components() {
		fmt.Fprintf(&list, "\n**%s.** %s\n\n| Id | What | Size | From, to |\n|---|---|---|---|\n", c.Name, c.Help)
		for _, l := range c.Sizes {
			fmt.Fprintf(&list, "| `%s` | %s | %v | %v, %v |\n", l.ID, strings.TrimSpace(l.Name+". "+l.Help), l.Default, l.Least, l.Most)
		}
	}
	want := before + from + strings.ReplaceAll(list.String(), ".** \n", ".**\n") + "\n" + to + after
	if *update {
		testza.AssertNoError(t, os.WriteFile(path, []byte(want), 0o644))
		return
	}
	testza.AssertEqual(t, want, string(doc), "go test ./look -run TestSizes_Doc -update writes it")
}

// What is made in a Scope has its theme and sizes, also in another one, and the window goes
// on as it was.
func TestScope(t *testing.T) {
	t.Cleanup(func() {
		SetSizes(nil)
		gui.SetTheme(ThemeDark)
	})
	SetSizes(map[string]float64{"button.pad-x": 20, "field.pad-x": 30})
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 300, Height: 200, State: new(int)})
	w.SetTheme(Theme(true, 16, Own{}))
	pads, colors := map[string]float32{}, map[string]*Colors{}
	drawn := map[string]Measure{}
	seen := func(name string) gui.View {
		drawn[name] = Measured()
		pads[name], pads[name+" of a field"] = ButtonPadX.Px(), gui.CurrentTheme().Cfg.PaddingField.Left
		colors[name] = Current()
		return Text(name, Current().Fg, 12)
	}
	in := func(s Scope, name string, more ...gui.View) gui.View {
		return s.View(func(*gui.Window) gui.View {
			return gui.Column(gui.ContainerCfg{Content: append([]gui.View{seen(name)}, more...)})
		})
	}
	w.SetView(func(*gui.Window) gui.View {
		return gui.Column(gui.ContainerCfg{Content: []gui.View{
			in(Scope{Dark: true, Text: 16, Usual: true}, "usual", in(Scope{Text: 24}, "light, large, as set")),
			gui.ViewFunc(func(*gui.Window) gui.View { return seen("window") }),
		}})
	})
	w.FrameFn()
	testza.AssertEqual(t, map[string]float32{
		"usual": 10, "usual of a field": 10, "light, large, as set": 30, "light, large, as set of a field": 45, "window": 20, "window of a field": 30,
	}, pads)
	testza.AssertEqual(t, map[string]bool{"usual": true, "light, large, as set": false, "window": true}, map[string]bool{
		"usual": colors["usual"].Dark, "light, large, as set": colors["light, large, as set"].Dark, "window": colors["window"].Dark,
	})
	testza.AssertEqual(t, float32(20), ButtonPadX.Set())
	// Whoever keeps what it drew tells klados' own sizes from the user's, at one text size.
	testza.AssertNotEqual(t, drawn["window"], drawn["usual"])
}

func TestSlider(t *testing.T) {
	s := Slider{ID: "a:slider", Says: "Size", Width: 114, Least: 10, Most: 20, Step: 0.5, Value: 15}
	var done []float32
	s.Do, s.Done = func(_ *gui.Window, v float32) { s.Value = v }, func() { done = append(done, s.Value) }
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 300, Height: 200, State: new(int)})
	w.SetTheme(ThemeDark)
	w.SetView(func(w *gui.Window) gui.View {
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PadAll(50), SizeBorder: gui.NoBorder, Content: []gui.View{s.View(w, &Dark)}})
	})
	w.FrameFn()
	do := func(kind gui.EventType, x float32) {
		w.EventFn(&gui.Event{Type: kind, MouseButton: gui.MouseLeft, MouseX: x, MouseY: 60})
		w.FrameFn()
	}
	// The thumb is 14 wide and goes 100 pixels: 10 of them are 1.
	do(gui.EventMouseDown, 50+7+50+5)
	testza.AssertEqual(t, float32(15), s.Value, "a press on the thumb")
	do(gui.EventMouseMove, 50+7+50+5+12)
	testza.AssertEqual(t, float32(16), s.Value, "in steps")
	do(gui.EventMouseMove, 50+7+50+5+17)
	testza.AssertEqual(t, float32(16.5), s.Value)
	do(gui.EventMouseMove, 1000)
	testza.AssertEqual(t, float32(20), s.Value)
	do(gui.EventMouseUp, 1000)
	do(gui.EventMouseMove, 60)
	testza.AssertEqual(t, float32(20), s.Value)
	do(gui.EventMouseDown, 50+7+31)
	do(gui.EventMouseUp, 50+7+31)
	testza.AssertEqual(t, float32(13), s.Value, "a press beside the thumb")
	testza.AssertEqual(t, []float32{15, 20, 20, 13}, done)

	key := func(k gui.KeyCode, mods gui.Modifier, want float32) {
		w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: k, Modifiers: mods})
		w.FrameFn()
		testza.AssertEqual(t, want, s.Value)
	}
	key(gui.KeyRight, 0, 13.5)
	key(gui.KeyUp, gui.ModShift, 18.5)
	key(gui.KeyRight, gui.ModShift, 20)
	key(gui.KeyLeft, gui.ModShift, 15)
	key(gui.KeyDown, 0, 14.5)
	key(gui.KeyLeft, gui.ModCtrl, 14.5)
	key(gui.KeyHome, 0, 10)
	key(gui.KeyEnd, 0, 20)
	w.EventFn(&gui.Event{Type: gui.EventMouseScroll, MouseX: 100, MouseY: 60, ScrollY: -3})
	w.FrameFn()
	testza.AssertEqual(t, float32(20), s.Value, "the wheel is for the page")
}
