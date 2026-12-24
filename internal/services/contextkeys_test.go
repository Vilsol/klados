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
	"github.com/Vilsol/klados/internal/testenv"
	"k8s.io/client-go/tools/clientcmd"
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
	app := &AppService{clusterMgr: mgr, config: cfg, session: sess, ctx: ctx}
	app.wireContextState([]string{other})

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
	testza.AssertEqual(t, "Prod (EKS)", mgr.DisplayName(id(eksName)), "names that the settings had by name hold at once")
	testza.AssertEqual(t, "shared · other.yaml", mgr.DisplayName(sharedOther))
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, cfg.LegacyNames())
	testza.AssertEqual(t, []string{"gone-context", "in-cluster"}, sess.LegacyNames())
	sess.Read(func(s *session.Session) {
		testza.AssertEqual(t, []string{id(eksName), id("team/dev"), sharedFirst}, s.ConnectedClusters)
		testza.AssertEqual(t, "payments", s.ActiveNamespaces[id(eksName)])
		testza.AssertEqual(t, id("my cluster"), s.OpenTabs[s.ActiveTab].ClusterContext)
	})

	// GetConfig and GetSession go out as stored: by id.
	configSvc := NewConfigService(ctx, cfg)
	configSvc.SetAppService(app)
	snap, err := configSvc.GetConfig()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "Shared, first file", *snap.Clusters[sharedFirst].DisplayName)
	testza.AssertNil(t, snap.Clusters["shared"])
	testza.AssertEqual(t, "Prod (EKS)", *snap.Clusters[id(eksName)].DisplayName)
	testza.AssertEqual(t, "pf-web", snap.PortForwards[id("admin@kind-kind")][0].ID)
	testza.AssertTrue(t, configSvc.GetResolvedPrefs(id(eksName)).ReadOnly)
	testza.AssertEqual(t, "Mine", *configSvc.GetClusterPrefs(id("my cluster")).DisplayName)
	testza.AssertNil(t, snap.KnownContexts, "the id memory holds paths and server URLs: it stays in the backend")
	testza.AssertNil(t, snap.LegacyContexts)
	got, err := app.GetSession()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{id(eksName), id("team/dev"), sharedFirst}, got.ConnectedClusters)
	testza.AssertEqual(t, "payments", got.ActiveNamespaces[id(eksName)])
	testza.AssertEqual(t, []string{id(eksName), id("my cluster"), id("admin@kind-kind")}, []string{got.OpenTabs[0].ClusterContext, got.OpenTabs[1].ClusterContext, got.OpenTabs[2].ClusterContext})

	// What it sends is stored by id; a context name is no reference.
	app.SaveUIState([]session.TabState{{ClusterContext: id("team/dev"), GVR: "core.v1.pods"}, {ClusterContext: "not-loaded", GVR: "core.v1.pods"}}, 1, false, 0, 0)
	testza.AssertNoError(t, configSvc.SetStartupBehavior("specific", id("team/dev")))
	testza.AssertNoError(t, configSvc.SetClusterSavedFilters(sharedFirst, "core.v1.pods", []config.SavedFilter{{Name: "f"}}))
	_, unknown := errors.AsType[*UnknownContextError](configSvc.SetClusterSavedFilters("shared", "core.v1.pods", []config.SavedFilter{{Name: "g"}}))
	testza.AssertTrue(t, unknown, "a name is refused, not stored")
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
	testza.AssertEqual(t, id("team/dev"), snap.StartupCluster, "the startup cluster goes out as stored, by id")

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
		testza.AssertFalse(t, c.PortForwards[goneID][0].Enabled)
		testza.AssertEqual(t, id("team/dev"), c.StartupCluster)
	})
	testza.AssertEqual(t, []string{"in-cluster"}, cfg.LegacyNames())
	sess.Read(func(s *session.Session) {
		testza.AssertFalse(t, slices.Contains(s.ConnectedClusters, goneID))
		testza.AssertEqual(t, "legacy-ns", s.ActiveNamespaces[goneID])
		testza.AssertNotEqual(t, goneID, s.LastActiveContext)
		testza.AssertNil(t, s.LegacyContexts["gone-context"])
		testza.AssertLen(t, s.PendingTabs, 1, "its tab reopens at the next start")
		testza.AssertEqual(t, goneID, s.PendingTabs[0].ClusterContext)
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
		app := &AppService{clusterMgr: cluster.NewManager(func(string, any) {}, cfg, ctx), config: cfg, session: sess, ctx: ctx}
		app.wireContextState(nil)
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
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	return startOver(t, cfg, sessiontest.Load(t))
}

func startOver(t *testing.T, cfg *config.Config, sess *session.Session) (*AppService, *ClusterService) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	mgr := cluster.NewManager(func(string, any) {}, cfg, ctx)
	t.Cleanup(func() { _ = mgr.DisconnectAll() })
	var paths []string
	cfg.Read(func(c *config.Config) { paths = slices.Clone(c.KubeconfigPaths) })
	app := &AppService{clusterMgr: mgr, config: cfg, session: sess, ctx: ctx}
	svc := &ClusterService{appService: app, session: sess, ctx: ctx}
	app.wireContextState(paths)
	return app, svc
}

