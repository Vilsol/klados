package exec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
)

func (s *site) auto(shell string) *Shell {
	s.t.Helper()
	sh, err := s.m.Open(s.t.Context(), s.id, "ns-000", "pod-0000000", "app", shell)
	testza.AssertNoError(s.t, err)
	return sh
}

// The best shell that is there runs, with what was typed and the size from before it was
// found, and one that is known is not looked for again.
func TestAuto_TheBestThatIsThere(t *testing.T) {
	for _, tc := range []struct {
		image string
		want  string
		tried string
		again string
	}{
		{"zsh bash ash sh", "zsh", "sh", "sh"},
		{"sh bash", "bash", "sh", "sh"},
		{"ash sh", "ash", "sh", "sh"},
		{"sh", "sh", "sh", "sh"},
		{"bash ash", "bash", "sh zsh bash", "bash"},
		{"zsh", "zsh", "sh zsh", "zsh"},
	} {
		t.Run(tc.image, func(t *testing.T) {
			s := newSite(t, asItIs)
			s.Shells.Image(strings.Fields(tc.image)...)
			s.Shells.Run(func(p *podexec.Shell) int {
				size := <-p.Sizes
				typed := make([]byte, 5)
				_, _ = io.ReadFull(p.In, typed)
				fmt.Fprintf(p.Out, "%s %dx%d %s", p.Name, size.Width, size.Height, typed)
				return 3
			})
			for _, tried := range []string{tc.tried, tc.again} {
				sh := s.auto(Auto)
				sh.Resize(101, 33)
				_, err := sh.Write([]byte("early"))
				testza.AssertNoError(t, err)
				name, began := sh.Began()
				testza.AssertTrue(t, began)
				testza.AssertEqual(t, tc.want, name)
				out, err := io.ReadAll(sh)
				testza.AssertEqual(t, tc.want+" 101x33 early", string(out))
				exit, ok := errors.AsType[utilexec.CodeExitError](err)
				testza.AssertTrue(t, ok && exit.Code == 3, err)
				testza.AssertEqual(t, tried, strings.Join(s.Shells.Tried(), " "))
			}
		})
	}
}

// However the runtime says it, a container without a shell is told from all else, and
// what the runtime wrote is not shown.
func TestAuto_NoShellInTheContainer(t *testing.T) {
	for name, runtime := range podexec.Runtimes {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, asItIs)
			s.Shells.Image()
			s.Shells.Runtime(runtime)
			none := func(tried string) {
				t.Helper()
				sh := s.auto(Auto)
				_, began := sh.Began()
				testza.AssertFalse(t, began)
				out, err := io.ReadAll(sh)
				testza.AssertEqual(t, "", string(out))
				_, ok := errors.AsType[*NotFoundError](err)
				testza.AssertTrue(t, ok, err)
				testza.AssertEqual(t, "app has no shell in it (klados looked for zsh, bash, ash and sh)", err.Error())
				testza.AssertEqual(t, tried, strings.Join(s.Shells.Tried(), " "))
			}
			none("sh zsh bash ash")
			none("sh")

			// Somebody put one there.
			s.Shells.Image("sh")
			s.Shells.Run(hello)
			out, err := io.ReadAll(s.auto(Auto))
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, "hello", string(out))

			// One by its name. Where there are others there is env, which says it.
			for _, image := range [][]string{nil, {"sh"}} {
				s.Shells.Image(image...)
				_, err = io.ReadAll(s.auto("zsh"))
				testza.AssertEqual(t, "app seems not to have zsh", err.Error())
			}
		})
	}
}

