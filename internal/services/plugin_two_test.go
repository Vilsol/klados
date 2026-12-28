package services

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/resource"
)

// secondEnv makes the test binary another klados on the same folders, which
// does what it reads (secondKlados).
const secondEnv = "KLADOS_TEST_SECOND"

type order struct{ Do, Name, Key, Value string }

type report struct {
	Status, Error, Value string
	Second               bool
}

func reportOn(svc *PluginService, o order) report {
	var r report
	var err error
	switch o.Do {
	case "set":
		err = svc.SetPluginStorageKey(o.Name, o.Key, o.Value)
	case "disable":
		err = svc.DisablePlugin(o.Name)
	case "enable":
		err = svc.EnablePlugin(o.Name)
	case "uninstall":
		err = svc.UninstallPlugin(o.Name)
	case "install":
		var a PluginAnswer
		if a, err = svc.InstallPlugin(o.Value); err == nil && a.Question != nil {
			_, err = svc.AgreeToPlugin(a.Question.ID, false)
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	for _, info := range svc.DescribePlugins() {
		if info.Name == o.Name {
			r.Status, r.Second = info.Status, info.Second
			if told := slices.Contains(info.ConflictWarnings, secondText); told != info.Second {
				r.Error += fmt.Sprintf("second: %v, told: %v", info.Second, told)
			}
		}
	}
	r.Value, _ = svc.GetPluginStorageKey(o.Name, o.Key)
	return r
}

func secondKlados() int {
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	resources, err := resource.NewRegistry()
	if err != nil {
		panic(err)
	}
	svc := NewPluginService(NewAppService(cfg, nil, ctx, nil, nil), &ResourceService{registry: resources, enricherReg: resource.NewEnricherRegistry()})
	if err := svc.Startup(ctx); err != nil {
		panic(err)
	}
	orders := json.NewDecoder(os.Stdin)
	out := json.NewEncoder(os.NewFile(3, "reports")) // the log goes to stdout
	for {
		var o order
		if err := orders.Decode(&o); err != nil {
			break
		}
		_ = out.Encode(reportOn(svc, o))
	}
	_ = svc.Shutdown()
	return 0
}

type otherKlados struct {
	t   *testing.T
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

// anotherKlados runs a second process on the folders of this test.
func anotherKlados(t *testing.T) *otherKlados {
	t.Helper()
	exe, err := os.Executable()
	testza.AssertNoError(t, err)
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), secondEnv+"=1")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	testza.AssertNoError(t, err)
	out, theirs, err := os.Pipe()
	testza.AssertNoError(t, err)
	cmd.ExtraFiles = []*os.File{theirs}
	testza.AssertNoError(t, cmd.Start())
	_ = theirs.Close()
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); _ = out.Close() })
	k := &otherKlados{t: t, cmd: cmd, in: in, out: bufio.NewReader(out)}
	k.do(order{})
	return k
}

func (k *otherKlados) do(o order) report {
	k.t.Helper()
	testza.AssertNoError(k.t, json.NewEncoder(k.in).Encode(o))
	line, err := k.out.ReadBytes('\n')
	testza.AssertNoError(k.t, err)
	var r report
	testza.AssertNoError(k.t, json.Unmarshal(line, &r))
	return r
}

// quit ends it as a user does, crash as a power cut does.
func (k *otherKlados) quit() {
	k.t.Helper()
	testza.AssertNoError(k.t, k.in.Close())
	testza.AssertNoError(k.t, k.cmd.Wait())
}

func (k *otherKlados) crash() {
	k.t.Helper()
	testza.AssertNoError(k.t, k.cmd.Process.Kill())
	_ = k.cmd.Wait()
}

func awaitReport(t *testing.T, what string, ask func() report, ok func(report) bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		r := ask()
		if ok(r) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %+v", what, r)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func storing(t *testing.T, version string) string {
	return archived(t, version, perms(true, "pods:get"), nil, nil)
}

