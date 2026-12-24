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
func crashAt(t *testing.T, n int, run func()) (int, map[string][]byte) {
	t.Helper()
	// The debounced save of the session may be in the hook while run returns.
	var mu sync.Mutex
	var writes int
	var snapshot map[string][]byte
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
	mu.Lock()
	defer mu.Unlock()
	return writes, snapshot
}

// restore puts the state files back as snapshot recorded them. A run that
// made fewer writes than the counting run has no such crash to replay: the
// session's debounced save is a write of its own only in a run that takes
// longer than the debounce.
func restore(t *testing.T, snapshot map[string][]byte) {
	t.Helper()
	if snapshot == nil {
		t.Skip("this run did not reach that write")
	}
	for _, p := range stateFiles() {
		if data, ok := snapshot[p]; ok {
			testza.AssertNoError(t, os.WriteFile(p, data, 0o600))
		} else {
			_ = os.Remove(p)
		}
	}
}

// assertHeldParked checks, after a restart, that prod's state is parked and
// whole (nothing lost: its settings and the session's namespace), and that
// it guards b while held.
func assertHeldParked(t *testing.T, app *AppService, svc *ClusterService, b string) {
	t.Helper()
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	testza.AssertTrue(t, app.ReadOnly(idFrom(t, app.clusterMgr, "prod", b)), "the guard")
	noNameKeys(t, app, "prod")
	parked := svc.ListKubeconfigIssues().Parked
	testza.AssertLen(t, parked, 1)
	testza.AssertContains(t, parked[0].Settings.Settings, "readOnly")
	testza.AssertTrue(t, parked[0].Session.Namespace)
}

// A crash before any write of the first start, or of the end of a hold,
// leaves files that the next start completes: the state is parked and
// whole, and merges into the right context when the hold ends.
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
			writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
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
			assertHeldParked(t, app, svc, b)
			writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
			app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			assertMerged(t, app, idFrom(t, app.clusterMgr, "prod", b))
		})
	}
	for n := 1; n <= release; n++ {
		t.Run(fmt.Sprint("release, crash before write ", n), func(t *testing.T) {
			dir := heldState(t, "a.yaml", "b.yaml")
			a := filepath.Join(dir, "a.yaml")
			b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
			app, _ := startApp(t)
			_, snapshot := crashAt(t, n, func() {
				writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
				app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			})
			restore(t, snapshot)
			app, _ = startApp(t)
			assertMerged(t, app, idFrom(t, app.clusterMgr, "prod", b))
		})
	}
}

// State under a name in a migrated file (a crash of an earlier build, an
// older build's write) is parked and held at the next start.
func TestCrash_NameKeyedStateWithoutAList(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", writeFile(t, dir, "unrelated.yaml", multiContextKubeconfig("https://u.invalid:6443", "unrelated")))
	missing := filepath.Join(dir, "missing.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	writeStateFiles(t, `{"schemaVersion":1,"kubeconfigPaths":["`+missing+`","`+b+`"],"clusters":{"prod":{"readOnly":true}}}`, `{"schemaVersion":1,"activeNamespaces":{"prod":"payments"}}`)
	app, svc := startApp(t)
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	testza.AssertTrue(t, app.ReadOnly(idFrom(t, app.clusterMgr, "prod", b)))
	noNameKeys(t, app, "prod")
	parked := svc.ListKubeconfigIssues().Parked
	testza.AssertLen(t, parked, 1)
	testza.AssertTrue(t, parked[0].Session.Namespace)
}

// The same with the name in config.json alone (review G1): it is held while
// a failed file comes before the name's context, and merges into that
// context once nothing does; the guard applies throughout.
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
			testza.AssertNil(t, snap.Clusters["prod"])
			testza.AssertEqual(t, blocked, cs.GetResolvedPrefs(id).HeldReadOnly)
			if blocked {
				testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
				return
			}
			testza.AssertLen(t, app.config.HeldNames(), 0)
			testza.AssertTrue(t, *snap.Clusters[id].ReadOnly, "merged into the context")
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

	testza.AssertLen(t, app.config.HeldNames(), 0)
	app.session.Read(func(s *session.Session) { testza.AssertEqual(t, "payments", s.ActiveNamespaces["prod"]) })
	mu.Lock()
	defer mu.Unlock()
	testza.AssertFalse(t, strings.Contains(logs.String(), "parked"), logs.String())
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
// session.json: both migrate, the session on disk and the config in memory,
// and nothing is stranded: at the next start the config migrates again and
// the name's state ends parked and held, or, once the missing file loads,
// moved into its context (config.json by the migration, the session's part
// merged into it by decision 4).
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
			assertHeldParked(t, app, svc, b)
			testza.AssertNoError(t, os.Chmod(cfgDir, 0o755))

			if laterLoads {
				writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
			}
			app, svc = startApp(t)
			if laterLoads {
				bID := idFrom(t, app.clusterMgr, "prod", b)
				app.config.Read(func(c *config.Config) {
					testza.AssertEqual(t, "A cluster", *c.Clusters[bID].DisplayName, "config.json migrates again, nothing blocks prod now")
					testza.AssertNil(t, c.LegacyContexts["prod"])
				})
				testza.AssertLen(t, app.parkedNames(), 0, "the session's part merges by decision 4")
				testza.AssertEqual(t, "payments", svc.GetActiveNamespace(bID))
				return
			}
			assertHeldParked(t, app, svc, b)
			writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
			app.clusterMgr.ReloadKubeconfigs([]string{a, b})
			assertMerged(t, app, idFrom(t, app.clusterMgr, "prod", b))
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
		assertHeldParked(t, app, svc, b)
		writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		assertMerged(t, app, idFrom(t, app.clusterMgr, "prod", b))
	})
	t.Run("restored from .bak after the hold ended", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		a := filepath.Join(dir, "a.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		app, _ := startApp(t)
		writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		bak, err := os.ReadFile(cfgPath() + ".bak")
		testza.AssertNoError(t, err)
		testza.AssertNoError(t, os.WriteFile(cfgPath(), bak, 0o600))
		app, _ = startApp(t)
		bID := idFrom(t, app.clusterMgr, "prod", b)
		app.config.Read(func(c *config.Config) {
			testza.AssertEqual(t, "A cluster", *c.Clusters[bID].DisplayName, "the restored file migrates as before ids")
			testza.AssertEqual(t, bID, c.StartupCluster)
		})
		testza.AssertLen(t, app.parkedNames(), 0)
		noNameKeys(t, app, "prod")
	})
	t.Run("an older migrated copy", func(t *testing.T) {
		dir := heldState(t, "a.yaml", "b.yaml")
		a := filepath.Join(dir, "a.yaml")
		b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
		app, _ := startApp(t)
		older, err := os.ReadFile(cfgPath())
		testza.AssertNoError(t, err)
		writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
		app.clusterMgr.ReloadKubeconfigs([]string{a, b})
		testza.AssertNoError(t, os.WriteFile(cfgPath(), older, 0o600))
		app, _ = startApp(t)
		assertMerged(t, app, idFrom(t, app.clusterMgr, "prod", b))
	})
}

