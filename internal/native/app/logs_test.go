package app

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/logview"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// logReader is a user in front of a list of three pods, whose first one is that
// container's.
func logReader(t testing.TB) (*user, *uitest.Cluster, *podlogs.Container) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(3)})
	prod := m.Clusters["prod"]
	namespace, name := prod.Pod(0)
	app := prod.Logs.Container(namespace, name, "app")
	prod.SetPod(t, 0, func(*corev1.Pod) {})
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "3 items, Live") // in their order
	u.sees("item", name)
	return u, prod, app
}

// Older lines that cannot be read are no log that ends there.
func TestOlderLinesThatCannotBeRead(t *testing.T) {
	u, prod, app := logReader(t)
	_, name := prod.Pod(0)
	for i := range 1500 {
		app.Write(fmt.Sprint("line ", i))
	}
	u.click("item", name)
	u.click("tab", "Logs")
	u.reads("textarea", "Log of pod "+name, "1,000 lines, following")
	prod.Wrap(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/log") {
				http.Error(w, "the kubelet is busy", http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	u.click("button", "Read the log from its start")
	u.sees("text", "Older lines could not be read: …")
}

// Everything about logs without a mouse: open, go up and down, search, copy,
// another container, back to the YAML.
func TestLogsByKeyboard(t *testing.T) {
	u, prod, app := logReader(t)
	_, name := prod.Pod(0)
	for i := range 3000 {
		app.Write(fmt.Sprint("line ", i))
	}
	app.Write("an error")
	log := "Log of pod " + name
	u.press("End", "Enter")
	u.sees("group", "Overview of Pod "+name)
	u.press("Ctrl+PageUp", "Ctrl+PageUp")
	u.isAt("textarea", "YAML of Pod "+name)
	u.press("Alt+L")
	u.reads("textarea", log, "1,000 lines, following. an error")
	u.isAt("textarea", log)
	app.Write("one more")
	u.reads("textarea", log, "1,001 lines, following. one more")

	u.press("PageUp")
	app.Write("two more", "three more")
	u.reads("textarea", log, "1,003 lines, 2 new below")
	u.sees("button", "2 new lines. Go to the end of the log, and follow it")
	u.press("Home")
	u.sees("text", "Scroll up for older lines")
	u.press("Up")
	u.reads("textarea", log, "2,006 lines")
	u.press("Home", "Up")
	u.reads("textarea", log, "3,004 lines")
	u.press("Home", "Up")
	u.sees("text", "This is the start of the log")
	u.press("End")
	u.reads("textarea", log, "3,004 lines, following. three more")

	u.types("/")
	u.isAt("textbox", "Search the log")
	u.types("error")
	u.sees("text", "1 line")
	u.press("Enter")
	u.sees("text", "1 of 1 line")
	u.reads("textarea", log, "an error")
	u.press("Escape")
	u.isAt("textarea", log)
	u.press("Shift+Up", "Shift+Up", "Ctrl+C")
	testza.AssertEqual(t, 1, strings.Count(u.desk.clipboard, "\n"))

	u.types("t")
	u.press("Ctrl+A", "Ctrl+C")
	testza.AssertEqual(t, 3003, strings.Count(u.desk.clipboard, "\n"))
	testza.AssertTrue(t, strings.HasPrefix(u.desk.clipboard, "20") && strings.HasSuffix(u.desk.clipboard, "three more"))
	u.types("w")
	testza.AssertTrue(t, u.client.logs.shown.Wrap && u.client.logs.shown.Timestamps)

	sidecar := prod.Logs.Container(namespaceOf(prod), name, "sidecar")
	sidecar.Write("proxy")
	u.click("button", "Container: app")
	u.press("Down", "Enter")
	u.reads("textarea", log, "1 line, following. proxy")
	u.press("Alt+L")
	u.isAt("textarea", "YAML of Pod "+name)
}

func namespaceOf(c *uitest.Cluster) string { namespace, _ := c.Pod(0); return namespace }

// The logs of the pod the user goes to next are shown as those of this one, and
// an edit of its YAML waits behind them.
func TestLogsStayFromPodToPod(t *testing.T) {
	u, prod, app := logReader(t)
	app.Write("hello")
	_, first := prod.Pod(0)
	namespace, second := prod.Pod(1)
	prod.Logs.Container(namespace, second, "app").Write("other")
	u.click("item", first)
	u.click("tab", "Logs")
	u.reads("textarea", "Log of pod "+first, "1 line, following. hello")
	u.click("item", second)
	u.reads("textarea", "Log of pod "+second, "1 line, following. other")
	u.misses("textarea", "Log of pod "+first)
	u.click("tab", "YAML")
	u.sees("textarea", "YAML of Pod "+second)

	// A deployment has a tab of its own for those of its pods.
	u.click("treeitem", "Deployments")
	u.click("item", prod.API.Name(synthetic.GVRDeployments, 0))
	u.sees("group", "Overview of Deployment "+prod.API.Name(synthetic.GVRDeployments, 0))
	u.click("tab", "Logs")
	u.isAt("textarea", "Logs of deployment "+prod.API.Name(synthetic.GVRDeployments, 0))
}

// The log of each pod is painted when the user goes to it, not only read out, and also
// if nothing more is written to any of them.
func TestLogsOfEachPodArePainted(t *testing.T) {
	u, prod, _ := logReader(t)
	for i := range 3 {
		namespace, name := prod.Pod(i)
		prod.Logs.Container(namespace, name, "app").Write("I am " + name)
	}
	for i := range 9 {
		_, name := prod.Pod(i % 3)
		u.click("item", name)
		if i == 0 {
			u.click("tab", "Logs")
		}
		u.reads("textarea", "Log of pod "+name, "1 line, following. I am "+name)
		u.until("the page of "+name, func() bool { return u.client.held.page == nil })
		testza.AssertTrue(t, u.client.logs.view.Draws() > 0, "%d: the log of %s is not on screen", i, name)
	}
}

func TestLogsHaveTheFontOfTerminals(t *testing.T) {
	u, prod, app := logReader(t)
	_, name := prod.Pod(0)
	for i := range 200 {
		app.Write(fmt.Sprint("line ", i))
	}
	u.click("item", name)
	u.click("tab", "Logs")
	u.reads("textarea", "Log of pod "+name, "200 lines")
	page := func() int { rows, _, _ := u.client.logs.view.Model.Log.Place(); return rows }
	before := page()
	u.press("Ctrl+K")
	u.types("larger text")
	u.press("Enter")
	u.until("larger lines", func() bool { return page() < before })
}

func TestLogsSayWhatIsTheMatter(t *testing.T) {
	u, prod, app := logReader(t)
	_, name := prod.Pod(0)
	log := "Log of pod " + name
	u.click("item", name)
	u.click("tab", "Logs")
	u.sees("group", "app has written nothing yet")
	app.Write("hello")
	u.reads("textarea", log, "hello")

	prod.Net.Refuse()
	u.sees("group", "The cluster does not answer. The log goes on when it is back")
	app.Write("meanwhile")
	prod.Net.Restore()
	u.reads("textarea", log, "2 lines, following. meanwhile")
	u.misses("group", "The cluster does not answer. The log goes on when it is back")

	app.Refuse(http.StatusForbidden, metav1.StatusReasonForbidden, "not for you")
	app.Break()
	u.sees("group", "You may not read the logs of this pod: not for you")
	app.Refuse(0, "", "")
	u.click("button", "Try again")
	app.Write("again")
	u.reads("textarea", log, "3 lines, following. again")

	app.Exit()
	prod.SetPod(t, 0, func(p *corev1.Pod) {
		s := &p.Status.ContainerStatuses[0]
		s.State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "back-off 5m0s"}}
		s.LastTerminationState.Terminated = &corev1.ContainerStateTerminated{ExitCode: 1}
	})
	u.sees("group", "app is waiting to start: CrashLoopBackOff. back-off 5m0s")
	testza.AssertNoError(t, prod.API.Delete(synthetic.GVRPods, 0))
	u.sees("group", "The pod is not there any more. This is what was read of its log")
	u.reads("textarea", log, "3 lines")
}

