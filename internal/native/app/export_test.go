package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/desktop/portal/portaltest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// Where there is no portal the file goes to the downloads folder, and the
// client says where that is.
func TestExport_ToTheDownloads(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.types("/ns:ns-001 ")
	u.reads("grid", "Pods", "10 items, Live")
	u.click("button", "Export")
	u.sees("item", "JSON, File all that the filter finds")
	u.client.shot("export", 1)
	u.press("Enter")
	home := os.Getenv("HOME")
	testza.AssertEqual(t, filepath.Join(home, "Downloads"), xdg.UserDirs.Download, "not that of the user")
	said := u.wait("group", "Saved to ~/Downloads/…", "in view", func(h thing) bool { return !h.hidden }).Label
	u.client.shot("export-said", 1)
	u.isAt("button", "Export")
	path := filepath.Join(home, strings.TrimPrefix(said, "Saved to ~"))
	testza.AssertTrue(t, strings.HasPrefix(filepath.Base(path), "core.v1.pods-") && strings.HasSuffix(path, ".yaml"), path)
	text, err := os.ReadFile(path)
	must(t, err)
	testza.AssertEqual(t, 10, strings.Count(string(text), "\n    namespace: ns-001\n")+strings.Count(string(text), "\n  namespace: ns-001\n"))

	u.types("/nothing ")
	u.sees("button", "Clear filter")
	u.press("Ctrl+K")
	u.types("export the list")
	u.misses("item", "Export the list as YAML…")
}

// With a portal the user says where, or nowhere.
func TestExport_WithThePortal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("there are portals on Linux only")
	}
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	path := filepath.Join(t.TempDir(), "my pods.json")
	bus := portaltest.Bus(t)
	portal := &portaltest.Portal{URIs: []string{"file://" + strings.ReplaceAll(path, " ", "%20")}}
	portaltest.Serve(t, bus, true, portal)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", bus)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	export := func(as string) {
		u.press("Ctrl+K")
		u.types("export the list as " + as)
		u.press("Enter")
	}
	export("json")
	u.sees("group", "Saved to "+path)
	u.isAt("grid", "Pods")
	text, err := os.ReadFile(path)
	must(t, err)
	testza.AssertEqual(t, 30, strings.Count(string(text), `"kind": "Pod"`))
	var name string
	must(t, portal.Seen().LastOpts["current_name"].Store(&name))
	testza.AssertTrue(t, strings.HasPrefix(name, "core.v1.pods-") && strings.HasSuffix(name, ".json"), name)

	portal.Answer(1) // cancelled
	export("yaml")
	u.until("the dialog", func() bool { return len(portal.Seen().Calls) == 2 })
	u.misses("group", "Exporting Pods…")
	u.misses("group", "Saved to…")

	portal.Answer(0, "file:///no/such/folder/pods.yaml")
	export("yaml")
	u.sees("group", "The export failed…")
	u.client.shot("export-failed", 1)
	u.sees("group", "The export failed. open /no/such/folder/pods.yaml: no such file or directory")
}

// What went wrong can be taken along, as in the web app.
func TestErrors_CanBeCopied(t *testing.T) {
	u := start(t, uitest.New(t, two()))
	u.client.tell(u.w, "error", "The export failed", "no space left on device")
	u.sees("group", "The export failed. no space left on device")
	u.click("button", "Copy")
	testza.AssertEqual(t, "The export failed\nno space left on device", u.desk.clipboard)
	u.misses("group", "The export failed. no space left on device")
}

// A webhook may refuse a change with any number of words, which must not push
// what closes the toast off the window.
func TestErrors_OfAnyLengthFit(t *testing.T) {
	u := start(t, uitest.New(t, two()))
	for _, why := range []string{strings.Repeat("denied by policy ", 300), strings.Repeat("denied\n", 300)} {
		u.client.tell(u.w, "error", "The change failed", why)
		u.sees("button", "Dismiss")
		u.click("button", "Copy")
		testza.AssertEqual(t, "The change failed\n"+strings.TrimSpace(why), u.desk.clipboard)
	}
}
