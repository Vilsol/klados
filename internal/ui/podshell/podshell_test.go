package podshell

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// rig is the Terminal tab of the first pod of a cluster, on the test's goroutine.
type rig struct {
	*testing.T
	*uitest.Loop
	*Tab
	c   *uitest.Cluster
	b   *inproc.Backend
	svc *boot.Services
}

func prepare(t *testing.T, writes bool) *rig {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(3)})
	m.AllowWrites = writes
	r := &rig{T: t, Loop: uitest.NewLoop(), c: m.Clusters["prod"], svc: m.Boot(t)}
	r.svc.App.ClusterManager().QuickMonitorForTest()
	r.b = inproc.New(r.svc, r.Post)
	t.Cleanup(func() { r.b.Close(); r.svc.Close() })
	shells := New(t.Context(), r.b, Options{
		Changed: func() {}, Written: func(*Session) { r.Post(func() {}) },
		After: func(d time.Duration, fn func()) { time.AfterFunc(d, func() { r.Post(fn) }) },
	})
	r.b.Connect(r.c.ID)
	r.Until(t, "the connection", func() bool { return len(shells.contexts) == 1 && shells.contexts[0].Status == cluster.StatusConnected })
	r.c.SetPod(t, 0, func(*corev1.Pod) {})
	namespace, name := r.c.Pod(0)
	r.Tab = shells.Tab(t.Context(), realtime.ObjectRef{Context: string(r.c.ID), GVR: synthetic.GVRPods, Namespace: namespace, Name: name})
	r.Until(t, "the pod", func() bool { return r.Container() != "" })
	return r
}

// begin is Tab.Begin for a tab that is drawn.
func (r *rig) begin() *Session {
	x := r.Begin()
	x.Resize(80, 24)
	return x
}

// text is all that is on the terminal.
func text(x *Session) string {
	x.Term.SelectAll()
	defer x.Term.ClearSelection()
	return x.Term.SelectedText()
}

func (r *rig) reads(x *Session, want string) {
	r.Helper()
	r.Cleanup(func() {
		if r.Failed() {
			r.Logf("%s: %q", x.Title(), text(x))
		}
	})
	r.Until(r.T, fmt.Sprintf("%q", want), func() bool { return strings.Contains(text(x), want) })
}

func (r *rig) ends(x *Session, why string) {
	r.Helper()
	r.Until(r.T, "the end", x.Ended)
	r.Until(r.T, why, func() bool { says, _ := x.Says(); return says == why })
}

func TestShell(t *testing.T) {
	r := prepare(t, true)
	testza.AssertEqual(t, "app", r.Container())
	testza.AssertEqual(t, "", r.Waits())
	testza.AssertNil(t, r.Shown())
	x := r.Begin()
	x.Resize(101, 33)
	testza.AssertEqual(t, "shell in app", x.Title())
	x.Input([]byte("size\r"))
	r.reads(x, "33 101")
	says, _ := x.Says()
	testza.AssertEqual(t, "", says)
	testza.AssertEqual(t, "bash in app", x.Title())
	testza.AssertEqual(t, x.In.Pod+", prod", x.Where())

	// Another one beside it, in another container.
	r.Choose("sidecar")
	r.Shells.Name = "sh"
	y := r.begin()
	r.reads(y, "sidecar@")
	testza.AssertTrue(t, r.Shown() == y)
	r.Show(x)
	testza.AssertTrue(t, r.Shown() == x && len(r.Sessions()) == 2 && r.Open() == 2)

	x.Input([]byte("exit 3\r"))
	r.ends(x, "The shell has ended with exit code 3")
	testza.AssertEqual(t, 1, r.Open())
	r.Close(x)
	testza.AssertTrue(t, r.Shown() == y)
	y.Input([]byte{4})
	r.ends(y, "The shell has ended")
	r.Close(y)
	testza.AssertLen(t, r.All(), 0)
}