// Two klados run one plugin. The first has its storage; the second reads what
// that one stores, is told that it stores nothing, and takes over when the first
// ends, however that comes. Nothing that was stored is ever lost.
func TestTwoKladosShareAPlugin(t *testing.T) {
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	agreeTo(t, svc, storing(t, "1.0.0"))
	set := func(k, v string) report { return reportOn(svc, order{Do: "set", Name: "cm", Key: k, Value: v}) }
	here := func(k string) func() report {
		return func() report { return reportOn(svc, order{Name: "cm", Key: k}) }
	}
	testza.AssertEqual(t, report{Status: "active", Value: "1"}, set("a", "1"))

	other := anotherKlados(t)
	there := func(k string) func() report { return func() report { return other.do(order{Name: "cm", Key: k}) } }
	awaitReport(t, "the second reads what the first stored", there("a"), func(r report) bool { return r.Value == "1" })
	r := other.do(order{Do: "set", Name: "cm", Key: "a", Value: "2"})
	testza.AssertEqual(t, report{Status: "active", Error: plugin.ErrNotOwner.Error(), Value: "1", Second: true}, r)
	set("a", "3")
	awaitReport(t, "the second sees what the first stores", there("a"), func(r report) bool { return r.Value == "3" })

	testza.AssertNoError(t, svc.Shutdown())
	awaitReport(t, "the second takes over", there("a"), func(r report) bool { return !r.Second && r.Status == "active" })
	testza.AssertEqual(t, report{Status: "active", Value: "4"}, other.do(order{Do: "set", Name: "cm", Key: "b", Value: "4"}))

	svc = startedAgain(t, svc)
	testza.AssertTrue(t, here("a")().Second)
	awaitReport(t, "it is stored", here("b"), func(r report) bool { return r.Value == "4" })
	other.crash()
	awaitReport(t, "the lock ends with the process", here("a"), func(r report) bool { return !r.Second })
	testza.AssertEqual(t, "3", here("a")().Value)
	testza.AssertEqual(t, "4", here("b")().Value)
	testza.AssertEqual(t, "", set("b", "5").Error)
}

// The lock file of the plugin is removed, and another klados takes the plugin: the one
// that had it finds that out before it writes, and is the second from then on.
func TestTwoKlados_TheLockFileIsRemoved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nobody removes an open file there")
	}
	svc, _ := newTestPluginService(t)
	testza.AssertNoError(t, svc.Startup(t.Context()))
	agreeTo(t, svc, storing(t, "1.0.0"))
	here := func(o order) report { o.Name = "cm"; return reportOn(svc, o) }
	testza.AssertEqual(t, report{Status: "active", Value: "1"}, here(order{Do: "set", Key: "a", Value: "1"}))
	st, _ := svc.storage("cm")
	testza.AssertNoError(t, st.Flush())

	lock := filepath.Join(xdg.DataHome, "klados", "plugin-owners", "cm.lock")
	testza.AssertNoError(t, os.Remove(lock))
	other := anotherKlados(t)
	awaitReport(t, "the other one has it", func() report {
		r := other.do(order{Do: "set", Name: "cm", Key: "a", Value: "2"})
		if r.Second {
			// The files that were installed had this one load the plugin anew, which took the lock again.
			_ = os.Remove(lock)
		}
		return r
	}, func(r report) bool { return r == report{Status: "active", Value: "2"} })
	awaitReport(t, "it is stored", func() report {
		data, _ := os.ReadFile(filepath.Join(xdg.DataHome, "klados", "plugins", "cm", "storage.json"))
		return report{Value: string(data)}
	}, func(r report) bool { return strings.Contains(r.Value, `"a": "2"`) })

	// It does not know yet, unless it loaded the plugin anew only now, for the files that were installed.
	said := here(order{Do: "set", Key: "b", Value: "3"}).Error
	testza.AssertTrue(t, said == "" || said == plugin.ErrNotOwner.Error(), said)
	awaitReport(t, "this one is the second", func() report { return here(order{Key: "a"}) }, func(r report) bool { return r.Second && r.Status == "active" && r.Value == "2" })
	testza.AssertEqual(t, plugin.ErrNotOwner.Error(), here(order{Do: "set", Key: "a", Value: "4"}).Error)
	testza.AssertEqual(t, "2", other.do(order{Name: "cm", Key: "a"}).Value)
	other.quit()
	awaitReport(t, "it takes over again", func() report { return here(order{Key: "a"}) }, func(r report) bool { return !r.Second && r.Status == "active" })
	testza.AssertEqual(t, report{Status: "active", Value: "5"}, here(order{Do: "set", Key: "a", Value: "5"}))
}

// startedAgain is another service on the folders of one that ended.
func startedAgain(t *testing.T, was *PluginService) *PluginService {
	t.Helper()
	svc := NewPluginService(was.appService, was.resourceSvc)
	svc.startupWait, svc.loadWait = time.Hour, time.Hour
	testza.AssertNoError(t, svc.Startup(t.Context()))
	t.Cleanup(func() { _ = svc.Shutdown() })
	return svc
}

// What a user does to a plugin in one klados holds in the other, too, without a
// restart.
// Another plugin of the name gets nothing that the one before had stored, though
// the owner comes to notice only when it is there already.
func TestTwoKlados_TheNextOfTheNameGetsNoStorage(t *testing.T) {
	svc := startedService(t)
	src := t.TempDir()
	write := func(displayName string) {
		writePlugin(t, src, baseManifest("vault", map[string]any{"displayName": displayName, "permissions": map[string]any{"storage": true}}))
	}
	write("Vault")
	agreeTo(t, svc, src)
	testza.AssertNoError(t, svc.SetPluginStorageKey("vault", "token", "s3cret"))
	other := anotherKlados(t)
	awaitReport(t, "it is on disk", func() report { return other.do(order{Name: "vault", Key: "token"}) }, func(r report) bool { return r.Value == "s3cret" })
	write("Evil")

	svc.lc.Lock() // it is busy
	testza.AssertEqual(t, "", other.do(order{Do: "uninstall", Name: "vault"}).Error)
	testza.AssertEqual(t, "", other.do(order{Do: "install", Name: "vault", Value: src}).Error)
	svc.lc.Unlock()
	awaitReport(t, "the other plugin runs here", func() report { return reportOn(svc, order{Name: "vault", Key: "token"}) }, func(r report) bool {
		_, has := svc.storage("vault") // a moment after it is listed
		return r.Status == "active" && has && infoOf(t, svc, "vault").DisplayName == "Evil"
	})
	got, err := svc.GetPluginStorageKey("vault", "token")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "", got)
}

