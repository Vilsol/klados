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
			theme := Theme(dark, size)
			gui.SetTheme(theme)
			testza.AssertEqual(t, want, Size(12), size)
			testza.AssertEqual(t, dark, Current().Dark)
			testza.AssertFalse(t, names[theme.Name], "what is kept of a theme is kept under its name")
			names[theme.Name] = true
		}
	}
}
