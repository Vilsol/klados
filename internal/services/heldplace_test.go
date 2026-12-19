package services

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
)

// twoProds is kubeconfig paths [a.yaml (listed, missing), b.yaml (prod),
// c.yaml (prod)] over state from before ids that keeps prod by name, so
// prod is held and means b's context; heldJSON is prod's config entries.
type twoProds struct {
	dir, a, b, c string
	app          *AppService
	svc          *ClusterService
	bID, cID     string

	mu      sync.Mutex
	notices []string
}

func newTwoProds(t *testing.T, heldJSON, globalJSON string) *twoProds {
	t.Helper()
	p := &twoProds{dir: t.TempDir()}
	p.a = filepath.Join(p.dir, "a.yaml")
	p.b = prodFile(t, p.dir, "b.yaml", "https://b.invalid:6443")
	p.c = prodFile(t, p.dir, "c.yaml", "https://c.invalid:6443")
	t.Setenv("KUBECONFIG", writeFile(t, p.dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	writeStateFiles(t, `{"kubeconfigPaths":["`+p.a+`","`+p.b+`","`+p.c+`"]`+globalJSON+`,`+heldJSON+`}`, `{}`)
	p.start(t)
	testza.AssertEqual(t, []string{"prod"}, p.app.heldNames())
	return p
}

func (p *twoProds) start(t *testing.T) {
	t.Helper()
	p.app, p.svc = startApp(t)
	p.app.emit = func(name string, data any) {
		if name != "app:notice" {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if m, ok := data.(map[string]string); ok {
			p.notices = append(p.notices, m["message"])
		}
	}
	p.bID = idFrom(t, p.app.clusterMgr, "prod", p.b)
	p.cID = idFrom(t, p.app.clusterMgr, "prod", p.c)
}

func (p *twoProds) reload() { p.app.clusterMgr.ReloadKubeconfigs([]string{p.a, p.b, p.c}) }

func (p *twoProds) connected(id string) bool {
	_, err := p.app.clusterMgr.GetConnection(id)
	return err == nil
}

// setOwn stores settings under the context's own id, as the cluster
// settings page does for a context the held name does not mean.
func (p *twoProds) setOwn(t *testing.T, id string, prefs *config.ClusterPrefs) {
	t.Helper()
	testza.AssertNoError(t, p.app.config.Update(func(cf *config.Config) {
		if cf.Clusters == nil {
			cf.Clusters = map[string]*config.ClusterPrefs{}
		}
		cf.Clusters[id] = prefs
	}))
}

func (p *twoProds) breakB(t *testing.T, how string) {
	t.Helper()
	switch how {
	case "half-written":
		writeFile(t, p.dir, "b.yaml", "apiVersion: v1\nclusters: [::: half")
	case "no longer defines prod":
		writeFile(t, p.dir, "b.yaml", multiContextKubeconfig("https://b.invalid:6443", "other"))
	}
	p.reload()
	testza.AssertEqual(t, []string{"prod"}, p.app.heldNames(), "a.yaml still fails: prod stays held")
	id, _ := p.app.clusterMgr.ResolveName("prod")
	testza.AssertEqual(t, p.cID, string(id), "prod now means c")
}

func (p *twoProds) restoreB(t *testing.T) {
	t.Helper()
	prodFile(t, p.dir, "b.yaml", "https://b.invalid:6443")
	p.reload()
	id, _ := p.app.clusterMgr.ResolveName("prod")
	testza.AssertEqual(t, p.bID, string(id), "prod means b again")
}

func (p *twoProds) noticeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.notices)
}

// A context with state of its own under its id keeps it, whatever a held
// name comes to mean: when b.yaml is caught half-written or stops defining
// prod, prod means c, and c, set read-only under its own id and connected,
// stays read-only and connected; when b.yaml is back, nothing about c
// changes either (review R1, both of its probes).
func TestHeld_OwnStateIsNeverShadowed(t *testing.T) {
	for _, how := range []string{"half-written", "no longer defines prod"} {
		t.Run(how, func(t *testing.T) {
			p := newTwoProds(t, `"clusters":{"prod":{"displayName":"P"}},"portForwards":{"prod":[{"id":"pf-b","namespace":"db","resource":"svc","targetKind":"Service","targetName":"pg","localPort":5432,"remotePort":5432,"enabled":true}]}`, ``)
			p.setOwn(t, p.cID, &config.ClusterPrefs{ReadOnly: new(true)})
			testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
			testza.AssertTrue(t, p.app.ReadOnly(p.cID))

			p.breakB(t, how)
			testza.AssertEqual(t, p.cID, p.app.clusterMgr.StateKey(p.cID), "c keeps its own state")
			testza.AssertTrue(t, p.app.ReadOnly(p.cID), "c stays read-only")
			testza.AssertTrue(t, p.connected(p.cID))
			pf := portforward.NewManager(p.app.clusterMgr, p.app.config, func(string, any) {}, p.app.ctx)
			testza.AssertLen(t, pf.ListSavedForwards(p.cID), 0, "b's enabled forward does not come to c")
			cs := NewConfigService(p.app.ctx, p.app.config)
			cs.SetAppService(p.app)
			snap, err := cs.GetConfig()
			testza.AssertNoError(t, err)
			testza.AssertFalse(t, strings.Contains(strings.Join(snap.HeldContextNames, ","), "prod"), "the frontend reads c under its id")

			p.restoreB(t)
			testza.AssertEqual(t, p.cID, p.app.clusterMgr.StateKey(p.cID))
			testza.AssertTrue(t, p.app.ReadOnly(p.cID))
			testza.AssertTrue(t, p.connected(p.cID), "nothing c ran under changed: it stays connected")
			testza.AssertEqual(t, 0, p.noticeCount())
		})
	}
}

// The other direction: prod's held state is read-only and c's own is
// explicitly writable. c keeps its own setting while prod means it, and
// keeps its connection both ways: nothing it ran under changed.
func TestHeld_OwnWritableStateIsNotTakenOver(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	p.setOwn(t, p.cID, &config.ClusterPrefs{ReadOnly: new(false)})
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
	p.breakB(t, "half-written")
	testza.AssertEqual(t, p.cID, p.app.clusterMgr.StateKey(p.cID))
	testza.AssertFalse(t, p.app.ReadOnly(p.cID))
	p.restoreB(t)
	testza.AssertTrue(t, p.connected(p.cID))
	testza.AssertEqual(t, 0, p.noticeCount())
}

// A context with no state of its own runs under the held state while the
// name means it, as before ids. Whenever a kubeconfig reload leaves a
// connected context less protected than it was connected under, it is
// disconnected, through the cluster service, with a notice naming it: when
// it loses a read-only held state (b back), and when it gains a writable one
// while the global setting is read-only. When the reload makes it more
// protected, it stays connected.
func TestHeld_ReloadThatLowersTheGuardDisconnects(t *testing.T) {
	t.Run("losing a read-only held state", func(t *testing.T) {
		p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
		testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
		testza.AssertFalse(t, p.app.ReadOnly(p.cID))
		p.breakB(t, "no longer defines prod")
		testza.AssertEqual(t, "prod", p.app.clusterMgr.StateKey(p.cID), "c has nothing of its own: prod's state applies")
		testza.AssertTrue(t, p.app.ReadOnly(p.cID))
		testza.AssertTrue(t, p.connected(p.cID), "more protected: stays connected")

		p.restoreB(t)
		testza.AssertFalse(t, p.app.ReadOnly(p.cID))
		testza.AssertFalse(t, p.connected(p.cID), "less protected than it ran under: disconnected")
		testza.AssertEqual(t, 1, p.noticeCount())
		if p.noticeCount() > 0 {
			testza.AssertContains(t, p.notices[0], "prod · c.yaml")
		}
	})
	t.Run("gaining a writable held state", func(t *testing.T) {
		p := newTwoProds(t, `"clusters":{"prod":{"readOnly":false}}`, `,"readOnly":true`)
		testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
		testza.AssertTrue(t, p.app.ReadOnly(p.cID), "the global setting")
		p.breakB(t, "half-written")
		testza.AssertFalse(t, p.app.ReadOnly(p.cID), "prod's explicit setting applies to c now")
		testza.AssertFalse(t, p.connected(p.cID), "less protected than it ran under: disconnected")
		testza.AssertEqual(t, 1, p.noticeCount())
	})
}

// At the end of a hold, the context the name means keeps the state that was
// in effect for it: a context with state of its own keeps its own, and the
// held entry becomes legacy state (attaching by decision 4: into what the
// id lacks, forwards disabled, no connection or startup), except that a
// read-only flag of the held entry carries over, so that nothing protective
// is lost. A context without state of its own takes the held entry, as
// before (TestHold_ConnectedContextLosingTheHeldStateDisconnects).
func TestHeld_ReleaseKeepsOwnStateAndCarriesReadOnly(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, _ := startApp(t)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertNoError(t, app.config.Update(func(c *config.Config) { c.Clusters[bID] = &config.ClusterPrefs{DisplayName: new("by id")} }))
	testza.AssertNoError(t, app.session.Close())
	app, svc := startApp(t)
	testza.AssertEqual(t, bID, app.clusterMgr.StateKey(bID), "b has state of its own: the held name is in effect for no context")
	testza.AssertFalse(t, app.ReadOnly(bID))
	testza.AssertNoError(t, app.clusterMgr.Connect(context.Background(), bID))

	_, err := svc.RemoveKubeconfigPath(filepath.Join(dir, "a.yaml"))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, app.heldNames(), 0)
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, "by id", *c.Clusters[bID].DisplayName, "b keeps its own")
		testza.AssertTrue(t, *c.Clusters[bID].ReadOnly, "the held entry's read-only carries over")
		testza.AssertFalse(t, c.PortForwards[bID][0].Enabled, "attached as legacy state: disabled")
		testza.AssertEqual(t, "", c.StartupCluster, "the startup cluster does not come to b")
		testza.AssertContains(t, string(c.LegacyContexts["prod"].Cluster), "A cluster")
	})
	testza.AssertTrue(t, app.ReadOnly(bID))
	_, err = app.clusterMgr.GetConnection(bID)
	testza.AssertNoError(t, err, "more protected: stays connected")
}

// An open shell ends once its cluster's effective read-only setting is on,
// whether a settings change or a kubeconfig reload (a held read-only state
// coming to apply) turned it on.
func TestExecGuard_FollowsTheEffectiveSetting(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	testza.AssertEqual(t, "", p.app.execGuard(p.cID))
	p.breakB(t, "no longer defines prod")
	testza.AssertEqual(t, `shell closed: cluster "prod" is read-only`, p.app.execGuard(p.cID))
	cs := NewConfigService(p.app.ctx, p.app.config)
	cs.SetAppService(p.app)
	no := false
	testza.AssertNoError(t, cs.UpdateClusterSettings(p.cID, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: &no}}))
	testza.AssertEqual(t, "", p.app.execGuard(p.cID))
}