// A tab with a command opens and shows only that; the shells are still those of
// the window.
func TestCommand(t *testing.T) {
	r := prepare(t, true)
	x := r.begin()
	only, shells := *r.Tab, *r.Tab
	only.Command, only.Only, shells.Only = "zsh", true, true
	testza.AssertNil(t, only.Shown())
	y := only.Begin()
	testza.AssertEqual(t, "zsh in app", y.Title())
	testza.AssertEqual(t, []*Session{y}, only.Sessions())
	testza.AssertEqual(t, []*Session{x}, shells.Sessions())
	testza.AssertEqual(t, []*Session{x, y}, r.Sessions())
	testza.AssertEqual(t, exec.Auto, r.Next(), "what the user chose stays")
}

func TestClosedShellIsGoneFromTheContainer(t *testing.T) {
	r := prepare(t, true)
	x := r.begin()
	r.reads(x, "@")
	testza.AssertEqual(t, 1, r.c.Shells.Running())
	testza.AssertTrue(t, strings.Contains(stacks(), "exec.(*Shell)"))
	r.Close(x)
	r.gone()
	late := time.Now().Add(30 * time.Second)
	for strings.Contains(stacks(), "internal/exec.") && time.Now().Before(late) {
		time.Sleep(time.Millisecond)
	}
	testza.AssertFalse(t, strings.Contains(stacks(), "internal/exec."), "goroutines of the shell are left")
}

func stacks() string {
	buf := make([]byte, 4<<20)
	return string(buf[:runtime.Stack(buf, true)])
}

// gone waits until nothing runs in the cluster.
func (r *rig) gone() {
	r.Helper()
	late := time.Now().Add(30 * time.Second)
	for r.c.Shells.Running() > 0 && time.Now().Before(late) {
		time.Sleep(time.Millisecond)
	}
	testza.AssertEqual(r.T, 0, r.c.Shells.Running())
}

func TestWhyNoShellBegan(t *testing.T) {
	r := prepare(t, true)
	r.Shells.Name = "zsh"
	x := r.begin()
	r.ends(x, "No shell could be opened: app seems not to have zsh")
	testza.AssertTrue(t, x.Missing())
	r.Close(x)

	// The user typed what does not exist, and left.
	r.Shells.Name = "sh"
	x = r.begin()
	x.Input([]byte("vim\rexit 127\r"))
	r.ends(x, "The shell has ended with exit code 127")
	testza.AssertFalse(t, x.Missing())
}

func TestAContainerWithoutAShell(t *testing.T) {
	r := prepare(t, true)
	r.c.Shells.Image()
	x := r.begin()
	r.ends(x, "No shell could be opened: app has no shell in it (klados looked for zsh, bash, ash and sh)")
	testza.AssertTrue(t, x.Missing())
	testza.AssertEqual(t, "shell in app", x.Title())
	testza.AssertEqual(t, "", text(x))
}

func TestNames_AreTheWebApps(t *testing.T) {
	web, err := os.ReadFile("../../../frontend/src/lib/components/panels/TerminalPanel.svelte")
	testza.AssertNoError(t, err)
	testza.AssertContains(t, string(web), `const AUTO = "`+exec.Auto+`"`)
	testza.AssertContains(t, string(web), `const shells = [AUTO, "`+strings.Join(exec.Names, `", "`)+`"];`)
}

// Shells that were found are counted by what they are.
func TestNamesOfFoundShells(t *testing.T) {
	r := prepare(t, true)
	x, y := r.begin(), r.begin()
	r.reads(x, "@")
	r.reads(y, "@")
	r.Shells.Name = "bash"
	z := r.begin()
	names := []string{x.Title(), y.Title(), z.Title()}
	slices.Sort(names)
	testza.AssertEqual(t, []string{"bash in app", "bash in app, 2", "bash in app, 3"}, names)
}

