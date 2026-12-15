package services

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

const eksName = "arn:aws:eks:eu-west-1:123456789012:cluster/prod"

// multiContextKubeconfig is a kubeconfig with one context per name, all on
// one cluster and user.
func multiContextKubeconfig(server string, names ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: %q}\nusers:\n- name: u\n  user: {token: tok}\ncontexts:\n", server)
	for _, n := range names {
		fmt.Fprintf(&b, "- name: %q\n  context: {cluster: c, user: u}\n", n)
	}
	return b.String()
}

// writeOldStateFiles puts the old-format fixtures (internal/config and
// internal/session testdata) into fresh XDG directories, with the config
// listing extraPaths, and returns both files' paths and original bytes.
func writeOldStateFiles(t *testing.T, extraPaths ...string) (cfgPath, sessPath string, cfgData, sessData []byte) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)

	raw, err := os.ReadFile(filepath.Join("..", "config", "testdata", "config-v0.json"))
	testza.AssertNoError(t, err)
	var m map[string]json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(raw, &m))
	m["kubeconfigPaths"], err = json.Marshal(extraPaths)
	testza.AssertNoError(t, err)
	cfgData, err = json.MarshalIndent(m, "", "  ")
	testza.AssertNoError(t, err)
	sessData, err = os.ReadFile(filepath.Join("..", "session", "testdata", "session-v0.json"))
	testza.AssertNoError(t, err)

	cfgPath = filepath.Join(xdg.ConfigHome, "klados", "config.json")
	sessPath = filepath.Join(xdg.StateHome, "klados", "session.json")
	for p, data := range map[string][]byte{cfgPath: cfgData, sessPath: sessData} {
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		testza.AssertNoError(t, os.WriteFile(p, data, 0o644))
	}
	return cfgPath, sessPath, cfgData, sessData
}

func idFrom(t *testing.T, mgr *cluster.Manager, name, source string) string {
	t.Helper()
	for _, kc := range mgr.ListContexts() {
		if kc.Name == name && kc.SourcePath == source {
			return string(kc.ID)
		}
	}
	t.Fatalf("no context %q from %s", name, source)
	return ""
}

