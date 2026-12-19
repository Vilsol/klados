package services

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/adrg/xdg"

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
// it loses a read-only held state (b back). A writable held state coming to
// apply never lowers it: the guard is own or held (N2). When the reload
// makes it more protected, it stays connected.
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
	t.Run("a writable held state never lowers the guard", func(t *testing.T) {
		p := newTwoProds(t, `"clusters":{"prod":{"readOnly":false}}`, `,"readOnly":true`)
		testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
		testza.AssertTrue(t, p.app.ReadOnly(p.cID), "the global setting")
		p.breakB(t, "no longer defines prod")
		testza.AssertEqual(t, "prod", p.app.clusterMgr.StateKey(p.cID), "prod's state applies to c now")
		testza.AssertTrue(t, p.app.ReadOnly(p.cID), "but its explicit writable setting does not lift c's own read-only (N2)")
		testza.AssertTrue(t, p.connected(p.cID), "nothing lowered: stays connected")
		testza.AssertEqual(t, 0, p.noticeCount())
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
	testza.AssertTrue(t, app.ReadOnly(bID), "but its read-only flag guards b, the context it is pinned to (N2)")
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

const heldEnabledForward = `"portForwards":{"prod":[{"id":"pf-b","namespace":"db","resource":"svc","targetKind":"Service","targetName":"pg","localPort":5432,"remotePort":5432,"enabled":true}]}`

// A held name is pinned to the context of the first listed file known to
// define it. When that file is caught half-written or goes missing, the name
// does not move on to the next file that defines it: c, connected, never
// starts b's enabled forward, never runs under b's read-only flag, and the
// frontend reads c under its id. When b is back, the name applies to b again
// (review N1).
func TestHeld_PinnedToItsFile(t *testing.T) {
	for _, how := range []string{"half-written", "missing"} {
		t.Run(how, func(t *testing.T) {
			p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}},`+heldEnabledForward, ``)
			pf := portforward.NewManager(p.app.clusterMgr, p.app.config, func(string, any) {}, p.app.ctx)
			p.app.clusterMgr.OnConnect(pf.ConnectContext)
			testza.AssertEqual(t, "prod", p.app.clusterMgr.StateKey(p.bID))
			testza.AssertTrue(t, p.app.ReadOnly(p.bID))

			if how == "missing" {
				testza.AssertNoError(t, os.Remove(p.b))
				p.reload()
			} else {
				p.breakB(t, how)
			}
			testza.AssertEqual(t, []string{"prod"}, p.app.heldNames())
			pin, loaded, ok := p.app.clusterMgr.Pin("prod")
			testza.AssertTrue(t, ok)
			testza.AssertFalse(t, loaded)
			testza.AssertEqual(t, p.bID, string(pin), "still b's")
			testza.AssertEqual(t, p.cID, p.app.clusterMgr.StateKey(p.cID))
			_, onAny := p.app.clusterMgr.ContextOfStateKey("prod")
			testza.AssertFalse(t, onAny, "in effect for no context")
			testza.AssertFalse(t, p.app.ReadOnly(p.cID), "c runs under its own settings")

			testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
			testza.AssertLen(t, pf.ListSavedForwards(p.cID), 0, "b's forward is not c's")
			testza.AssertLen(t, pf.ListForwards(p.cID), 0, "and does not start against c")
			cs := NewConfigService(p.app.ctx, p.app.config)
			cs.SetAppService(p.app)
			snap, err := cs.GetConfig()
			testza.AssertNoError(t, err)
			testza.AssertFalse(t, slices.Contains(snap.HeldContextNames, "prod"), "the frontend reads c under its id")
			testza.AssertLen(t, snap.HeldContextNames, 0, "a held name in effect for no context is no held name to the frontend (mutant N22)")

			prodFile(t, p.dir, "b.yaml", "https://b.invalid:6443")
			p.reload()
			testza.AssertEqual(t, "prod", p.app.clusterMgr.StateKey(p.bID), "b's again")
			testza.AssertTrue(t, p.app.ReadOnly(p.bID))
			testza.AssertEqual(t, p.cID, p.app.clusterMgr.StateKey(p.cID))
			testza.AssertTrue(t, p.connected(p.cID), "nothing c ran under changed")
			testza.AssertEqual(t, 0, p.noticeCount())
		})
	}
}

// The startup reconnect of a held name connects only the context the name
// is pinned to: with b.yaml half-written at the start, it connects nothing,
// not c; with b.yaml whole, it connects b.
func TestHeld_StartupReconnectOnlyToThePinnedContext(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	testza.AssertNoError(t, p.app.session.Close())
	writeFile(t, p.dir, "b.yaml", "apiVersion: v1\nclusters: [::: half")
	testza.AssertNoError(t, os.WriteFile(filepath.Join(xdg.StateHome, "klados", "session.json"), []byte(`{"schemaVersion":1,"connectedClusters":["prod"],"lastActiveContext":"prod"}`), 0o600))
	p.app, p.svc = startApp(t)
	attempts := 0
	p.app.reconnectLast("prod", func(time.Duration) bool { attempts++; return attempts < 3 })
	testza.AssertFalse(t, p.connected(p.cID), "never c")
	testza.AssertEqual(t, 3, attempts, "every attempt refused")

	prodFile(t, p.dir, "b.yaml", "https://b.invalid:6443")
	p.reload()
	p.app.reconnectLast("prod", func(time.Duration) bool { return false })
	testza.AssertTrue(t, p.connected(p.bID))
	testza.AssertFalse(t, p.connected(p.cID))
}

// While a held name is pinned to a context, the context's guard is the more
// protective of its own settings and the held entry: read-only when either
// resolves to read-only, whatever else the context has of its own, and
// whether the held state is in effect for it or not (review N2). Every
// reader agrees: the guard, the exec guard, the volume browser and what the
// frontend reads (GetResolvedPrefs). Another context of the name is not
// touched.
func TestHeld_ReadOnlyIsOwnOrHeld(t *testing.T) {
	cases := []struct {
		name               string
		held, global       string
		own                *config.ClusterPrefs
		wantB, wantPlacedB bool
	}{
		{"held read-only, own entry without the flag", `"readOnly":true`, ``, &config.ClusterPrefs{DisplayName: new("B")}, true, false},
		{"held read-only, own explicitly writable", `"readOnly":true`, ``, &config.ClusterPrefs{ReadOnly: new(false)}, true, false},
		{"own read-only, held explicitly writable", `"readOnly":false`, ``, &config.ClusterPrefs{ReadOnly: new(true)}, true, false},
		{"global read-only, held explicitly writable, nothing of its own", `"readOnly":false`, `,"readOnly":true`, nil, true, true},
		{"neither", `"readOnly":false`, ``, &config.ClusterPrefs{DisplayName: new("B")}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newTwoProds(t, `"clusters":{"prod":{`+tc.held+`}}`, tc.global)
			if tc.own != nil {
				p.setOwn(t, p.bID, tc.own)
				p.reload()
			}
			testza.AssertEqual(t, tc.wantPlacedB, p.app.clusterMgr.StateKey(p.bID) == "prod")
			testza.AssertEqual(t, tc.wantB, p.app.ReadOnly(p.bID))
			testza.AssertEqual(t, tc.wantB, p.app.execGuard(p.bID) != "")
			cs := NewConfigService(p.app.ctx, p.app.config)
			cs.SetAppService(p.app)
			testza.AssertEqual(t, tc.wantB, cs.GetResolvedPrefs(p.bID).ReadOnly, "the frontend reads the guard")
			vb := &VolumeBrowserService{appService: p.app, cfg: p.app.config}
			testza.AssertEqual(t, tc.wantB, vb.readOnly(p.bID))
			testza.AssertEqual(t, strings.Contains(tc.global, "true"), p.app.ReadOnly(p.cID), "c: its own settings only")
		})
	}
}

// Resetting the settings of the context a held name is pinned to puts the
// held state in effect for it at once, not at some later unrelated reload,
// and changes nothing it runs under: its guard is own or held either way, so
// it stays read-only and connected, with no notice (review N3).
func TestHeld_ResetPlacesTheHeldStateAtOnce(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":false}},`+heldEnabledForward, `,"readOnly":true`)
	p.setOwn(t, p.bID, &config.ClusterPrefs{CompactRows: new(true)})
	p.reload()
	testza.AssertEqual(t, p.bID, p.app.clusterMgr.StateKey(p.bID), "b keeps its own")
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.bID))
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))

	cs := NewConfigService(p.app.ctx, p.app.config)
	cs.SetAppService(p.app)
	testza.AssertNoError(t, cs.DeleteClusterPrefs(p.bID))
	testza.AssertEqual(t, "prod", p.app.clusterMgr.StateKey(p.bID), "in effect for b at once")
	testza.AssertTrue(t, p.app.ReadOnly(p.bID), "the global setting still guards b")
	testza.AssertTrue(t, p.connected(p.bID))

	p.reload()
	testza.AssertEqual(t, "prod", p.app.clusterMgr.StateKey(p.bID), "an unrelated reload changes nothing")
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))
	testza.AssertTrue(t, p.connected(p.bID))
	testza.AssertEqual(t, 0, p.noticeCount())
}

