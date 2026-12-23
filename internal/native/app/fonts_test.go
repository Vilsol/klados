package app

import (
	"os"
	"strconv"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// What no font can draw is said once.
func TestCharactersWithoutAFont(t *testing.T) {
	u := start(t, uitest.New(t, all()))
	glyph.OnMissingGlyph("\x01")
	glyph.OnMissingGlyph("中")
	glyph.OnMissingGlyph("😀")
	u.sees("group", "Some characters cannot be shown. No font on this system has them; the first were of the kind: Han. …")
	u.click("button", "Dismiss")
	glyph.OnMissingGlyph("가")
	u.settle()
	u.misses("group", "Some characters cannot be shown. …")
}

// TestScreensOfFonts keeps pictures of text at the usual scales, for a person to
// look at: a list beside a page, and YAML.
func TestScreensOfFonts(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, scale := range []float32{1, 1.5, 2} {
			r := open(t, uitest.New(t, all()), 1400, 800)
			r.w.SetTheme(th)
			_, err := soft.NewRenderer(r.w, scale)
			testza.AssertNoError(t, err)
			r.sh.OpenCluster(r.id("prod"))
			r.rows(30)
			for i, tab := range []string{detail.Overview, detail.YAML} {
				r.chosen[synthetic.GVRPods] = tab
				r.sh.OpenObject(r.nth(synthetic.GVRPods, i))
				r.until(tab, func() bool { return r.page != nil && r.page.on == tab && r.held.page == nil && settled(r.tab()) })
				r.shot("fonts-"+tab+"-"+theme+"-"+strconv.Itoa(int(scale*100)), scale)
			}
		}
	}
}
