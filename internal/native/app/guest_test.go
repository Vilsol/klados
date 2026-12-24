package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// Checks 17 to 19: three plugins with a program and a column, of which one never
// ends, and one may not read pods.
func TestChecks17To19(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(200)})
	plugins := map[string]pluginFiles{}
	for name, may := range map[string]string{"guest-echo": `"get", "list", "watch"`, "guest-loop": `"get", "list", "watch"`, "guest-noperm": ""} {
		resources := "[]"
		if may != "" {
			resources = fmt.Sprintf(`[{"group": "", "version": "v1", "resource": "pods", "verbs": [%s]}]`, may)
		}
		key := map[string]string{"guest-echo": "guestEcho", "guest-loop": "guestLoop", "guest-noperm": "guestNoperm"}[name]
		plugins[name] = pluginFiles{
			"manifest.json": fmt.Sprintf(`{"schemaVersion": 1, "name": %q, "version": "0.1.0", "displayName": %q, "minHostVersion": "0.0.0",
				"permissions": {"resources": %s, "wasi": {"env": true}},
				"extensions": {"enrichers": {"gvrs": ["core.v1.pods"], "wasm": "plugin.wasm"}, "ui": ["ui/"]}}`, name, name, resources),
			"ui/column.yaml": fmt.Sprintf("schema: ui/1.0\nslot: listColumn\nid: out\nlabel: %s\ngvr: core.v1.pods\nvalue: {text: \"'read ' + plugins.%s.name\"}\n", name, key),
		}
	}
	installed(t, m, plugins)
	wasm := filepath.Join(t.TempDir(), "guest.wasm")
	build := exec.Command("go", "build", "-buildmode=c-shared", "-o", wasm, ".")
	build.Dir = "../../plugin/testdata/guest"
	build.Env = append(append(os.Environ(), goEnv...), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the guest: %v\n%s", err, out)
	}
	program, err := os.ReadFile(wasm)
	must(t, err)
	for name := range plugins {
		must(t, os.WriteFile(filepath.Join(xdg.DataHome, "klados", "plugins", name, "plugin.wasm"), program, 0o600))
	}
	u := start(t, m)
	u.client.resize(1900, 800) // for all columns
	u.click("item", "prod")
	u.counts(200)
	u.compiled("group", "The plugin guest-loop failed. plugin_enrich timed out after 250ms") // which does not stay
	u.compiled("item", "guest-echo read ")

	u.check("17 the column of a plugin is after klados' own", func(u *user) {
		u.click("button", "Name")
		u.reads("item", pod(3), "guest-echo read "+pod(3))
		titles := u.titles()
		testza.AssertContains(u, titles[len(titles)-3:], "guest-echo", "%v", titles)
	})
	u.check("18 a program that never ends leaves the list as usable as it was", func(u *user) {
		u.click("button", "Name")
		u.seesRows(0, func(i int) string { return pod(199 - i) })
		u.types("/" + pod(17))
		u.counts(1)
		u.click("button", "Clear")
		u.counts(200)
		u.reads("item", pod(199), "guest-echo read "+pod(199))
	})
	u.check("19 a program that may not read pods gets none", func(u *user) {
		testza.AssertNotContains(u, u.outline(), "guest-noperm read")
	})
	u.check("and the page of the plugins says how each does", func(u *user) {
		u.toPlugins()
		u.reads("group", "Plugin guest-echo", "Active")
		u.reads("group", "Plugin guest-loop", "Error")
		u.sees("text", "enricher for core.v1.pods refused: the plugin lacks get permission on it")
	})
}
