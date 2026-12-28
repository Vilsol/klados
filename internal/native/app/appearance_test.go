package app

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

var clock = regexp.MustCompile(`\d\d:\d\d:\d\d`)

// picture is all that the window shows: its texts with their colours and sizes,
// and what the CPU renderer draws of it, but for the time.
func (u *user) picture() (texts []string, pixels []byte) {
	u.Helper()
	var times []area
	var walk func(l *gui.Layout)
	walk = func(l *gui.Layout) {
		if s := l.Shape; s != nil && s.TC != nil && s.TC.Text != "" {
			if clock.MatchString(s.TC.Text) {
				times = append(times, areaOf(s))
			}
			texts = append(texts, fmt.Sprint(clock.ReplaceAllString(s.TC.Text, "now"), s.TC.TextStyle.Color, s.TC.TextStyle.Size))
		}
		for i := range l.Children {
			walk(&l.Children[i])
		}
	}
	walk(u.w.TestRender(nil))
	path := filepath.Join(u.TempDir(), "window.png")
	must(u, soft.RenderToPNG(u.w, 1, path))
	file, err := os.ReadFile(path)
	must(u, err)
	shown, err := png.Decode(bytes.NewReader(file))
	must(u, err)
	for y := range shown.Bounds().Dy() {
		for x := range shown.Bounds().Dx() {
			r, g, b, _ := shown.At(x, y).RGBA()
			if slices.ContainsFunc(times, func(a area) bool { return a.has(float32(x), float32(y)) }) {
				r, g, b = 0, 0, 0
			}
			pixels = append(pixels, byte(r>>8), byte(g>>8), byte(b>>8))
		}
	}
	return texts, pixels
}

// What is switched while the client runs looks as if it had been started so:
// nothing keeps the colours or the size it had.
func TestAppearance_SwitchedWhileRunning(t *testing.T) {
	t.Setenv("NATIVE_SCREENSHOTS", t.TempDir()) // one renderer measures from the start
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	seen := func(config string, change func(u *user)) ([]string, []byte) {
		m := uitest.New(t, two())
		settings(t, config)
		u := start(t, m)
		defer u.client.close()
		u.click("item", "prod")
		u.reads("grid", "Pods", "30 items, Live")
		u.click("item", "pod-0000029")
		u.sees("group", "Overview of Pod pod-0000029")
		u.click("tab", "YAML")
		u.sees("textarea", "YAML of Pod pod-0000029")
		u.client.reads("yaml")
		if before, _ := u.picture(); change != nil {
			change(u)
			after, _ := u.picture()
			testza.AssertNotEqual(t, before, after, "nothing changed")
		}
		u.client.sh.Say("")
		u.mouse(gui.EventMouseMove, gui.MouseInvalid, 700, 5)
		u.w.SetFocus(listID + ":rows")
		u.settle()
		return u.picture()
	}
	command := func(title string) func(*user) {
		return func(u *user) {
			u.press("Ctrl+K")
			u.types(title)
			u.press("Enter")
		}
	}
	for _, c := range []struct {
		name, config, like string
		change             func(*user)
	}{
		{"light", `{"theme":"dark"}`, `{"theme":"light"}`, command("use light colours")},
		{"dark", `{"theme":"light"}`, `{"theme":"dark"}`, command("use dark colours")},
		{"larger text", `{"theme":"dark"}`, `{"theme":"dark","fontSize":18}`, func(u *user) { u.press("Ctrl+=", "Ctrl+=") }},
		{"smaller text", `{"theme":"dark","fontSize":14}`, `{"theme":"dark","fontSize":12}`, func(u *user) { u.press("Ctrl+=", "Ctrl+0", "Ctrl+-", "Ctrl+-") }},
		{"own colours", `{"theme":"dark"}`, `{"theme":"dark","accentColor":"#ec4899","containerStateColors":{"healthy":"#06b6d4"}}`, func(u *user) {
			testza.AssertNoError(u, u.client.b.SaveSetting("", "accentColor", "#ec4899"))
			testza.AssertNoError(u, u.client.b.SaveSetting("", "containerStateColors/healthy", "#06b6d4"))
			u.client.settingsChanged(u.w)
		}},
		{"own sizes", `{"theme":"dark"}`, `{"theme":"dark","native":{"sizes":{"button.pad-x":16,"strip.pad-y":12,"badge.radius":8}}}`, func(u *user) {
			for id, px := range map[string]float64{"button.pad-x": 16, "strip.pad-y": 12, "badge.radius": 8} {
				testza.AssertNoError(u, u.client.setSize(u.w, look.Sized(id), px))
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantTexts, want := seen(c.like, nil)
			texts, got := seen(c.config, c.change)
			testza.AssertEqual(t, wantTexts, texts)
			var where image.Rectangle
			for i := range want {
				if want[i] != got[i] {
					at := image.Pt(i/3%1280, i/3/1280)
					where = where.Union(image.Rectangle{at, at.Add(image.Pt(1, 1))})
				}
			}
			testza.AssertEqual(t, image.Rectangle{}, where, "what is drawn otherwise")
		})
	}
}

// It stays so in the next run, and the desktop app's settings are as they were.
func TestAppearance_Stays(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := uitest.New(t, two())
	settings(t, `{"theme":"dark"}`)
	u := start(t, m)
	u.press("Ctrl+K")
	u.types("light colours")
	u.press("Enter", "Ctrl+=")
	u.sees("group", "The text is 17 pixels now")
	u.client.close()

	u = start(t, m)
	testza.AssertEqual(t, look.Light.Bg, u.w.Theme().Cfg.ColorBackground)
	testza.AssertEqual(t, 17, u.client.textSize())
	for range 20 {
		u.press("Ctrl+=")
	}
	testza.AssertEqual(t, maxText, u.client.textSize())
	u.press("Ctrl+K")
	u.types("dark colours")
	u.press("Enter")
	testza.AssertEqual(t, look.Dark.Bg, u.w.Theme().Cfg.ColorBackground)
}
