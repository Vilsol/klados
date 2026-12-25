package services

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/statefile"
	"github.com/Vilsol/klados/internal/testenv"
)

// firstEnv makes the test binary the klados that has the settings of the test's
// folders, until it is killed. Each line it gets is a theme to set.
const firstEnv = "KLADOS_TEST_FIRST"

func firstKlados() int {
	ctx := context.Background()
	cfg, sess, release, err := LoadState(ctx)
	if err != nil || cfg.Second() {
		panic(fmt.Sprint("not the first: ", err))
	}
	defer release()
	app := NewAppService(cfg, sess, ctx, nil, nil)
	app.DisablePortForwarding()
	if err := app.Startup(ctx); err != nil {
		panic(err)
	}
	out := os.NewFile(3, "answers") // the log goes to stdout
	for in := bufio.NewScanner(os.Stdin); ; {
		_, _ = fmt.Fprintln(out, "ready")
		if !in.Scan() {
			return 0
		}
		if err := cfg.Update(func(c *config.Config) { c.Theme = in.Text() }); err != nil {
			panic(err)
		}
	}
}

// startFirst returns how to have it save a theme, and how to kill it.
func startFirst(t *testing.T) (save func(theme string), kill func()) {
	t.Helper()
	exe, err := os.Executable()
	testza.AssertNoError(t, err)
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), firstEnv+"=1")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	testza.AssertNoError(t, err)
	out, theirs, err := os.Pipe()
	testza.AssertNoError(t, err)
	cmd.ExtraFiles = []*os.File{theirs}
	testza.AssertNoError(t, cmd.Start())
	_ = theirs.Close()
	kill = func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	t.Cleanup(func() { kill(); _ = out.Close() })
	answers := bufio.NewReader(out)
	ready := func() {
		t.Helper()
		_, err := answers.ReadString('\n')
		testza.AssertNoError(t, err)
	}
	ready()
	return func(theme string) {
		t.Helper()
		_, err := io.WriteString(in, theme+"\n")
		testza.AssertNoError(t, err)
		ready()
	}, kill
}

// stateFolders are folders of its own with these two files and a kubeconfig that
// has one context, prod.
func stateFolders(t *testing.T, cfg, sess func(id string) string) (id string) {
	t.Helper()
	t.Cleanup(xdg.Reload)
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, dir)
	}
	xdg.Reload()
	file := writeFile(t, dir, "kube.yaml", multiContextKubeconfig("https://prod.invalid:6443", "prod"))
	t.Setenv("KUBECONFIG", file)
	app, _ := startApp(t)
	id = idFrom(t, app.clusterMgr, "prod", file)
	testza.AssertNoError(t, app.session.Close())
	writeStateFiles(t, cfg(id), sess(id))
	poll := statePoll
	statePoll = 5 * time.Millisecond
	t.Cleanup(func() { statePoll = poll })
	return id
}

// ownState has the lock files of another klados.
func ownState() (*statefile.Owner, error) {
	return statefile.Own(config.LockFile(), session.LockFile())
}

func bare(string) string { return `{"schemaVersion":1,"theme":"dark"}` }

// startState is another klados on the folders, in this process.
func startState(t *testing.T) *AppService {
	t.Helper()
	cfg, sess, release, err := LoadState(t.Context())
	testza.AssertNoError(t, err)
	app := NewAppService(cfg, sess, t.Context(), nil, nil)
	testza.AssertNoError(t, app.Startup(t.Context()))
	t.Cleanup(func() { _ = app.Shutdown(); release() })
	return app
}

func onFile(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.LoadDetached()
	testza.AssertNoError(t, err)
	return c
}

func theme(c *config.Config) (theme string) {
	c.Read(func(c *config.Config) { theme = c.Theme })
	return theme
}

// Two klados on the same folders, the first one a process that is killed: the second
// one saves nothing, starts none of the saved port-forwards and shows what the first
// one saves; then it takes over, and nothing of either is lost.
func TestSecondKlados_FollowsAndTakesOver(t *testing.T) {
	id := stateFolders(t, func(id string) string {
		return `{"schemaVersion":1,"theme":"dark","portForwards":{"` + id + `":[{"id":"pf","namespace":"ns","resource":"web","targetKind":"selector","targetName":"web","targetGVR":"core.v1.services","localPort":0,"remotePort":80,"enabled":true}]}}`
	}, bare)
	save, kill := startFirst(t)
	app := startState(t)
	testza.AssertTrue(t, app.Second())
	testza.AssertNoError(t, app.clusterMgr.Connect(t.Context(), id))
	testza.AssertLen(t, app.portForwardManager.ListForwards(id), 0, "they are the first one's to run")
	testza.AssertLen(t, app.portForwardManager.ListSavedForwards(id), 1)

	testza.AssertNoError(t, app.SetReadOnly(t.Context(), true))
	app.session.Update(func(s *session.Session) { s.SidebarWidth = 222 })
	testza.AssertNoError(t, app.session.Save())
	testza.AssertFalse(t, onFile(t).ReadOnly, "none of it is saved")

	save("light")
	testenv.Eventually(t, "the second to show what the first saved", func() bool { return theme(app.config) == "light" })
	testza.AssertTrue(t, app.ReadOnly(id), "what was set here holds")
	testza.AssertTrue(t, app.Second())
	testza.AssertLen(t, app.portForwardManager.ListForwards(id), 0)

	kill()
	testenv.Eventually(t, "the second to take over", func() bool { return !app.Second() })
	file := onFile(t)
	testza.AssertEqual(t, "light", theme(file))
	testza.AssertTrue(t, file.ReadOnly)
	testza.AssertTrue(t, file.PortForwards[id][0].Enabled, "saved as on, as the first one had it")
	testenv.Eventually(t, "the saved forward to be kept up here now", func() bool { return len(app.portForwardManager.ListForwards(id)) == 1 })
	sess, err := session.LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 222, sess.SidebarWidth)

	third := startState(t)
	testza.AssertTrue(t, third.Second(), "now that one has the settings")
	testza.AssertNoError(t, app.Shutdown())
	app.config.Owner().Release()
	testenv.Eventually(t, "the third to take over", func() bool { return !third.Second() })
}

