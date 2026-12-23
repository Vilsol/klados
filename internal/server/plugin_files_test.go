package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/services"
)

// A link of a template may lead to a page or a picture that the plugin brought,
// which klados serves from its own origin: its scripts would have every RPC.
func TestPluginFiles_AsADocumentRunNothing(t *testing.T) {
	dir := t.TempDir()
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "evil"), 0o755))
	app := &services.AppService{}
	app.RegisterPluginsDir(dir)
	srv := New(t.Context(), NewHub(t.Context()), Deps{App: app}, Options{Addr: "127.0.0.1:0"})
	testza.AssertNoError(t, srv.Start(t.Context()))
	t.Cleanup(func() { _ = srv.Stop() })

	for name, mime := range map[string]string{
		"page.html": "text/html; charset=utf-8",
		"icon.svg":  "image/svg+xml",
		"index.js":  "application/javascript; charset=utf-8",
		"notes":     "text/plain; charset=utf-8",
	} {
		testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "evil", name), []byte("<script>fetch('/klados.v1.AppService/GetCapabilities')</script>"), 0o644))
		resp := doRequest(t, srv, probe{http.MethodGet, "/plugins/evil/" + name, ""}, nil)
		testza.AssertEqual(t, http.StatusOK, resp.StatusCode, name)
		testza.AssertEqual(t, "sandbox", resp.Header.Get("Content-Security-Policy"), name)
		testza.AssertEqual(t, "nosniff", resp.Header.Get("X-Content-Type-Options"), name)
		if name != "notes" {
			testza.AssertEqual(t, mime, resp.Header.Get("Content-Type"), name)
		}
	}
}