// Writes by id race the end of a hold without a lock between them: each
// lands under its context's id, and the parked state merges into b around
// them, never under the name.
func TestHold_WritesDuringTheEndOfAHold(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	a := filepath.Join(dir, "a.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, svc := startApp(t)
	bID := idFrom(t, app.clusterMgr, "prod", b)
	pf := newPortForwards(app)
	done, written := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			testza.AssertNoError(t, svc.SwitchNamespace(bID, fmt.Sprint("ns-", i)))
			testza.AssertNoError(t, pf.SaveForward(bID, config.SavedPortForward{ID: "pf-b", Namespace: "db", Resource: "svc", TargetKind: "Service", TargetName: "pg", LocalPort: 5433, RemotePort: 5432}))
			if i == 0 {
				close(written)
			}
		}
	})
	// b has values of its own before the hold ends.
	<-written
	writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs([]string{a, b})
	time.Sleep(20 * time.Millisecond)
	close(done)
	wg.Wait()
	testza.AssertLen(t, app.parkedNames(), 0)
	app.config.Read(func(c *config.Config) {
		testza.AssertEqual(t, "A cluster", *c.Clusters[bID].DisplayName)
		testza.AssertTrue(t, *c.Clusters[bID].ReadOnly)
		var ids []string
		for _, f := range c.PortForwards[bID] {
			ids = append(ids, f.ID)
			testza.AssertFalse(t, f.Enabled)
		}
		testza.AssertEqual(t, []string{"pf-b", "pf-a"}, ids, "b's own forward and the merged one, disabled")
	})
	testza.AssertTrue(t, strings.HasPrefix(svc.GetActiveNamespace(bID), "ns-"), "b's own namespace wins")
	noNameKeys(t, app, "prod")
}

func newPortForwards(app *AppService) *portforward.Manager {
	return portforward.NewManager(app.clusterMgr, app.config, func(string, any) {}, app.ctx)
}

// config.json that cannot be written when a hold would end: the session's
// part merges and the name stays held with its settings parked, guarding b;
// the hold ends once the file can be written.
func TestF2_ConfigBlockedAtTheRelease(t *testing.T) {
	dir := heldState(t, "a.yaml", "b.yaml")
	a := filepath.Join(dir, "a.yaml")
	b := prodFile(t, dir, "b.yaml", "https://b.invalid:6443")
	app, _ := startApp(t)
	cfgDir := filepath.Join(xdg.ConfigHome, "klados")
	testza.AssertNoError(t, os.Chmod(cfgDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(cfgDir, 0o755) })
	writeFile(t, dir, "a.yaml", multiContextKubeconfig("https://a.invalid:6443", "other"))
	app.clusterMgr.ReloadKubeconfigs([]string{a, b})
	testza.AssertEqual(t, []string{"prod"}, app.config.HeldNames())
	testza.AssertTrue(t, app.ReadOnly(idFrom(t, app.clusterMgr, "prod", b)))

	testza.AssertNoError(t, os.Chmod(cfgDir, 0o755))
	app.clusterMgr.ReloadKubeconfigs([]string{a, b})
	assertMerged(t, app, idFrom(t, app.clusterMgr, "prod", b))
}
