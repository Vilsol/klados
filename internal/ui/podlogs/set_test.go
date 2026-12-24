package podlogs_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	. "github.com/Vilsol/klados/internal/ui/podlogs"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// web is a deployment with some pods, whose containers have written nothing yet.
type web struct {
	*rig
	pods []string
}

func deploy(t *testing.T, pods int) *web {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: pods, synthetic.GVRDeployments: 1}, Namespaces: 1}})
	r := &rig{T: t, Loop: uitest.NewLoop(), c: m.Clusters["prod"]}
	svc := m.Boot(t)
	svc.App.ClusterManager().QuickMonitorForTest()
	r.b = inproc.New(svc, r.Post)
	t.Cleanup(func() { r.b.Close(); svc.Close() })
	r.b.WatchContexts(t.Context(), func(list []cluster.KubeContext) { r.status = list[0].Status })
	r.b.Connect(r.c.ID)
	r.b.Activate(r.c.ID)
	r.Until(t, "the connection", func() bool { return r.status == cluster.StatusConnected })
	w := &web{rig: r}
	for i := range pods {
		_, name := r.c.Pod(i)
		w.pods = append(w.pods, name)
		w.logs(i, "app")
		w.logs(i, "sidecar")
		r.c.SetPod(t, i, func(*corev1.Pod) {})
	}
	return w
}

func (w *web) logs(i int, container string) *podlogs.Container {
	namespace, name := w.c.Pod(i)
	return w.c.Logs.Container(namespace, name, container)
}

func (w *web) open(opt Options) *web {
	w.rig.options(&opt)
	ctx, cancel := context.WithCancel(w.T.Context())
	w.Cleanup(cancel)
	ref := realtime.ObjectRef{Context: string(w.c.ID), GVR: synthetic.GVRDeployments, Namespace: w.c.API.Namespace(synthetic.GVRDeployments, 0), Name: w.c.API.Name(synthetic.GVRDeployments, 0)}
	w.View = OpenWorkload(ctx, w.b, ref, "deployment web", opt)
	return w
}

// streams waits for the cluster to serve so many logs, which posts nothing here.
func (w *web) streams(n int) {
	w.Helper()
	ticks := time.NewTicker(5 * time.Millisecond)
	defer ticks.Stop()
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-ticks.C:
				w.Post(func() {})
			case <-done:
				return
			}
		}
	}()
	w.Until(w.T, fmt.Sprint(n, " streams"), func() bool { return w.c.Logs.Reading() == n })
}

// line is one of a container, as it is shown.
func (w *web) line(i int, mark, container, text string) string {
	return fmt.Sprintf("%s %s %-7s | %s", mark, w.pods[i][strings.LastIndexByte(w.pods[i], '-')+1:], container, text)
}

func TestSetReadsAllPodsByTime(t *testing.T) {
	w := deploy(t, 3)
	w.logs(1, "app").Write("one")
	w.logs(0, "app").Write("two")
	w.logs(2, "sidecar").Write("three")
	w.open(Options{})
	want := []string{w.line(1, "B", "app", "one"), w.line(0, "A", "app", "two"), w.line(2, "C", "sidecar", "three")}
	w.reads(want...)
	testza.AssertEqual(t, "3 pods", w.Says())
	testza.AssertEqual(t, "", w.Notice().Text)

	// A line that comes late goes where it belongs.
	at := time.Now()
	w.logs(0, "app").WriteAt(at.Add(time.Second), "five")
	w.reads(append(want, w.line(0, "A", "app", "five"))...)
	w.logs(1, "app").WriteAt(at, "four")
	w.reads(append(want, w.line(1, "B", "app", "four"), w.line(0, "A", "app", "five"))...)
}

func TestSetFollowsPodsThatComeAndGo(t *testing.T) {
	w := deploy(t, 3)
	testza.AssertNoError(t, w.c.API.Delete(synthetic.GVRPods, 2))
	w.logs(0, "app").Write("old")
	w.open(Options{})
	old := w.line(0, "A", "app", "old")
	w.reads(old)

	w.logs(2, "app").Write("I am new")
	testza.AssertNoError(t, w.c.API.Create(synthetic.GVRPods, 2))
	came := w.line(2, "C", "app", "I am new")
	short := func(i int) string { return w.pods[i][strings.LastIndexByte(w.pods[i], '-')+1:] }
	new := "── New pod: C " + short(2) + " ──"
	w.reads(old, new, came)

	// The lines of one that is gone stay, and its streams end.
	testza.AssertNoError(t, w.c.API.Delete(synthetic.GVRPods, 0))
	w.Until(t, "that it is gone", func() bool { return w.Says() == "2 pods, 1 gone" })
	testza.AssertTrue(t, w.Pods()[0].Gone)
	w.logs(1, "app").Write("still here")
	want := []string{old, new, came, "── Gone pod: A " + short(0) + " ──", w.line(1, "B", "app", "still here")}
	w.reads(want...)

	// Another one of its name goes on.
	w.logs(0, "app").Restart()
	w.logs(0, "app").Write("again")
	testza.AssertNoError(t, w.c.API.Create(synthetic.GVRPods, 0))
	w.reads(append(want, "── A: From here on it is another pod of this name ──", w.line(0, "A", "app", "again"))...)
}

