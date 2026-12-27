package app

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The sizes of the user are kept as far as they differ from klados' own, and hold in the
// next run. What klados cannot use of them is no harm.
func TestSizes_AreKept(t *testing.T) {
	t.Cleanup(func() {
		look.SetSizes(nil)
		gui.SetTheme(look.ThemeDark)
	})
	m := uitest.New(t, two())
	settings(t, `{"theme":"dark","native":{"sizes":{"badge.radius":9,"badge.text":400,"badge.was-once":3}}}`)
	u := start(t, m)
	testza.AssertEqual(t, float32(9), look.BadgeRadius.Set())
	testza.AssertEqual(t, look.BadgeText.Default, look.BadgeText.Set())

	testza.AssertNoError(t, u.client.setSize(u.w, look.ButtonPadX, 20))
	testza.AssertNoError(t, u.client.setSize(u.w, look.ButtonPadY, 8))
	testza.AssertNoError(t, u.client.setSize(u.w, look.ButtonPadY, float64(look.ButtonPadY.Default)))
	testza.AssertNotNil(t, u.client.setSize(u.w, look.ButtonText, 200))
	testza.AssertEqual(t, map[string]float64{"badge.radius": 9, "badge.text": 400, "badge.was-once": 3, "button.pad-x": 20}, u.client.ownSizes())
	u.client.resetSizes(u.w, look.BadgeRadius)
	u.client.close()

	u = start(t, m)
	testza.AssertEqual(t, float32(20), look.ButtonPadX.Set())
	testza.AssertEqual(t, look.BadgeRadius.Default, look.BadgeRadius.Set(), "it was reset, though config.json has it")
	testza.AssertNoError(t, u.client.setSize(u.w, look.StripGap, 9))
	u.client.resetSizes(u.w, look.ButtonPadX.Of.Sizes...)
	testza.AssertEqual(t, look.ButtonPadX.Default, look.ButtonPadX.Set())
	testza.AssertEqual(t, float32(9), look.StripGap.Set())
	u.client.resetAllSizes(u.w)
	testza.AssertEqual(t, map[string]float64{}, u.client.ownSizes())
	testza.AssertEqual(t, look.StripGap.Default, look.StripGap.Set())
}
