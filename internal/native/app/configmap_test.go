package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// A ConfigMap with 300 keys, a value too long for the model of the panel and one
// that is not text, read with the keyboard and with the mouse.
func TestAUserAtAConfigMap(t *testing.T) {
	const lines = 20_000
	log := func(last string) string {
		return strings.Repeat("2026-12-20T12:00:00Z request handled in 12 ms\n", lines-1) + last + "\n"
	}
	r := openOn(t, synthetic.GVRConfigMaps, 0)
	data := map[string]any{"app.log": log("the end")}
	for i := range 299 {
		data[fmt.Sprintf("key-%03d", i)] = fmt.Sprintf("value %d", i)
	}
	r.patch(synthetic.GVRConfigMaps, map[string]any{"data": nil})
	r.patch(synthetic.GVRConfigMaps, map[string]any{"data": data, "binaryData": map[string]any{"logo.png": "iVBORw0KGgo="}})
	u := sit(t, r.w)
	u.client = r

	u.check("the long one says how long it is", func(u *user) {
		u.click("tab", "Data")
		u.wait("group", "Data (300 keys)", "there", func(thing) bool { return true })
		u.sees("text", "app.log")
		u.sees("text", "898.4 KiB")
		u.misses("textarea", "app.log")
	})
	u.check("all of it with the keyboard", func(u *user) {
		u.press("Tab")
		u.isAt("button", "Copy app.log")
		u.press("Tab", "Tab")
		u.isAt("button", "Show all 20000 lines")
		u.press("Enter")
		u.reads("textarea", "app.log", "20000 lines")
		u.isAt("button", "Show the first 15 lines")
		u.press("Shift+Tab")
		u.isAt("textarea", "app.log")
		r.shot("configmap-long", 1)
		u.press("Ctrl+End", "Shift+Home", "Ctrl+C")
		testza.AssertEqual(u, "the end", u.desk.clipboard)
	})
	u.check("it changes meanwhile", func(u *user) {
		r.patch(synthetic.GVRConfigMaps, map[string]any{"data": map[string]any{"app.log": log("another end")}})
		u.until("the new text", func() bool {
			u.press("Ctrl+End", "Shift+Home", "Ctrl+C")
			return u.desk.clipboard == "another end"
		})
		u.isAt("textarea", "app.log")
	})
	u.check("copied whole", func(u *user) {
		u.press("Shift+Tab", "Enter")
		u.isAt("button", "Copied")
		testza.AssertTrue(u, u.desk.clipboard == log("another end"))
		u.press("Tab", "Tab", "Enter")
		u.misses("textarea", "app.log")
		u.isAt("button", "Show all 20000 lines")
	})
	u.check("the rest of the keys", func(u *user) {
		u.wheel("group", "Data of ConfigMap "+r.page.o.ID.Name, 10_000)
		u.click("button", "Show 100 more")
		u.isAt("group", "100 more, from here on")
		u.sees("text", "key-199")
		u.misses("button", "Show 100 more")
		u.press("Tab")
		u.isAt("button", "Copy key-199")
	})
	u.check("a value that is not text", func(u *user) {
		u.wheel("group", "Data of ConfigMap "+r.page.o.ID.Name, 10_000)
		u.sees("text", "All 300 are shown")
		u.misses("text", "iVBORw0KGgo=")
		u.click("button", "logo.png (binary)")
		u.sees("text", "base64")
		u.wheel("group", "Data of ConfigMap "+r.page.o.ID.Name, 10_000)
		u.sees("text", "iVBORw0KGgo=")
		r.shot("configmap-binary", 1)
	})
}
