package services

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/session"
)

// The reviewers' probes of the held-name mechanism (docs/audit, rounds 1 to
// 3), under the rule that replaced it: parked state applies to no context
// and causes no action; a held name's read-only setting guards every
// context of the name.

const probeHeldForward = `"portForwards":{"prod":[{"id":"pf-b","namespace":"db","resource":"svc","targetKind":"Service","targetName":"pg","localPort":5432,"remotePort":5432,"enabled":true}]}`

func probeForwards(app *AppService) *portforward.Manager {
	pf := portforward.NewManager(app.clusterMgr, app.config, func(string, any) {}, app.ctx)
	app.clusterMgr.OnConnect(pf.ConnectContext)
	return pf
}

// asJSON is v's JSON, for fields a probe reads by name.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	testza.AssertNoError(t, err)
	return string(b)
}

// noNameKeys checks that no context state is stored under the name.
func noNameKeys(t *testing.T, app *AppService, name string) {
	t.Helper()
	app.config.Read(func(c *config.Config) {
		testza.AssertNil(t, c.Clusters[name])
		testza.AssertNil(t, c.Metrics[name])
		testza.AssertLen(t, c.PortForwards[name], 0)
		testza.AssertNotEqual(t, name, c.StartupCluster)
	})
	app.session.Read(func(s *session.Session) {
		testza.AssertFalse(t, slices.Contains(s.ConnectedClusters, name))
		testza.AssertNotEqual(t, name, s.LastActiveContext)
		_, ok := s.ActiveNamespaces[name]
		testza.AssertFalse(t, ok)
	})
}

// F1, path 1: b.yaml, the file prod's state is recorded for, is broken,
// and the user removes it in the app while a.yaml, which never loaded, may
// still define prod. The state stays parked for the user (review M2): it
// never reaches c, c stays guarded, and when a.yaml later loads nothing of
// b's comes to c.
func TestProbe_F1_RemovingTheBrokenDefiner(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}},`+probeHeldForward, ``)
	pf := probeForwards(p.app)
	writeFile(t, p.dir, "b.yaml", "apiVersion: v1\nclusters: [::: half")
	p.reload()
	_, err := p.svc.RemoveKubeconfigPath(p.b)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames())
	testza.AssertTrue(t, p.app.ReadOnly(p.cID), "c is guarded while it is not known whose state it is")
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
	testza.AssertLen(t, pf.ListSavedForwards(p.cID), 0)
	testza.AssertLen(t, pf.ListForwards(p.cID), 0)

	writeFile(t, p.dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	p.app.clusterMgr.ReloadKubeconfigs([]string{p.a, p.c})
	p.app.config.Read(func(c *config.Config) {
		testza.AssertNil(t, c.Clusters[p.cID], "nothing of b's comes to c later either")
		testza.AssertLen(t, c.PortForwards[p.cID], 0)
		testza.AssertNotNil(t, c.LegacyContexts["prod"], "parked for the user")
	})
	noNameKeys(t, p.app, "prod")
}

// F1, path 2: b.yaml moves to b2.yaml, listed after c, while its old path
// stays listed (missing). c never gets b's forward; both contexts called
// prod are read-only while prod is held, b2 included.
func TestProbe_F1_MovedFileWithItsOldPathStillListed(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}},`+probeHeldForward, ``)
	pf := probeForwards(p.app)
	b2 := filepath.Join(p.dir, "b2.yaml")
	testza.AssertNoError(t, os.Rename(p.b, b2))
	p.app.clusterMgr.ReloadKubeconfigs([]string{p.a, p.b, p.c, b2})
	b2ID := idFrom(t, p.app.clusterMgr, "prod", b2)
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
	testza.AssertLen(t, pf.ListSavedForwards(p.cID), 0)
	testza.AssertLen(t, pf.ListForwards(p.cID), 0)
	testza.AssertTrue(t, p.app.ReadOnly(b2ID), "the cluster the held state was made for keeps the guard")
	testza.AssertTrue(t, p.app.ReadOnly(p.cID))
	noNameKeys(t, p.app, "prod")
}

