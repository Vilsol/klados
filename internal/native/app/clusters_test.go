package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func TestClusters_FavouritesAndOrder(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	testza.AssertEqual(t, []string{"prod", "staging"}, u.items())
	u.press("Down", "Ctrl+D")
	testza.AssertEqual(t, []string{"staging", "prod"}, u.items())
	u.click("button", "staging is no longer a favourite")
	testza.AssertEqual(t, []string{"prod", "staging"}, u.items())
	u.click("button", "Order of the clusters")
	u.types("connected")
	u.press("Enter")
	u.click("button", "Connect staging")
	u.until("the connected one to be first", func() bool { return slices.Equal([]string{"staging", "prod"}, u.items()) })
	u.click("button", "Make prod a favourite")
	u.client.close()
	u = start(t, m)
	u.press("Alt+Home")
	testza.AssertEqual(t, "prod", u.items()[0])
}

// A kubeconfig is added and removed with the keyboard, and nothing of it is in what
// the desktop app has.
func TestClusters_AddAndRemoveAKubeconfig(t *testing.T) {
	m := uitest.New(t, two())
	desktop(t, `{"schemaVersion":1,"kubeconfigPaths":[]}`)
	file, err := os.ReadFile(m.Kubeconfig)
	testza.AssertNoError(t, err)
	u := start(t, m)
	u.press("Ctrl+K")
	u.types("add a kubeconfig")
	u.press("Enter")
	u.isAt("textbox", "File")
	u.types("Downloads/it.yaml")
	u.press("Enter")
	u.sees("group", "Say all of where it is, from the / or ~/")
	u.click("button", "Paste it")
	u.isAt("textarea", "Kubeconfig")
	u.desk.clipboard = "users: ["
	u.press("Ctrl+V")
	u.press("Ctrl+Enter")
	u.sees("group", "not a valid kubeconfig")
	u.press("Ctrl+A")
	u.desk.clipboard = strings.ReplaceAll(string(file), "name: staging\n", "name: imported\n")
	u.press("Ctrl+V", "Ctrl+Enter")
	u.misses("dialog", "Add a kubeconfig")

	// Twins are told apart, and by where they come from.
	u.until("four", func() bool { return len(u.items()) == 4 })
	var twin string
	for _, name := range u.items() {
		if strings.HasPrefix(name, "prod · ") && !strings.HasSuffix(name, "config") {
			twin = name
		}
	}
	testza.AssertNotEqual(t, "", twin, u.items())
	u.reads("item", twin, "kubeconfigs-native")
	u.click("button", "What to do with "+twin)
	u.types("remove")
	u.press("Enter")
	u.sees("dialog", "Remove the kubeconfig?")
	u.click("button", "Remove")
	u.until("two", func() bool { return slices.Equal([]string{"prod", "staging"}, u.items()) })
	left, err := os.ReadDir(filepath.Join(xdg.ConfigHome, "klados", "kubeconfigs-native"))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, left, 0)
	u.click("button", "What to do with prod")
	u.misses("item", "Remove its kubeconfig…")
}

const parkedConfig = `{"schemaVersion":1,"kubeconfigPaths":["/nowhere/work.yaml"],"legacyContexts":{"old":{"cluster":{"readOnly":true,"accentColor":"#ff0000"}}}}`

func TestClusters_ProblemsAndWhatIsKept(t *testing.T) {
	m := uitest.New(t, two())
	desktop(t, parkedConfig)
	u := start(t, m)
	u.click("button", "2 problems with the kubeconfigs")
	u.misses("group", "/nowhere/work.yaml: …")
	u.click("button", "2 problems with the kubeconfigs")
	u.sees("group", "/nowhere/work.yaml: …")
	u.sees("group", "Kept for old, from before contexts had ids: read-only, a cluster setting…")
	u.misses("button", "Apply to …")

	u.click("button", "Discard what is kept for old")
	u.sees("text", `Settings kept for "old" from before context ids. Deleted: accent colour, read-only. This holds…`)
	u.click("button", "Cancel")
	u.sees("group", "Kept for old…")
	u.click("button", "Discard what is kept for old")
	u.click("button", "Discard")
	u.misses("group", "Kept for old…")
	u.client.close()

	u = start(t, m)
	u.sees("button", "1 problem with the kubeconfigs")
	u.misses("group", "Kept for old…")
}