// A cleaner removes the lock files of the klados that has the settings, so that the
// next one has them, too: what either changes is there in the end.
func TestLostState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	removeLocks := func() {
		t.Helper()
		testza.AssertNoError(t, os.Remove(config.LockFile()))
		testza.AssertNoError(t, os.Remove(session.LockFile()))
	}
	// Either file may be the first that is saved: session.json is, by itself, soon
	// after the start.
	for _, first := range []string{"config.json", "session.json"} {
		t.Run(first, func(t *testing.T) {
			lostState(t, removeLocks, first == "session.json")
		})
	}
}

func lostState(t *testing.T, removeLocks func(), sessionFirst bool) {
	stateFolders(t, bare, bare)
	app := startState(t)
	testza.AssertFalse(t, app.Second())
	var save func(string)
	var kill func()
	app.config.Read(func(*config.Config) { // or a save makes new locks before the other one comes
		app.session.Read(func(*session.Session) {
			removeLocks()
			save, kill = startFirst(t)
		})
	})
	if sessionFirst {
		testza.AssertNoError(t, app.session.Save())
		testenv.Eventually(t, "the config to follow", app.Second)
	}
	save("light")

	testza.AssertNoError(t, app.SetReadOnly(t.Context(), true))
	testza.AssertTrue(t, app.Second())
	testenv.Eventually(t, "what the other saved", func() bool { return theme(app.config) == "light" })
	testza.AssertFalse(t, onFile(t).ReadOnly, "the other one has the settings")
	app.session.Update(func(s *session.Session) { s.SidebarWidth = 222 })
	save("system")
	testenv.Eventually(t, "what the other saved", func() bool { return theme(app.config) == "system" })

	kill()
	testenv.Eventually(t, "it to have the settings again", func() bool { return !app.Second() })
	file := onFile(t)
	testza.AssertEqual(t, "system", theme(file))
	testza.AssertTrue(t, file.ReadOnly)

	removeLocks()
	testza.AssertNoError(t, app.config.Update(func(c *config.Config) { c.Theme = "dark" }))
	testza.AssertFalse(t, app.Second(), "nobody else took them")
	testza.AssertEqual(t, "dark", theme(onFile(t)))
	testza.AssertNoError(t, app.Shutdown())
	sess, err := session.LoadSecond()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 222, sess.SidebarWidth)
}

// A second klados writes no kubeconfig that would be in no list once it ends.
func TestSecondKlados_ImportsNothingNew(t *testing.T) {
	stateFolders(t, bare, bare)
	imports := filepath.Join(filepath.Dir(config.LockFile()), "kubeconfigs")
	files := func() (names []string) {
		t.Helper()
		all, err := filepath.Glob(filepath.Join(imports, "*"))
		testza.AssertNoError(t, err)
		for _, path := range all {
			names = append(names, filepath.Base(path))
		}
		return names
	}
	first := startState(t)
	_, err := NewClusterService(first, first.session).ImportKubeconfigContent(multiContextKubeconfig("https://one.invalid", "one"))
	testza.AssertNoError(t, err)
	had := files()
	testza.AssertLen(t, had, 1)

	second := startState(t)
	clusters := NewClusterService(second, second.session)
	_, err = clusters.ImportKubeconfigContent(multiContextKubeconfig("https://two.invalid", "two"))
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "another klados")
	testza.AssertEqual(t, had, files())
	fresh := strings.Replace(multiContextKubeconfig("https://one.invalid", "one"), "token: ", "token: new-", 1)
	_, err = clusters.ImportKubeconfigContent(fresh)
	testza.AssertNoError(t, err, "the first one lists this file")
	testza.AssertEqual(t, had, files())
	kept, err := os.ReadFile(filepath.Join(imports, had[0]))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, fresh, string(kept))

	testza.AssertNoError(t, first.Shutdown())
	first.config.Owner().Release()
	testenv.Eventually(t, "the second to take over", func() bool { return !second.Second() })
	_, err = clusters.ImportKubeconfigContent(multiContextKubeconfig("https://two.invalid", "two"))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, files(), 2)
	testza.AssertLen(t, onFile(t).KubeconfigPaths, 2)
}

// A lock that cannot be is no other klados: the settings are saved as ever.
func TestLoadState_WithoutLocks(t *testing.T) {
	stateFolders(t, bare, bare)
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(config.LockFile(), "x"), 0o700))
	for range 2 {
		app := startState(t)
		testza.AssertFalse(t, app.Second())
		next := map[string]string{"dark": "light", "light": "dark"}[theme(app.config)]
		testza.AssertNoError(t, app.config.Update(func(c *config.Config) { c.Theme = next }))
		testza.AssertEqual(t, next, theme(onFile(t)))
	}
}

// klados goes on to follow config.json after a mistake in taking it in, with no lock left.
func TestFollowConfig_GoesOnAfterAPanic(t *testing.T) {
	caught.Expect(t)
	stateFolders(t, bare, bare)
	app := startState(t)
	_ = app.Shutdown()
	var times atomic.Int32
	app.FollowConfig(func() (bool, error) {
		if times.Add(1) == 1 {
			panic("on purpose")
		}
		return false, nil
	})
	testenv.Eventually(t, "it to look again", func() bool { return times.Load() > 2 })
}
