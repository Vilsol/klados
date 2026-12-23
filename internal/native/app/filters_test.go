package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// configured writes config.json, before the client starts.
func configured(t testing.TB, m *uitest.Machine, text string) string {
	t.Helper()
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "klados", "config.json")
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(text), 0o600))
	return path
}

// A filter is used, saved, renamed and deleted, with the keyboard alone.
func TestSavedFilters(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	const settings = `{"schemaVersion":2,"savedFilters":{"core.v1.pods":[{"name":"First namespace","search":"ns:ns-000"}]}}`
	path := configured(t, m, settings)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")

	u.check("one of config.json is used", func(u *user) {
		u.press("Alt+F")
		u.sees("dialog", "Saved filters")
		u.sees("item", "First namespace, ns:ns-000, all clusters, in config.json")
		u.misses("button", "Rename First namespace")
		u.press("F2", "Shift+Delete") // it is not the client's
		u.client.shot("filters", 1)
		u.press("Enter")
		u.misses("dialog", "")
		u.reads("grid", "Pods", "10 items, Live")
	})

	u.check("what is in the box is saved", func(u *user) {
		u.types("/pod-0000003")
		u.reads("grid", "Pods", "1 item")
		u.press("Enter", "Alt+F")
		u.press("Down", "Enter")
		u.sees("textbox", "A name for the filter")
		u.press("Enter") // without a name nothing is saved
		u.types("three")
		u.client.shot("filters-name", 1)
		u.press("Enter")
		u.misses("dialog", "")
		u.sees("group", "Saved the filter “three”")
	})

	u.check("it is another filter of the same name for all clusters", func(u *user) {
		u.press("Ctrl+K")
		u.types("save the filter")
		u.press("Enter")
		u.types("three")
		u.reads("item", "Save for this cluster, replaces the one of that name", "")
		u.press("Down", "Enter", "Alt+F")
		u.sees("item", "three, ns:ns-000 pod-0000003, this cluster")
		u.sees("item", "three, ns:ns-000 pod-0000003, all clusters")
	})

	u.check("one is renamed, and deleted", func(u *user) {
		u.press("Down", "F2")
		u.isAt("textbox", "Another name for three")
		u.press("End")
		u.types(" everywhere")
		u.press("Enter")
		u.sees("item", "three everywhere, ns:ns-000 pod-0000003, all clusters")
		u.press("Down", "Down", "F2", "Escape")
		u.isAt("textbox", "Find a saved filter")
		u.press("Down", "Down", "Shift+Delete")
		u.misses("item", "three, ns:ns-000 pod-0000003, this cluster")
		u.client.shot("filters-own", 1)
		u.press("Escape")
		u.isAt("grid", "Pods")
	})

	u.check("the palette has them too", func(u *user) {
		u.press("Ctrl+K")
		u.types("first namespace")
		u.press("Enter")
		u.reads("grid", "Pods", "10 items, Live")
		u.press("Ctrl+K")
		u.types("delete the filter three")
		u.press("Enter", "Alt+F")
		u.misses("item", "three everywhere…")
	})

	u.client.close()
	left, err := os.ReadFile(path)
	must(t, err)
	testza.AssertEqual(t, settings, string(left))
}

// The namespaces somebody works with come first.
func TestFavouriteNamespaces(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.press("Alt+N")
	u.types("ns-002")
	u.press("Enter", "Alt+N", "Home")
	u.types("ns-001")
	u.press("Ctrl+D")
	u.sees("item", "ns-001 favourite")
	u.sees("button", "ns-001 is no longer a favourite")
	u.press("Escape")
	u.press("Alt+N")
	u.press("Up", "Down", "Enter") // all of them
	u.reads("grid", "Pods", "30 items, Live")
	u.press("Alt+N")
	u.client.shot("namespaces", 1)
	items := u.items()
	items = items[slices.Index(items, "All namespaces"):]
	testza.AssertEqual(t, []string{"All namespaces", "ns-001 favourite", "ns-002 used last", "ns-000"}, items[:4])
	u.press("Down", "Ctrl+D")
	u.misses("item", "ns-001 favourite")
	u.sees("item", "ns-001")
}
