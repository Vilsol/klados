package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// logsRig is a server with a cluster whose pods have written nothing yet.
type logsRig struct {
	*testing.T
	*uitest.Machine
	c    *uitest.Cluster
	svc  *boot.Services
	port int
}

func newLogsRig(t *testing.T, cfg synthetic.Config) *logsRig {
	m := uitest.New(t, map[string]synthetic.Config{"prod": cfg})
	svc := m.Boot(t)
	t.Cleanup(svc.Close)
	svc.App.ClusterManager().QuickMonitorForTest()
	srv := server.New(svc.App.Ctx(), svc.Hub, svc.Deps, server.Options{})
	testza.AssertNoError(t, srv.Start(t.Context()))
	t.Cleanup(func() { _ = srv.Stop() })
	r := &logsRig{T: t, Machine: m, c: m.Clusters["prod"], svc: svc, port: srv.Port()}
	testza.AssertNoError(t, svc.Cluster.Connect(string(r.c.ID)))
	testza.AssertNoError(t, svc.Cluster.Activate(string(r.c.ID)))
	testenv.Eventually(t, "the connection", func() bool {
		return svc.Cluster.ListContexts()[0].Status == cluster.StatusConnected
	})
	for i := range cfg.Count[synthetic.GVRPods] {
		r.log(i, "app")
		r.log(i, "sidecar")
		r.c.SetPod(t, i, func(*corev1.Pod) {})
	}
	return r
}

func (r *logsRig) name(i int) string { _, name := r.c.Pod(i); return name }

func (r *logsRig) log(i int, container string) *podlogs.Container {
	namespace, name := r.c.Pod(i)
	return r.c.Logs.Container(namespace, name, container)
}

func (r *logsRig) restarted(i int, n int32) {
	r.c.SetPod(r.T, i, func(p *corev1.Pod) {
		s := &p.Status.ContainerStatuses[0]
		s.RestartCount, s.State = n, corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
		s.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}
	})
}

type logsLine struct {
	From int    `json:"f"`
	Time string `json:"t"`
	Text string `json:"x"`
}

// browser is what packages/ui (LogLines) and the panels do with the messages.
type browser struct {
	*logsRig
	ask   map[string]any
	conn  *websocket.Conn
	lines []logsLine
	// held is what the server said of each container last, by its name.
	held  map[string]json.RawMessage
	names map[int]string
	state map[string]any
	err   error
}

func (r *logsRig) browse(ask map[string]any) *browser {
	b := &browser{logsRig: r, ask: ask, held: map[string]json.RawMessage{}}
	ask["context"], ask["keep"] = r.c.ID, 50_000
	b.dial()
	return b
}

func (r *logsRig) browsePod(i int, container string) *browser {
	namespace, name := r.c.Pod(i)
	return r.browse(map[string]any{"gvr": synthetic.GVRPods, "namespace": namespace, "name": name, "container": container})
}

func (b *browser) dial() {
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws/podlogs", b.port), nil)
	testza.AssertNoError(b.T, err)
	b.conn, b.names = conn, map[int]string{}
	b.Cleanup(func() { _ = conn.Close() })
	held := []json.RawMessage{}
	for _, h := range b.held {
		held = append(held, h)
	}
	b.ask["held"], b.ask["count"] = held, len(b.lines)
	if len(b.lines) > 0 && b.lines[0].Time != "" {
		b.ask["first"] = b.lines[0].Time
	}
	testza.AssertNoError(b.T, conn.WriteJSON(b.ask))
}