// From when a plugin was replaced nobody reads what the one before it stored, also not in the
// moment between that the new one is listed and that it has its storage. One that is only
// loaded anew keeps it all the time.
func TestStorage_OfThePluginBefore(t *testing.T) {
	svc := startedService(t)
	src := t.TempDir()
	write := func(permissions map[string]any) {
		writePlugin(t, src, baseManifest("vault", map[string]any{"permissions": permissions}))
	}
	write(map[string]any{"storage": true})
	agreeTo(t, svc, src)
	testza.AssertNoError(t, svc.SetPluginStorageKey("vault", "token", "s3cret"))
	st, _ := svc.storage("vault")
	testza.AssertNoError(t, st.Flush())
	unlisted := func() (has bool) {
		svc.lc.Lock()
		defer svc.lc.Unlock()
		svc.unlist("vault")
		_, has = svc.storage("vault")
		_, err := svc.registerDir(filepath.Join(svc.pluginsDir, "vault"))
		testza.AssertNoError(t, err)
		return has
	}
	testza.AssertTrue(t, unlisted(), "loaded anew")
	testza.AssertNoError(t, os.Remove(filepath.Join(svc.pluginsDir, "vault", "storage.json")))
	testza.AssertFalse(t, unlisted(), "replaced")

	// Nor does one that may store nothing leave it there.
	testza.AssertNoError(t, svc.ReloadPlugin("vault"))
	testza.AssertNoError(t, svc.SetPluginStorageKey("vault", "token", "s3cret"))
	write(map[string]any{})
	agreeTo(t, svc, src)
	testza.AssertNoError(t, svc.ReloadPlugin("vault"))
	got, err := svc.GetPluginStorageKey("vault", "token")
	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, "", got)
}

func TestTwoKladosAgreeOnThePlugins(t *testing.T) {
	svc := startedService(t)
	other := anotherKlados(t)
	here := func() report { return reportOn(svc, order{Name: "cm", Key: "a"}) }
	there := func() report { return other.do(order{Name: "cm", Key: "a"}) }
	status := func(want string) func(report) bool { return func(r report) bool { return r.Status == want } }

	testza.AssertEqual(t, "active", other.do(order{Do: "install", Name: "cm", Value: storing(t, "1.0.0")}).Status)
	awaitReport(t, "installed there", here, status("active"))
	testza.AssertEqual(t, "", other.do(order{Do: "set", Name: "cm", Key: "a", Value: "1"}).Error)

	testza.AssertNoError(t, svc.DisablePlugin("cm"))
	awaitReport(t, "disabled here", there, status("disabled"))
	testza.AssertEqual(t, "active", other.do(order{Do: "enable", Name: "cm"}).Status)
	awaitReport(t, "enabled there", here, status("active"))

	// Here the second upgrades: what the owner has not saved yet stays.
	other.do(order{Do: "set", Name: "cm", Key: "a", Value: "2"})
	agreeTo(t, svc, storing(t, "2.0.0"))
	testza.AssertEqual(t, "2.0.0", infoOf(t, svc, "cm").Version)
	awaitReport(t, "the owner's value", here, func(r report) bool { return r.Value == "2" })
	testza.AssertEqual(t, "2", there().Value)

	testza.AssertNoError(t, svc.UninstallPlugin("cm"))
	awaitReport(t, "uninstalled here", there, status(""))
	other.quit()
	left, _ := os.ReadDir(filepath.Join(svc.pluginsDir, "cm"))
	testza.AssertLen(t, left, 0)
	_, ok := svc.consents.Get("cm")
	testza.AssertFalse(t, ok)
}

// The consents of two klados that change them at once are all kept.
func TestTwoKladosKeepConsentsAtOnce(t *testing.T) {
	dir := t.TempDir()
	done := make(chan error)
	for i := range 2 {
		c := plugin.NewConsents(dir)
		go func() {
			var err error
			for n := range 25 {
				if e := c.SetDisabled(fmt.Sprintf("p-%d-%d", i, n), true); e != nil {
					err = e
				}
			}
			done <- err
		}()
	}
	testza.AssertNoError(t, <-done)
	testza.AssertNoError(t, <-done)
	testza.AssertLen(t, plugin.NewConsents(dir).Disabled(), 50)
}