func TestSetSwitchesPodsAndContainers(t *testing.T) {
	w := deploy(t, 2)
	w.logs(0, "app").Write("a1")
	w.logs(0, "sidecar").Write("s1")
	w.logs(1, "app").Write("b1")
	w.open(Options{})
	a1, s1, b1 := w.line(0, "A", "app", "a1"), w.line(0, "A", "sidecar", "s1"), w.line(1, "B", "app", "b1")
	w.reads(a1, s1, b1)
	w.streams(4)

	w.Switch(w.pods[0], false)
	w.reads(b1)
	testza.AssertEqual(t, "2 pods, 1 on", w.Says())
	w.streams(2)
	w.logs(0, "app").Write("a2")
	w.logs(1, "app").Write("b2")
	b2 := w.line(1, "B", "app", "b2")
	w.reads(b1, b2)
	w.Switch(w.pods[0], true)
	w.reads(a1, s1, b1, w.line(0, "A", "app", "a2"), b2)

	w.SwitchContainer("app", false)
	w.reads(s1)
	of, name := w.Whole()
	testza.AssertEqual(t, "web.log", name)
	testza.AssertEqual(t, 2, len(of))
	testza.AssertEqual(t, "["+w.pods[0]+"/sidecar] ", of[0].Prefix)
	w.SwitchAll(false)
	testza.AssertEqual(t, 0, w.Log.Lines())
	w.SwitchAll(true)
	w.reads(a1, s1, b1, w.line(0, "A", "app", "a2"), b2)
}

func TestSetReadsOlderLines(t *testing.T) {
	w := deploy(t, 2)
	var want []string
	for i := range 900 {
		w.logs(i%2, "app").Write(fmt.Sprint("line ", i))
		want = append(want, w.line(i%2, string(rune('A'+i%2)), "app", fmt.Sprint("line ", i)))
	}
	w.open(Options{})
	w.Until(t, "the first lines", func() bool { return w.Log.S.Len() > 0 })
	testza.AssertTrue(t, w.Log.S.Len() < 900, "not all at once")
	there, _ := w.Older()
	testza.AssertTrue(t, there)
	for there {
		got := w.text()
		testza.AssertEqual(t, want[900-len(got):], got, "none is missing between two")
		w.LoadOlder(false)
		w.Until(t, "older lines", func() bool { _, reading := w.Older(); return !reading })
		there, _ = w.Older()
	}
	w.reads(want...)
}

// TestSetOutlivesAnOutage: nothing is lost or there twice, and the order is that
// of the times, whatever broke off.
func TestSetOutlivesAnOutage(t *testing.T) {
	w := deploy(t, 2)
	w.logs(0, "app").Write("one")
	w.open(Options{})
	one := w.line(0, "A", "app", "one")
	w.reads(one)
	w.c.Net.Silence()
	w.says("The cluster does not answer")
	w.logs(1, "app").Write("two")
	w.logs(0, "app").Write("three")
	w.c.Net.Restore()
	w.reads(one, w.line(1, "B", "app", "two"), w.line(0, "A", "app", "three"))

	w.Rest(true)
	w.streams(0)
	w.logs(1, "app").Write("four")
	w.Rest(false)
	w.reads(one, w.line(1, "B", "app", "two"), w.line(0, "A", "app", "three"), w.line(1, "B", "app", "four"))
}

func TestSetReadsNoMoreThanSoManyStreams(t *testing.T) {
	const pods = MostStreams/2 + 3
	w := deploy(t, pods)
	for i := range pods {
		w.logs(i, "app").Write("line of " + w.pods[i])
	}
	w.open(Options{})
	w.says("Klados reads 100 containers at once, and 6 more wait")
	w.streams(MostStreams)
	testza.AssertEqual(t, "AZ", w.Pods()[51].Mark)
	w.SwitchContainer("sidecar", false)
	w.Until(t, "a line of each", func() bool { return w.Log.S.Len() == pods })
	w.Until(t, "that nothing is said", func() bool { return w.Notice().Text == "" })
	w.streams(pods)
}

func TestSetSaysWhatIsTheMatter(t *testing.T) {
	w := deploy(t, 3)
	w.logs(1, "app").Refuse(http.StatusForbidden, metav1.StatusReasonForbidden, "no logs for you")
	w.open(Options{})
	w.says("You may not read the logs of " + w.pods[1])
	testza.AssertTrue(t, w.Notice().Retry)
	w.logs(1, "app").Refuse(0, "", "")
	w.Retry()
	w.says("None of the containers has written anything yet")
	w.c.SetPod(t, 0, func(p *corev1.Pod) {
		p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
	})
	w.says("A " + w.pods[0][strings.LastIndexByte(w.pods[0], '-')+1:] + ": app is waiting to start: CrashLoopBackOff")
	w.SwitchAll(false)
	w.says("All of them are switched off")

	// A selector that finds nothing.
	opt := Options{}
	w.rig.options(&opt)
	none, err := labels.Parse("app=nothing,tier in (a,b)")
	testza.AssertNoError(t, err)
	w.View = OpenSelected(t.Context(), w.b, string(w.c.ID), w.c.API.Namespace(synthetic.GVRPods, 0), none, opt)
	w.says("There is no pod with app=nothing,tier in (a,b) in ")
}

func TestLetters(t *testing.T) {
	var got []string
	for _, n := range []int{0, 25, 26, 51, 52, 701, 702} {
		got = append(got, Letters(n))
	}
	testza.AssertEqual(t, []string{"A", "Z", "AA", "AZ", "BA", "ZZ", "AAA"}, got)
}