func (b *browser) read() (size int) {
	var f struct {
		Puts []struct {
			At    string     `json:"at"`
			Lines []logsLine `json:"lines"`
		} `json:"puts"`
		Sources []struct {
			From int             `json:"from"`
			Held json.RawMessage `json:"held"`
		} `json:"sources"`
		State map[string]any `json:"state"`
	}
	_ = b.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	_, data, err := b.conn.ReadMessage()
	if err != nil {
		b.Fatal(err)
	}
	testza.AssertNoError(b.T, json.Unmarshal(data, &f))
	for _, p := range f.Puts {
		switch p.At {
		case "end":
			b.lines = append(b.lines, p.Lines...)
		case "start":
			b.lines = append(p.Lines, b.lines...)
		default:
			for _, l := range p.Lines {
				at := len(b.lines)
				for i := at - 1; i >= 0 && (b.lines[i].Time == "" || b.lines[i].Time > l.Time); i-- {
					if b.lines[i].Time != "" {
						at = i
					}
				}
				b.lines = slices.Insert(b.lines, at, l)
			}
		}
	}
	for _, s := range f.Sources {
		var of struct{ Pod, Container string }
		testza.AssertNoError(b.T, json.Unmarshal(s.Held, &of))
		b.names[s.From] = of.Container
		b.held[of.Pod+"/"+of.Container] = s.Held
	}
	if f.State != nil {
		b.state = f.State
	}
	return len(data)
}

func (b *browser) say(msg map[string]any) { testza.AssertNoError(b.T, b.conn.WriteJSON(msg)) }

func (b *browser) until(what string, done func() bool) {
	b.Helper()
	b.Cleanup(func() {
		if b.Failed() {
			b.Logf("%s: state %v, lines %q", what, b.state, b.texts()[max(len(b.lines)-8, 0):])
		}
	})
	for !done() {
		b.read()
		b.say(map[string]any{"type": "taken"})
	}
}

func (b *browser) texts() []string {
	out := make([]string, len(b.lines))
	for i, l := range b.lines {
		out[i] = l.Text
	}
	return out
}

func (b *browser) shows(want ...string) {
	b.Helper()
	b.until(strconv.Quote(want[len(want)-1]), func() bool { return len(b.lines) >= len(want) })
	testza.AssertEqual(b.T, want, b.texts())
}

func (b *browser) notice(part string) {
	b.Helper()
	b.until(part, func() bool { text, _ := b.state["text"].(string); return strings.Contains(text, part) })
}

const restartedNote = "── The container was restarted ──"

func TestPodLogs_GoOnAfterAnOutageARestartAndALostConnection(t *testing.T) {
	r := newLogsRig(t, uitest.Pods(3))
	b := r.browsePod(0, "app")
	b.notice("app has written nothing yet")
	r.log(0, "app").Write("one")
	b.shows("one")
	testza.AssertEqual(t, "app", b.names[b.lines[0].From])

	r.c.Net.Silence()
	b.notice("The cluster does not answer")
	r.log(0, "app").Write("two")
	r.c.Net.Restore()
	b.shows("one", "two")

	r.log(0, "app").Restart()
	r.log(0, "app").Write("three")
	r.restarted(0, 1)
	b.shows("one", "two", restartedNote, "three")

	// The browser's machine was asleep, and its container was restarted meanwhile.
	_ = b.conn.Close()
	testenv.Eventually(t, "the end of the streams", func() bool { return r.c.Logs.Reading() == 0 })
	r.log(0, "app").Write("four")
	r.log(0, "app").Restart()
	r.log(0, "app").Write("five")
	r.restarted(0, 2)
	b.dial()
	b.shows("one", "two", restartedNote, "three", "four", restartedNote, "five")

	// So was its pod replaced by one of the same name.
	_ = b.conn.Close()
	testenv.Eventually(t, "the end of the streams", func() bool { return r.c.Logs.Reading() == 0 })
	testza.AssertNoError(t, r.c.API.Delete(synthetic.GVRPods, 0))
	r.log(0, "app").Restart()
	r.log(0, "app").Write("six")
	testza.AssertNoError(t, r.c.API.Create(synthetic.GVRPods, 0))
	b.dial()
	b.shows("one", "two", restartedNote, "three", "four", restartedNote, "five", "── From here on it is another pod of this name ──", "six")

	testza.AssertNoError(t, r.c.API.Delete(synthetic.GVRPods, 0))
	b.notice("The pod is not there any more")
	testza.AssertEqual(t, 9, len(b.lines))
}