// heldState writes the state of the B1 review finding: an old config and
// session that keep prod's state by name, and kubeconfigPaths in the order
// given ("missing" is a listed file that does not exist yet). It returns the
// directory the files are in.
func heldState(t *testing.T, paths ...string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	var listed []string
	for _, p := range paths {
		listed = append(listed, `"`+filepath.Join(dir, p)+`"`)
	}
	writeStateFiles(t,
		`{"kubeconfigPaths":[`+strings.Join(listed, ",")+`],"startupBehavior":"specific","startupCluster":"prod","clusters":{"prod":{"displayName":"A cluster","readOnly":true}},"portForwards":{"prod":[{"id":"pf-a","namespace":"db","resource":"svc","targetKind":"Service","targetName":"postgres","localPort":5432,"remotePort":5432,"enabled":true}]}}`,
		`{"connectedClusters":["prod"],"lastActiveContext":"prod","activeNamespaces":{"prod":"payments"}}`)
	return dir
}

func prodFile(t *testing.T, dir, name, server string) string {
	t.Helper()
	return writeFile(t, dir, name, multiContextKubeconfig(server, "prod"))
}

// assertParked checks that prod's state, held, applies to no context and
// that nothing reads it but the read-only guard: b (heldState's prod) is
// read-only by it, no state is keyed by the name, the frontend sees none of
// it, and the issues panel lists it.
func assertParked(t *testing.T, app *AppService, svc *ClusterService, b string) {
	t.Helper()
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertTrue(t, app.ReadOnly(bID), "the held read-only setting guards every context called prod")
	noNameKeys(t, app, "prod")
	configSvc := NewConfigService(app.ctx, app.config)
	configSvc.SetAppService(app)
	snap, err := configSvc.GetConfig()
	testza.AssertNoError(t, err)
	testza.AssertNil(t, snap.Clusters[bID])
	testza.AssertLen(t, snap.HeldContextNames, 0)
	testza.AssertEqual(t, "", snap.StartupCluster)
	testza.AssertTrue(t, configSvc.GetResolvedPrefs(bID).HeldReadOnly)
	sessSnap, err := app.GetSession()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "", sessSnap.LastActiveContext)
	testza.AssertLen(t, sessSnap.ConnectedClusters, 0)
	parked := svc.ListKubeconfigIssues().Parked
	testza.AssertLen(t, parked, 1)
	testza.AssertEqual(t, config.ParkedSettings{Settings: []string{"displayName", "readOnly"}, Forwards: 1, StartupCluster: true}, parked[0].Settings)
	testza.AssertEqual(t, session.ParkedState{Namespace: true, Connected: true}, parked[0].Session)
}

// assertMoved checks that prod's state moved to id by the migration's rule:
// the startup cluster, connection and last active context included.
func assertMoved(t *testing.T, app *AppService, id string) {
	t.Helper()
	testza.AssertLen(t, app.config.HeldNames(), 0)
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, "A cluster", *c.Clusters[id].DisplayName)
		testza.AssertTrue(t, *c.Clusters[id].ReadOnly)
		testza.AssertTrue(t, c.PortForwards[id][0].Enabled, "moved, not merged: as the migration moves it")
		testza.AssertEqual(t, id, c.StartupCluster)
		testza.AssertNil(t, c.Clusters["prod"])
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertEqual(t, id, s.LastActiveContext)
		testza.AssertEqual(t, []string{id}, s.ConnectedClusters)
		testza.AssertEqual(t, "payments", s.ActiveNamespaces[id])
	})
}

