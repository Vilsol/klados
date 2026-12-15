package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
	mgr.SetContextMemory(configMemory{cfg: cfg, sess: sess})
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
	testza.AssertNil(t, snap.KnownContexts, "the id memory holds paths and server URLs: it stays in the backend")
	testza.AssertNil(t, snap.LegacyContexts)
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
	snap, err = configSvc.GetConfig()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "team/dev", snap.StartupCluster, "the startup cluster goes out under the key the frontend knows")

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

	// One: its settings and namespace attach, except the tabs (they wait for
	// a start); its startup cluster, connection and last-active mark never
	// do, and its saved forwards attach disabled.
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
		testza.AssertFalse(t, slices.Contains(s.ConnectedClusters, goneID))
		testza.AssertEqual(t, "legacy-ns", s.ActiveNamespaces[goneID])
		testza.AssertNotEqual(t, goneID, s.LastActiveContext)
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
		mgr.SetContextMemory(configMemory{cfg: cfg, sess: sess})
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

// writeStateFiles puts cfgJSON and sessJSON into fresh XDG directories.
func writeStateFiles(t *testing.T, cfgJSON, sessJSON string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	xdg.Reload()
	t.Cleanup(xdg.Reload)
	for p, data := range map[string]string{
		filepath.Join(xdg.ConfigHome, "klados", "config.json"): cfgJSON,
		filepath.Join(xdg.StateHome, "klados", "session.json"): sessJSON,
	} {
		testza.AssertNoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		testza.AssertNoError(t, os.WriteFile(p, []byte(data), 0o644))
	}
}

// startApp is the kubeconfig and state part of AppService.Startup over the
// files in the XDG directories, with a ClusterService over it.
func startApp(t *testing.T) (*AppService, *ClusterService) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	sess := sessiontest.Load(t)
	mgr := cluster.NewManager(func(string, any) {}, cfg, ctx)
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	mgr.SetContextMemory(configMemory{cfg: cfg, sess: sess})
	var paths []string
	cfg.Read(func(c *config.Config) { paths = slices.Clone(c.KubeconfigPaths) })
	testza.AssertNoError(t, mgr.LoadKubeconfigs(paths))
	migrateContextState(ctx, mgr, cfg, sess)
	mgr.OnLoad(func() { attachLegacyState(ctx, mgr, cfg, sess, false) })
	app := &AppService{clusterMgr: mgr, config: cfg, session: sess, ctx: ctx}
	return app, &ClusterService{appService: app, session: sess, ctx: ctx}
}

// The state of the B1 review finding: two listed files define prod, the
// first (a.yaml, whose prod the state belonged to) is missing at the first
// start of this version.
func heldMigrationState(t *testing.T) (a, b string) {
	t.Helper()
	dir := t.TempDir()
	unrelated := writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated"))
	t.Setenv("KUBECONFIG", unrelated)
	a = filepath.Join(dir, "a.yaml")
	b = writeFile(t, dir, "b.yaml", multiContextKubeconfig("https://b.invalid:6443", "prod"))
	writeStateFiles(t,
		`{"kubeconfigPaths":["`+a+`","`+b+`"],"startupBehavior":"specific","startupCluster":"prod","clusters":{"prod":{"displayName":"A cluster","readOnly":true}},"portForwards":{"prod":[{"id":"pf-a","namespace":"db","resource":"svc","targetKind":"Service","targetName":"postgres","localPort":5432,"remotePort":5432,"enabled":true}]}}`,
		`{"connectedClusters":["prod"],"lastActiveContext":"prod","activeNamespaces":{"prod":"payments"}}`)
	return a, b
}