func TestPodLogs_OlderLinesAndTheRoomForThem(t *testing.T) {
	r := newLogsRig(t, uitest.Pods(1))
	var want []string
	for i := range 3000 {
		want = append(want, fmt.Sprint("line ", i))
	}
	r.log(0, "app").Write(want...)
	b := r.browsePod(0, "app")
	b.shows(want[2000:]...)
	b.until("that there are older ones", func() bool { return b.state["older"] == true })
	b.say(map[string]any{"type": "older"})
	b.shows(want[1000:]...)

	// A new connection has the older ones, too.
	_ = b.conn.Close()
	b.dial()
	r.log(0, "app").Write("line 3000")
	want = append(want, "line 3000")
	b.shows(want[1000:]...)
	b.say(map[string]any{"type": "older", "all": true})
	b.shows(want...)
	b.until("that there are no older ones", func() bool { return b.state["older"] == nil && b.state["loads"] == 1.0 })

	namespace, name := r.c.Pod(0)
	few := r.browse(map[string]any{"gvr": synthetic.GVRPods, "namespace": namespace, "name": name, "container": "app", "lines": 10, "once": true})
	few.shows(want[2991:]...)
	few.until("the end", func() bool { return few.state["ended"] == true })
	testza.AssertEqual(t, 1, r.c.Logs.Reading())
}

func TestPodLogs_AllContainersByTimeAndThoseBefore(t *testing.T) {
	r := newLogsRig(t, uitest.Pods(1))
	r.log(0, "app").Write("one")
	r.log(0, "sidecar").Write("two")
	b := r.browsePod(0, "")
	b.shows("one", "two")
	at := time.Now()
	r.log(0, "app").WriteAt(at.Add(time.Second), "four")
	b.shows("one", "two", "four")
	r.log(0, "sidecar").WriteAt(at, "three")
	b.shows("one", "two", "three", "four")
	testza.AssertEqual(t, "sidecar", b.names[b.lines[2].From])

	r.log(0, "app").Restart()
	r.restarted(0, 1)
	namespace, name := r.c.Pod(0)
	before := r.browse(map[string]any{"gvr": synthetic.GVRPods, "namespace": namespace, "name": name, "container": "app", "previous": true})
	before.shows("one", "four")
	before.notice("before its last restart")
}

func TestPodLogs_OfAWorkloadWhosePodsComeAndGo(t *testing.T) {
	r := newLogsRig(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3, synthetic.GVRDeployments: 1}, Namespaces: 1})
	testza.AssertNoError(t, r.c.API.Delete(synthetic.GVRPods, 2))
	r.log(0, "app").Write("old")
	b := r.browse(map[string]any{"gvr": synthetic.GVRDeployments, "namespace": r.c.API.Namespace(synthetic.GVRDeployments, 0), "name": r.c.API.Name(synthetic.GVRDeployments, 0)})
	b.shows("old")
	b.until("the number of pods", func() bool { return b.state["pods"] == "2 pods" })

	r.log(2, "app").Write("new")
	testza.AssertNoError(t, r.c.API.Create(synthetic.GVRPods, 2))
	came := "── New pod: " + r.name(2) + " ──"
	b.shows("old", came, "new")
	testza.AssertNoError(t, r.c.API.Delete(synthetic.GVRPods, 0))
	gone := "── Gone pod: " + r.name(0) + " ──"
	b.shows("old", came, "new", gone)

	r.c.Net.Refuse()
	b.notice("The cluster does not answer")
	r.log(1, "app").Write("during")
	r.c.Net.Restore()
	b.shows("old", came, "new", gone, "during")

	// Pods come and go also while the browser is away.
	_ = b.conn.Close()
	testza.AssertNoError(t, r.c.API.Delete(synthetic.GVRPods, 2))
	b.dial()
	b.shows("old", came, "new", gone, "during", "── Gone pod: "+r.name(2)+" ──")
	r.log(1, "app").Write("after")
	b.shows("old", came, "new", gone, "during", "── Gone pod: "+r.name(2)+" ──", "after")

	// Nothing is read for a context that is not there any more, or for nobody.
	r.WriteKubeconfig(t)
	b.notice("The cluster does not answer")
	testenv.Eventually(t, "the end of the streams", func() bool { return r.c.Logs.Reading() == 0 })
}

