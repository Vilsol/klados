package podlogs_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/logview"
	. "github.com/Vilsol/klados/internal/ui/podlogs"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// rig is the log of the first pod of a cluster, on the test's goroutine.
type rig struct {
	*testing.T
	*uitest.Loop
	*View
	c            *uitest.Cluster
	b            *inproc.Backend
	app, sidecar *podlogs.Container
	status       cluster.ConnectionStatus
}

// prepare has a cluster whose first pod has written nothing yet.
func prepare(t *testing.T) *rig {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(3)})
	r := &rig{T: t, Loop: uitest.NewLoop(), c: m.Clusters["prod"]}
	svc := m.Boot(t)
	svc.App.ClusterManager().QuickMonitorForTest()
	r.b = inproc.New(svc, r.Post)
	t.Cleanup(func() { r.b.Close(); svc.Close() })
	r.b.WatchContexts(t.Context(), func(list []cluster.KubeContext) { r.status = list[0].Status })
	r.b.Connect(r.c.ID)
	r.Until(t, "the connection", func() bool { return r.status == cluster.StatusConnected })
	namespace, name := r.c.Pod(0)
	r.app, r.sidecar = r.c.Logs.Container(namespace, name, "app"), r.c.Logs.Container(namespace, name, "sidecar")
	r.c.SetPod(t, 0, func(*corev1.Pod) {})
	return r
}

func (r *rig) options(opt *Options) {
	opt.Changed, opt.Post = func() {}, r.Post
	opt.After = func(d time.Duration, fn func()) {
		if d != Patience {
			d = 5 * time.Millisecond
		}
		time.AfterFunc(d, func() { r.Post(fn) })
	}
}

func (r *rig) open(opt Options) *rig {
	namespace, name := r.c.Pod(0)
	r.options(&opt)
	ctx, cancel := context.WithCancel(r.T.Context())
	r.Cleanup(cancel)
	r.View = Open(ctx, r.b, realtime.ObjectRef{Context: string(r.c.ID), GVR: synthetic.GVRPods, Namespace: namespace, Name: name}, opt)
	return r
}

func (r *rig) text() []string {
	r.Log.SelectAll()
	defer r.Log.Unselect()
	if r.Log.S.Len() == 0 {
		return nil
	}
	return strings.Split(r.Log.SelectedText(), "\n")
}

func (r *rig) reads(want ...string) {
	r.Helper()
	r.Cleanup(func() {
		if got := r.text(); r.Failed() {
			r.Logf("notice %q, %d lines, the last %q", r.Notice().Text, len(got), got[max(len(got)-5, 0):])
			r.Logf("%s", strings.Join(r.State(), "\n"))
		}
	})
	r.Until(r.T, fmt.Sprintf("%q", want[max(len(want)-5, 0):]), func() bool { return slices.Equal(r.text(), want) })
}

func (r *rig) says(part string) {
	r.Helper()
	r.Until(r.T, part, func() bool { return strings.Contains(r.Notice().Text, part) })
}

// restarted has the kubelet say that app was started anew n times in all.
func (r *rig) restarted(n int32) {
	r.c.SetPod(r.T, 0, func(p *corev1.Pod) {
		s := &p.Status.ContainerStatuses[0]
		s.RestartCount, s.State = n, corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
		s.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}
	})
}

func (r *rig) waits(reason, message string) {
	r.c.SetPod(r.T, 0, func(p *corev1.Pod) {
		p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}}
	})
}

