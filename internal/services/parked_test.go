package services

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
)

// twoProds is kubeconfig paths [a.yaml (listed, missing), b.yaml (prod),
// c.yaml (prod)] over state from before ids that keeps prod by name, so
// prod is held and its state parked; heldJSON is prod's config entries.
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
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames())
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
// settings page does.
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
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames(), "a.yaml still fails: prod stays held")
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

func (p *twoProds) configService() *ConfigService {
	cs := NewConfigService(p.app.ctx, p.app.config)
	cs.SetAppService(p.app)
	return cs
}

// While a name is held, every loaded context of that name is read-only
// when its own settings or the held entry resolve to read-only, whichever
// file it comes from; nothing else changes it. Every reader agrees: the
// guard, the exec guard, the volume browser and GetResolvedPrefs, which
// also says when the held entry is the reason.
func TestHeld_ReadOnlyIsOwnOrHeld(t *testing.T) {
	cases := []struct {
		name         string
		held, global string
		own          *config.ClusterPrefs
		want, byHeld bool
	}{
		{"held read-only, own entry without the flag", `"readOnly":true`, ``, &config.ClusterPrefs{DisplayName: new("B")}, true, true},
		{"held read-only, own explicitly writable", `"readOnly":true`, ``, &config.ClusterPrefs{ReadOnly: new(false)}, true, true},
		{"own read-only, held explicitly writable", `"readOnly":false`, ``, &config.ClusterPrefs{ReadOnly: new(true)}, true, false},
		{"global read-only, held explicitly writable, nothing of its own", `"readOnly":false`, `,"readOnly":true`, nil, true, false},
		{"global read-only, held unset, own explicitly writable: the old build's resolution", `"displayName":"P"`, `,"readOnly":true`, &config.ClusterPrefs{ReadOnly: new(false)}, true, true},
		{"global read-only, held explicitly writable, own explicitly writable", `"readOnly":false`, `,"readOnly":true`, &config.ClusterPrefs{ReadOnly: new(false)}, false, false},
		{"neither", `"readOnly":false`, ``, &config.ClusterPrefs{DisplayName: new("B")}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newTwoProds(t, `"clusters":{"prod":{`+tc.held+`}}`, tc.global)
			cs := p.configService()
			for _, id := range []string{p.bID, p.cID} {
				if tc.own != nil {
					p.setOwn(t, id, tc.own)
				}
				testza.AssertEqual(t, tc.want, p.app.ReadOnly(id))
				testza.AssertEqual(t, tc.want, p.app.execGuard(id) != "")
				testza.AssertEqual(t, tc.want, cs.GetResolvedPrefs(id).ReadOnly, "the frontend reads the guard")
				testza.AssertEqual(t, tc.byHeld, cs.GetResolvedPrefs(id).HeldReadOnly)
			}
			testza.AssertEqual(t, strings.Contains(tc.global, "true"), p.app.ReadOnly(idFrom(t, p.app.clusterMgr, "unrelated", filepath.Join(p.dir, "unrelated.yaml"))), "a context of another name: its own settings only")
		})
	}
}

// An open shell ends while its cluster is read-only, whether its own
// settings or a held entry of its name make it so; discarding the held
// entry lifts the latter.
func TestExecGuard_FollowsTheEffectiveSetting(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	testza.AssertEqual(t, `shell closed: cluster "prod · c.yaml" is read-only`, p.app.execGuard(p.cID))
	no := false
	testza.AssertNoError(t, p.configService().UpdateClusterSettings(p.cID, config.ClusterSettingsPatch{ReadOnly: config.Optional[bool]{Set: true, Value: &no}}))
	testza.AssertNotEqual(t, "", p.app.execGuard(p.cID), "the held entry still guards it")
	testza.AssertNoError(t, p.svc.DiscardParkedState("prod"))
	testza.AssertEqual(t, "", p.app.execGuard(p.cID))
}