// Who asks for a shell gets the one that is there, or one is due once the container runs.
func TestWant(t *testing.T) {
	r := prepare(t, true)
	due := func(what string) {
		t.Helper()
		r.Until(t, what, r.Due)
		r.begin()
		testza.AssertFalse(t, r.Wanted())
	}
	testza.AssertFalse(t, r.Wanted())
	r.Want("")
	due("a shell in the first container")
	x := r.Shown()
	r.Want("")
	r.Want("app")
	testza.AssertFalse(t, r.Wanted(), "it is there")

	r.Want("sidecar")
	due("one in the other container")
	testza.AssertEqual(t, "sidecar", r.Shown().In.Name)
	r.Want("app")
	testza.AssertTrue(t, r.Shown() == x && !r.Wanted())
	x.Input([]byte("exit\r"))
	r.Until(t, "the end", x.Ended)
	r.Want("")
	testza.AssertFalse(t, r.Wanted(), "that it ended is what there is to see")
	r.Want("app")
	due("another one")

	// Another tab of the pod leads to those that run.
	down := r.Shells.Docked(t.Context(), r.ref)
	r.Until(t, "the pod", func() bool { return down.Container() != "" })
	down.Want("")
	testza.AssertFalse(t, down.Wanted())

	r.c.SetPod(t, 0, func(pod *corev1.Pod) {
		pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}
	})
	r.Until(t, "that it waits", func() bool { return r.Waits() != "" })
	r.Close(r.Shown())
	r.Want("app")
	r.Until(t, "what the user may", func() bool { return !r.asking })
	testza.AssertTrue(t, r.Wanted() && !r.Due())
	r.c.SetPod(t, 0, func(pod *corev1.Pod) {
		pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	})
	due("a shell once it runs")
}

func TestTheContainerThatThePodNames(t *testing.T) {
	r := prepare(t, true)
	for named, want := range map[string]string{"sidecar": "sidecar", "gone": "app"} {
		r.c.SetPod(t, 0, func(pod *corev1.Pod) {
			pod.Annotations = map[string]string{"kubectl.kubernetes.io/default-container": named}
		})
		r.Until(t, named, func() bool {
			tab := r.Shells.Tab(t.Context(), r.ref)
			r.Until(t, "the pod", func() bool { return tab.Container() != "" })
			return tab.Container() == want
		})
	}
}

// answered has the cluster answer every request for a shell like that.
func (r *rig) answered(answer http.HandlerFunc) {
	r.c.Wrap(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasSuffix(req.URL.Path, "/exec") {
				answer(w, req)
				return
			}
			next.ServeHTTP(w, req)
		})
	})
}

