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

// A component of the frame is shown, and whoever changes one of its sizes sees that there.
func TestFrameDemos_ShowEverySize(t *testing.T) {
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	shown := func(component string, in look.Scope) []byte {
		const width, height = 420, 620
		w := gui.NewTestWindow(t, gui.WindowCfg{Width: width, Height: height, State: new(int)})
		w.SetTextMeasurer(looktest.Metrics{})
		_, err := soft.NewRenderer(w, 1)
		testza.AssertNoError(t, err)
		defer soft.Release(w)
		w.SetTheme(look.ThemeDark)
		w.SetView(func(*gui.Window) gui.View {
			return in.View(func(w *gui.Window) gui.View {
				var views []gui.View
				for _, d := range new(gallery.Shelf).Of(component, w, width-20) {
					views = append(views, d.View)
				}
				return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFill, Color: look.Current().Bg, Padding: gui.PadAll(10), Content: views})
			})
		})
		w.FrameFn()
		w.FrameFn()
		img, err := soft.RenderToImage(w, 1)
		testza.AssertNoError(t, err)
		return img.Pix
	}
	in, n := look.Scope{Dark: true, Text: look.UsualSize}, 0
	for _, l := range []*look.Length{look.HeaderHeight, look.PickerText, look.SideWidth, look.TitleBarText, look.StatusBarHeight, look.PaletteWidth, look.KeyText, look.SettingPad, look.ClusterRow} {
		c := l.Of
		testza.AssertNotNil(t, frameDemos[c.ID], c.ID)
		n++
		look.SetSizes(nil)
		usual := shown(c.ID, in)
		for _, l := range c.Sizes {
			other := l.Least
			if l.Default == l.Least {
				other = l.Most
			}
			look.SetSizes(map[string]float64{l.ID: float64(other)})
			testza.AssertFalse(t, bytes.Equal(usual, shown(c.ID, in)), l.ID+" changes nothing in its demo")
		}
		look.SetSizes(nil)
		for _, other := range []look.Scope{{Text: look.UsualSize}, {Dark: true, Text: 24}} {
			testza.AssertFalse(t, bytes.Equal(usual, shown(c.ID, other)), c.ID, other)
		}
	}
	testza.AssertEqual(t, len(frameDemos), n)
}
