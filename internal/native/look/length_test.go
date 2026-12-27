package look

import (
	"math"
	"regexp"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
)

func TestSizes_Table(t *testing.T) {
	id := regexp.MustCompile(`^[a-z]+(-[a-z]+)*\.[a-z]+(-[a-z]+)*$`)
	names, seen := map[string]bool{}, map[string]bool{}
	for _, c := range Components() {
		testza.AssertFalse(t, names[c.Name], c.Name)
		names[c.Name] = true
		of := map[string]bool{}
		for _, l := range c.Sizes {
			testza.AssertTrue(t, id.MatchString(l.ID), l.ID)
			testza.AssertFalse(t, seen[l.ID], l.ID)
			testza.AssertFalse(t, of[l.Name], l.ID+": "+l.Name)
			seen[l.ID], of[l.Name] = true, true
			testza.AssertEqual(t, l, Sized(l.ID))
			testza.AssertNil(t, l.Fits(float64(l.Default)), l.ID)
			testza.AssertTrue(t, l.Least < l.Most && l.Step > 0 && l.Name != "", l.ID)
			testza.AssertTrue(t, math.Mod(float64(l.Default-l.Least), float64(l.Step)) == 0, l.ID)
		}
	}
	testza.AssertNil(t, Sized("button.color"))
}

func TestSizes_OfTheUser(t *testing.T) {
	t.Cleanup(func() {
		SetSizes(nil)
		gui.SetTheme(ThemeDark)
	})
	klados := Theme(true, 16, Own{}).Name
	SetSizes(map[string]float64{"button.pad-x": 20, "button.pad-y": 1000, "badge.radius": math.NaN(), "badge.text": 12, "no.such": 7})
	testza.AssertEqual(t, float32(20), ButtonPadX.Set())
	testza.AssertEqual(t, ButtonPadY.Default, ButtonPadY.Set())
	testza.AssertEqual(t, BadgeRadius.Default, BadgeRadius.Set())
	theirs := Theme(true, 24, Own{})
	testza.AssertNotEqual(t, Theme(true, 24, Own{Accent: "#ec4899"}).Name, theirs.Name)
	gui.SetTheme(theirs)
	testza.AssertEqual(t, float32(30), ButtonPadX.Px(), "it grows with the text")
	testza.AssertTrue(t, Current().Dark)
	SetSizes(map[string]float64{"button.pad-x": 21})
	testza.AssertNotEqual(t, theirs.Name, Theme(true, 24, Own{}).Name, "what is kept of a theme is not right for other sizes")
	SetSizes(map[string]float64{"badge.text": 12})
	testza.AssertEqual(t, klados, Theme(true, 16, Own{}).Name)
}

func TestPx(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(ThemeDark) })
	for size, want := range map[int][4]float32{10: {0, 1, 3, 8}, 16: {0, 1, 5, 12}, 24: {0, 2, 8, 18}} {
		gui.SetTheme(Theme(false, size, Own{}))
		testza.AssertEqual(t, want, [4]float32{Px(0), Px(1), Px(5), Px(12)}, size)
	}
}
