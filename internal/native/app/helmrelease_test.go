package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/release/common"
	helmrelease "helm.sh/helm/v4/pkg/release/v1"

	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// helmCluster is what a user does by the side of klados to the namespace ns-000.
type helmCluster struct {
	t   *testing.T
	api http.Handler
}

func (h helmCluster) post(kind string, obj map[string]any) {
	h.t.Helper()
	b, _ := json.Marshal(obj)
	rec := httptest.NewRecorder()
	h.api.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/namespaces/ns-000/"+kind, bytes.NewReader(b)))
	testza.AssertEqual(h.t, http.StatusCreated, rec.Code, rec.Body.String())
}

func (h helmCluster) has(path string) bool {
	rec := httptest.NewRecorder()
	h.api.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/ns-000/"+path, nil))
	return rec.Code == http.StatusOK
}

func (h helmCluster) release(revision int, status common.Status, manifest string, values map[string]any) {
	h.t.Helper()
	data, err := helm.EncodeRelease(&helmrelease.Release{
		Name: "shop", Namespace: "ns-000", Version: revision, Manifest: manifest, Config: values,
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: "shop", Version: fmt.Sprintf("1.%d.0", revision), AppVersion: "2.1", APIVersion: "v2", Description: "The shop of the fake cluster"}},
		Info:  &helmrelease.Info{Status: status, FirstDeployed: time.Now().Add(-90 * time.Hour), LastDeployed: time.Now().Add(-time.Duration(10-revision) * time.Hour), Description: "Upgrade complete", Notes: "Thank you for installing shop."},
		Hooks: []*helmrelease.Hook{{Name: "shop-test", Kind: "Pod", Events: []helmrelease.HookEvent{helmrelease.HookTest}, Manifest: "apiVersion: v1\nkind: Pod\nmetadata: {name: shop-test, annotations: {helm.sh/hook: test}}\n"}},
	})
	testza.AssertNoError(h.t, err)
	h.post("secrets", map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": helm.ReleaseSecretType, "data": map[string]any{"release": data},
		"metadata": map[string]any{"name": fmt.Sprintf("sh.helm.release.v1.shop.v%d", revision), "namespace": "ns-000", "labels": map[string]any{"owner": "helm", "name": "shop", "status": status.String(), "version": fmt.Sprint(revision)}},
	})
}

// A user at a Helm release: what it has, what is hidden, a rollback and an uninstall.
func TestAUserAtAHelmRelease(t *testing.T) {
	t.Run("1280 dark", func(t *testing.T) { atAHelmRelease(t, 1280, "dark") })
	if os.Getenv("NATIVE_SCREENSHOTS") != "" {
		t.Run("1280 light", func(t *testing.T) { atAHelmRelease(t, 1280, "light") })
		t.Run("700 dark", func(t *testing.T) { atAHelmRelease(t, 700, "dark") })
		t.Run("700 light", func(t *testing.T) { atAHelmRelease(t, 700, "light") })
	}
}

