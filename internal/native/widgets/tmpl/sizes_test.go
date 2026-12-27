package tmpl

import (
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/look/looktest"
)

// With text of another size, in a window that is as much larger, every template looks as
// before, only larger: nothing stays as it was, no text is cut, and none touches a line.
func TestSizes_GrowWithTheText(t *testing.T) {
	t.Setenv("NATIVE_SCREENSHOTS", t.TempDir()) // texts are measured with the font
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	n := 0
	cases(t, func(name, dir string, data []byte) {
		if strings.Contains(string(data), `"svg": "`) {
			return // a picture of a plugin is as large as that says
		}
		t.Run(name, func(t *testing.T) {
			drawn := func(size, width int) looktest.Drawn {
				gui.SetTheme(look.Theme(true, size, look.Own{}))
				r := newRigIn(t, width*size/look.UsualSize, 1200*size/look.UsualSize, string(data), dir)
				return looktest.Take(r.w.TestRender(nil))
			}
			n++ // of the hundreds of cases each is drawn with the largest, and one of the others
			for _, size := range []int{24, []int{12, 16, 20}[n%3]} {
				k := float32(size) / look.UsualSize
				var now looktest.Drawn
				var wrong, flips []string
				for _, width := range []int{900, 1000, 1100} {
					now = drawn(size, width)
					if wrong, flips = looktest.Grown(drawn(look.UsualSize, width), now, k); len(flips) == 0 {
						break
					}
				}
				for _, w := range slices.Concat(flips, wrong, looktest.Cramped(now, 1.5*k)) {
					t.Errorf("text of %d: %s", size, w)
				}
			}
		})
	})
}

// A badge beside a title has all of its text, whatever the sizes of both are.
func TestSizes_NoBadgeIsCut(t *testing.T) {
	t.Setenv("NATIVE_SCREENSHOTS", t.TempDir()) // texts are measured with the font
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	for _, size := range []int{16, 24} {
		look.SetSizes(map[string]float64{"badge.pad-x": 16})
		gui.SetTheme(look.Theme(true, size, look.Own{}))
		r := newRig(t, 900, 300, `{"model":"model/1.0","slot":"detailTab","template":"t","blocks":[{"t":"list","k":"0","items":[{"k":"a","title":"cart-tls","accessories":[{"t":"badge","text":"Expired"}]}]}]}`)
		drawn := slices.ContainsFunc(r.w.Renderers(), func(c gui.RenderCmd) bool { return c.Text == "Expired" })
		testza.AssertTrue(t, drawn, size)
	}
}