// BenchmarkFastLog is what the CPU does for a frame of the whole window at 4K, 60
// times a second, while a pod writes 10,000 lines a second into a log that has
// 100,000 already.
func BenchmarkFastLog(b *testing.B) {
	m := uitest.New(b, map[string]synthetic.Config{"prod": uitest.Pods(100)})
	r := open(b, m, 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(b, err)
	r.sh.OpenCluster(r.id("prod"))
	r.until("the rows", func() bool { return r.list != nil && r.list.T.Total() == 100 })
	prod, i := m.Clusters["prod"], 0
	for ; podlogs.Of(prod.API.Name(synthetic.GVRPods, i), "app").Rate < 10_000; i++ {
	}
	namespace, name := prod.Pod(i)
	r.sh.OpenObject(shell.ObjectID{GVR: synthetic.GVRPods, Namespace: namespace, Name: name})
	r.sh.SetFull(true)
	r.until("the tabs", r.hasLogs)
	r.showLogs(r.w, true)
	r.until("the log", func() bool { return r.logs.view.HasText() })
	r.logs.view.Model.LoadOlder(true)
	store := r.logs.view.Model.Log.S
	r.until("all of it", func() bool { return store.Len() > 100_000 })
	r.flood(b, store)
}

// BenchmarkManyLogs is that for the logs of a workload: 20 pods that write 50,000
// lines a second together, put in the order of their times.
func BenchmarkManyLogs(b *testing.B) {
	const pods, each = 20, 2500
	m := uitest.New(b, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: pods, synthetic.GVRDeployments: 1}, Namespaces: 1}})
	prod := m.Clusters["prod"]
	var apps []*podlogs.Container
	for i := range pods {
		namespace, name := prod.Pod(i)
		apps = append(apps, prod.Logs.Container(namespace, name, "app"))
		prod.Logs.Container(namespace, name, "sidecar")
	}
	r := open(b, m, 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(b, err)
	r.sh.OpenCluster(r.id("prod"))
	r.until("the rows", func() bool { return r.list != nil && r.list.T.Total() == pods })
	r.sh.OpenObject(shell.ObjectID{GVR: synthetic.GVRDeployments, Namespace: prod.API.Namespace(synthetic.GVRDeployments, 0), Name: prod.API.Name(synthetic.GVRDeployments, 0)})
	r.sh.SetFull(true)
	r.until("the tabs", r.hasLogs)
	r.showLogs(r.w, true)
	var writers sync.WaitGroup
	ctx, stop := context.WithCancel(b.Context())
	defer writers.Wait()
	defer stop()
	writers.Go(func() {
		n := 0
		for began := time.Now(); ctx.Err() == nil; time.Sleep(5 * time.Millisecond) {
			for ; n < int(time.Since(began)*each/time.Second); n++ {
				_, text := podlogs.Line(n)
				for _, app := range apps {
					app.Write(text)
				}
			}
		}
	})
	r.until("the log", func() bool { return r.logs.view.HasText() })
	r.flood(b, r.logs.view.Model.Log.S)
}