// What is kept for a name whose file did not load protects every context of the
// name, until the user says which one it is for.
func TestClusters_ApplyWhatIsKept(t *testing.T) {
	m := uitest.New(t, two())
	m.AllowWrites = true
	desktop(t, `{"schemaVersion":1,"kubeconfigPaths":["/nowhere/work.yaml"],"heldContextNames":["prod"],"heldContexts":{"prod":{"doubt":["/nowhere/work.yaml"]}},
		"legacyContexts":{"prod":{"cluster":{"readOnly":true,"accentColor":"#ff0000"},"portForwards":[{"id":"f1","namespace":"ns-000","targetKind":"pod","targetName":"web","remotePort":80,"enabled":true}]}}}`)
	u := start(t, m)
	id := u.client.id("prod")
	testza.AssertTrue(t, u.client.b.ReadOnly(id))
	u.sees("button", "2 problems with the kubeconfigs")
	u.sees("group", "Kept for prod, from before contexts had ids: read-only, a cluster setting, a port-forward…")
	u.click("button", "Apply to prod…")
	u.sees("dialog", "Apply what is kept for prod to prod?")
	u.sees("text", `Settings kept for "prod" from before context ids. Into prod: read-only, accent colour, 1 saved port-forward (off). This holds…`)
	u.click("button", "Apply")
	u.misses("group", "Kept for prod…")

	applied := func(u *user) {
		u.Helper()
		testza.AssertTrue(u, u.client.b.ReadOnly(id), "its own now")
		testza.AssertEqual(u, "#ff0000", u.client.b.Settings(id).AccentColor)
		testza.AssertTrue(u, u.client.svc.Layers.Get(string(id), "readOnly").Locked, "what protects can only be made stricter")
		testza.AssertNotNil(u, u.client.b.SaveSetting(id, "readOnly", false))
		u.press("Alt+P")
		u.reads("item", "Pod web:80", "of the desktop app")
	}
	u.click("item", "prod")
	u.counts(30)
	applied(u)
	u.client.close()
	applied(start(t, m))
}

func TestShots_Clusters(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := uitest.New(t, two())
	settings(t, strings.Replace(parkedConfig, `"schemaVersion":1`, `"schemaVersion":1,"theme":"dark"`, 1))
	u := start(t, m)
	u.click("button", "Make staging a favourite")
	u.client.shot("clusters-dark", 1)
	u.press("Ctrl+K")
	u.types("add a kubeconfig")
	u.press("Enter")
	u.client.shot("clusters-add-dark", 1)
	u.click("button", "Paste it")
	testza.AssertNoError(t, u.client.b.SaveSetting("", "theme", "light"))
	testza.AssertNoError(t, u.client.b.SaveSetting("", "fontSize", 24))
	u.client.dress(u.w)
	u.client.shot("clusters-add-light-150", 1)
	u.press("Escape")
	u.client.resize(640, 800)
	u.client.shot("clusters-light-150-narrow", 1)
}

func TestScreensOfWhatIsKept(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			m := uitest.New(t, two())
			settings(t, `{"schemaVersion":1,"theme":"`+theme+`","kubeconfigPaths":["/nowhere/work.yaml"],"heldContextNames":["prod"],"heldContexts":{"prod":{"doubt":["/nowhere/work.yaml"]}},"legacyContexts":{"prod":{"cluster":{"readOnly":true,"accentColor":"#ff0000"}}}}`)
			u := start(t, m)
			u.sees("button", "Apply to prod…")
			u.client.shot("kept-"+theme, 1)
			u.click("button", "Apply to prod…")
			u.sees("button", "Apply")
			u.client.shot("kept-question-"+theme, 1)
		})
	}
}
