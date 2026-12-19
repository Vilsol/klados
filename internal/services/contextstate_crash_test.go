package services

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/session/sessiontest"
	"github.com/Vilsol/klados/internal/statefile"
)

// stateFiles are config.json and session.json of the current test.
func stateFiles() []string {
	return []string{filepath.Join(xdg.ConfigHome, "klados", "config.json"), filepath.Join(xdg.StateHome, "klados", "session.json")}
}

// crashAt runs run and records the state files as they were just before
// its write number n (1-based): what a crash there leaves on disk. It
// returns how many writes run made, and whether n was reached.
func crashAt(t *testing.T, n int, run func()) (writes int, snapshot map[string][]byte) {
	t.Helper()
	var mu sync.Mutex
	statefile.SetBeforeWrite(func(string) {
		mu.Lock()
		defer mu.Unlock()
		writes++
		if writes == n {
			snapshot = map[string][]byte{}
			for _, p := range stateFiles() {
				data, err := os.ReadFile(p)
				if err == nil {
					snapshot[p] = data
				}
			}
		}
	})
	t.Cleanup(func() { statefile.SetBeforeWrite(nil) })
	run()
	statefile.SetBeforeWrite(nil)
	return writes, snapshot
}

// restore puts the state files back as snapshot recorded them.
func restore(t *testing.T, snapshot map[string][]byte) {
	t.Helper()
	for _, p := range stateFiles() {
		if data, ok := snapshot[p]; ok {
			testza.AssertNoError(t, os.WriteFile(p, data, 0o600))
		} else {
			_ = os.Remove(p)
		}
	}
}

// assertHeldInEffect checks, after a restart, that prod's state is what the
// guards and the frontend both see (review F1: never one without the other).
func assertHeldInEffect(t *testing.T, app *AppService, svc *ClusterService) {
	t.Helper()
	cs := NewConfigService(app.ctx, app.config)
	cs.SetAppService(app)
	snap, err := cs.GetConfig()
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, cs.GetResolvedPrefs("prod").ReadOnly, "the guard")
	testza.AssertTrue(t, snap.Clusters["prod"] != nil && *snap.Clusters["prod"].ReadOnly, "what the frontend shows")
	testza.AssertEqual(t, "payments", svc.GetActiveNamespace("prod"))
}

// A crash before any write of the first start, or of the end of a hold,
// leaves files that the next start completes: the state is in effect and
// ends at the right context (review F1).
func TestCrash_EveryWriteOfTheFirstStartAndARelease(t *testing.T) {
	var firstStart, release int
	t.Run("count", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		firstStart, _ = crashAt(t, 0, func() { startApp(t) })
	})
	t.Run("count release", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		app, _ := startApp(t)
		release, _ = crashAt(t, 0, func() {
			prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
			app.clusterMgr.ReloadKubeconfigs([]string{filepath.Join(dir, "a.yaml"), b})
		})
	})
	testza.AssertTrue(t, firstStart >= 3, firstStart)
	testza.AssertTrue(t, release >= 2, release)

	for n := 1; n <= firstStart; n++ {
		t.Run(fmt.Sprint("first start, crash before write ", n), func(t *testing.T) {
			dir := heldState(t, "a.yaml", "b.yaml")
			a := filepath.Join(dir, "a.yaml")
			b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
			_, snapshot := crashAt(t, n, func() { startApp(t) })
			restore(t, snapshot)
			app, svc := startApp(t)
			assertHeldInEffect(t, app, svc)
			prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
			app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
		})
	}
	for n := 1; n <= release; n++ {
		t.Run(fmt.Sprint("release, crash before write ", n), func(t *testing.T) {
			dir := heldState(t, "a.yaml", "b.yaml")
			a := filepath.Join(dir, "a.yaml")
			b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
			app, _ := startApp(t)
			_, snapshot := crashAt(t, n, func() {
				prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
				app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			})
			restore(t, snapshot)
			app, _ = startApp(t)
			assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
		})
	}
}

