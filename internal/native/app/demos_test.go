package app

import (
	"bytes"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
	"github.com/Vilsol/klados/internal/native/widgets/gallery"
)

// demoPicture is a picture of the demos of a component.
func demoPicture(t *testing.T, component string, in look.Scope) []byte {
	t.Helper()
	const width, height = 420, 620
	w := gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, State: new(safety)})
	w.SetTextMeasurer(looktest.Metrics{})
	_, err := soft.NewRenderer(w, 1)
	testza.AssertNoError(t, err)
	defer soft.Release(w)
	var shelf gallery.Shelf
	defer shelf.Close()
	w.SetTheme(look.ThemeDark)
	w.SetView(func(*gui.Window) gui.View {
		return in.View(func(w *gui.Window) gui.View {
			var views []gui.View
			for _, d := range shelf.Of(component, w, width-20) {
				views = append(views, d.View)
			}
			return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFill, Color: look.Current().Bg, Padding: gui.PadAll(10), Content: views})
		})
	})
	w.SetFocus(map[string]string{"tab": demoID + "tab-open", "tab-button": demoID + "tab-button-to-close"}[component]) // which shows the corners
	w.FrameFn()
	w.FrameFn()
	img, err := soft.RenderToImage(w, 1)
	testza.AssertNoError(t, err)
	return img.Pix
}

// Every component can be shown, here or in widgets/gallery, and whoever changes a size of
// one that the window draws itself sees that in its demo.
func TestDemos_ShowEverySize(t *testing.T) {
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	in, ours := look.Scope{Dark: true, Text: look.UsualSize}, 0
	for _, c := range look.Components() {
		testza.AssertTrue(t, gallery.Has(c.ID), c.Name+" has no demo")
		if frameDemos[c.ID] == nil && objectDemos[c.ID] == nil {
			continue
		}
		ours++
		usual := demoPicture(t, c.ID, in)
		for _, l := range c.Sizes {
			other := l.Least
			if l.Default == l.Least {
				other = l.Most
			}
			look.SetSizes(map[string]float64{l.ID: float64(other)})
			testza.AssertFalse(t, bytes.Equal(usual, demoPicture(t, c.ID, in)), l.ID+" changes nothing in its demo")
		}
		look.SetSizes(nil)
		for _, other := range []look.Scope{{Text: look.UsualSize}, {Dark: true, Text: 24}} {
			testza.AssertFalse(t, bytes.Equal(usual, demoPicture(t, c.ID, other)), c.ID, other)
		}
	}
	testza.AssertEqual(t, len(frameDemos)+len(objectDemos), ours)
}
