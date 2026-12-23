package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	marker = `{"schemaVersion":1,"name":"marker","version":"0.1.0","displayName":"Marker","minHostVersion":"0.1.0",
	"permissions":{"logs":true,"exec":true,"resources":[{"group":"","version":"v1","resource":"pods","verbs":["get","list","watch","patch","update"]}]},"extensions":{"ui":["ui/"]}}`
	markerTab = `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - text: "mark: ${metadata.?labels[?'mark'].orValue('none')}"
  - actions:
      - id: mark
        label: Mark it
        patch: {body: "{'metadata': {'labels': {'mark': 'yes'}}}", undo: {body: "{'metadata': {'labels': {'mark': null}}}"}}
        confirm: {title: "Really?", preview: true}
      - id: events
        label: Its events
        navigate: {to: tab, tab: events}
`
)

// marked is a user at the page of a pod with a plugin's tab. The client loads
// no plugins, and klados' own templates change nothing yet, so both the plugin
// and its tab in the bar are there for the test only.
func marked(t *testing.T, writes bool) (*user, *uitest.Cluster) {
	t.Helper()
	u, prod := templated(t, writes, markerTab)
	u.sees("text", "mark: none")
	return u, prod
}

// templated is a user at the tab "Mark" of a pod, which the template draws.
func templated(t *testing.T, writes bool, template string) (*user, *uitest.Cluster) {
	t.Helper()
	return templatedAt(t, writes, template, 1280, 800)
}

func templatedAt(t *testing.T, writes bool, template string, width, height int) (*user, *uitest.Cluster) {
	t.Helper()
	m := uitest.New(t, two())
	m.AllowWrites, m.Plugins = writes, true
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "marker")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o750))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(marker), 0o600))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "tab.yaml"), []byte(template), 0o600))
	r := open(t, m, width, height)
	r.tabsOf = func(d *resource.Descriptor) []detail.Tab {
		return slices.Insert(detail.Tabs(d), 1, detail.Tab{ID: "mark", Label: "Mark", Plugin: "marker"})
	}
	u := sit(t, r.w)
	u.client = r
	u.click("item", "prod")
	u.click("button", "Name")
	u.click("item", pod(0))
	u.click("tab", "Mark")
	u.isAt("group", "Mark of Pod "+pod(0))
	return u, m.Clusters["prod"]
}

func patched(c *uitest.Cluster) (n int) {
	for _, w := range c.Writes() {
		if strings.HasPrefix(w, "PATCH ") {
			n++
		}
	}
	return n
}

// From the click to the toast and back, in the window: the question is a dialog
// with the rest of the window out of reach, and the keyboard goes back to where
// it was.
func TestAnActionOfAPanel(t *testing.T) {
	u, prod := marked(t, true)
	u.press("Tab")
	u.isAt("button", "Mark it")
	u.press("Enter")
	u.sees("dialog", "…")
	u.sees("group", "The cluster checked this. What changes:")
	testza.AssertTrue(t, u.client.modal(), "one at a time")
	u.press("Ctrl+K", "Ctrl+PageDown")
	testza.AssertEqual(t, "mark", u.client.page.on, "the window behind it does nothing")
	u.press("Escape")
	u.misses("dialog", "…")
	u.isAt("button", "Mark it")
	before := patched(prod)
	testza.AssertLen(t, prod.Tries(), 1, "the preview changes nothing")

	u.press("Space")
	u.sees("group", "The cluster checked this. What changes:")
	u.hasRead("Change")
	u.press("Enter")
	u.misses("dialog", "…")
	u.sees("button", "Undo")
	u.isAt("button", "Mark it")
	testza.AssertEqual(t, before+1, patched(prod))
	u.click("button", "Undo")
	u.until("the undo", func() bool { return patched(prod) == before+2 })
	u.click("button", "Its events")
	u.sees("group", "Events of Pod "+pod(0))
}

func TestAnActionWhereNothingMayBeChanged(t *testing.T) {
	u, prod := marked(t, false)
	u.reads("button", "Mark it", "Read-only mode is on for prod")
	u.press("Tab", "Enter")
	u.settle()
	u.misses("dialog", "…")
	testza.AssertLen(t, prod.Writes(), 0)
}
