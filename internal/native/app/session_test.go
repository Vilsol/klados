package app

import (
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/uitest"
)

// What the desktop app would change in its files on a start: a retired field,
// and state that a build from before context ids kept under a name.
const (
	desktopConfig = `{"theme":"dark","newListEngine":true,"realtime":{"loading":{"metadataFirst":true,"fullSweep":"onDemand"}},
  "startupClusters":["prod"],"contexts":{"prod":{"readOnly":false,"favoriteNamespaces":["ns-001"],"portForwards":[{"namespace":"ns-001","kind":"pod","name":"pod-0000001","localPort":18080,"remotePort":80,"enabled":true}]}}}`
	desktopSession = `{"activeContext":"prod","window":{"width":1000,"height":700},"tabs":[{"id":"1","context":"prod","gvr":"core.v1.pods"}]}`
)

// Everything the client has is used once: no cluster is written to (rig.close
// asks each what it was told), and no file of the desktop app is touched.
func TestAWholeSession(t *testing.T) {
	m := uitest.New(t, two())
	m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(10, api) })
	config := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "klados", "config.json")
	state := filepath.Join(os.Getenv("XDG_STATE_HOME"), "klados", "session.json")
	for path, text := range map[string]string{config: desktopConfig, state: desktopSession} {
		must(t, os.MkdirAll(filepath.Dir(path), 0o700))
		must(t, os.WriteFile(path, []byte(text), 0o600))
	}
	home := filepath.Dir(os.Getenv("XDG_CONFIG_HOME"))
	before := filesIn(t, home)
	u := start(t, m)

	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items")
	u.click("button", "Load the values that are missing in this list")
	u.reads("grid", "Pods", "30 items, Live")
	for _, column := range []string{"Name", "Restarts", "Status"} {
		u.click("button", column)
	}
	u.types("/ns:ns-001")
	u.reads("grid", "Pods", "10 items, Live")
	u.types(" nothing")
	u.click("button", "Clear filter")
	u.counts(30)
	u.wheel("grid", "Pods", 3)

	u.click("checkbox", "Select all 30 that match")
	u.click("button", "Clear the selection")
	u.isAt("grid", "Pods")
	u.press("Home", "Space", "Shift+Down", "Ctrl+Shift+C", "Delete", "Shift+F10")
	u.click("menuitem", "Copy the names")
	u.press("Escape")

	u.click("button", "Name")
	u.press("Home", "Enter")
	u.click("tab", "YAML")
	u.click("textarea", "YAML of Pod "+pod(0))
	u.press("Ctrl+A", "Ctrl+C", "Ctrl+F")
	u.types("image")
	u.press("F3", "Shift+F3", "Escape", "Ctrl+Alt+G")
	u.types("3")
	u.press("Enter", "F5")
	for _, box := range []string{"Hide managedFields", "Indent guides", "Word wrap"} {
		u.click("checkbox", box)
	}
	for _, button := range []string{"Copy", "Copy name", "Refresh", "Give the object the whole page", "Put the object beside the list"} {
		u.click("button", button)
	}
	u.click("link", "Namespace ns-000")
	u.sees("group", "Namespace ns-000")
	u.click("button", "Close the object")

	u.click("combobox", "Namespaces: All namespaces")
	u.click("item", "ns-001…")
	u.press("Escape")
	u.reads("grid", "Pods", "10 items, Live")

	for _, name := range []string{"Config", "ConfigMaps", "Secrets", "Cluster", "Nodes", "Namespaces"} {
		u.click("treeitem", name)
	}
	u.reads("grid", "Namespaces", "3 items")

	// Every command that the palette offers, but for the two that end this.
	for _, c := range u.client.offered(u.w) {
		if c.Title == "Quit" || strings.HasPrefix(c.Title, "Disconnect") {
			continue
		}
		u.press("Ctrl+K")
		u.types(c.Title)
		u.press("Enter", "Escape")
		if u.client.draft != nil {
			u.press("Escape")
		}
		if u.client.sh.Place().Context == "" {
			u.click("item", "prod")
		}
	}

	prod := m.Clusters["prod"]
	prod.Net.Refuse()
	u.click("button", "Retry now")
	prod.Net.Restore()
	u.press("Ctrl+K")
	u.types("Pods")
	u.press("Enter")
	u.reads("grid", "Pods", "Live")
	u.press("Ctrl+K")
	u.types("Disconnect prod")
	u.press("Enter")
	u.click("item", "staging")
	u.reads("grid", "Pods", "7 items")
	u.press("Ctrl+Q")
	testza.AssertTrue(t, u.w.CloseRequested())

	testza.AssertContains(t, prod.Asked(), "POST /apis/authorization.k8s.io/v1/selfsubjectrulesreviews", "what is asked is seen")
	u.client.close()
	after := filesIn(t, home)
	for path, was := range before {
		testza.AssertEqual(t, was, after[path], path)
		delete(after, path)
	}
	testza.AssertEqual(t, []string{filepath.Join(filepath.Dir(state), "session-native.json")}, slices.Collect(maps.Keys(after)), "its own")
}

type file struct {
	text  string
	since int64
}

// filesIn are the files below dir as they are now.
func filesIn(t testing.TB, dir string) map[string]file {
	t.Helper()
	out := map[string]file{}
	must(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		out[path] = file{string(text), info.ModTime().UnixNano()}
		return err
	}))
	return out
}

// Sizes that no screen has, after which the window or its list could not be got
// at again.
func TestASessionFileWithAbsurdSizes(t *testing.T) {
	m := uitest.New(t, two())
	state := filepath.Join(os.Getenv("XDG_STATE_HOME"), "klados", "session-native.json")
	must(t, os.MkdirAll(filepath.Dir(state), 0o700))
	must(t, os.WriteFile(state, []byte(`{"sidebarWidth":5000,"terminalFontSize":-7,"window":{"width":1073741824,"height":800},"bottomPanel":{"open":true,"height":-9000}}`), 0o600))
	r := open(t, m, 0, 0)
	width, height := r.w.WindowSize()
	testza.AssertEqual(t, [2]int{firstWidth, firstHeight}, [2]int{width, height})
	testza.AssertEqual(t, float32(maxSide), r.sideWidth)
}