// While a listed file did not load, nothing stored by name is given to a
// context: the issues report says why, and nothing connects.
func assertHeld(t *testing.T, app *AppService, svc *ClusterService, missing string) {
	t.Helper()
	app.config.Read(func(c *config.Config) {
		testza.AssertLen(t, c.Clusters, 0)
		testza.AssertLen(t, c.PortForwards, 0)
		testza.AssertEqual(t, "", c.StartupCluster)
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertLen(t, s.ConnectedClusters, 0)
		testza.AssertEqual(t, "", s.LastActiveContext, "nothing to reconnect at start")
	})
	testza.AssertEqual(t, []string{"prod"}, app.config.PendingLegacyNames())
	issues := svc.ListKubeconfigIssues()
	i := slices.IndexFunc(issues.Errors, func(e cluster.SourceError) bool { return e.Path == missing })
	testza.AssertTrue(t, i >= 0, issues)
	testza.AssertContains(t, issues.Errors[i].Error, heldSettingsNote)
}

// The file comes back: the state moves to its prod, the context the name
// meant before ids, as the migration would have moved it, and nothing of it
// connects or forwards on its own.
func TestMigrateContextState_ListedFileMissingAtFirstStart(t *testing.T) {
	a, b := heldMigrationState(t)
	app, svc := startApp(t)
	mgr := app.clusterMgr
	assertHeld(t, app, svc, a)

	writeFile(t, filepath.Dir(a), "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "prod"))
	mgr.ReloadKubeconfigs([]string{a, b})
	aID, bID := idFrom(t, mgr, "prod", a), idFrom(t, mgr, "prod", b)
	app.config.Read(func(c *config.Config) {
		testza.AssertNil(t, c.Clusters[bID], "A's settings must not stick to B's cluster")
		testza.AssertNil(t, c.PortForwards[bID], "A's port-forward must not be restored against B")
		testza.AssertEqual(t, "A cluster", *c.Clusters[aID].DisplayName)
		testza.AssertTrue(t, c.Clusters[aID].ReadOnly != nil && *c.Clusters[aID].ReadOnly)
		testza.AssertEqual(t, "pf-a", c.PortForwards[aID][0].ID)
		testza.AssertFalse(t, c.PortForwards[aID][0].Enabled, "attached forwards are disabled")
		testza.AssertEqual(t, "", c.StartupCluster, "a held startup cluster never attaches")
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertEqual(t, "payments", s.ActiveNamespaces[aID])
		testza.AssertLen(t, s.ConnectedClusters, 0)
		testza.AssertEqual(t, "", s.LastActiveContext)
	})
	testza.AssertLen(t, app.config.LegacyNames(), 0)
	testza.AssertLen(t, app.session.LegacyNames(), 0)
	for _, e := range svc.ListKubeconfigIssues().Errors {
		testza.AssertFalse(t, strings.Contains(e.Error, heldSettingsNote))
	}
}

// The user removes the stale path instead: the name now means the only
// context left, and the state attaches to it, as the version before ids
// showed it while the file was missing.
func TestMigrateContextState_StalePathRemoved(t *testing.T) {
	a, b := heldMigrationState(t)
	app, svc := startApp(t)
	assertHeld(t, app, svc, a)

	_, err := svc.RemoveKubeconfigPath(a)
	testza.AssertNoError(t, err)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, "A cluster", *c.Clusters[bID].DisplayName)
		testza.AssertFalse(t, c.PortForwards[bID][0].Enabled)
	})
	testza.AssertLen(t, app.config.LegacyNames(), 0)
	testza.AssertLen(t, svc.ListKubeconfigIssues().Errors, 0)
}

// A missing $KUBECONFIG entry holds state back like a missing added path,
// and the issues report lists it although kubectl ignores it.
func TestMigrateContextState_MissingKubeconfigEnvEntry(t *testing.T) {
	dir := t.TempDir()
	b := writeFile(t, dir, "b.yaml", multiContextKubeconfig("https://b.invalid:6443", "prod"))
	missing := filepath.Join(dir, "missing.yaml")
	t.Setenv("KUBECONFIG", missing+string(os.PathListSeparator)+b)
	writeStateFiles(t, `{"clusters":{"prod":{"displayName":"P"}}}`, `{}`)
	app, svc := startApp(t)
	testza.AssertEqual(t, []string{"prod"}, app.config.LegacyNames())
	issues := svc.ListKubeconfigIssues()
	testza.AssertEqual(t, []cluster.SourceError{{Path: missing, Error: "file not found. " + heldSettingsNote}}, issues.Errors)
}