// flood reports what a frame costs, 60 times a second, while lines come.
func (r *rig) flood(b *testing.B, store *logview.Store) {
	_, from := store.Range()
	var build []time.Duration
	began := time.Now()
	for i := range b.N {
		time.Sleep(time.Until(began.Add(time.Duration(i) * time.Second / 60)))
		if r.w.FrameFn() {
			t := r.w.Timings()
			build = append(build, t.ViewGen+t.LayoutArrange+t.RenderBuild)
		}
	}
	_, to := store.Range()
	if len(build) == 0 {
		return // the first round is of one frame
	}
	slices.Sort(build)
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	b.ReportMetric(float64(build[len(build)/2].Microseconds()), "µs-p50")
	b.ReportMetric(float64(build[len(build)*95/100].Microseconds()), "µs-p95")
	b.ReportMetric(float64(build[len(build)-1].Microseconds()), "µs-max")
	b.ReportMetric(float64(to-from)/time.Since(began).Seconds(), "lines/s")
	b.ReportMetric(float64(store.Len()), "lines")
	b.ReportMetric(float64(mem.HeapAlloc)/1e6, "MB-heap")
	b.ReportMetric(0, "ns/op")
}

// TestScreensOfLogs keeps pictures for a person to look at.
func TestScreensOfLogs(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, size := range []struct {
			name          string
			width, height int
			scale         float32
		}{{"1280", 1280, 800, 1}, {"4k", 1920, 1080, 2}} {
			u, prod, app := logReader(t)
			_, name := prod.Pod(0)
			for i := range 400 {
				at, text := podlogs.Line(i)
				app.WriteAt(at, text)
			}
			r := u.client
			r.w.SetTheme(th)
			r.resize(size.width, size.height)
			_, err := soft.NewRenderer(r.w, size.scale)
			testza.AssertNoError(t, err)
			shot := func(name string) { r.shot("logs-"+name+"-"+theme+"-"+size.name, size.scale) }
			u.click("item", name)
			u.click("tab", "Logs")
			u.reads("textarea", "Log of pod "+name, "400 lines, following")
			shot("beside")
			u.press("Alt+Enter")
			u.types("w")
			u.types("t")
			u.press("PageUp")
			app.Write("one", "two")
			u.types("/")
			u.types("items/9")
			u.press("Enter")
			prod.SetPod(t, 0, func(p *corev1.Pod) {
				p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff", Message: "back-off 5m0s restarting failed container=app pod=" + name}}
			})
			u.sees("group", "app is waiting to start: …")
			shot("full")
			u.click("button", "Container: app")
			shot("menu")
		}
	}
}