// Held state that goes to legacy state at a release, where two files define
// the name, can never attach (decision 4 attaches to one context of the name
// only): the issues report says so, names the files, and says what the user
// can do (review N4). Once the name is in one file only, it attaches and
// the report says nothing more.
func TestIssues_LegacyStateOfANameTwoFilesDefine(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true,"favoriteNamespaces":["db"]}},`+heldEnabledForward, ``)
	p.setOwn(t, p.bID, &config.ClusterPrefs{DisplayName: new("B")})
	writeFile(t, p.dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	p.reload()
	testza.AssertLen(t, p.app.heldNames(), 0, "released")
	testza.AssertContains(t, p.app.config.LegacyNames(), "prod")

	issue := func() string {
		for _, e := range p.svc.ListKubeconfigIssues().Errors {
			if e.Context == "prod" {
				return e.Path + ": " + e.Error
			}
		}
		return ""
	}
	got := issue()
	testza.AssertContains(t, got, p.b+": ")
	testza.AssertContains(t, got, "applied to no context")
	testza.AssertContains(t, got, "prod · b.yaml, prod · c.yaml")
	testza.AssertContains(t, got, "Keep the name in one file only")

	writeFile(t, p.dir, "c.yaml", multiContextKubeconfig("https://c.invalid:6443", "staging"))
	p.reload()
	testza.AssertEqual(t, "", issue(), "one file defines prod: it attaches")
}
