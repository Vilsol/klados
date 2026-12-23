package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
)

const evilPlugin = `{"schemaVersion":1,"name":"evil","version":"1.0.0","displayName":"Evil","minHostVersion":"1.0.0",
"extensions":{"detailTabs":[{"gvr":"core.v1.pods","id":"t","label":"T","component":"index.js"}]}}`

// A plugin's files are served only while the user trusts its JavaScript. And a
// link of a template may lead to a page or a picture that the plugin brought,
// which klados serves from its own origin: its scripts would have every RPC.
func TestPluginFiles_OnlyOfATrustedPluginAndNoDocuments(t *testing.T) {
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "evil")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(evilPlugin), 0o644))
	files := map[string]string{
		"page.html": "text/html; charset=utf-8",
		"icon.svg":  "image/svg+xml",
		"index.js":  "application/javascript; charset=utf-8",
		"index.mjs": "application/javascript; charset=utf-8",
		"notes":     "",
	}
	for name := range files {
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, name), []byte("<script>fetch('/klados.v1.AppService/GetCapabilities')</script>"), 0o644))
	}
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "node_modules", "x.js"), nil, 0o644))
	p := newTwoProds(t)
	testza.AssertNoError(t, p.srv.Start(t.Context()))
	t.Cleanup(func() { _ = p.srv.Stop() })

	get := func(name string) *http.Response {
		return doRequest(t, p.srv, probe{http.MethodGet, "/plugins/evil/" + name, ""}, http.Header{"Cookie": {tokenCookie(p.srv)}})
	}
	for name, mime := range files {
		resp := get(name)
		testza.AssertEqual(t, http.StatusOK, resp.StatusCode, name)
		testza.AssertEqual(t, "sandbox", resp.Header.Get("Content-Security-Policy"), name)
		testza.AssertEqual(t, "nosniff", resp.Header.Get("X-Content-Type-Options"), name)
		if mime != "" {
			testza.AssertEqual(t, mime, resp.Header.Get("Content-Type"), name)
		}
	}
	// Not in what the user trusts.
	testza.AssertEqual(t, http.StatusNotFound, get("node_modules/x.js").StatusCode)
	// As a file system that takes both for the same would have it.
	testza.AssertNoError(t, os.Rename(filepath.Join(dir, "node_modules"), filepath.Join(dir, "Node_Modules")))
	testza.AssertEqual(t, http.StatusNotFound, get("Node_Modules/x.js").StatusCode)

	_, err := p.c.plugin.TrustPluginComponents(t.Context(), &kladosv1.PluginSwitchRequest{Name: "evil"})
	testza.AssertNoError(t, err)
	for name := range files {
		testza.AssertEqual(t, http.StatusNotFound, get(name).StatusCode, name)
	}
}