// Apply to…: the user ends a hold by picking the context: the parked state
// merges into it, conservatively, and the name is no longer held, so the
// other context of the name follows its own settings again (rule 3b).
func TestApplyParked(t *testing.T) {
	p := newTwoProds(t, `"startupCluster":"prod","clusters":{"prod":{"readOnly":true,"favoriteNamespaces":["db"]}},`+probeHeldForward, ``)
	p.setOwn(t, p.cID, &config.ClusterPrefs{FavoriteNS: []string{"mine"}})
	testza.AssertNoError(t, p.svc.ApplyParkedState("prod", p.cID))
	testza.AssertLen(t, p.app.config.HeldNames(), 0)
	testza.AssertLen(t, p.app.parkedNames(), 0)
	p.app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, `{"readOnly":true,"favoriteNamespaces":["mine"]}`, asJSON(t, c.Clusters[p.cID]))
		testza.AssertLen(t, c.PortForwards[p.cID], 1)
		testza.AssertFalse(t, c.PortForwards[p.cID][0].Enabled)
		testza.AssertNil(t, c.Clusters[p.bID])
		testza.AssertEqual(t, "", c.StartupCluster)
	})
	testza.AssertTrue(t, p.app.ReadOnly(p.cID))
	testza.AssertFalse(t, p.app.ReadOnly(p.bID), "the doubt is settled: b follows its own settings")

	p.reload()
	testza.AssertLen(t, p.app.config.HeldNames(), 0, "a.yaml still fails, but nothing is held any more")
}

// Apply to… takes a loaded context of the name only, and something parked.
func TestApplyParked_Refusals(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	other := idFrom(t, p.app.clusterMgr, "unrelated", filepath.Join(p.dir, "unrelated.yaml"))
	testza.AssertContains(t, p.svc.ApplyParkedState("prod", other).Error(), `apply only to a context called "prod"`)
	testza.AssertEqual(t, `no settings are kept for "nope"`, p.svc.ApplyParkedState("nope", p.cID).Error(), "the name first (review M4)")
	_, unknown := errors.AsType[*UnknownContextError](p.svc.ApplyParkedState("prod", "prod"))
	testza.AssertTrue(t, unknown, "a name is no reference")
	testza.AssertContains(t, p.svc.ApplyParkedState("unrelated", other).Error(), "no settings are kept")
	testza.AssertContains(t, p.svc.DiscardParkedState("unrelated").Error(), "no settings are kept")
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames(), "nothing changed")
}

// Discard: the user deletes the parked state, in both files; the hold
// ends and nothing guards by it any more.
func TestDiscardParked(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertTrue(t, app.ReadOnly(bID))
	testza.AssertNoError(t, svc.DiscardParkedState("prod"))
	testza.AssertLen(t, app.config.HeldNames(), 0)
	testza.AssertLen(t, app.parkedNames(), 0)
	app.session.Read(func(s *session.Session) { testza.AssertNil(t, s.LegacyContexts["prod"]) })
	testza.AssertFalse(t, app.ReadOnly(bID))
	testza.AssertLen(t, svc.ListKubeconfigIssues().Parked, 0)

	writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
	app.config.Read(func(c *config.Config) { testza.AssertNil(t, c.Clusters[bID], "nothing comes back") })
}