// assertMerged checks that prod's parked state merged into id at the end
// of its hold, conservatively: settings and namespace where id had none,
// read-only, the forward disabled; no startup cluster, connection or last
// active context.
func assertMerged(t *testing.T, app *AppService, id string) {
	t.Helper()
	testza.AssertLen(t, app.config.HeldNames(), 0)
	testza.AssertLen(t, app.parkedNames(), 0)
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, "A cluster", *c.Clusters[id].DisplayName)
		testza.AssertTrue(t, *c.Clusters[id].ReadOnly)
		testza.AssertEqual(t, "pf-a", c.PortForwards[id][0].ID)
		testza.AssertFalse(t, c.PortForwards[id][0].Enabled, "merged disabled")
		testza.AssertEqual(t, "", c.StartupCluster)
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertEqual(t, "", s.LastActiveContext)
		testza.AssertLen(t, s.ConnectedClusters, 0)
		testza.AssertEqual(t, "payments", s.ActiveNamespaces[id])
	})
	noNameKeys(t, app, "prod")
}

func noteFor(svc *ClusterService, path string) string {
	for _, e := range svc.ListKubeconfigIssues().Errors {
		if e.Path == path && e.Context == "" {
			return e.Error
		}
	}
	return ""
}

// A listed file that did not load after the first file defining a name
// cannot have owned it: the name migrates at once.
func TestHold_FailedSourceAfterTheDefiner(t *testing.T) {
	dir := heldState(t, "b.yaml", "a.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", b))
	testza.AssertFalse(t, strings.Contains(noteFor(svc, filepath.Join(dir, "a.yaml")), "may define"))
}

// One before it may have: prod's state is parked, held and recorded for b
// (its first file then), with a.yaml in doubt. A write for the name is
// refused; writes for b go to b's own entry. When a.yaml loads and defines
// prod too, it is not known whose state it is: it stays parked and held,
// guarding both, until the user applies it.
func TestHold_FailedSourceBeforeTheDefiner(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	a := filepath.Join(dir, "a.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	assertParked(t, app, svc, b)
	note := noteFor(svc, a)
	testza.AssertContains(t, note, "It may define prod")
	testza.AssertContains(t, note, "Removing it from the list leaves them for you to apply or discard")
	bID := idFrom(t, app.clusterMgr, "prod", b)
	rec, recorded := app.config.Held("prod")
	testza.AssertTrue(t, recorded)
	testza.AssertEqual(t, bID, rec.ID)
	testza.AssertLen(t, rec.Doubt, 1)

	configSvc := NewConfigService(app.ctx, app.config)
	configSvc.SetAppService(app)
	accent := "#ff0000"
	_, unknown := errors.AsType[*UnknownContextError](configSvc.UpdateClusterSettings("prod", config.ClusterSettingsPatch{AccentColor: config.Optional[string]{Set: true, Value: &accent}}))
	testza.AssertTrue(t, unknown, "a name is no reference")
	_, unknown = errors.AsType[*UnknownContextError](svc.SwitchNamespace("prod", "orders"))
	testza.AssertTrue(t, unknown)
	testza.AssertNoError(t, configSvc.UpdateClusterSettings(bID, config.ClusterSettingsPatch{AccentColor: config.Optional[string]{Set: true, Value: &accent}}))
	testza.AssertNoError(t, svc.SwitchNamespace(bID, "orders"))

	prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
	app.clusterMgr.ReloadKubeconfigs([]string{a, b})
	aID := idFrom(t, app.clusterMgr, "prod", a)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames(), "contested: the user decides")
	rec, _ = app.config.Held("prod")
	testza.AssertLen(t, rec.Doubt, 0)
	testza.AssertLen(t, rec.Contested, 1)
	testza.AssertTrue(t, app.ReadOnly(aID) && app.ReadOnly(bID))
	parked := svc.ListKubeconfigIssues().Parked
	testza.AssertLen(t, parked, 1)
	testza.AssertContains(t, parked[0].Reason, "define \"prod\" too")
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, `{"accentColor":"#ff0000"}`, asJSON(t, c.Clusters[bID]), "b keeps its own, nothing more")
		testza.AssertNil(t, c.Clusters[aID])
	})

	testza.AssertNoError(t, svc.ApplyParkedState("prod", aID))
	assertMerged(t, app, aID)
	testza.AssertEqual(t, "orders", svc.GetActiveNamespace(bID))
	testza.AssertFalse(t, app.ReadOnly(bID), "the hold is over: b follows its own settings")
	testza.AssertEqual(t, "", noteFor(svc, a))
}