func atAHelmRelease(t *testing.T, width int, theme string) {
	object := func(kind, name, more string) string {
		return "---\napiVersion: v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n" + more
	}
	clusters := all()
	clusters["prod"].Count[synthetic.GVRConfigMaps], clusters["prod"].Count[synthetic.GVRSecrets] = 1, 1
	m := uitest.New(t, clusters)
	m.AllowWrites = true
	h := helmCluster{t, m.Clusters["prod"].API.Handler()}
	h.release(1, common.StatusSuperseded, object("ConfigMap", "shop", "data: {tier: back}\n")+object("ConfigMap", "shop-old", ""), map[string]any{"tier": "back"})
	h.release(2, common.StatusDeployed, object("ConfigMap", "shop", "data: {tier: front}\n")+object("Secret", "shop", "stringData: {password: hunter2}\n"), map[string]any{"dsn": "pg://shop:hunter2@db"})
	h.post("configmaps", map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "shop", "namespace": "ns-000"}, "data": map[string]any{"tier": "front"}})

	r := open(t, m, width, 1000)
	testza.AssertNoError(t, r.b.SaveSetting("", "theme", theme))
	r.settingsChanged(r.w)
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.until("the kinds", func() bool { return r.sh.Snapshot().KindsKnown })
	r.sh.OpenObject(shell.ObjectID{GVR: helm.VirtualGVR, Namespace: "ns-000", Name: "shop"})
	r.until("the release", func() bool { return r.page != nil && r.held.page == nil && settled(r.tab()) })
	u := sit(t, r.w)
	u.client = r
	says := func(u *user, texts ...string) {
		u.until(strings.Join(texts, ", "), func() bool {
			out := u.outline()
			for _, text := range texts {
				if !strings.Contains(out, text) {
					return false
				}
			}
			return true
		})
	}

	shots := func(name string) { r.shot(fmt.Sprintf("native-%s-%d-%s", name, width, theme), 1) }

	u.check("what the release is", func(u *user) {
		says(u, "Deployed", "shop 1.2.0", "The shop of the fake cluster")
		shots("overview")
	})
	u.check("what it has, and what the cluster lacks of it", func(u *user) {
		u.click("tab", "Notes")
		says(u, "Thank you for installing shop.")
		u.click("tab", "Hooks")
		says(u, "Pod/shop-test")
		shots("hooks")
		u.click("tab", "Resources")
		says(u, "1 object of 2 is missing in the cluster", "Secret/shop")
		shots("resources")
	})
	u.check("values are hidden until the user asks", func(u *user) {
		u.click("tab", "Manifest")
		says(u, "password: ••••••••")
		testza.AssertNotContains(u, u.outline(), "hunter2")
		shots("manifest")
		u.click("tab", "Values")
		says(u, "dsn: ••••••••")
		shots("values")
		u.click("button", "Show values")
		says(u, "pg://shop:hunter2@db")
		u.press("Escape")
		u.until("the values to be gone", func() bool { return !strings.Contains(u.outline(), "hunter2") })
	})
	u.check("the revisions, compared", func(u *user) {
		u.click("tab", "History")
		u.sees("button", "Compare 2 with…")
		shots("history")
		u.click("button", "Compare 2 with…")
		says(u, "tier: back", "tier: front")
		testza.AssertNotContains(u, u.outline(), "hunter2")
		shots("compare")
		u.press("Escape")
		u.misses("dialog", "Revision 2 of shop, compared")
	})
	u.check("a rollback says what it does, and does it", func(u *user) {
		u.click("button", "Roll back to 1…")
		says(u, "What happens to its objects (3)", "shop-old")
		shots("roll-back")
		u.click("button", "Roll back to revision 1")
		u.until("the object that it creates", func() bool { return h.has("configmaps/shop-old") })
		says(u, "Rollback to 1")
		u.click("tab", "Overview")
		says(u, "Roll back shop to revision 1: done")
		shots("rolled-back")
	})
	u.check("an uninstall says what it deletes, and does it", func(u *user) {
		u.click("button", "Uninstall…")
		says(u, "Deletes 2 objects of the cluster")
		shots("uninstall")
		u.click("button", "Uninstall")
		u.until("the objects to be gone", func() bool { return !h.has("configmaps/shop") && !h.has("secrets/sh.helm.release.v1.shop.v1") })
		says(u, "Uninstall shop")
		shots("uninstalled")
	})
}

// What klados would stop halfway is said before it is closed.
func TestAUserQuitsWhileHelmIsAtWork(t *testing.T) {
	r := open(t, uitest.New(t, two()), 1000, 700)
	u := sit(t, r.w)
	u.client = r
	r.plugins.Now.Operations = []services.Operation{{ID: "1", Plugin: ui.App, Label: "Roll back shop to revision 1", Whole: true, Status: services.ActionRunning}}
	u.press("Ctrl+Q")
	u.sees("dialog", "Quit now?")
	u.sees("text", "Roll back shop to revision 1 is not done. The window closes, and klados gives it 10 seconds to finish. Then it is stopped, which can leave it half done.")
	u.click("button", "Stay")
	u.misses("dialog", "Quit now?")
}