// F1, path 3: the first start of this build (or one with a lost id memory)
// while b.yaml, the file the old build read prod from, is broken or missing
// and c.yaml also defines prod. Nothing acts on c: no reconnect, no forward;
// c is read-only while prod is held.
func TestProbe_F1_FirstStartWithTheDefinerFailing(t *testing.T) {
	for _, how := range []string{"broken", "missing"} {
		t.Run(how, func(t *testing.T) {
			dir := t.TempDir()
			b := filepath.Join(dir, "b.yaml")
			if how == "broken" {
				writeFile(t, dir, "b.yaml", "apiVersion: v1\nclusters: [::: half")
			}
			c := prodFile(t, dir, "c.yaml", "https://c.invalid:6443")
			t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
			writeStateFiles(t,
				`{"kubeconfigPaths":["`+b+`","`+c+`"],"startupBehavior":"specific","startupCluster":"prod","clusters":{"prod":{"readOnly":true}},`+probeHeldForward+`}`,
				`{"connectedClusters":["prod"],"lastActiveContext":"prod","activeNamespaces":{"prod":"payments"}}`)
			app, svc := startApp(t)
			pf := probeForwards(app)
			cID := idFrom(t, app.clusterMgr, "prod", c)
			testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())

			app.connectAtStart("prod", nil, func(time.Duration) bool { return false })
			_, err := app.clusterMgr.GetConnection(cID)
			testza.AssertNotNil(t, err, "the startup reconnect does not reach c")
			testza.AssertTrue(t, app.ReadOnly(cID))
			testza.AssertNoError(t, app.clusterMgr.Connect(context.Background(), cID))
			testza.AssertLen(t, pf.ListSavedForwards(cID), 0)
			testza.AssertLen(t, pf.ListForwards(cID), 0)
			testza.AssertEqual(t, "", svc.GetActiveNamespace(cID))
			noNameKeys(t, app, "prod")
			issues := asJSON(t, svc.ListKubeconfigIssues())
			testza.AssertContains(t, issues, `"name":"prod","held":true,"readOnly":true`)
			testza.AssertContains(t, issues, `"doubt":["`+b+`"]`)
		})
	}
}

// N1: b.yaml caught half-written while c, with no settings of its own,
// connects: b's held, enabled forward never starts against c.
func TestProbe_N1_HeldForwardsNeverFollowTheName(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"displayName":"P"}},`+probeHeldForward, ``)
	pf := probeForwards(p.app)
	writeFile(t, p.dir, "b.yaml", "apiVersion: v1\nclusters: [::: half")
	p.reload()
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
	testza.AssertLen(t, pf.ListSavedForwards(p.cID), 0)
	testza.AssertLen(t, pf.ListForwards(p.cID), 0)
	testza.AssertLen(t, pf.ListSavedForwards(p.bID), 0, "nor against b: parked state starts nothing")
}

// N2: the held entry is read-only and b has settings of its own: b is
// read-only during the hold, and when the hold ends the held entry merges
// into b conservatively: b's own values win, the rest fills in, read-only
// carries over, the forward joins disabled, the startup cluster does not.
func TestProbe_N2_HeldReadOnlyWhileTheContextHasOwnSettings(t *testing.T) {
	p := newTwoProds(t, `"startupBehavior":"specific","startupCluster":"prod","clusters":{"prod":{"readOnly":true,"displayName":"P","favoriteNamespaces":["db"]}},`+probeHeldForward, ``)
	p.setOwn(t, p.bID, &config.ClusterPrefs{DisplayName: new("B")})
	p.reload()
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))

	writeFile(t, p.dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	p.reload()
	testza.AssertLen(t, p.app.config.HeldNames(), 0)
	p.app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, `{"readOnly":true,"displayName":"B","favoriteNamespaces":["db"]}`, asJSON(t, c.Clusters[p.bID]), "b's own value wins, the held entry fills what b has not set")
		testza.AssertEqual(t, `[{"id":"pf-b","namespace":"db","resource":"svc","targetKind":"Service","targetName":"pg","localPort":5432,"remotePort":5432,"enabled":false}]`, asJSON(t, c.PortForwards[p.bID]))
		testza.AssertEqual(t, "", c.StartupCluster)
		testza.AssertNil(t, c.LegacyContexts["prod"], "merged into exactly one context")
		testza.AssertNil(t, c.Clusters[p.cID])
	})
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))
	testza.AssertFalse(t, p.app.ReadOnly(p.cID), "c follows its own settings again")
}

// N3: resetting b's settings during a hold changes nothing parked: b gets
// none of prod's forwards, stays guarded by the global setting, connected,
// with no notice, before and after an unrelated reload.
func TestProbe_N3_ResettingOwnSettingsHandsNothingOver(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":false}},`+probeHeldForward, `,"readOnly":true`)
	pf := probeForwards(p.app)
	p.setOwn(t, p.bID, &config.ClusterPrefs{CompactRows: new(true)})
	p.reload()
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.bID))
	cs := NewConfigService(p.app.ctx, p.app.config)
	cs.SetAppService(p.app)
	testza.AssertNoError(t, cs.UpdateClusterSettings(p.bID, config.ClusterSettingsPatch{CompactRows: config.Optional[bool]{Set: true}}))
	for range 2 {
		testza.AssertTrue(t, p.app.ReadOnly(p.bID))
		testza.AssertTrue(t, p.connected(p.bID))
		testza.AssertLen(t, pf.ListSavedForwards(p.bID), 0)
		p.reload()
	}
	testza.AssertEqual(t, 0, p.noticeCount())
}