// The first start of this version over files an older one wrote: state moves
// to the context each name resolved to, the name-keyed frontend still sees
// and sends names, and legacy state attaches only once exactly one context
// has its name.
func TestMigrateContextState_OldFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	work := writeFile(t, dir, "work.yaml", multiContextKubeconfig("https://work.invalid:6443", eksName, "team/dev", "admin@kind-kind", "my cluster", "生产-クラスター", "shared"))
	other := writeFile(t, dir, "other.yaml", multiContextKubeconfig("https://other.invalid:6443", "shared"))
	t.Setenv("KUBECONFIG", work)
	cfgPath, sessPath, cfgData, sessData := writeOldStateFiles(t, other)

	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	sess := sessiontest.Load(t)
	mgr := cluster.NewManager(func(string, any) {}, cfg, ctx)
	mgr.SetContextMemory(configMemory{cfg})
	testza.AssertNoError(t, mgr.LoadKubeconfigs([]string{other}))
	migrateContextState(ctx, mgr, cfg, sess)
	mgr.OnLoad(func() { attachLegacyState(ctx, mgr, cfg, sess, false) })

	for p, data := range map[string][]byte{cfgPath: cfgData, sessPath: sessData} {
		bak, err := os.ReadFile(p + ".bak")
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, string(data), string(bak))
	}

	id := func(name string) string { return idFrom(t, mgr, name, work) }
	sharedFirst, sharedOther := id("shared"), idFrom(t, mgr, "shared", other)
	cfg.Read(func(c *config.Config) {
		testza.AssertEqual(t, config.CurrentSchemaVersion, c.SchemaVersion)
		testza.AssertEqual(t, "Prod (EKS)", *c.Clusters[id(eksName)].DisplayName)
		testza.AssertEqual(t, "Mine", *c.Clusters[id("my cluster")].DisplayName)
		testza.AssertEqual(t, "#30d030", *c.Clusters[id("生产-クラスター")].AccentColor)
		testza.AssertEqual(t, "Shared, first file", *c.Clusters[sharedFirst].DisplayName, "an ambiguous name's state goes to the first in load order")
		testza.AssertNil(t, c.Clusters[sharedOther])
		testza.AssertEqual(t, "pf-web", c.PortForwards[id("admin@kind-kind")][0].ID)
		testza.AssertEqual(t, "http://prometheus.monitoring.svc:9090", c.Metrics[id(eksName)].PrometheusURL)
		testza.AssertEqual(t, "", c.StartupCluster)
		testza.AssertLen(t, c.KnownContexts, 7, "the id memory is saved")
	})
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, cfg.LegacyNames())
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, sess.LegacyNames())
	sess.Read(func(s *session.Session) {
		testza.AssertEqual(t, []string{id(eksName), id("team/dev"), sharedFirst}, s.ConnectedClusters)
		testza.AssertEqual(t, "payments", s.ActiveNamespaces[id(eksName)])
		testza.AssertEqual(t, id("my cluster"), s.OpenTabs[s.ActiveTab].ClusterContext)
	})

	// The frontend still knows contexts by name.
	app := &AppService{clusterMgr: mgr, config: cfg, session: sess}
	configSvc := NewConfigService(ctx, cfg)
	configSvc.SetAppService(app)
	snap, err := configSvc.GetConfig()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Shared, first file", *snap.Clusters["shared"].DisplayName)
	testza.AssertEqual(t, "Prod (EKS)", *snap.Clusters[eksName].DisplayName)
	testza.AssertEqual(t, "pf-web", snap.PortForwards["admin@kind-kind"][0].ID)
	testza.AssertTrue(t, configSvc.GetResolvedPrefs(eksName).ReadOnly)
	testza.AssertEqual(t, "Mine", *configSvc.GetClusterPrefs("my cluster").DisplayName)
	got, err := app.GetSession()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{eksName, "team/dev", "shared"}, got.ConnectedClusters)
	testza.AssertEqual(t, "payments", got.ActiveNamespaces[eksName])
	testza.AssertEqual(t, []string{eksName, "my cluster", "admin@kind-kind"}, []string{got.OpenTabs[0].ClusterContext, got.OpenTabs[1].ClusterContext, got.OpenTabs[2].ClusterContext})

	// What it sends by name is stored by id.
	app.SaveUIState([]session.TabState{{ClusterContext: "team/dev", GVR: "core.v1.pods"}, {ClusterContext: "not-loaded", GVR: "core.v1.pods"}}, 1, false, 0, 0)
	testza.AssertNoError(t, configSvc.SetStartupBehavior("specific", "team/dev"))
	testza.AssertNoError(t, configSvc.SetClusterSavedFilters("shared", "core.v1.pods", []config.SavedFilter{{Name: "f"}}))
	sess.Read(func(s *session.Session) {
		testza.AssertEqual(t, id("team/dev"), s.OpenTabs[0].ClusterContext)
		testza.AssertEqual(t, "not-loaded", s.OpenTabs[1].ClusterContext)
	})
	cfg.Read(func(c *config.Config) {
		testza.AssertEqual(t, id("team/dev"), c.StartupCluster)
		testza.AssertEqual(t, "f", c.Clusters[sharedFirst].SavedFilters["core.v1.pods"][0].Name)
	})

	// Two contexts named gone-context: nothing attaches (decision 4).
	gone1 := writeFile(t, dir, "gone1.yaml", multiContextKubeconfig("https://gone1.invalid:6443", "gone-context"))
	gone2 := writeFile(t, dir, "gone2.yaml", multiContextKubeconfig("https://gone2.invalid:6443", "gone-context"))
	mgr.ReloadKubeconfigs([]string{other, gone1, gone2})
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, cfg.LegacyNames())
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, sess.LegacyNames())
	g1, g2 := idFrom(t, mgr, "gone-context", gone1), idFrom(t, mgr, "gone-context", gone2)
	cfg.Read(func(c *config.Config) {
		testza.AssertNil(t, c.Clusters[g1])
		testza.AssertNil(t, c.Clusters[g2])
	})

	// One: it attaches, except the tabs (they wait for a start) and the
	// startup cluster, which was chosen since.
	mgr.ReloadKubeconfigs([]string{other, gone2})
	goneID := idFrom(t, mgr, "gone-context", gone2)
	cfg.Read(func(c *config.Config) {
		testza.AssertEqual(t, "Gone", *c.Clusters[goneID].DisplayName)
		testza.AssertEqual(t, "http://gone.invalid:9090", c.Metrics[goneID].PrometheusURL)
		testza.AssertEqual(t, "pf-gone", c.PortForwards[goneID][0].ID)
		testza.AssertEqual(t, id("team/dev"), c.StartupCluster)
	})
	testza.AssertEqual(t, []string{"in-cluster"}, cfg.LegacyNames())
	sess.Read(func(s *session.Session) {
		testza.AssertTrue(t, slices.Contains(s.ConnectedClusters, goneID))
		testza.AssertEqual(t, "legacy-ns", s.ActiveNamespaces[goneID])
		testza.AssertEqual(t, goneID, s.LastActiveContext)
		testza.AssertNotNil(t, s.LegacyContexts["gone-context"].OpenTabs)
	})

	// On disk too.
	var onDisk config.Config
	data, err := os.ReadFile(cfgPath)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(data, &onDisk))
	testza.AssertEqual(t, "Gone", *onDisk.Clusters[goneID].DisplayName)
}

// A start over files this version already migrated changes nothing.
func TestMigrateContextState_SecondStartIsNoOp(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	work := writeFile(t, dir, "work.yaml", multiContextKubeconfig("https://work.invalid:6443", eksName, "team/dev", "admin@kind-kind", "my cluster", "生产-クラスター", "shared"))
	t.Setenv("KUBECONFIG", work)
	cfgPath, sessPath, _, _ := writeOldStateFiles(t)

	start := func() {
		cfg, err := config.Load()
		testza.AssertNoError(t, err)
		sess, err := session.Load()
		testza.AssertNoError(t, err)
		mgr := cluster.NewManager(func(string, any) {}, cfg, ctx)
		mgr.SetContextMemory(configMemory{cfg})
		testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
		migrateContextState(ctx, mgr, cfg, sess)
	}
	start()
	first := map[string][]byte{}
	for _, p := range []string{cfgPath, sessPath} {
		first[p], _ = os.ReadFile(p)
	}
	start()
	for _, p := range []string{cfgPath, sessPath} {
		again, err := os.ReadFile(p)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, string(first[p]), string(again), p)
		_, err = os.Stat(p + ".bak.2")
		testza.AssertTrue(t, os.IsNotExist(err))
	}
}