// A connection never depends on parked state: b, guarded by the held entry,
// keeps its connection when a.yaml loads, whether the state merges into b
// (a.yaml does not define prod) or stays held (it does: contested).
func TestHold_EndingNeverDisconnects(t *testing.T) {
	for _, definesProd := range []bool{true, false} {
		t.Run(fmt.Sprintf("the returning file defines prod: %v", definesProd), func(t *testing.T) {
			dir := heldState(t, "a.yaml", "b.yaml")
			a := filepath.Join(dir, "a.yaml")
			b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
			app, _ := startApp(t)
			bID := idFrom(t, app.clusterMgr, "prod", b)
			testza.AssertNoError(t, app.clusterMgr.Connect(context.Background(), bID))
			testza.AssertTrue(t, app.ReadOnly(bID))

			if definesProd {
				prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
			} else {
				writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
			}
			app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			testza.AssertEqual(t, definesProd, len(app.config.HeldNames()) == 1)
			_, err := app.clusterMgr.GetConnection(bID)
			testza.AssertNoError(t, err, "still connected")
			testza.AssertTrue(t, app.ReadOnly(bID), "merged read-only, or still held")
		})
	}
}

// Each held name ends its hold when nothing before its own definer fails.
func TestHold_TwoNamesEndAtDifferentTimes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	x, y := filepath.Join(dir, "x.yaml"), filepath.Join(dir, "y.yaml")
	b := writeFile(t, dir, "b.yaml", multiContextKubeconfig("https://b.invalid:6443", "prod"))
	c := writeFile(t, dir, "c.yaml", multiContextKubeconfig("https://c.invalid:6443", "dev"))
	paths := []string{x, b, y, c}
	writeStateFiles(t, `{"kubeconfigPaths":["`+strings.Join(paths, `","`)+`"],"clusters":{"prod":{"displayName":"P"},"dev":{"displayName":"D"}}}`, `{}`)
	app, _ := startApp(t)
	testza.AssertEqual(t, []string{"dev", "prod"}, app.config.HeldNames())

	writeFile(t, dir, "x.yaml", multiContextKubeconfig("https://x.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs(paths)
	testza.AssertEqual(t, []string{"dev"}, app.config.HeldNames())
	app.config.Read(func(cf *config.Config) {
		testza.AssertEqual(t, "P", *cf.Clusters[idFrom(t, app.clusterMgr, "prod", b)].DisplayName)
	})

	writeFile(t, dir, "y.yaml", multiContextKubeconfig("https://y.invalid:6443", "another"))
	app.clusterMgr.ReloadKubeconfigs(paths)
	testza.AssertLen(t, app.config.HeldNames(), 0)
	app.config.Read(func(cf *config.Config) {
		testza.AssertEqual(t, "D", *cf.Clusters[idFrom(t, app.clusterMgr, "dev", c)].DisplayName)
	})
}

// A hold that outlives restarts stays, is never migrated twice, and keeps
// what the context was given by id meanwhile as the context's own.
func TestHold_PermanentAcrossRestarts(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertNoError(t, svc.SwitchNamespace(bID, "orders"))
	testza.AssertNoError(t, app.session.Close())

	app, svc = startApp(t)
	testza.AssertLen(t, app.config.PendingContextKeys(), 0)
	assertParked(t, app, svc, b)
	testza.AssertEqual(t, "orders", svc.GetActiveNamespace(idFrom(t, app.clusterMgr, "prod", b)), "")
	_, err := os.Stat(filepath.Join(xdg.ConfigHome, "klados", "config.json.bak.2"))
	testza.AssertTrue(t, os.IsNotExist(err), "nothing was migrated again")
}

// Removing the path that held the name, a file never loaded, leaves the
// doubt it raised unresolved: the state stays parked and held for the user,
// and Apply to b ends it.
func TestHold_RemovingTheBlockerLeavesItToTheUser(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	_, err := svc.RemoveKubeconfigPath(filepath.Join(dir, "a.yaml"))
	testza.AssertNoError(t, err)
	assertParked(t, app, svc, b)
	issues := svc.ListKubeconfigIssues()
	testza.AssertLen(t, issues.Errors, 0)
	testza.AssertLen(t, issues.Parked, 1)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertNoError(t, svc.ApplyParkedState("prod", bID))
	assertMerged(t, app, bID)
}

// An empty first file at the very first start holds nothing: nothing is
// remembered of it yet, and an empty file is normal (a documented limit,
// review R3). A held name's missing file that comes back empty is being
// written: the hold stays for that load.
func TestHold_EmptyFiles(t *testing.T) {
	t.Run("empty at the first start", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		writeFile(t, dir, "a.yaml", "")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		app, svc := startApp(t)
		assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", b))
		testza.AssertLen(t, svc.ListKubeconfigIssues().Errors, 0)
	})
	t.Run("missing, then written by truncate and write", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		a := filepath.Join(dir, "a.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		app, svc := startApp(t)
		writeFile(t, dir, "a.yaml", "")
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
		testza.AssertContains(t, noteFor(svc, a), "the file is empty")
		writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		assertMerged(t, app, idFrom(t, app.clusterMgr, "prod", b))
	})
}