// F2: b's own read-only is off, the global setting is off, and prod's held
// entry is read-only: b stays read-only, and every reader says why, the
// settings page (GetResolvedPrefs) and the issues panel.
func TestProbe_F2_HeldReadOnlyIsShownAsTheReason(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	cs := NewConfigService(p.app.ctx, p.app.config)
	cs.SetAppService(p.app)
	no := false
	testza.AssertNoError(t, cs.UpdateClusterSettings(p.bID, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: &no}}))
	testza.AssertNoError(t, p.app.SetReadOnly(context.Background(), false))
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))
	testza.AssertFalse(t, *cs.GetClusterPrefs(p.bID).ReadOnly, "b's own setting is what the user set")
	resolved := asJSON(t, cs.GetResolvedPrefs(p.bID))
	testza.AssertContains(t, resolved, `"readOnly":true`)
	testza.AssertContains(t, resolved, `"heldReadOnly":true`)
	testza.AssertContains(t, asJSON(t, p.svc.ListKubeconfigIssues()), `"name":"prod","held":true,"readOnly":true`)
}

// R1: c, read-only by its own setting and connected, stays read-only and
// connected while b.yaml stops defining prod, is caught half-written, and
// comes back.
func TestProbe_R1_ConnectedContextKeepsItsOwnGuard(t *testing.T) {
	for _, how := range []string{"no longer defines prod", "half-written"} {
		t.Run(how, func(t *testing.T) {
			p := newTwoProds(t, `"clusters":{"prod":{"displayName":"P"}}`, ``)
			p.setOwn(t, p.cID, &config.ClusterPrefs{ReadOnly: new(true)})
			testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
			p.breakB(t, how)
			testza.AssertTrue(t, p.app.ReadOnly(p.cID))
			testza.AssertTrue(t, p.connected(p.cID))
			p.restoreB(t)
			testza.AssertTrue(t, p.app.ReadOnly(p.cID))
			testza.AssertTrue(t, p.connected(p.cID))
			testza.AssertEqual(t, 0, p.noticeCount())
		})
	}
}

// Round 2, A: c has no settings of its own and b.yaml fails: c gets none of
// b's state, is read-only while prod is held (its held entry is), and stays
// connected throughout. Rewritten: the old rule kept c writable here.
func TestProbe_NoContextGainsTheHeldState(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}},`+probeHeldForward, ``)
	pf := probeForwards(p.app)
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
	testza.AssertTrue(t, p.app.ReadOnly(p.cID))
	p.breakB(t, "half-written")
	testza.AssertTrue(t, p.app.ReadOnly(p.cID))
	testza.AssertLen(t, pf.ListSavedForwards(p.cID), 0)
	p.restoreB(t)
	testza.AssertTrue(t, p.app.ReadOnly(p.cID))
	testza.AssertTrue(t, p.connected(p.cID))
	testza.AssertEqual(t, 0, p.noticeCount())
}

// Round 2, D: a flapping b.yaml changes no guard and sends no notice, with
// or without reconnects. Rewritten: the old rule sent one notice.
func TestProbe_FlappingFileSendsNoNotice(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":false}}`, `,"readOnly":true`)
	testza.AssertNoError(t, p.app.clusterMgr.Connect(context.Background(), p.cID))
	for range 4 {
		p.breakB(t, "half-written")
		testza.AssertTrue(t, p.app.ReadOnly(p.cID))
		p.restoreB(t)
	}
	testza.AssertTrue(t, p.connected(p.cID))
	testza.AssertEqual(t, 0, p.noticeCount())
}