// State under a name that no list holds, in a migrated file (a crash
// between writes of the build before this fix), is held at the next start:
// the guard reads what the frontend shows.
func TestCrash_NameKeyedStateWithoutAList(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	missing := filepath.Join(dir, "missing.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	writeStateFiles(t, `{"schemaVersion":1,"kubeconfigPaths":["`+missing+`","`+b+`"],"clusters":{"prod":{"readOnly":true}}}`, `{"schemaVersion":1,"activeNamespaces":{"prod":"payments"}}`)
	app, svc := startApp(t)
	assertHeldInEffect(t, app, svc)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
}

// The same with the name in config.json alone (the state a crash of the F1
// build left, review G1): it is held while a failed file comes before the
// name's context, and moves to that context once nothing does; the guard
// applies throughout.
func TestCrash_NameKeyedStateInTheConfigAlone(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		t.Run(fmt.Sprint("blocked: ", blocked), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
			b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
			paths := `"` + b + `"`
			if blocked {
				paths = `"` + filepath.Join(dir, "missing.yaml") + `",` + paths
			}
			writeStateFiles(t, `{"schemaVersion":1,"kubeconfigPaths":[`+paths+`],"clusters":{"prod":{"readOnly":true}}}`, `{"schemaVersion":1}`)
			app, _ := startApp(t)
			id := idFrom(t, app.clusterMgr, "prod", b)
			cs := NewConfigService(app.ctx, app.config)
			cs.SetAppService(app)
			testza.AssertTrue(t, cs.GetResolvedPrefs(id).ReadOnly, "the guard")
			snap, err := cs.GetConfig()
			testza.AssertNoError(t, err)
			if blocked {
				testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
				testza.AssertTrue(t, *snap.Clusters["prod"].ReadOnly, "what the frontend shows")
				return
			}
			testza.AssertLen(t, app.config.HeldNames(), 0)
			testza.AssertNil(t, snap.Clusters["prod"])
			testza.AssertTrue(t, *snap.Clusters[id].ReadOnly, "moved to the context")
		})
	}
}

// Beside a config.json of a newer version, which this build never changes,
// nothing can be held: state under a name in session.json is left as it is,
// and no load claims to hold it.
func TestReconcile_NewerConfigHoldsNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	writeStateFiles(t, `{"schemaVersion":99,"kubeconfigPaths":["`+b+`"]}`, `{"schemaVersion":1,"activeNamespaces":{"prod":"payments"}}`)
	var logs bytes.Buffer
	var mu sync.Mutex
	ctx, cancel := context.WithCancel(slox.Into(context.Background(), slog.New(slog.NewTextHandler(lockedWriter{&mu, &logs}, nil))))
	t.Cleanup(cancel)
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	mgr := cluster.NewManager(func(string, any) {}, cfg, ctx)
	app := &AppService{clusterMgr: mgr, config: cfg, session: sessiontest.Load(t), ctx: ctx}
	app.wireContextState([]string{b})
	mgr.ReloadKubeconfigs([]string{b})

	testza.AssertLen(t, app.heldNames(), 0)
	app.session.Read(func(s *session.Session) { testza.AssertEqual(t, "payments", s.ActiveNamespaces["prod"]) })
	mu.Lock()
	defer mu.Unlock()
	testza.AssertFalse(t, strings.Contains(logs.String(), "holding it"), logs.String())
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// config.json that cannot be written at the first start, beside a writable
// session.json: the session waits for the config, and nothing is stranded
// (review F2).
func TestF2_ConfigBlockedAtTheFirstStart(t *testing.T) {
	for _, laterLoads := range []bool{false, true} {
		t.Run(fmt.Sprint("missing file loads by the next start: ", laterLoads), func(t *testing.T) {
			dir := heldState(t, "a.yaml", "b.yaml")
			a := filepath.Join(dir, "a.yaml")
			b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
			cfgDir := filepath.Join(xdg.ConfigHome, "klados")
			testza.AssertNoError(t, os.Chmod(cfgDir, 0o500))
			t.Cleanup(func() { _ = os.Chmod(cfgDir, 0o755) })
			app, svc := startApp(t)
			assertHeldInEffect(t, app, svc)
			app.session.Read(func(s *session.Session) { testza.AssertEqual(t, 0, s.SchemaVersion, "the session waits") })
			testza.AssertNoError(t, os.Chmod(cfgDir, 0o755))

			if laterLoads {
				prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
			}
			app, svc = startApp(t)
			if laterLoads {
				assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
				return
			}
			assertHeldInEffect(t, app, svc)
			prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
			app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
		})
	}
}

