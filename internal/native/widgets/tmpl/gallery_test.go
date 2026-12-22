package tmpl

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
)

// walk visits the shapes of a layout, with whether something around them hides
// what leaves it.
func walk(l *gui.Layout, clipped bool, visit func(s *gui.Shape, clipped bool)) {
	if l.Shape == nil {
		return
	}
	visit(l.Shape, clipped)
	for i := range l.Children {
		walk(&l.Children[i], clipped || l.Shape.Clip, visit)
	}
}

// Nothing leaves the panel, whatever its width. The pictures of this test are
// the native half of the gallery (mise run ui:gallery has the web's): with
// NATIVE_SCREENSHOTS=<dir>, and fonts (nix develop "path:$PWD/spikes/nativeui#gogui").
func TestGallery(t *testing.T) {
	pictures := os.Getenv("NATIVE_SCREENSHOTS") != ""
	defer gui.SetTheme(gui.CurrentTheme())
	cases(t, func(name, _ string, data []byte) {
		name = strings.ReplaceAll(strings.TrimPrefix(name, "render/"), "/", "_")
		for _, width := range []int{280, 1280, 3840} {
			for _, theme := range []gui.Theme{look.ThemeDark, look.ThemeLight} {
				if width == 3840 && theme.Name == look.ThemeLight.Name {
					continue
				}
				gui.SetTheme(theme)
				r := newRig(t, width, 800, string(data))
				page := r.w.TestRender(nil)
				bottom := float32(0)
				walk(page, true, func(s *gui.Shape, _ bool) {
					if s.ID == "page" {
						bottom = 0
						return
					}
					bottom = max(bottom, s.Y+s.Height)
				})
				panel := &page.Children[0]
				if panel.Shape.ID == "page" {
					panel = &panel.Children[0]
				}
				walk(panel, false, func(s *gui.Shape, clipped bool) {
					if right := s.X + s.Width; !clipped && right > panel.Shape.X+r.p.Width+0.5 {
						text := ""
						if s.TC != nil {
							text = s.TC.Text
						}
						t.Errorf("%s at %d: %s %q ends %.0f px outside", name, width, s.ID, text, right-panel.Shape.X-r.p.Width)
					}
				})
				if pictures {
					r = newRig(t, width, int(min(max(bottom+16, 60), 4000)), string(data))
					r.now = noon.Add(flash) // what loads shows its bars
					r.w.InvalidateLayout()
					r.frames(2)
					r.shoot(fmt.Sprintf("%s-%d-%s", name, width, strings.TrimPrefix(theme.Name, "klados-")))
				}
			}
		}
	})
}