func numbered(from, to int) (lines []string) {
	for i := from; i < to; i++ {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	return lines
}

const (
	restartedNote = "── The container was restarted ──"
	lostNote      = "── Lines may be missing here: the log was rotated, or the container restarted ──"
	rotatedNote   = "── Lines may be missing here: the log was rotated ──"
)

func TestLastLinesThenFollow(t *testing.T) {
	r := prepare(t).open(Options{})
	r.says("app has written nothing yet")
	r.app.Write("one")
	r.reads("one")
	testza.AssertEqual(t, Notice{}, r.Notice())
	r.app.Write("two", "three")
	r.reads("one", "two", "three")
}

// A log that nobody looks at reads nothing, and goes on where it was.
func TestRest(t *testing.T) {
	r := prepare(t).open(Options{})
	r.app.Write("one")
	r.reads("one")
	r.Rest(true)
	r.app.Write("two")
	r.waits("CrashLoopBackOff", "") // news of the pod begin nothing either
	r.Until(t, "the news", func() bool { c, _ := r.Pod().Container("app"); return c.State.Waiting != nil })
	testza.AssertEqual(t, []string{"one"}, r.text())
	r.restarted(0)
	r.Rest(false)
	r.reads("one", "two")
	r.app.Write("three")
	r.reads("one", "two", "three")
}

// Older lines come when they are asked for, up to the first one, and what is
// followed meanwhile stays whole.
func TestOlder(t *testing.T) {
	r := prepare(t)
	r.app.Write(numbered(0, 3500)...)
	r.open(Options{})
	r.reads(numbered(2500, 3500)...)
	there, reading := r.Older()
	testza.AssertTrue(t, there && !reading)
	r.LoadOlder(false)
	r.LoadOlder(false)
	r.reads(numbered(1500, 3500)...)
	r.app.Write("line 3500")
	r.reads(numbered(1500, 3501)...)
	r.LoadOlder(false)
	r.reads(numbered(0, 3501)...)
	r.LoadOlder(false)
	r.Until(t, "the start", func() bool { there, _ := r.Older(); return !there })
	r.reads(numbered(0, 3501)...)

	r.app.Restart()
	r.app.Write(numbered(0, 5000)...)
	r.open(Options{Limits: logview.Limits{Lines: 3000, Bytes: 1 << 30}})
	r.reads(numbered(4000, 5000)...)
	r.LoadOlder(true)
	r.reads(numbered(2000, 5000)...)
	there, _ = r.Older()
	testza.AssertFalse(t, there, "there is no room for them")
}

// Of all containers the lines are in the order of time, also the older ones.
func TestAllContainers(t *testing.T) {
	r := prepare(t)
	at := time.Now().Add(-time.Hour)
	var want []string
	for i := range 2400 {
		at = at.Add(time.Second / 2)
		c, name := r.app, "app"
		if i%40 == 0 {
			c, name = r.sidecar, "sidecar"
		}
		c.WriteAt(at, fmt.Sprint("line ", i))
		want = append(want, fmt.Sprint("[", name, "] line ", i))
	}
	r.open(Options{})
	r.ShowAll()
	_, one := r.Container()
	testza.AssertFalse(t, one)
	r.Until(t, "the last lines", func() bool { return r.Log.S.Len() > 1000 })
	n := r.Log.S.Len()
	r.reads(want[2400-n:]...)
	r.LoadOlder(false)
	r.Until(t, "older ones", func() bool { return r.Log.S.Len() > n })
	n = r.Log.S.Len()
	r.reads(want[2400-n:]...)
	r.LoadOlder(true)
	r.reads(want...)
	r.sidecar.Write("new")
	r.reads(append(want, "[sidecar] new")...)

	r.Show("sidecar")
	r.Until(t, "the sidecar", func() bool { return r.Log.S.Len() == 61 })
}

// A container that ends and is started again: its log goes on behind the old
// one, however that came to its end.
func TestRestart(t *testing.T) {
	r := prepare(t).open(Options{})
	r.app.Write("one", "two")
	r.reads("one", "two")
	r.app.Restart()
	r.app.Write("three")
	r.restarted(1)
	r.reads("one", "two", restartedNote, "three")

	// The connection broke before the last lines, which the cluster still has.
	r.c.Net.Silence()
	r.Until(t, "the outage", func() bool { return r.status == cluster.StatusError })
	r.says("does not answer")
	r.app.Write("four")
	r.app.Restart()
	r.app.Write("five")
	r.c.Net.Restore()
	r.restarted(2)
	r.reads("one", "two", restartedNote, "three", "four", restartedNote, "five")

	// Twice meanwhile: what the first of them wrote is lost.
	r.c.Net.Silence()
	// The notice comes before the end of the stream, which may still bring a line.
	r.Until(t, "the end of the stream", func() bool { return r.Streams() == 0 })
	r.app.Write("lost")
	r.app.Restart()
	r.app.Restart()
	r.app.Write("six")
	r.restarted(4)
	r.c.Net.Restore()
	r.reads("one", "two", restartedNote, "three", "four", restartedNote, "five", lostNote, "six")

	r.SetPrevious(true)
	r.says("app had written nothing before its last restart")
	r.app.Write("seven")
	r.app.Restart()
	r.restarted(5)
	r.SetPrevious(false)
	r.SetPrevious(true)
	r.reads("six", "seven")
	r.says("The log of app before its last restart. It had ended with exit code 1")
}

func TestOutage(t *testing.T) {
	r := prepare(t).open(Options{})
	r.app.Write(numbered(0, 10)...)
	r.reads(numbered(0, 10)...)
	for name, down := range map[string]func(){"silent": r.c.Net.Silence, "refusing": r.c.Net.Refuse} {
		from := r.Log.S.Len()
		down()
		r.Until(t, name, func() bool { return r.status == cluster.StatusError })
		r.says("does not answer")
		r.app.Write(numbered(from, from+10)...)
		r.c.Net.Restore()
		r.reads(numbered(0, from+10)...)
	}
	// A connection that breaks while the cluster is fine.
	r.app.Break()
	r.app.Write("line 30")
	r.reads(numbered(0, 31)...)

	// The cluster does not have the last line any more.
	r.app.Break()
	r.app.Rotate()
	r.app.Write("after")
	r.reads(append(numbered(0, 31), rotatedNote, "after")...)
}

func TestStates(t *testing.T) {
	r := prepare(t)
	r.waits("ImagePullBackOff", "Back-off pulling image")
	r.app.Refuse(http.StatusBadRequest, metav1.StatusReasonBadRequest, "container is waiting to start")
	r.open(Options{})
	r.says("app is waiting to start: ImagePullBackOff. Back-off pulling image")
	testza.AssertEqual(t, Warn, r.Notice().Tone)
	testza.AssertEqual(t, 0, r.app.Reads(), "there is nothing to read")

	r.app.Refuse(0, "", "")
	r.app.Write("hello")
	r.c.SetPod(t, 0, func(p *corev1.Pod) {
		p.Status.ContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	})
	r.reads("hello")

	// It crashes, and waits for its next start.
	r.app.Write("panic")
	r.app.Exit()
	r.c.SetPod(t, 0, func(p *corev1.Pod) {
		s := &p.Status.ContainerStatuses[0]
		s.State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
		s.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{ExitCode: 2}
	})
	r.says("CrashLoopBackOff")
	r.reads("hello", "panic")

	r.app.Refuse(http.StatusForbidden, metav1.StatusReasonForbidden, "pods is forbidden")
	r.Show("sidecar")
	r.Show("app")
	r.says("You may not read the logs of this pod")
	testza.AssertTrue(t, r.Notice().Retry)
	reads := r.app.Reads()
	r.c.SetPod(t, 0, func(p *corev1.Pod) { p.Labels = map[string]string{"a": "b"} })
	r.app.Refuse(0, "", "")
	r.Retry()
	r.reads("hello", "panic")
	testza.AssertEqual(t, reads+1, r.app.Reads(), "it is asked again only when the user wants")

	testza.AssertNoError(t, r.c.API.Delete(synthetic.GVRPods, 0))
	r.says("The pod is not there any more. This is what was read of its log")
	r.reads("hello", "panic")
}

// Another pod of the name, as a StatefulSet makes it, goes on in the same log,
// from its first line.
func TestReplacedPod(t *testing.T) {
	r := prepare(t).open(Options{})
	r.app.Write("one")
	r.reads("one")
	r.app.Exit()
	testza.AssertNoError(t, r.c.API.Delete(synthetic.GVRPods, 0))
	r.says("not there any more")
	r.Until(t, "the end of its log", func() bool { return r.Ended() })
	r.app.Restart()
	r.app.Write(numbered(0, 1500)...)
	testza.AssertNoError(t, r.c.API.Create(synthetic.GVRPods, 0))
	r.reads(append([]string{"one", "── From here on it is another pod of this name ──"}, numbered(0, 1500)...)...)
}

// A pod that writes as fast as it can: all of it arrives, in order, and no more
// is kept than there is room for.
func TestFastWriter(t *testing.T) {
	r := prepare(t).open(Options{Limits: logview.Limits{Lines: 20_000, Bytes: 8 << 20}})
	r.says("nothing yet")
	const lines = 100_000
	go func() {
		for i := 0; i < lines; i += 100 {
			r.app.Write(numbered(i, i+100)...)
		}
	}()
	next := 0
	r.Until(t, "the last line", func() bool {
		first, end := r.Log.S.Range()
		for n := max(int64(next), first); n < end; n++ {
			l, _ := r.Log.S.Line(n)
			testza.AssertEqual(t, fmt.Sprint("line ", n), l.Text)
		}
		next = int(end)
		testza.AssertTrue(t, r.Log.S.Len() <= 20_000 && r.Log.S.Bytes() <= 10<<20)
		return end == lines
	})
}