// A klados that does not write config.json does again at each start what the user
// chose, for as long as the file keeps the same.
func TestParkedChoices(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml", "c.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	c := prodFile(t, dir, "c.yaml", "https://c.invalid:6443")
	path := filepath.Join(xdg.ConfigHome, "klados", "config.json")
	file, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	var app *AppService
	start := func() *ClusterService {
		if app != nil {
			testza.AssertNoError(t, app.session.Close())
		}
		cfg, err := config.LoadDetached()
		testza.AssertNoError(t, err)
		sess, err := session.LoadNative()
		testza.AssertNoError(t, err)
		var svc *ClusterService
		app, svc = startOver(t, cfg, sess)
		return svc
	}
	svc := start()
	bID, cID := idFrom(t, app.clusterMgr, "prod", b), idFrom(t, app.clusterMgr, "prod", c)
	testza.AssertTrue(t, app.ReadOnly(bID))
	testza.AssertNoError(t, svc.ApplyParkedState("prod", cID))
	applied := func() {
		t.Helper()
		testza.AssertLen(t, app.config.HeldNames(), 0)
		testza.AssertTrue(t, app.ReadOnly(cID))
		testza.AssertFalse(t, app.ReadOnly(bID))
	}
	applied()
	testza.AssertLen(t, app.mergedByThemselves(), 0)
	start()
	applied()
	said := func(texts ...string) {
		t.Helper()
		testza.AssertLen(t, app.mergedByThemselves(), 1)
		for _, text := range append(texts, "As you chose in an earlier run: ", `kept for "prod"`) {
			testza.AssertContains(t, app.mergedByThemselves()[0].Text, text)
		}
	}
	said("Into prod · c.yaml", "No longer read-only: prod · b.yaml.")
	now, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(file), string(now))

	// Without the context it still protects the others.
	testza.AssertNoError(t, os.Rename(c, c+".away"))
	start()
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	testza.AssertTrue(t, app.ReadOnly(bID))
	testza.AssertNoError(t, os.Rename(c+".away", c))
	app.clusterMgr.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b, c})
	applied()

	// The desktop app keeps something else now: that is for the user to say again.
	testza.AssertNoError(t, os.WriteFile(path, []byte(strings.Replace(string(file), "A cluster", "Another", 1)), 0o600))
	svc = start()
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	app.session.Read(func(s *session.Session) { testza.AssertLen(t, s.ParkedChoices, 0) })
	testza.AssertNoError(t, svc.DiscardParkedState("prod"))
	start()
	testza.AssertLen(t, app.config.HeldNames(), 0)
	testza.AssertFalse(t, app.ReadOnly(cID))
	said("Deleted: ", "No longer read-only: ")
}

// Beside a config.json of a newer klados nothing is changed, and that is said.
func TestParkedState_OfANewerConfig(t *testing.T) {
	writeStateFiles(t, `{"schemaVersion":99,"legacyContexts":{"prod":{"cluster":{"readOnly":true}}}}`, `{}`)
	_, svc := startApp(t)
	testza.AssertContains(t, svc.DiscardParkedState("prod").Error(), "newer klados")
}

// Rule 3c is narrow: removing a path the id memory does not know to define
// the held name, or one that is not its first known definer, discards
// nothing.
func TestHold_RemovingAnotherFileDiscardsNothing(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	extra := writeFile(t, p.dir, "extra.yaml", multiContextKubeconfig("https://x.invalid:6443", "x"))
	_, err := p.svc.AddKubeconfigPath(extra)
	testza.AssertNoError(t, err)
	_, err = p.svc.RemoveKubeconfigPath(extra)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames())
	_, err = p.svc.RemoveKubeconfigPath(p.c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames(), "c is not prod's first known file")
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))
}