// Any other failure is said as it is, and nothing else is tried.
func TestAuto_OtherFailures(t *testing.T) {
	onNode := func(text string) podexec.Runtime {
		return func(string) (string, string, int) {
			return "error executing command in container: failed to exec in container: " + text, "", 0
		}
	}
	written := func(text string, code int) podexec.Runtime {
		return func(string) (string, string, int) { return "", text, code }
	}
	for want, runtime := range map[string]podexec.Runtime{
		"cannot exec in a stopped container":                                         onNode("cannot exec in a stopped container"),
		`chdir to cwd ("/app") set in config.json failed: no such file or directory`: onNode(`OCI runtime exec failed: exec failed: unable to start container process: chdir to cwd ("/app") set in config.json failed: no such file or directory: unknown`),
		`exec: "sh": permission denied`:                                              onNode(`OCI runtime exec failed: exec failed: unable to start container process: exec: "sh": permission denied: unknown`),
		"open /proc/4711/ns/mnt: no such file or directory":                          onNode("open /proc/4711/ns/mnt: no such file or directory"),
		"cannot exec in a paused container":                                          written("OCI runtime exec failed: exec failed: cannot exec in a paused container: unknown\r\n", 126),
		"open /dev/pts/0: operation not permitted":                                   written("OCI runtime exec failed: open /dev/pts/0: operation not permitted: unknown\r\n", 126),
	} {
		t.Run(want, func(t *testing.T) {
			s := newSite(t, asItIs)
			s.Shells.Image()
			s.Shells.Runtime(runtime)
			sh := s.auto(Auto)
			_, began := sh.Began()
			testza.AssertFalse(t, began)
			out, err := io.ReadAll(sh)
			testza.AssertContains(t, string(out)+err.Error(), want)
			_, missing := errors.AsType[*NotFoundError](err)
			testza.AssertFalse(t, missing)
			testza.AssertEqual(t, []string{"sh"}, s.Shells.Tried())
		})
	}
	for name, answer := range map[string]http.HandlerFunc{
		`container not found ("app")`: says(http.StatusInternalServerError, `container not found ("app")`),
		"cannot create resource":      says(http.StatusForbidden, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"User \"dev\" cannot create resource \"pods/exec\""}`),
		"cannot be reached":           func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			s := newSite(t, func(h http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/exec") {
						asked.Add(1)
						testza.AssertEqual(t, "sh", r.URL.Query().Get("command"))
						answer(w, r)
						return
					}
					h.ServeHTTP(w, r)
				})
			})
			_, err := io.ReadAll(s.auto(Auto))
			testza.AssertContains(t, cluster.Cause(err), name)
			testza.AssertTrue(t, asked.Load() > 0)
		})
	}
}

// Of the containers of a Windows node the pod tells.
func TestAuto_Windows(t *testing.T) {
	for name, on := range map[string]string{"the os of the pod": `"os":{"name":"windows"},`, "its nodes": `"nodeSelector":{"kubernetes.io/os":"windows"},`} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, func(h http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pods/pod-0000000") {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"pod-0000000"},"spec":{`, on, `"containers":[{"name":"app"}]},"status":{"containerStatuses":[{"name":"app","image":"x","imageID":""}]}}`)
						return
					}
					h.ServeHTTP(w, r)
				})
			})
			s.Shells.Runtime(podexec.Runtimes["Windows"])
			s.Shells.Image("powershell", "cmd")
			s.Shells.Run(hello)
			for _, tried := range []string{"pwsh powershell", "powershell"} {
				sh := s.auto(Auto)
				shell, _ := sh.Began()
				testza.AssertEqual(t, "powershell", shell)
				out, err := io.ReadAll(sh)
				testza.AssertNoError(t, err)
				testza.AssertEqual(t, "hello", string(out))
				testza.AssertEqual(t, tried, strings.Join(s.Shells.Tried(), " "))
			}
			s.Shells.Image()
			_, err := io.ReadAll(s.auto(Auto))
			testza.AssertEqual(t, "app has no shell in it (klados looked for pwsh, powershell and cmd)", err.Error())
		})
	}
}

// The script does in real shells what it is to do in containers: all that this machine has.
func TestAuto_TheScriptInRealShells(t *testing.T) {
	real := map[string][]string{}
	for _, name := range append([]string{"dash", "mksh", "ksh"}, Names...) {
		if path, err := osexec.LookPath(name); err == nil {
			real[name] = []string{path}
		}
	}
	if path, err := osexec.LookPath("busybox"); err == nil {
		real["busybox sh"] = []string{path, "sh"}
	}
	t.Log(slices.Sorted(maps.Keys(real)))
	sh, err := osexec.LookPath("sh")
	testza.AssertNoError(t, err)
	for name, argv := range real {
		for _, tc := range []struct{ there, file, want, args string }{
			{"ash bash zsh", "", "zsh", "-f"}, // or it would ask about its startup files
			{"ash bash zsh", ".zshrc", "zsh", ""},
			{"bash ash", "", "bash", ""},
			{"ash", "", "ash", ""},
		} {
			dir := t.TempDir()
			for _, s := range strings.Fields(tc.there) {
				testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, s), []byte("#!"+sh+"\necho \"$TERM $$ $*\"; exit 7\n"), 0o700))
			}
			if tc.file != "" {
				testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, tc.file), nil, 0o600))
			}
			cmd := osexec.CommandContext(t.Context(), argv[0], append(argv[1:], "-c", script)...)
			// The last keeps the zshenv of NixOS from setting another PATH.
			cmd.Env = []string{"PATH=" + dir, "HOME=" + dir, "__ETC_ZSHENV_SOURCED=1"}
			// BusyBox may become its own ash, whatever there is of that name.
			cmd.Stdin = strings.NewReader("echo \"$TERM $$ $*\"; exit 7\n")
			var out strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &out
			err := cmd.Run()
			exit, ok := errors.AsType[*osexec.ExitError](err)
			testza.AssertTrue(t, ok && exit.ExitCode() == 7, "%s: %v", name, err)
			// It is the process itself.
			testza.AssertEqual(t, fmt.Sprintf("\x1b_klados:%s\x1b\\xterm-256color %d %s\n", tc.want, cmd.Process.Pid, tc.args), out.String(), name)
		}
	}
}