// S1 and B1: old files keep prod's state by name and a listed file that
// did not load comes before prod's first file. Nothing of prod's acts: no
// reconnect, no startup cluster, no forward, no namespace; b is guarded
// by the held read-only entry. When a.yaml loads, prod's state merges into
// b, conservatively.
func TestProbe_B1_HeldStateIsParkedUntilTheDoubtIsGone(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	pf := probeForwards(app)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertTrue(t, app.ReadOnly(bID))
	app.session.Read(func(s *session.Session) {
		testza.AssertEqual(t, "", s.LastActiveContext, "the startup reconnect has nothing to connect")
		testza.AssertLen(t, s.ConnectedClusters, 0)
	})
	testza.AssertNoError(t, app.clusterMgr.Connect(context.Background(), bID))
	testza.AssertLen(t, pf.ListForwards(bID), 0)
	testza.AssertEqual(t, "", svc.GetActiveNamespace(bID))
	noNameKeys(t, app, "prod")

	writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
	testza.AssertLen(t, app.config.HeldNames(), 0)
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, `{"readOnly":true,"displayName":"A cluster"}`, asJSON(t, c.Clusters[bID]))
		testza.AssertEqual(t, `[{"id":"pf-a","namespace":"db","resource":"svc","targetKind":"Service","targetName":"postgres","localPort":5432,"remotePort":5432,"enabled":false}]`, asJSON(t, c.PortForwards[bID]), "merged disabled")
		testza.AssertEqual(t, "", c.StartupCluster)
	})
	testza.AssertEqual(t, "payments", svc.GetActiveNamespace(bID))
	app.session.Read(func(s *session.Session) {
		testza.AssertEqual(t, "", s.LastActiveContext)
	})
	testza.AssertLen(t, pf.ListForwards(bID), 0, "nothing started")
}

// Review round 4 (the redesign): M1 and M2. The state of a held name goes
// by itself only to the context it was recorded for; a reorder, a move with
// the old path removed, or a removed file the memory never knew changes
// nothing about whose it is.

const m1Held = `"clusters":{"prod":{"readOnly":true,"displayName":"B's prod"}},"metrics":{"prod":{"prometheusUrl":"http://prom-of-b"}},` + probeHeldForward

// assertNothingOf checks that none of b's held state reached id.
func assertNothingOf(t *testing.T, app *AppService, id string) {
	t.Helper()
	app.config.Read(func(c *config.Config) {
		testza.AssertNil(t, c.Clusters[id])
		testza.AssertNil(t, c.Metrics[id])
		testza.AssertLen(t, c.PortForwards[id], 0)
	})
}

// M1, reorder: the list becomes [a, c, b] during the hold, then a.yaml
// loads without prod: the state merges into b, its recorded context.
func TestProbe_M1_ReorderedDuringTheHold(t *testing.T) {
	p := newTwoProds(t, m1Held, ``)
	testza.AssertNoError(t, p.app.config.Update(func(c *config.Config) { c.KubeconfigPaths = []string{p.a, p.c, p.b} }))
	p.app.clusterMgr.ReloadKubeconfigs([]string{p.a, p.c, p.b})
	writeFile(t, p.dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	p.app.clusterMgr.ReloadKubeconfigs([]string{p.a, p.c, p.b})
	testza.AssertLen(t, p.app.config.HeldNames(), 0)
	assertNothingOf(t, p.app, p.cID)
	p.app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, `{"readOnly":true,"displayName":"B's prod"}`, asJSON(t, c.Clusters[p.bID]))
		testza.AssertEqual(t, "http://prom-of-b", c.Metrics[p.bID].PrometheusURL)
	})
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))
	testza.AssertFalse(t, p.app.ReadOnly(p.cID))
	testza.AssertEqual(t, 1, p.noticeCount(), "the user is told of a merge nobody chose")
	testza.AssertContains(t, p.notices[0], "Into prod · b.yaml: read-only, display name, Prometheus URL, 1 saved port-forward (off).")
	testza.AssertContains(t, p.notices[0], "No longer read-only: prod · c.yaml.")
}