func TestPodLogs_OfACronJobAreThoseOfItsJobs(t *testing.T) {
	const cronJobs, jobs = "batch.v1.cronjobs", "batch.v1.jobs"
	r := newLogsRig(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 3}, Namespaces: 1, BareKinds: 2})
	own := func(pod, job int) {
		r.c.SetPod(t, pod, func(p *corev1.Pod) {
			p.Labels = map[string]string{"job-name": r.c.API.Name(jobs, job)}
			p.OwnerReferences = []metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "Job", Name: r.c.API.Name(jobs, job), UID: types.UID(r.c.API.UID(jobs, job))}}
		})
	}
	for i, text := range []string{"of its job", "of another job", "of no job"} {
		r.log(i, "app").Write(text)
	}
	own(0, 0)
	own(1, 1)
	namespace, name := r.c.API.Namespace(cronJobs, 0), r.c.API.Name(cronJobs, 0)
	b := r.browse(map[string]any{"gvr": cronJobs, "namespace": namespace, "name": name})
	b.notice("There is no pod of the cronjob " + name)

	body := fmt.Sprintf(`{"metadata":{"ownerReferences":[{"apiVersion":"batch/v1","kind":"CronJob","name":%q,"uid":%q}]}}`, name, r.c.API.UID(cronJobs, 0))
	req := httptest.NewRequest(http.MethodPatch, "/apis/batch/v1/namespaces/"+namespace+"/jobs/"+r.c.API.Name(jobs, 0), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/merge-patch+json")
	resp := httptest.NewRecorder()
	r.c.API.Handler().ServeHTTP(resp, req)
	testza.AssertEqual(t, http.StatusOK, resp.Code)
	b.shows("of its job")
	b.until("the number of pods", func() bool { return b.state["pods"] == "1 pod" })
}

// A browser that takes nothing leaves the lines where they are, and gets all once
// it does.
func TestPodLogs_ABrowserThatIsSlow(t *testing.T) {
	r := newLogsRig(t, uitest.Pods(1))
	b := r.browsePod(0, "app")
	b.notice("nothing yet")
	const lines = 200_000
	text := strings.Repeat("x", 100)
	for i := 0; i < lines; i += 1000 {
		batch := make([]string, 1000)
		for j := range batch {
			batch[j] = strconv.Itoa(i+j) + " " + text
		}
		r.log(0, "app").Write(batch...)
	}
	b.until("the first lines", func() bool { return len(b.lines) > 0 })
	next, most := 0, 0
	for next < lines {
		for _, l := range b.lines {
			if !strings.HasPrefix(l.Text, strconv.Itoa(next)+" ") {
				t.Fatalf("line %d is %q", next, l.Text)
			}
			next++
		}
		if b.lines = nil; next < lines {
			most = max(most, b.read())
			b.say(map[string]any{"type": "taken"})
		}
	}
	testza.AssertTrue(t, most < 8<<20, fmt.Sprint("a message of ", most, " bytes"))
}

// What a user has no right to is said as the buttons say it, and not in the words of the
// API server; when they have it, what else is wrong is.
func TestPodLogs_WithoutTheRight(t *testing.T) {
	r := newLogsRig(t, synthetic.Config{Count: map[string]int{synthetic.GVRPods: 1}, Namespaces: 1})
	namespace, _ := r.c.Pod(0)
	r.log(0, "app").Refuse(http.StatusForbidden, metav1.StatusReasonForbidden, "the kubelet does not let the API server in")
	r.browsePod(0, "app").notice("You may not read the logs of this pod: the kubelet does not let the API server in")
	r.c.API.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{{Verbs: []string{"get", "list", "watch"}, APIGroups: []string{"*"}, Resources: []string{"pods", "events", "namespaces"}}}})
	testza.AssertNoError(t, r.svc.Cluster.Disconnect(string(r.c.ID)))
	testza.AssertNoError(t, r.svc.Cluster.Connect(string(r.c.ID)))
	r.browsePod(0, "app").notice("The cluster does not let you read the logs of pods in namespace " + namespace)
}