// autoOver is Auto over an executor that runs stream.
func autoOver(t *testing.T, stream func(context.Context, remotecommand.StreamOptions) error) *Shell {
	t.Helper()
	m := newTestManager(&fakeProvider{conn: fakeConn()})
	m.newExecutor = func(*cluster.Connection, *execSession, []string) (remotecommand.Executor, error) {
		return &fakeExecutor{finished: make(chan struct{}), stream: stream}, nil
	}
	sh, err := m.Open(t.Context(), "ctx", "ns", "pod", "c", Auto)
	testza.AssertNoError(t, err)
	t.Cleanup(sh.Close)
	return sh
}

// A shell that does not say which it is gets the terminal after a moment, and before that
// if it has written much.
func TestAuto_AShellThatSaysNothing(t *testing.T) {
	for name, writes := range map[string]string{"after a moment": "$ ", "at once": strings.Repeat("x", maxHeld+1)} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				sh := autoOver(t, func(_ context.Context, opts remotecommand.StreamOptions) error {
					_, _ = io.WriteString(opts.Stdout, writes)
					typed := make([]byte, 2)
					_, _ = io.ReadFull(opts.Stdin, typed)
					_, _ = opts.Stdout.Write(typed)
					return utilexec.CodeExitError{Code: 127, Err: errors.New("127")}
				})
				_, _ = sh.Write([]byte("ls"))
				shell, began := sh.Began()
				testza.AssertTrue(t, began && shell == "")
				testza.AssertEqual(t, len(writes) < maxHeld, time.Since(start) == patience)
				out, err := io.ReadAll(sh)
				testza.AssertEqual(t, writes+"ls", string(out))
				_, missing := errors.AsType[*NotFoundError](err)
				testza.AssertFalse(t, missing, "it ran")
			})
		})
	}
}

// What a shell says comes in any pieces, after a warning too, and once: a program cannot
// say it again.
func TestAuto_WhatAShellSaysOfItself(t *testing.T) {
	sh := autoOver(t, func(_ context.Context, opts remotecommand.StreamOptions) error {
		for _, piece := range []string{"sh: warning\r\n\x1b_kla", "dos:ba", "sh\x1b", "\\$ ", "\x1b_klados:zsh\x1b\\"} {
			_, _ = io.WriteString(opts.Stdout, piece)
		}
		return nil
	})
	shell, _ := sh.Began()
	testza.AssertEqual(t, "bash", shell)
	out, err := io.ReadAll(sh)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "sh: warning\r\n$ \x1b_klados:zsh\x1b\\", string(out))
}

// A terminal behind a websocket is told which shell it has, before what that writes.
func TestHandleConn_SaysWhichShell(t *testing.T) {
	h := newExecHarness(t, context.Background(), 0)
	h.shell = Auto
	id, client, _ := h.open(func(_ context.Context, opts remotecommand.StreamOptions) error {
		_, _ = io.WriteString(opts.Stdout, "\x1b_klados:ash\x1b\\/ # ")
		return nil
	})
	_, first, err := client.ReadMessage()
	testza.AssertNoError(t, err)
	var said map[string]string
	testza.AssertNoError(t, json.Unmarshal(first, &said))
	testza.AssertEqual(t, map[string]string{"type": "shell", "name": "ash"}, said)
	_, second, err := client.ReadMessage()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/ # ", string(second))
	h.waitHandled(id)
}
