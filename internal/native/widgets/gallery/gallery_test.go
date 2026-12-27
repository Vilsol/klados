package gallery

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	"github.com/go-gui-org/go-gui/gui/svg"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// stand is a window of a theme with the demos of components, drawn in a Scope.
func stand(t *testing.T, width, height int, window gui.Theme, in look.Scope, components ...string) *gui.Window {
	t.Helper()
	shelves := make([]Shelf, len(components))
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, State: new(int)})
	w.SetSvgParser(svg.New())
	w.SetTheme(window)
	w.SetView(func(*gui.Window) gui.View {
		return in.View(func(w *gui.Window) gui.View {
			var views []gui.View
			for i, component := range components {
				if len(components) > 1 {
					views = append(views, wide(float32(width-20), look.Strong(look.Components()[i].Name, look.Current().Muted, 12)))
				}
				for _, d := range shelves[i].Of(component, w, float32(width-20)) {
					views = append(views, d.View)
				}
			}
			return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFill, Color: look.Current().Bg, Padding: gui.PadAll(10), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: views})
		})
	})
	t.Cleanup(func() {
		for i := range shelves {
			shelves[i].Close()
		}
	})
	return w
}

// shown is a picture of the demos of a component.
func shown(t *testing.T, component string, window gui.Theme, in look.Scope) []byte {
	t.Helper()
	w := stand(t, 640, 760, window, in, component)
	w.SetTextMeasurer(looktest.Metrics{})
	_, err := soft.NewRenderer(w, 1)
	testza.AssertNoError(t, err)
	defer soft.Release(w)
	if component == "menu" {
		w.SetFocus(id + "items") // the chosen item has corners
	}
	for range 4 {
		w.FrameFn()
	}
	img, err := soft.RenderToImage(w, 1)
	testza.AssertNoError(t, err)
	return img.Pix
}

// A component is shown, and whoever changes one of its sizes sees that there. It is drawn
// in the theme and the text size of the demo, whatever those of the window are.
func TestEverySizeOfEveryComponent(t *testing.T) {
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	in := look.Scope{Dark: true, Text: look.UsualSize}
	for _, c := range look.Components() {
		if !Has(c.ID) {
			continue // the window shows it (app/demos_test.go, which says if nobody does)
		}
		t.Run(c.ID, func(t *testing.T) {
			look.SetSizes(nil)
			usual := shown(t, c.ID, look.ThemeDark, in)
			for _, l := range c.Sizes {
				other := l.Least
				if l.Default == l.Least {
					other = l.Most
				}
				look.SetSizes(map[string]float64{l.ID: float64(other)})
				if bytes.Equal(usual, shown(t, c.ID, look.ThemeDark, in)) {
					t.Error(l.ID + " changes nothing in its demo")
				}
			}
			look.SetSizes(nil)
			for _, other := range []look.Scope{{Text: look.UsualSize}, {Dark: true, Text: 24}} {
				if bytes.Equal(usual, shown(t, c.ID, look.ThemeDark, other)) {
					t.Errorf("it is as it was in %+v", other)
				}
			}
			if !bytes.Equal(usual, shown(t, c.ID, look.Theme(false, 24, look.Own{Accent: "#ec4899"}), in)) {
				t.Error("something of it is drawn in the theme of the window")
			}
		})
	}
}

// What the user did to a demo is there until another one is shown.
func TestShelf(t *testing.T) {
	for name := range all {
		testza.AssertTrue(t, slices.ContainsFunc(look.Components(), func(c *look.Component) bool { return c.ID == name }), name+" is no component")
	}
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: 400, Height: 400, State: new(int)})
	ended := 0
	at := Stand{w, 100, &Shelf{of: "a", kept: map[string]any{}}}
	count := func() (*int, func()) { return new(int), func() { ended++ } }
	*keep(at, "n", count) = 3
	testza.AssertEqual(t, 3, *keep(at, "n", count))
	at.shelf.Of("a", w, 100)
	testza.AssertEqual(t, 3, *keep(at, "n", count))
	at.shelf.Of("b", w, 100)
	testza.AssertEqual(t, 1, ended)
	testza.AssertEqual(t, 0, *keep(at, "n", count))
	at.shelf.Close()
	testza.AssertEqual(t, 2, ended)
	testza.AssertEqual(t, Shelf{}, *at.shelf)
}

func TestScreenshots(t *testing.T) {
	dir := os.Getenv("NATIVE_SCREENSHOTS")
	if dir == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	var ids []string
	for _, c := range look.Components() {
		ids = append(ids, c.ID)
	}
	w := stand(t, 1000, 9200, look.ThemeDark, look.Scope{Text: 24}, ids...)
	_, err := soft.NewRenderer(w, 1) // which gives the window its fonts
	testza.AssertNoError(t, err)
	defer soft.Release(w)
	for range 6 {
		w.FrameFn()
	}
	testza.AssertNoError(t, soft.RenderToPNG(w, 1, filepath.Join(dir, "gallery-light-24.png")))
}