// An empty ~/.kube/config (many setups touch one) holds nothing and is no
// kubeconfig problem (review R3).
func TestHold_EmptyHomeKubeconfig(t *testing.T) {
	home := clientcmd.RecommendedHomeFile
	testza.AssertTrue(t, strings.Contains(home, "klados-test-home"), home)
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(home), 0o700))
	testza.AssertNoError(t, os.WriteFile(home, nil, 0o600))
	t.Cleanup(func() { _ = os.Remove(home) })
	t.Setenv("KUBECONFIG", "")
	testza.AssertNoError(t, os.Unsetenv("KUBECONFIG"))
	dir := t.TempDir()
	b := writeFile(t, dir, "b.yaml", multiContextKubeconfig("https://b.invalid:6443", "prod"))
	writeStateFiles(t, `{"kubeconfigPaths":["`+b+`"],"clusters":{"prod":{"displayName":"P"}}}`, `{}`)
	app, svc := startApp(t)
	testza.AssertNoError(t, app.session.Close())
	app, svc = startApp(t)
	testza.AssertLen(t, app.config.HeldNames(), 0)
	testza.AssertLen(t, svc.ListKubeconfigIssues().Errors, 0)
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, "P", *c.Clusters[idFrom(t, app.clusterMgr, "prod", b)].DisplayName)
	})
}

// During a hold every write goes to the context's own entry: b's read-only
// set by id stays b's when the parked namespace (the session kept state
// under the name, config.json nothing) merges in.
func TestHold_WritesGoToTheContextsOwnEntry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	missing := filepath.Join(dir, "missing.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	writeStateFiles(t, `{"kubeconfigPaths":["`+missing+`","`+b+`"]}`, `{"activeNamespaces":{"prod":"payments"}}`)
	app, svc := startApp(t)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	bID := idFrom(t, app.clusterMgr, "prod", b)
	cs := NewConfigService(app.ctx, app.config)
	cs.SetAppService(app)
	yes := true
	testza.AssertNoError(t, cs.UpdateClusterSettings(bID, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: &yes}}))
	testza.AssertTrue(t, cs.GetResolvedPrefs(bID).ReadOnly)
	testza.AssertFalse(t, cs.GetResolvedPrefs(bID).HeldReadOnly)
	testza.AssertEqual(t, "", svc.GetActiveNamespace(bID))

	writeFile(t, dir, "missing.yaml", multiContextKubeconfig("https://m.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs([]string{missing, b})
	testza.AssertLen(t, app.config.HeldNames(), 0)
	testza.AssertTrue(t, cs.GetResolvedPrefs(bID).ReadOnly)
	testza.AssertEqual(t, "payments", svc.GetActiveNamespace(bID))
	noNameKeys(t, app, "prod")
}

// Removing, in the app, the file of the context a held name's state was
// recorded for discards the state when nothing is in doubt, as before ids
// (rule 3c); while a file that never loaded comes before it, the state may
// be that file's: it stays parked, its recorded context forgotten, for the
// user (review M2).
func TestHold_RemovingTheRecordedContextsFile(t *testing.T) {
	setup := func(t *testing.T) (dir, missing, b string, app *AppService, svc *ClusterService) {
		dir = t.TempDir()
		t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
		missing = filepath.Join(dir, "missing.yaml")
		b = prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		writeStateFiles(t, `{"kubeconfigPaths":["`+missing+`","`+b+`"],"clusters":{"prod":{"displayName":"B prod","readOnly":true}},"portForwards":{"prod":[{"id":"pf-b","namespace":"db","resource":"svc","targetKind":"Service","targetName":"postgres","localPort":5432,"remotePort":5432,"enabled":true}]}}`, `{"activeNamespaces":{"prod":"payments"}}`)
		app, svc = startApp(t)
		return
	}
	t.Run("in doubt", func(t *testing.T) {
		dir, _, b, app, svc := setup(t)
		_, err := svc.RemoveKubeconfigPath(b)
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
		rec, recorded := app.config.Held("prod")
		testza.AssertTrue(t, recorded)
		testza.AssertEqual(t, "", rec.ID, "the recorded context is forgotten")
		c := prodFile(t, dir, "c.yaml", "https://c.invalid:6443")
		_, err = svc.AddKubeconfigPath(c)
		testza.AssertNoError(t, err)
		cID := idFrom(t, app.clusterMgr, "prod", c)
		testza.AssertTrue(t, app.ReadOnly(cID), "still held: c is guarded")
		app.config.Read(func(cf *config.Config) { testza.AssertNil(t, cf.Clusters[cID]) })
	})
	t.Run("nothing in doubt", func(t *testing.T) {
		dir, missing, b, app, svc := setup(t)
		bID := idFrom(t, app.clusterMgr, "prod", b)
		writeFile(t, dir, "b.yaml", "apiVersion: v1\nclusters: [::: half")
		writeFile(t, dir, "missing.yaml", multiContextKubeconfig("https://m.invalid:6443", "other"))
		app.clusterMgr.ReloadKubeconfigs([]string{missing, b})
		rec, _ := app.config.Held("prod")
		testza.AssertTrue(t, rec.Settled(), "no doubt left, b not loaded: it waits for b")
		testza.AssertEqual(t, bID, rec.ID)
		_, err := svc.RemoveKubeconfigPath(b)
		testza.AssertNoError(t, err)
		testza.AssertLen(t, app.config.HeldNames(), 0)
		testza.AssertLen(t, app.parkedNames(), 0, "discarded, in both files")
	})
}

// When the context has settings of its own at the end of a hold (written
// by id during it, or by an older build), they win field by field; the held
// entry fills the rest and its read-only setting carries over.
func TestHold_OwnEntryWinsAtTheEnd(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, _ := startApp(t)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertNoError(t, app.config.Update(func(c *config.Config) {
		c.Clusters[bID] = &config.ClusterPrefs{DisplayName: new("by id"), ReadOnly: new(false)}
	}))
	writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, `{"readOnly":true,"displayName":"by id"}`, asJSON(t, c.Clusters[bID]))
		testza.AssertNil(t, c.LegacyContexts["prod"])
	})
}