// A downgrade to a build from before ids, edits there, then this build again:
// the id entries stay in effect, the old build's edits under a name whose id
// has an entry are put aside as legacy state, and names it added move to
// their ids.
func TestMigrateContextState_DowngradeThenUpgrade(t *testing.T) {
	dir := t.TempDir()
	work := writeFile(t, dir, "work.yaml", multiContextKubeconfig("https://work.invalid:6443", "prod", "dev"))
	t.Setenv("KUBECONFIG", work)
	writeStateFiles(t, `{"clusters":{"prod":{"displayName":"before"}}}`, `{"activeNamespaces":{"prod":"ns-before"}}`)
	app, _ := startApp(t)
	prodID, devID := idFrom(t, app.clusterMgr, "prod", work), idFrom(t, app.clusterMgr, "dev", work)
	testza.AssertNoError(t, app.session.Close())

	// What the old build writes: no schemaVersion, knownContexts or
	// legacyContexts; the id keys kept; its edits by name.
	writeStateFiles(t,
		`{"clusters":{"`+prodID+`":{"displayName":"before"},"prod":{"displayName":"old build"},"dev":{"displayName":"dev"}}}`,
		`{"activeNamespaces":{"`+prodID+`":"ns-before","prod":"ns-old-build"}}`)
	app, _ = startApp(t)
	testza.AssertEqual(t, prodID, idFrom(t, app.clusterMgr, "prod", work))
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, "before", *c.Clusters[prodID].DisplayName)
		testza.AssertEqual(t, "dev", *c.Clusters[devID].DisplayName)
		testza.AssertNil(t, c.Clusters["prod"])
		testza.AssertEqual(t, `{"displayName":"old build"}`, string(c.LegacyContexts["prod"].Cluster))
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertEqual(t, "ns-before", s.ActiveNamespaces[prodID])
		testza.AssertEqual(t, `"ns-old-build"`, string(s.LegacyContexts["prod"].ActiveNamespace))
	})
}