// Parked state of a name two loaded files define never merges on its own
// (decision 4): the issues panel lists it with both contexts to apply it
// to, and once one file defines the name it merges.
func TestIssues_ParkedStateOfANameTwoFilesDefine(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true,"favoriteNamespaces":["db"]}},`+probeHeldForward, ``)
	testza.AssertNoError(t, p.app.config.Update(func(c *config.Config) { c.HeldContextNames, c.HeldContexts = nil, nil }))
	p.reload()
	testza.AssertEqual(t, []string{"prod"}, p.app.config.LegacyNames(), "not held: waits by decision 4")

	parked := p.svc.ListKubeconfigIssues().Parked
	testza.AssertLen(t, parked, 1)
	testza.AssertEqual(t, `2 loaded kubeconfig files define "prod".`, parked[0].Reason)
	testza.AssertEqual(t, []ParkedTarget{{ID: p.bID, DisplayName: "prod · b.yaml"}, {ID: p.cID, DisplayName: "prod · c.yaml"}}, parked[0].Contexts)
	testza.AssertEqual(t, config.ParkedSettings{Settings: []string{"favoriteNamespaces", "readOnly"}, Forwards: 1}, parked[0].Settings)
	testza.AssertFalse(t, p.app.ReadOnly(p.cID), "parked, not held: no guard")

	writeFile(t, p.dir, "c.yaml", multiContextKubeconfig("https://c.invalid:6443", "staging"))
	p.reload()
	testza.AssertLen(t, p.svc.ListKubeconfigIssues().Parked, 1, "one file defines prod, after a.yaml, which does not load")
	writeFile(t, p.dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	p.reload()
	testza.AssertLen(t, p.svc.ListKubeconfigIssues().Parked, 0, "nothing in doubt: it merges")
	testza.AssertTrue(t, p.app.ReadOnly(p.bID))
}

// A stray name-keyed entry in a migrated file (an older build's write, an
// interrupted start, an older copy of the file) is parked at the next
// load, never read as a context's. A name no file defines is plain legacy
// state (not held, it guards nothing) that merges by decision 4 once one
// context has the name and nothing fails before it.
func TestStray_NameKeyedStateIsParked(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"displayName":"P"}}`, ``)
	testza.AssertNoError(t, p.app.config.Update(func(c *config.Config) {
		c.Clusters["dev"] = &config.ClusterPrefs{ReadOnly: new(true)}
		c.PortForwards = map[string][]config.SavedPortForward{"dev": {{ID: "pf", Enabled: true}}}
	}))
	p.app.session.Update(func(s *session.Session) { s.LastActiveContext = "dev" })
	p.reload()
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames(), "dev, defined by no loaded file, is legacy state")
	testza.AssertContains(t, p.app.parkedNames(), "dev")
	noNameKeys(t, p.app, "dev")
	dev := writeFile(t, p.dir, "dev.yaml", multiContextKubeconfig("https://d.invalid:6443", "dev"))
	_, err := p.svc.AddKubeconfigPath(dev)
	testza.AssertNoError(t, err)
	devID := idFrom(t, p.app.clusterMgr, "dev", dev)
	testza.AssertFalse(t, p.app.ReadOnly(devID), "legacy state guards nothing; a.yaml before it keeps it waiting")
	writeFile(t, p.dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	p.app.clusterMgr.ReloadKubeconfigs([]string{p.a, p.b, p.c, dev})
	p.app.config.Read(func(c *config.Config) {
		testza.AssertTrue(t, *c.Clusters[devID].ReadOnly)
		testza.AssertFalse(t, c.PortForwards[devID][0].Enabled)
	})
	p.app.session.Read(func(s *session.Session) { testza.AssertEqual(t, "", s.LastActiveContext) })
}

// A stray whose name a loaded file defines, with nothing failing before
// it, is held for that context and merges into it at once.
func TestStray_MergesIntoItsRecordedContext(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	c := prodFile(t, dir, "c.yaml", "https://c.invalid:6443")
	writeStateFiles(t, `{"schemaVersion":1,"kubeconfigPaths":["`+b+`","`+c+`"],"clusters":{"prod":{"readOnly":true,"displayName":"old build"}}}`, `{"schemaVersion":1}`)
	app, svc := startApp(t)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	testza.AssertLen(t, app.parkedNames(), 0)
	app.config.Read(func(cf *config.Config) {
		testza.AssertEqual(t, `{"readOnly":true,"displayName":"old build"}`, asJSON(t, cf.Clusters[bID]))
	})
	merged := svc.ListKubeconfigIssues().Merged
	testza.AssertLen(t, merged, 1, "an automatic merge is listed")
	testza.AssertContains(t, merged[0].Text, "Into prod · b.yaml: read-only, display name.")
}