func TestARefusalIsForPeople(t *testing.T) {
	r := prepare(t, true)
	for want, answer := range map[string]http.HandlerFunc{
		"the cluster cannot be reached: it closed the connection without an answer": func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		},
		`you may not open one in this pod: pods "web" is forbidden: User "dev" cannot create resource "pods/exec"`: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"pods \"web\" is forbidden: User \"dev\" cannot create resource \"pods/exec\""}`)
		},
		"app is not running": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `container not found ("app")`, http.StatusInternalServerError)
		},
	} {
		r.answered(answer)
		r.ends(r.begin(), "No shell could be opened: "+want)
	}
}

func TestAContainerThatDoesNotRun(t *testing.T) {
	r := prepare(t, true)
	r.answered(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusInternalServerError) })
	x := r.begin()
	r.c.SetPod(t, 0, func(pod *corev1.Pod) {
		pod.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
	})
	r.ends(x, "No shell could be opened: app is waiting to start: CrashLoopBackOff")
}

func TestContainerThatEndsTakesItsShellAlong(t *testing.T) {
	r := prepare(t, true)
	x := r.begin()
	r.reads(x, "@")
	r.c.Shells.Kill()
	// The kubelet says so a little later.
	r.Until(t, "the end", x.Ended)
	r.c.SetPod(t, 0, func(pod *corev1.Pod) {
		c := &pod.Status.ContainerStatuses[0]
		c.RestartCount++
		c.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{ExitCode: 137, Reason: "OOMKilled"}
	})
	r.ends(x, "The shell has ended: app was restarted. It had ended with exit code 137 (OOMKilled)")
}

func TestReadOnlyEndsShells(t *testing.T) {
	r := prepare(t, true)
	x := r.begin()
	r.reads(x, "@")
	on := true
	testza.AssertNoError(t, r.svc.Settings.Update(func(c *config.Config) {
		c.Clusters = map[string]*config.ClusterPrefs{string(r.c.ID): {ReadOnly: &on}}
	}))
	r.ends(x, `Shell closed: cluster "prod" is read-only`)
	r.ends(r.begin(), `No shell could be opened: opening a shell refused: cluster "prod" is read-only`)
}

func TestWithoutAllowWritesNothingIsOpened(t *testing.T) {
	r := prepare(t, false)
	r.ends(r.begin(), `No shell could be opened: opening a shell refused: cluster "prod" is read-only`)
	testza.AssertLen(t, r.c.Writes(), 0)
}

func TestOutageAndDisconnect(t *testing.T) {
	r := prepare(t, true)
	x := r.begin()
	r.reads(x, "@")
	r.c.Net.Silence()
	r.Until(t, "the outage", func() bool { return r.contexts[0].Status == cluster.StatusError })
	says, _ := x.Says()
	testza.AssertEqual(t, "The cluster does not answer. The shell goes on if it is back in time", says)
	late := r.begin()
	r.Until(t, "the end", late.Ended)
	r.Until(t, "why", func() bool {
		says, _ := late.Says()
		return says == "No shell could be opened: the cluster does not answer"
	})
	testza.AssertFalse(t, x.Ended())
	r.c.Net.Restore()
	r.Until(t, "the cluster", func() bool { return r.contexts[0].Status == cluster.StatusConnected })
	x.Input([]byte("echo still here\r"))
	r.reads(x, "\nstill here")

	r.c.Net.Refuse()
	r.ends(x, "The shell broke off: the connection to its cluster was lost")
	r.Until(t, "the outage", func() bool { return r.contexts[0].Status == cluster.StatusError })
	r.c.Net.Restore()
	r.Until(t, "the cluster", func() bool { return r.contexts[0].Status == cluster.StatusConnected })
	x = r.begin()
	r.reads(x, "@")
	r.b.Disconnect(r.c.ID)
	r.ends(x, "The shell ended with the connection to its cluster")
}

// A paste of a megabyte arrives whole and in order, and what is typed after it
// comes after it.
func TestLargePaste(t *testing.T) {
	r := prepare(t, true)
	const size = 1 << 20
	got := make(chan []byte, 1)
	r.c.Shells.Run(func(s *podexec.Shell) int {
		b := make([]byte, size+3)
		_, _ = io.ReadFull(s.In, b)
		got <- b
		return 0
	})
	x := r.begin()
	want := make([]byte, size)
	random := rand.New(rand.NewPCG(1, 2))
	for i := range want {
		want[i] = byte('!' + random.IntN(90))
	}
	x.Input(x.Term.EncodePaste(string(want)))
	x.Input([]byte("end"))
	r.ends(x, "The shell has ended")
	testza.AssertTrue(t, bytes.Equal(append(want, "end"...), <-got))
}

// A flood stays within bounds, and Ctrl+C ends it.
func TestFlood(t *testing.T) {
	r := prepare(t, true)
	x := r.begin()
	x.Input([]byte("yes\r"))
	rows := func() int64 { x.Term.Lock(); defer x.Term.Unlock(); return x.Term.ScreenTop() }
	r.Until(t, "a lot", func() bool { return rows() > 250_000 })
	x.Term.Lock()
	testza.AssertTrue(t, x.Term.ScrollbackBytes() <= scrollback && x.Term.ScrollbackLines() <= 100_000)
	x.Term.Unlock()
	// What was written is still on its way when the program ends.
	x.Input([]byte{3})
	x.Input([]byte("exit 5\r"))
	r.gone()
}

// A pod's shells are on its page or in the bottom panel, each in one of them.
func TestDock(t *testing.T) {
	r := prepare(t, true)
	first, second := r.begin(), r.begin()
	r.Show(first)
	down := r.Shells.Docked(t.Context(), r.ref)
	testza.AssertNil(t, down.Shown())
	r.Until(t, "the pod", func() bool { return down.Container() != "" })
	there := down.Begin()
	r.Dock()
	testza.AssertNil(t, r.Shown())
	testza.AssertEqual(t, []*Session{first, second, there}, down.Sessions())
	testza.AssertEqual(t, down.Sessions(), r.Elsewhere())
	testza.AssertTrue(t, down.Shown() == first)
	testza.AssertEqual(t, 3, r.Open())

	again := r.begin()
	testza.AssertTrue(t, r.Shown() == again && down.Shown() == first)
}