// M1, move: b.yaml becomes b2.yaml (re-homed, b's id), listed after c with
// the old path still listed; then the old paths are removed. b2 keeps the
// guard, c gets nothing; the state waits for the user, a.yaml never having
// loaded.
func TestProbe_M1_MovedThenOldPathRemoved(t *testing.T) {
	p := newTwoProds(t, m1Held, ``)
	b2 := filepath.Join(p.dir, "b2.yaml")
	testza.AssertNoError(t, os.Rename(p.b, b2))
	testza.AssertNoError(t, p.app.config.Update(func(c *config.Config) { c.KubeconfigPaths = []string{p.a, p.b, p.c, b2} }))
	p.app.clusterMgr.ReloadKubeconfigs([]string{p.a, p.b, p.c, b2})
	b2ID := idFrom(t, p.app.clusterMgr, "prod", b2)
	testza.AssertEqual(t, p.bID, b2ID, "re-homed")
	_, err := p.svc.RemoveKubeconfigPath(p.b)
	testza.AssertNoError(t, err)
	_, err = p.svc.RemoveKubeconfigPath(p.a)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames())
	testza.AssertTrue(t, p.app.ReadOnly(b2ID))
	testza.AssertTrue(t, p.app.ReadOnly(p.cID))
	assertNothingOf(t, p.app, p.cID)
	rec, _ := p.app.config.Held("prod")
	testza.AssertEqual(t, p.bID, rec.ID, "still b's, now at b2.yaml")
}

// M1 with the doubt resolved instead: the move, then a.yaml loads without
// prod: the state merges into b2, b's id.
func TestProbe_M1_MovedThenTheDoubtResolves(t *testing.T) {
	p := newTwoProds(t, m1Held, ``)
	b2 := filepath.Join(p.dir, "b2.yaml")
	testza.AssertNoError(t, os.Rename(p.b, b2))
	paths := []string{p.a, p.b, p.c, b2}
	testza.AssertNoError(t, p.app.config.Update(func(c *config.Config) { c.KubeconfigPaths = paths }))
	p.app.clusterMgr.ReloadKubeconfigs(paths)
	writeFile(t, p.dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	p.app.clusterMgr.ReloadKubeconfigs(paths)
	testza.AssertLen(t, p.app.config.HeldNames(), 0)
	assertNothingOf(t, p.app, p.cID)
	p.app.config.Read(func(c *config.Config) { testza.AssertEqual(t, "http://prom-of-b", c.Metrics[p.bID].PrometheusURL) })
}

// firstStartBrokenB is the first start of this build while b.yaml, where
// the old build read prod from, is broken; c.yaml also defines prod.
func firstStartBrokenB(t *testing.T) (b, c string, app *AppService, svc *ClusterService) {
	dir := t.TempDir()
	b = filepath.Join(dir, "b.yaml")
	writeFile(t, dir, "b.yaml", "apiVersion: v1\nclusters: [::: half")
	c = prodFile(t, dir, "c.yaml", "https://c.invalid:6443")
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	writeStateFiles(t, `{"kubeconfigPaths":["`+b+`","`+c+`"],`+m1Held+`}`, `{}`)
	app, svc = startApp(t)
	return b, c, app, svc
}

// M1, the first start: the user removes the broken b.yaml, which the id
// memory never knew. Whose state it is stays unknown: nothing goes to c.
func TestProbe_M1_FirstStartRemovingTheUnknownBrokenDefiner(t *testing.T) {
	b, c, app, svc := firstStartBrokenB(t)
	cID := idFrom(t, app.clusterMgr, "prod", c)
	_, err := svc.RemoveKubeconfigPath(b)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	assertNothingOf(t, app, cID)
	testza.AssertTrue(t, app.ReadOnly(cID))
}

// M2: the first start, then the user removes c.yaml, the recorded
// context's file, while b.yaml, unknown and broken, may define prod: the
// state is not discarded; it waits for the user.
func TestProbe_M2_FirstStartRemovingTheSecondDefiner(t *testing.T) {
	b, c, app, svc := firstStartBrokenB(t)
	_, err := svc.RemoveKubeconfigPath(c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	testza.AssertEqual(t, []string{"prod"}, app.parkedNames())
	rec, _ := app.config.Held("prod")
	testza.AssertEqual(t, "", rec.ID)
	testza.AssertEqual(t, []string{b}, rec.Doubt)
	testza.AssertTrue(t, app.config.HeldReadOnly("prod"), "the read-only flag is kept")
}
