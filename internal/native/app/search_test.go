package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const filter = "Filter Pods"

func TestTheFilterBox(t *testing.T) {
	u := start(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(90)}))
	u.click("item", "prod")
	u.counts(90)

	u.check("a qualifier and a value, by the keys", func(u *user) {
		u.press("Ctrl+F")
		u.isAt("textbox", filter)
		u.reads("item", "namespace:", "Filter by namespace")
		u.types("ns")
		u.misses("item", "label:")
		u.press("Tab")
		u.reads("item", "ns-001", "30 objects")
		u.press("Down", "Enter")
		u.sees("button", "Remove ns:ns-001")
		u.counts(30)
		u.isAt("textbox", filter)
	})

	u.check("a label by the mouse", func(u *user) {
		u.click("item", "label:")
		u.click("item", "tier")
		u.click("item", "backend")
		u.sees("button", "Remove l:tier=backend")
		u.isAt("textbox", filter)
		u.counts(30)
		u.types("-l:team")
		u.press("Escape")
		u.misses("group", "Suggestions")
		u.counts(0)
	})

	u.check("Backspace takes a letter, then a word", func(u *user) {
		u.press(strings.Fields(strings.Repeat("Backspace ", len("-l:team")))...)
		u.counts(30)
		u.sees("button", "Remove l:tier=backend")
		u.press("Backspace")
		u.misses("button", "Remove l:tier=backend")
		u.sees("button", "Remove ns:ns-001")
	})

	u.check("what cannot be asked for says so and leaves the rows", func(u *user) {
		u.types("web OR db ")
		u.sees("group", "OR is not supported…")
		u.counts(30)
		u.click("button", "Remove OR")
		u.misses("group", "OR is not supported…")
		u.counts(0)
	})

	u.check("Escape closes the suggestions, clears the filter and leaves the box", func(u *user) {
		u.sees("group", "Suggestions")
		u.press("Escape")
		u.misses("group", "Suggestions")
		u.sees("button", "Remove web")
		u.press("Escape")
		u.misses("button", "Remove web")
		u.counts(90)
		u.isAt("textbox", filter)
		u.press("Escape")
		u.isAt("grid", "Pods")
	})

	u.check("Enter goes to the rows, which keep the filter", func(u *user) {
		u.types("/a b")
		u.press("Enter")
		u.isAt("grid", "Pods")
		u.misses("group", "Suggestions")
		u.press("Backspace")
		u.sees("button", "Remove a")
		u.click("button", "Clear")
		u.counts(90)
	})
}

// By the values of a column: which there are, how many rows of those that the
// other words leave have each, and what is not known.
func TestTheFilterBox_ByAColumn(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(90)})
	u := start(t, m)
	api := m.Clusters["prod"].API
	u.client.patch(pods, fields{"status": fields{"phase": "Failed", "reason": "Evicted", "containerStatuses": nil}})
	u.click("item", "prod")
	u.counts(90)

	u.check("the qualifier, the column and the value, by the keys", func(u *user) {
		u.press("Ctrl+F")
		u.types("col")
		u.reads("item", "column:", "Filter by a column's value")
		u.press("Tab")
		u.sees("item", "status")
		u.sees("item", "restarts")
		u.types("stat")
		u.misses("item", "restarts")
		u.press("Tab")
		u.reads("item", "Running", "89 objects")
		u.reads("item", "Evicted", "1 objects")
		u.press("Down", "Enter")
		u.sees("button", "Remove col:status=Evicted")
		u.counts(1)
		u.isAt("textbox", filter)
	})

	u.check("another value is an alternative", func(u *user) {
		u.types("col:status=")
		u.reads("item", "Running", "89 objects") // its own words apart
		u.press("Enter")
		u.sees("button", "Remove col:status=Running")
		u.counts(90)
		u.click("button", "Remove col:status=Evicted")
		u.counts(89)
		u.click("button", "Clear")
		u.counts(90)
	})

	u.check("the counts are of what the other words leave, and follow the rows", func(u *user) {
		u.types("/ns:ns-000 col:status=")
		u.reads("item", "Running", "29 objects")
		must(t, api.Delete(pods, 3))
		u.reads("item", "Running", "28 objects")
		u.press("Down")
		must(t, api.Delete(pods, 6))
		u.reads("item", "Running", "27 objects")
		u.press("Enter")
		u.sees("button", "Remove col:status=Evicted")
		u.counts(1)
	})

	u.check("- negates, a column alone is any value, and one that is not there is said", func(u *user) {
		u.click("button", "Clear")
		u.types("/-col:status=Evicted ")
		u.sees("button", "Remove -col:status=Evicted")
		u.counts(87)
		u.press("Backspace")
		u.types("-col:status ")
		u.counts(0)
		u.press("Backspace")
		u.types("col:status ")
		u.counts(88)
		u.types("col:nope=")
		u.off("item", "This list has no column nope")
		u.sees("group", "This list has no column nope")
		u.counts(88)
	})
}

// TestTheFilterBox_Pictures leaves pictures in NATIVE_SCREENSHOTS, if set.
func TestTheFilterBox_Pictures(t *testing.T) {
	out := os.Getenv("NATIVE_SCREENSHOTS")
	if out == "" {
		t.Skip("NATIVE_SCREENSHOTS is not set")
	}
	u := start(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(300)}))
	u.click("item", "prod")
	u.counts(300)
	shoot := func(name string) {
		u.settle()
		for theme, th := range map[string]gui.Theme{"light": look.ThemeLight, "dark": look.ThemeDark} {
			u.w.SetTheme(th)
			u.settle()
			for size, scale := range map[string]float32{"1280": 1, "4k": 3} {
				testza.AssertNoError(t, soft.RenderToPNG(u.w, scale, filepath.Join(out, "filter-"+name+"-"+theme+"-"+size+".png")))
			}
		}
	}
	u.press("Ctrl+F")
	shoot("empty")
	u.types("ns:ns-001 l:")
	u.sees("item", "tier")
	u.press("Down")
	shoot("keys")
	u.press("Escape")
	u.types("tier=backend -ann:prometheus.io/port=80 n:pod web or -\"a b\" ")
	u.sees("group", "OR is not supported…")
	shoot("refused")
	u.press("Escape")
	shoot("refused-only")
	u.press("Escape")
	u.types("col:status=Running col:ready=")
	u.sees("item", "2/2")
	shoot("column")
}