// TestScreensOfWorkloadLogs does so for the logs of several pods, a line that is
// open, and a window with them.
func TestScreensOfWorkloadLogs(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, width := range []int{700, 1500} {
			u, prod, of := workload(t, 9)
			for i := range 300 {
				at, text := podlogs.Line(i)
				of(i%9, "app").WriteAt(at, text)
			}
			at, _ := podlogs.Line(301)
			of(1, "app").WriteAt(at, `I1222 08:15:30.123456       1 controller.go:42] "Synced" pod="web/app-1" took=12`)
			of(2, "sidecar").WriteAt(at, `10.0.0.7 - joe [22/Dec/2026:08:15:30 +0000] "GET /a?b=1 HTTP/1.1" 503 12 "-" "curl"`)
			of(3, "app").WriteAt(at, `{"level":"error","ts":"2026-12-22T08:15:30Z","msg":"no route to the shop","status":502,"retry":true,"err":"dial tcp\n\tat net.go:12","request":{"path":"/api/v1/items","tags":["a","b"]}}`)
			prod.SetPod(t, 4, func(p *corev1.Pod) {
				p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
			})
			r := u.client
			r.w.SetTheme(th)
			r.resize(width, 800)
			shot := func(name string) { r.shot(fmt.Sprintf("workload-%s-%s-%d", name, theme, width), 1) }
			u.press("Alt+L", "Alt+Enter")
			u.isAt("textarea", webLogs)
			u.reads("textarea", webLogs, "303 lines")
			u.sees("group", "E 0000004: app is waiting to start: CrashLoopBackOff")
			u.press("Enter")
			u.click("button", "Pods and containers: 9 pods")
			u.click("checkbox", "Pod B pod-0000001")
			u.sees("button", "Pods and containers: 9 pods, 8 on")
			shot("open")
			u.click("textarea", webLogs)
			u.press("Alt+W")
			p := u.opened()
			p.isAt("textarea", webLogs)
			other := *r
			other.w = p.w
			other.shot(fmt.Sprintf("workload-window-%s-%d", theme, width), 1)
		}
	}
}

// The keyboard waits in a log for the lines of the container that the user went to.
func TestTheKeyboardStaysWhileALogIsRead(t *testing.T) {
	u, prod, app := logReader(t)
	namespace, name := prod.Pod(0)
	sidecar, log := prod.Logs.Container(namespace, name, "sidecar"), "Log of pod "+name
	app.Write("hello")
	u.click("item", name)
	u.sees("tab", "Logs")
	u.press("Alt+L")
	u.isAt("textarea", log)
	u.click("button", "Container: app")
	u.press("Down", "Enter")
	u.misses("textarea", log)
	sidecar.Write("proxy")
	u.isAt("textarea", log)
	u.press("Ctrl+F")
	u.isAt("textbox", "Search the log")
}