// A missing $KUBECONFIG entry, which kubectl ignores, is reported only while
// it holds something back, with how to end it.
func TestHold_MissingKubeconfigEnvEntry(t *testing.T) {
	dir := t.TempDir()
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	missing := filepath.Join(dir, "missing.yaml")
	writeStateFiles(t, `{"clusters":{"prod":{"displayName":"P"}}}`, `{}`)
	t.Setenv("KUBECONFIG", b+string(os.PathListSeparator)+missing)
	_, svc := startApp(t)
	testza.AssertLen(t, svc.ListKubeconfigIssues().Errors, 0, "it comes after prod: nothing held, nothing reported")

	writeStateFiles(t, `{"clusters":{"prod":{"displayName":"P"}}}`, `{}`)
	t.Setenv("KUBECONFIG", missing+string(os.PathListSeparator)+b)
	app, svc := startApp(t)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	issues := svc.ListKubeconfigIssues()
	testza.AssertLen(t, issues.Errors, 1)
	testza.AssertEqual(t, missing, issues.Errors[0].Path)
	testza.AssertContains(t, issues.Errors[0].Error, "file not found. It may define prod")
	testza.AssertContains(t, issues.Errors[0].Error, "Removing it from the list leaves them for you to apply or discard")
}

// A held name whose recorded context's file stops defining it waits for it:
// even when a.yaml is removed and two other files define prod, nothing
// merges into either; both are guarded, and the panel says why.
func TestHold_RecordedContextGoneWaits(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	a := filepath.Join(dir, "a.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	writeFile(t, dir, "b.yaml", multiContextKubeconfig("https://b.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs([]string{a, b})
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())

	_, err := svc.RemoveKubeconfigPath(a)
	testza.AssertNoError(t, err)
	c := prodFile(t, dir, "c.yaml", "https://c.invalid:6443")
	d := prodFile(t, dir, "d.yaml", "https://d.invalid:6443")
	app.clusterMgr.ReloadKubeconfigs([]string{b, c, d})
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames(), "waits for b's prod")
	app.config.Read(func(cf *config.Config) {
		testza.AssertNil(t, cf.Clusters[idFrom(t, app.clusterMgr, "prod", c)])
		testza.AssertEqual(t, "", cf.StartupCluster)
	})
	parked := svc.ListKubeconfigIssues().Parked
	testza.AssertLen(t, parked, 1)
	testza.AssertTrue(t, parked[0].Held)
	testza.AssertTrue(t, parked[0].ReadOnly)
	testza.AssertFalse(t, parked[0].TargetLoaded)
	testza.AssertLen(t, parked[0].Contexts, 2)
	testza.AssertTrue(t, app.ReadOnly(idFrom(t, app.clusterMgr, "prod", c)))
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
		testza.AssertEqual(t, "before", *c.Clusters[prodID].DisplayName, "the id's own values win the merge")
		testza.AssertEqual(t, "dev", *c.Clusters[devID].DisplayName)
		testza.AssertNil(t, c.Clusters["prod"])
		testza.AssertNil(t, c.LegacyContexts["prod"], "merged into prod's one context")
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertEqual(t, "ns-before", s.ActiveNamespaces[prodID])
		testza.AssertNil(t, s.LegacyContexts["prod"])
	})
}

