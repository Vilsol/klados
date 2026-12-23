package look

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

func TestTheme_TextSize(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(ThemeDark) })
	names := map[string]bool{}
	for size, want := range map[int]float32{10: 7.5, 16: 12, 24: 18} {
		for _, dark := range []bool{true, false} {
			theme := Theme(dark, size, Own{})
			gui.SetTheme(theme)
			testza.AssertEqual(t, want, Size(12), size)
			testza.AssertEqual(t, dark, Current().Dark)
			testza.AssertFalse(t, names[theme.Name], "what is kept of a theme is kept under its name")
			names[theme.Name] = true
		}
	}
}

func TestTheme_OwnColors(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(ThemeDark) })
	own := Own{Accent: "#ec4899", Healthy: "#010203"}
	gui.SetTheme(Theme(true, 20, own))
	testza.AssertEqual(t, gui.Hex(0x010203), Current().Healthy)
	testza.AssertEqual(t, Dark.Creating, Current().Creating)
	testza.AssertEqual(t, gui.Hex(0xec4899), Current().Accent)
	testza.AssertEqual(t, float32(15), Size(12))
	testza.AssertEqual(t, Current().Accent, gui.CurrentTheme().Cfg.ColorBorderFocus)
	name := gui.CurrentTheme().Name
	gui.SetTheme(Theme(true, 20, Own{}))
	testza.AssertEqual(t, Dark.Accent, Current().Accent)
	testza.AssertNotEqual(t, name, gui.CurrentTheme().Name)
	gui.SetTheme(Theme(false, 16, own))
	testza.AssertFalse(t, Current().Dark)
}
