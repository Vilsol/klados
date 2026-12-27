package gallery

import (
	"bytes"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// shown is a picture of the demos of a component.
func shown(t *testing.T, component string, in look.Scope) []byte {
	const width, height = 420, 520
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, State: new(int)})
	w.SetTextMeasurer(looktest.Metrics{})
	_, err := soft.NewRenderer(w, 1)
	testza.AssertNoError(t, err)
	defer soft.Release(w)
	w.SetTheme(look.ThemeDark)
	w.SetView(func(*gui.Window) gui.View {
		return in.View(func(w *gui.Window) gui.View {
			var views []gui.View
			for _, d := range Of(component, w, width-20) {
				views = append(views, d.View)
			}
			return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFill, Color: look.Current().Bg, Padding: gui.PadAll(10), Content: views})
		})
	})
	w.SetFocus(id + "items") // the chosen item of a menu has corners
	w.FrameFn()
	w.FrameFn()
	img, err := soft.RenderToImage(w, 1)
	testza.AssertNoError(t, err)
	return img.Pix
}

// ofTheWindow says whether the window (../../app) draws c, whose test has the demo: those
// are after the last one of the widgets.
func ofTheWindow(c *look.Component) bool {
	return slices.Index(look.Components(), c) > slices.Index(look.Components(), look.BarSize.Of)
}

// A component is shown, and whoever changes one of its sizes sees that there.
func TestEverySizeOfEveryComponent(t *testing.T) {
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	in := look.Scope{Dark: true, Text: look.UsualSize}
	for _, c := range look.Components() {
		if all[c.ID] == nil && ofTheWindow(c) {
			continue
		}
		look.SetSizes(nil)
		usual := shown(t, c.ID, in)
		for _, l := range c.Sizes {
			other := l.Least
			if l.Default == l.Least {
				other = l.Most
			}
			look.SetSizes(map[string]float64{l.ID: float64(other)})
			testza.AssertFalse(t, bytes.Equal(usual, shown(t, c.ID, in)), l.ID+" changes nothing in its demo")
		}
		look.SetSizes(nil)
		for _, other := range []look.Scope{{Text: look.UsualSize}, {Dark: true, Text: 24}} {
			testza.AssertFalse(t, bytes.Equal(usual, shown(t, c.ID, other)), c.ID, other)
		}
	}
}