// An older build drops the id memory; the next start of this one, while a
// context's file is missing, finds state under an id it can place nowhere.
// It stays under the id, so the context gets it back, read-only guard
// included, when its file returns (review finding D1).
func TestMigrateContextState_DowngradeThenUpgradeWithFileMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	a := prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
	writeStateFiles(t, `{"kubeconfigPaths":["`+a+`"],"startupBehavior":"specific","startupCluster":"prod","clusters":{"prod":{"readOnly":true}}}`, `{"activeNamespaces":{"prod":"payments"}}`)
	app, _ := startApp(t)
	id := idFrom(t, app.clusterMgr, "prod", a)
	testza.AssertNoError(t, app.session.Close())

	// An older build's run: what it does not know is gone.
	for _, p := range stateFiles() {
		data, err := os.ReadFile(p)
		testza.AssertNoError(t, err)
		var doc map[string]any
		testza.AssertNoError(t, json.Unmarshal(data, &doc))
		for _, k := range []string{"schemaVersion", "knownContexts", "legacyContexts", "heldContextNames"} {
			delete(doc, k)
		}
		out, err := json.Marshal(doc)
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.WriteFile(p, out, 0o600))
	}

	testza.AssertNoError(t, os.Remove(a))
	app, svc := startApp(t)
	testza.AssertLen(t, app.config.LegacyNames(), 0, "an id is no legacy name")
	testza.AssertLen(t, app.session.LegacyNames(), 0)
	testza.AssertLen(t, app.config.HeldNames(), 0, "nor a held one")

	prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
	app.clusterMgr.ReloadKubeconfigs([]string{a})
	testza.AssertEqual(t, id, idFrom(t, app.clusterMgr, "prod", a), "the same derived id")
	cs := NewConfigService(app.ctx, app.config)
	cs.SetAppService(app)
	testza.AssertTrue(t, cs.GetResolvedPrefs(id).ReadOnly, "the read-only guard is back")
	testza.AssertEqual(t, "payments", svc.GetActiveNamespace(id))
	app.config.Read(func(c *config.Config) { testza.AssertEqual(t, id, c.StartupCluster) })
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
		"SetPrometheusEndpoint":  func(ref string) error { return metricsSvc.SetPrometheusEndpoint(ref, "http://p.invalid") },
	}
	for name, write := range writes {
		for _, ref := range []string{"not-loaded", "prod"} {
			_, unknown := errors.AsType[*UnknownContextError](write(ref))
			testza.AssertTrue(t, unknown, name, ref)
		}
	}
	app.config.Read(func(c *config.Config) {
		testza.AssertLen(t, c.Clusters, 0)
		testza.AssertLen(t, c.Metrics, 0)
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertLen(t, s.ActiveNamespaces, 0)
		testza.AssertEqual(t, "", s.LastActiveContext)
	})

	// The file goes away: prod's id, with settings stored under it, is
	// remembered, not loaded.
	testza.AssertNoError(t, configSvc.SetClusterPrefs(prodID, &config.ClusterPrefs{}))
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