// Apply and Discard decide in one config.json write: a crash before any of
// their writes leaves the entry whole, and a restart finishes a decided
// one, its session part into the context chosen, never splitting it
// (review M3).
func TestCrash_ApplyAndDiscardNeverSplit(t *testing.T) {
	setup := func(t *testing.T) (app *AppService, svc *ClusterService, bID, cID string) {
		dir := heldState(t, "a.yaml", "b.yaml", "c.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		c := prodFile(t, dir, "c.yaml", "https://c.invalid:6443")
		app, svc = startApp(t)
		testza.AssertNoError(t, app.session.Save())
		return app, svc, idFrom(t, app.clusterMgr, "prod", b), idFrom(t, app.clusterMgr, "prod", c)
	}
	run := func(t *testing.T, svc *ClusterService, op, cID string) {
		if op == "apply" {
			testza.AssertNoError(t, svc.ApplyParkedState("prod", cID))
		} else {
			testza.AssertNoError(t, svc.DiscardParkedState("prod"))
		}
	}
	for _, op := range []string{"apply", "discard"} {
		var writes int
		t.Run(op+" count", func(t *testing.T) {
			_, svc, _, cID := setup(t)
			writes, _ = crashAt(t, 0, func() { run(t, svc, op, cID) })
		})
		testza.AssertTrue(t, writes >= 3, op, writes)
		for n := 1; n <= writes; n++ {
			t.Run(fmt.Sprintf("%s, crash before write %d", op, n), func(t *testing.T) {
				app, svc, bID, cID := setup(t)
				_, snapshot := crashAt(t, n, func() { run(t, svc, op, cID) })
				testza.AssertNoError(t, app.session.Close())
				restore(t, snapshot)
				app, _ = startApp(t)
				if len(app.parkedNames()) > 0 {
					testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames(), "undecided: whole and held")
					testza.AssertTrue(t, app.config.Parked("prod").StartupCluster)
					testza.AssertTrue(t, app.session.Parked("prod").Namespace)
					return
				}
				app.session.Read(func(s *session.Session) {
					want := map[string]string{"apply": "payments", "discard": ""}[op]
					testza.AssertEqual(t, want, s.ActiveNamespaces[cID], "the session's part followed the decision")
					testza.AssertEqual(t, "", s.ActiveNamespaces[bID])
				})
				app.config.Read(func(c *config.Config) {
					testza.AssertLen(t, c.ParkedOutcomes, 0, "the outcome is finished")
					testza.AssertNil(t, c.Clusters[bID])
					if op == "apply" {
						testza.AssertEqual(t, "A cluster", *c.Clusters[cID].DisplayName)
					}
				})
			})
		}
	}
}

// Discard takes the lock that settling and Apply take, so neither can see
// half of it.
func TestDiscardParked_TakesTheParkLock(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	p.app.parkMu.Lock()
	done := make(chan error, 1)
	go func() { done <- p.app.DiscardParked("prod") }()
	select {
	case err := <-done:
		p.app.parkMu.Unlock()
		t.Fatalf("Discard ran while the lock was held: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	p.app.parkMu.Unlock()
	testza.AssertNoError(t, <-done)
	testza.AssertLen(t, p.app.parkedNames(), 0)
}

// The preview says what Apply and Discard do: which context gets which
// kinds of settings, what its own values drop, what does not carry over,
// and which contexts stop being read-only (review M4).
func TestPreviewParked(t *testing.T) {
	p := newTwoProds(t, `"startupCluster":"prod","clusters":{"prod":{"readOnly":true,"displayName":"P","accentColor":"#111111"}},`+probeHeldForward, ``)
	p.setOwn(t, p.cID, &config.ClusterPrefs{DisplayName: new("C")})
	sum, err := p.svc.PreviewParkedState("prod", p.cID)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `Settings kept for "prod" from before context ids. Into prod · c.yaml: read-only, accent colour, 1 saved port-forward (off). Dropped, prod · c.yaml has its own: display name. Not carried over: startup cluster. No longer read-only: prod · b.yaml.`, sum.Text)
	sum, err = p.svc.PreviewParkedState("prod", "")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `Settings kept for "prod" from before context ids. Deleted: accent colour, display name, read-only, 1 saved port-forward, startup cluster. No longer read-only: prod · b.yaml, prod · c.yaml.`, sum.Text)
	_, err = p.svc.PreviewParkedState("nope", "")
	testza.AssertEqual(t, `no settings are kept for "nope"`, err.Error())
	testza.AssertEqual(t, []string{"prod"}, p.app.config.HeldNames(), "a preview changes nothing")
}

// The issues report says why a held name waits: a doubtful file still
// listed may yet load; one no longer listed never will, so the user
// applies or discards.
func TestIssues_DoubtListedOrNot(t *testing.T) {
	p := newTwoProds(t, `"clusters":{"prod":{"readOnly":true}}`, ``)
	reason := func() string {
		parked := p.svc.ListKubeconfigIssues().Parked
		testza.AssertLen(t, parked, 1)
		return parked[0].Reason
	}
	testza.AssertEqual(t, `A kubeconfig file listed before the first one defining "prod" did not load (`+p.a+`). It may define "prod" too, so it is not known which context these settings belong to until it loads. Apply them to a context, or discard them.`, reason())
	_, err := p.svc.RemoveKubeconfigPath(p.a)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `A kubeconfig file that may have defined "prod" is no longer listed and never loaded (`+p.a+`), so it will not tell whose these settings are. Apply them to a context, or discard them.`, reason())
}
