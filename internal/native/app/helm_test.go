package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"

	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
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
	data, err := helm.EncodeRelease(&release.Release{
		Name: "shop", Namespace: "ns-000", Version: revision, Manifest: manifest, Config: values,
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: "shop", Version: fmt.Sprintf("1.%d.0", revision), AppVersion: "2.1", APIVersion: "v2", Description: "The shop of the fake cluster"}},
		Info:  &release.Info{Status: status, FirstDeployed: time.Now().Add(-90 * time.Hour), LastDeployed: time.Now().Add(-time.Duration(10-revision) * time.Hour), Description: "Upgrade complete", Notes: "Thank you for installing shop."},
		Hooks: []*release.Hook{{Name: "shop-test", Kind: "Pod", Events: []release.HookEvent{release.HookTest}, Manifest: "apiVersion: v1\nkind: Pod\nmetadata: {name: shop-test, annotations: {helm.sh/hook: test}}\n"}},
	})
	testza.AssertNoError(h.t, err)
	h.post("secrets", map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": helm.ReleaseSecretType, "data": map[string]any{"release": data},
		"metadata": map[string]any{"name": fmt.Sprintf("sh.helm.release.v1.shop.v%d", revision), "namespace": "ns-000", "labels": map[string]any{"owner": "helm", "name": "shop", "status": status.String(), "version": fmt.Sprint(revision)}},
	})
}

// A user at a Helm release: what it has, what is hidden, a rollback and an uninstall.
func TestAUserAtAHelmRelease(t *testing.T) {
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

	r := open(t, m, 1280, 1000)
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

	u.check("what the release is", func(u *user) {
		says(u, "Deployed", "shop 1.2.0", "The shop of the fake cluster")
		u.client.shot("helm-overview", 1)
	})
	u.check("what it has, and what the cluster lacks of it", func(u *user) {
		u.click("tab", "Notes")
		says(u, "Thank you for installing shop.")
		u.click("tab", "Hooks")
		says(u, "Pod/shop-test")
		u.client.shot("helm-hooks", 1)
		u.click("tab", "Resources")
		says(u, "1 object of 2 is missing in the cluster", "Secret/shop")
		u.client.shot("helm-resources", 1)
	})
	u.check("values are hidden until the user asks", func(u *user) {
		u.click("tab", "Manifest")
		says(u, "password: ••••••••")
		testza.AssertNotContains(u, u.outline(), "hunter2")
		u.client.shot("helm-manifest", 1)
		u.click("tab", "Values")
		says(u, "dsn: ••••••••")
		u.client.shot("helm-values", 1)
		u.click("button", "Show values")
		says(u, "pg://shop:hunter2@db")
		u.press("Escape")
		u.until("the values to be gone", func() bool { return !strings.Contains(u.outline(), "hunter2") })
	})
	u.check("the revisions, compared", func(u *user) {
		u.click("tab", "History")
		u.sees("button", "Compare with…")
		u.client.shot("helm-history", 1)
		u.click("button", "Compare with…")
		says(u, "tier: back", "tier: front")
		testza.AssertNotContains(u, u.outline(), "hunter2")
		u.client.shot("helm-compare", 1)
		u.press("Escape")
		u.misses("dialog", "Revision 2 of shop, compared")
	})
	u.check("a rollback says what it does, and does it", func(u *user) {
		u.click("button", "Roll back to it…")
		says(u, "What happens to its objects (3)", "shop-old")
		u.client.shot("helm-roll-back", 1)
		u.click("button", "Roll back to revision 1")
		u.until("the object that it creates", func() bool { return h.has("configmaps/shop-old") })
		says(u, "Rollback to 1")
		u.click("tab", "Overview")
		says(u, "Roll back shop to revision 1: done")
		u.client.shot("helm-rolled-back", 1)
	})
	u.check("an uninstall says what it deletes, and does it", func(u *user) {
		u.click("button", "Uninstall…")
		says(u, "Deletes 2 objects of the cluster")
		u.client.shot("helm-uninstall", 1)
		u.click("button", "Uninstall")
		u.until("the objects to be gone", func() bool { return !h.has("configmaps/shop") && !h.has("secrets/sh.helm.release.v1.shop.v1") })
		says(u, "Uninstall shop")
		u.client.shot("helm-uninstalled", 1)
	})
}