// config.json restored from its backup, or replaced by an older migrated
// copy, beside a newer session.json: the state reconciles (review F2).
func TestF2_ConfigRestoredOrOlder(t *testing.T) {
	cfgPath := func() string { return stateFiles()[0] }
	t.Run("restored from .bak while held", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		a := filepath.Join(dir, "a.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		startApp(t)
		bak, err := os.ReadFile(cfgPath() + ".bak")
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.WriteFile(cfgPath(), bak, 0o600))
		app, svc := startApp(t)
		assertHeldInEffect(t, app, svc)
		prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
	})
	t.Run("restored from .bak after the release", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		a := filepath.Join(dir, "a.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		app, _ := startApp(t)
		prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		bak, err := os.ReadFile(cfgPath() + ".bak")
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.WriteFile(cfgPath(), bak, 0o600))
		app, _ = startApp(t)
		assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
	})
	t.Run("an older migrated copy", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		a := filepath.Join(dir, "a.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		app, _ := startApp(t)
		older, err := os.ReadFile(cfgPath())
		testza.AssertNoError(t, err)
		prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		testza.AssertNoError(t, os.WriteFile(cfgPath(), older, 0o600))
		app, _ = startApp(t)
		assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
	})
}

// A write for the context a held name means (by its id, whose state key is
// the name during the hold) that comes while the hold ends waits until the
// held set follows the moved state, and lands under the id; the port-forward
// manager's saves too (review Q01, Q02, Q14). The write starts between the
// release and the refresh of the held set; without the state lock it would
// land under the name and be lost.
func TestHold_WriteDuringTheReleaseWaits(t *testing.T) {
	cases := map[string]func(app *AppService, svc *ClusterService, id string) error{
		"namespace": func(_ *AppService, svc *ClusterService, id string) error { return svc.SwitchNamespace(id, "orders") },
		"forward": func(app *AppService, _ *ClusterService, id string) error {
			return newPortForwards(app).SaveForward(id, config.SavedPortForward{ID: "pf-a", Namespace: "db", Resource: "svc", TargetKind: "Service", TargetName: "pg", LocalPort: 5432, RemotePort: 5432, Enabled: false})
		},
	}
	for name, write := range cases {
		t.Run(name, func(t *testing.T) {
			dir := heldState(t, "a.yaml", "b.yaml")
			a := filepath.Join(dir, "a.yaml")
			b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
			app, svc := startApp(t)
			bID := idFrom(t, app.clusterMgr, "prod", b)
			testza.AssertEqual(t, "prod", app.clusterMgr.StateKey(bID), "held")
			done := make(chan error, 1)
			app.afterRelease = func() {
				go func() { done <- write(app, svc, bID) }()
				select {
				case err := <-done:
					done <- err
				case <-time.After(200 * time.Millisecond):
				}
			}
			prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
			app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			testza.AssertNoError(t, <-done)
			aID := idFrom(t, app.clusterMgr, "prod", a)
			app.config.Read(func(c *config.Config) {
				testza.AssertNil(t, c.PortForwards["prod"], "nothing stranded under the name")
				testza.AssertTrue(t, c.PortForwards[aID][0].Enabled, "the held forward moved to a.yaml's prod")
				if name == "forward" {
					testza.AssertFalse(t, c.PortForwards[bID][0].Enabled, "the write landed under b.yaml's prod's id")
				}
			})
			app.session.Read(func(s *session.Session) {
				_, stranded := s.ActiveNamespaces["prod"]
				testza.AssertFalse(t, stranded)
				testza.AssertEqual(t, "payments", s.ActiveNamespaces[aID])
				if name == "namespace" {
					testza.AssertEqual(t, "orders", s.ActiveNamespaces[bID])
				}
			})
		})
	}
}

func newPortForwards(app *AppService) *portforward.Manager {
	return portforward.NewManager(app.clusterMgr, app.config, func(string, any) {}, app.ctx)
}

// config.json that cannot be written when a hold would end: nothing moves,
// in memory or on disk, the session included; the hold ends once it can
// (review F2: the session never releases ahead of the config).
func TestF2_ConfigBlockedAtTheRelease(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	a := filepath.Join(dir, "a.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	cfgDir := filepath.Join(xdg.ConfigHome, "klados")
	testza.AssertNoError(t, os.Chmod(cfgDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(cfgDir, 0o755) })
	prodFile(t, dir, "a.yaml", "https://a.invalid:6443")
	app.clusterMgr.ReloadKubeconfigs([]string{a, b})
	testza.AssertEqual(t, []string{"prod"}, app.heldNames())
	data, err := os.ReadFile(stateFiles()[1])
	testza.AssertNoError(t, err)
	testza.AssertContains(t, string(data), `"prod": "payments"`, "session.json kept it under the name")

	testza.AssertNoError(t, os.Chmod(cfgDir, 0o755))
	app.clusterMgr.ReloadKubeconfigs([]string{a, b})
	assertMoved(t, app, idFrom(t, app.clusterMgr, "prod", a))
	_ = svc
}