// Which cluster klados connects when it starts is what the settings say; those
// of the native client are in its session.
func TestStartup_BeginsAsConfigured(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "one", "two")))
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1}`)
	first, _ := startApp(t)
	one, two := idFrom(t, first.clusterMgr, "one", filepath.Join(dir, "a.yaml")), idFrom(t, first.clusterMgr, "two", filepath.Join(dir, "a.yaml"))
	for _, tc := range []struct{ behavior, chosen, own, want string }{
		{"", two, "", one},
		{"last", two, "", one},
		{"chooser", two, "", ""},
		{"specific", two, "", two},
		{"specific", "", "", ""},
		{"specific", two, `,"settings":{"":{"startupBehavior":"last"}}`, one},
	} {
		writeStateFiles(t, `{"schemaVersion":1,"startupBehavior":"`+tc.behavior+`","startupCluster":"`+tc.chosen+`"}`,
			`{"schemaVersion":1,"connectedClusters":["`+one+`"],"lastActiveContext":"`+one+`"`+tc.own+`}`)
		cfg, err := config.Load()
		testza.AssertNoError(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		app := NewAppService(cfg, sessiontest.Load(t), ctx, nil, nil)
		app.DisablePortForwarding()
		testza.AssertNoError(t, app.Startup(ctx))
		var last string
		app.session.Read(func(s *session.Session) { last = s.LastActiveContext })
		testza.AssertEqual(t, tc.want, last, tc)
		if tc.want != "" {
			testenv.Eventually(t, "the cluster to be activated", func() bool { return app.clusterMgr.IsActivated(tc.want) })
		}
		for _, id := range []string{one, two} {
			if id != tc.want {
				_, err := app.clusterMgr.GetConnection(id)
				testza.AssertNotNil(t, err, tc)
			}
		}
		_ = app.Shutdown()
		cancel()
	}
}

// The startup reconnect connects by id only: a held name is no reference,
// so it connects nothing.
func TestReconnectLast_HeldName(t *testing.T) {
	dir := heldState(t, "missing.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, _ := startApp(t)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	app.reconnectLast("prod", func(time.Duration) bool { return false })
	_, err := app.clusterMgr.GetConnection(idFrom(t, app.clusterMgr, "prod", b))
	testza.AssertNotNil(t, err)
}

// The startup cluster is stored as given, never refused: a value that names
// no loaded context (review N4), a context name, and a context id alike; and
// read back as stored.
func TestSetStartupBehavior_FreeText(t *testing.T) {
	dir := t.TempDir()
	work := writeFile(t, dir, "work.yaml", multiContextKubeconfig("https://work.invalid:6443", "prod"))
	t.Setenv("KUBECONFIG", work)
	writeStateFiles(t, `{"schemaVersion":1}`, `{"schemaVersion":1}`)
	app, _ := startApp(t)
	configSvc := NewConfigService(app.ctx, app.config)
	configSvc.SetAppService(app)

	for _, typed := range []string{"p", "pr", "pro"} {
		testza.AssertNoError(t, configSvc.SetStartupBehavior("specific", typed))
		snap, err := configSvc.GetConfig()
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, typed, snap.StartupCluster)
	}
	testza.AssertNoError(t, configSvc.SetStartupBehavior("specific", "prod"))
	app.config.Read(func(c *config.Config) { testza.AssertEqual(t, "prod", c.StartupCluster, "a name is no reference") })
	id := idFrom(t, app.clusterMgr, "prod", work)
	testza.AssertNoError(t, configSvc.SetStartupBehavior("specific", id))
	snap, err := configSvc.GetConfig()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, id, snap.StartupCluster)
	testza.AssertNoError(t, configSvc.SetStartupBehavior("chooser", ""))
	app.config.Read(func(c *config.Config) { testza.AssertEqual(t, "", c.StartupCluster) })
}

// Legacy state waits while a failed file comes before the one context of its
// name: that file may define the name too.
func TestLegacyAttach_WaitsForAnEarlierFailedFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	a := filepath.Join(dir, "a.yaml")
	writeStateFiles(t, `{"kubeconfigPaths":["`+a+`"],"clusters":{"gone":{"displayName":"G"}}}`, `{}`)
	app, svc := startApp(t)
	testza.AssertEqual(t, []string{"gone"}, app.config.LegacyNames())

	c := writeFile(t, dir, "c.yaml", multiContextKubeconfig("https://c.invalid:6443", "gone"))
	_, err := svc.AddKubeconfigPath(c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"gone"}, app.config.LegacyNames(), "a.yaml comes before c.yaml")
	testza.AssertContains(t, noteFor(svc, a), "It may define gone")

	_, err = svc.RemoveKubeconfigPath(a)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, app.config.LegacyNames(), 0)
	app.config.Read(func(cf *config.Config) {
		testza.AssertEqual(t, "G", *cf.Clusters[idFrom(t, app.clusterMgr, "gone", c)].DisplayName)
	})
}

// The issues report names only the legacy state that waits for a failed
// file: a name two contexts have never attaches, so it waits for nothing.
func TestHoldNote_WaitingNamesOnlyUnique(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	a := filepath.Join(dir, "a.yaml")
	c := writeFile(t, dir, "c.yaml", multiContextKubeconfig("https://c.invalid:6443", "solo", "twice"))
	d := writeFile(t, dir, "d.yaml", multiContextKubeconfig("https://d.invalid:6443", "twice"))
	writeStateFiles(t, `{"schemaVersion":1,"kubeconfigPaths":["`+a+`","`+c+`","`+d+`"],"legacyContexts":{"solo":{"cluster":{"displayName":"S"}},"twice":{"cluster":{"displayName":"T"}}}}`, `{"schemaVersion":1}`)
	_, svc := startApp(t)
	note := noteFor(svc, a)
	testza.AssertContains(t, note, "It may define solo")
	testza.AssertFalse(t, strings.Contains(note, "twice"), note)
}