// A per-cluster write for a name no loaded context has never makes the
// snapshots the name-keyed frontend reads depend on map order.
func TestKeyedSession_PassThroughWriteDoesNotShadowTheID(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	unrelated := writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated"))
	t.Setenv("KUBECONFIG", unrelated)
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1,"activeNamespaces":{"prod":"old-ns"}}`)
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	sess := sessiontest.Load(t)
	mgr := cluster.NewManager(func(string, any) {}, cfg, ctx)
	mgr.SetContextMemory(configMemory{cfg: cfg, sess: sess})
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	app := &AppService{clusterMgr: mgr, config: cfg, session: sess}

	p := writeFile(t, dir, "p.yaml", multiContextKubeconfig("https://p.invalid:6443", "prod"))
	mgr.ReloadKubeconfigs([]string{p})
	key := app.stateKey("prod")
	sess.Update(func(s *session.Session) { s.ActiveNamespaces[key] = "new-ns" })

	for range 200 {
		snap, err := app.GetSession()
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, "new-ns", snap.ActiveNamespaces["prod"])
	}
}

// A per-cluster write for a reference that is neither a loaded context nor a
// remembered id is refused; a remembered id that is not loaded right now
// (state the frontend read from GetConfig) is written under the id.
func TestPerClusterWrites_UnknownReference(t *testing.T) {
	dir := t.TempDir()
	work := writeFile(t, dir, "work.yaml", multiContextKubeconfig("https://work.invalid:6443", "prod"))
	t.Setenv("KUBECONFIG", work)
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1}`)
	app, svc := startApp(t)
	configSvc := NewConfigService(app.ctx, app.config)
	configSvc.SetAppService(app)
	metricsSvc := &MetricsService{appService: app, ctx: app.ctx}
	prodID := idFrom(t, app.clusterMgr, "prod", work)

	writes := map[string]func(ref string) error{
		"SwitchNamespace":        func(ref string) error { return svc.SwitchNamespace(ref, "ns") },
		"SetLastActiveContext":   app.SetLastActiveContext,
		"SetClusterPrefs":        func(ref string) error { return configSvc.SetClusterPrefs(ref, &config.ClusterPrefs{}) },
		"UpdateClusterSettings":  func(ref string) error { return configSvc.UpdateClusterSettings(ref, config.ClusterSettingsPatch{}) },
		"SetClusterSavedFilters": func(ref string) error { return configSvc.SetClusterSavedFilters(ref, "core.v1.pods", nil) },
		"SetStartupBehavior":     func(ref string) error { return configSvc.SetStartupBehavior("specific", ref) },
		"SetPrometheusEndpoint":  func(ref string) error { return metricsSvc.SetPrometheusEndpoint(ref, "http://p.invalid") },
	}
	for name, write := range writes {
		_, unknown := errors.AsType[*UnknownContextError](write("not-loaded"))
		testza.AssertTrue(t, unknown, name)
	}
	app.config.Read(func(c *config.Config) {
		testza.AssertNil(t, c.Clusters["not-loaded"])
		testza.AssertNil(t, c.Metrics["not-loaded"])
		testza.AssertEqual(t, "", c.StartupCluster)
	})
	app.session.Read(func(s *session.Session) {
		_, ok := s.ActiveNamespaces["not-loaded"]
		testza.AssertFalse(t, ok)
	})

	// The file goes away: prod's id, with settings stored under it, is
	// remembered, not loaded.
	testza.AssertNoError(t, configSvc.SetClusterPrefs("prod", &config.ClusterPrefs{}))
	testza.AssertNoError(t, os.Remove(work))
	app.clusterMgr.ReloadKubeconfigs(nil)
	testza.AssertNoError(t, svc.SwitchNamespace(prodID, "kept"))
	testza.AssertNoError(t, configSvc.SetStartupBehavior("chooser", prodID))
	app.session.Read(func(s *session.Session) { testza.AssertEqual(t, "kept", s.ActiveNamespaces[prodID]) })
}

// The startup reconnect retries by id: a reload between two attempts that
// makes the name mean another file's context does not connect that one.
func TestReconnectLast_RetriesByID(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	// b's prod cannot connect yet: its user is defined nowhere.
	b := writeFile(t, dir, "b.yaml", "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: \"https://b.invalid:6443\"}\ncontexts:\n- name: prod\n  context: {cluster: c, user: nobody}\n")
	a := filepath.Join(dir, "a.yaml")
	writeStateFiles(t, `{"schemaVersion":1,"kubeconfigPaths":["`+a+`","`+b+`"]}`, `{"schemaVersion":1}`)
	app, _ := startApp(t)
	bID := idFrom(t, app.clusterMgr, "prod", b)

	waits := 0
	app.reconnectLast(bID, func(time.Duration) bool {
		waits++
		writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "prod"))
		writeFile(t, dir, "b.yaml", multiContextKubeconfig("https://b.invalid:6443", "prod"))
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		return true
	})
	testza.AssertEqual(t, 1, waits)
	conn, err := app.clusterMgr.GetConnection(bID)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "https://b.invalid:6443", conn.Config.Host)
	_, err = app.clusterMgr.GetConnection(idFrom(t, app.clusterMgr, "prod", a))
	testza.AssertNotNil(t, err, "a.yaml's prod, which the name now means, was never connected")
}
