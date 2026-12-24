package app

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/logview"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	web     = "app-0000000"
	webLogs = "Logs of deployment " + web
)

// workload is a user in front of the page of a deployment with some pods, whose
// containers write what the test says.
func workload(t testing.TB, pods int) (*user, *uitest.Cluster, func(pod int, container string) *podlogs.Container) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: pods, synthetic.GVRDeployments: 1}, Namespaces: 1}})
	prod := m.Clusters["prod"]
	of := func(pod int, container string) *podlogs.Container {
		namespace, name := prod.Pod(pod)
		return prod.Logs.Container(namespace, name, container)
	}
	for i := range pods {
		of(i, "app")
		of(i, "sidecar")
		prod.SetPod(t, i, func(*corev1.Pod) {})
	}
	u := start(t, m)
	u.click("item", "prod")
	u.click("treeitem", "Deployments")
	u.reads("grid", "Deployments", "1 items, Live")
	u.click("item", web)
	u.sees("tab", "Logs")
	return u, prod, of
}

func TestLogsOfAWorkload(t *testing.T) {
	u, prod, of := workload(t, 3)
	of(1, "app").Write("first")
	of(0, "app").Write("second")
	u.press("Alt+L")
	u.isAt("textarea", webLogs)
	u.reads("textarea", webLogs, "2 lines, following. A 0000000 app     | second")

	// A pod that comes, and one that goes.
	_, gone := prod.Pod(2)
	of(2, "sidecar").Write("third")
	u.reads("textarea", webLogs, "3 lines, following. C 0000002 sidecar | third")
	must(t, prod.API.Delete(synthetic.GVRPods, 2))
	u.sees("button", "Pods and containers: 2 pods, 1 gone")
	u.reads("textarea", webLogs, "4 lines, following. ── Gone pod: C 0000002 ──")

	// Pods and containers are switched off and on by the keyboard.
	u.click("button", "Pods and containers: 2 pods, 1 gone")
	u.sees("checkbox", "Pod C "+gone+", which is gone")
	u.click("checkbox", "Pod A pod-0000000")
	u.reads("textarea", webLogs, "3 of 4 lines")
	u.sees("button", "Pods and containers: 2 pods, 1 on, 1 gone")
	u.isAt("checkbox", "Pod A pod-0000000")
	u.press("Space")
	u.sees("button", "Pods and containers: 2 pods, 1 gone")
	u.click("checkbox", "Container sidecar")
	u.reads("textarea", webLogs, "3 of 4 lines, following")
	u.click("button", "Switch all pods and containers on")
	u.click("button", "Switch all pods off")
	u.sees("group", "All of them are switched off")
	u.click("button", "Switch all pods and containers on")
	u.reads("textarea", webLogs, "4 lines")

	// It moves to the bottom panel as it is, and follows there.
	u.press("Alt+J")
	u.isAt("textarea", webLogs)
	u.sees("tab", "Logs of "+web+", 2 pods, 1 gone, prod")
	of(0, "app").Write("fourth")
	u.reads("textarea", webLogs, "5 lines, following. A 0000000 app     | fourth")
	u.press("Ctrl+W")
	u.misses("group", "Bottom panel")
	u.until("the end of the reading", func() bool { return prod.Logs.Reading() == 0 })
}

// A CronJob has the logs of what its jobs run, and a job those of its own pods.
func TestLogsOfACronJob(t *testing.T) {
	const cronJobs, jobs = "batch.v1.cronjobs", "batch.v1.jobs"
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: 2}, BareKinds: 1, Namespaces: 1}})
	prod := m.Clusters["prod"]
	namespace, name := prod.Pod(0)
	prod.Logs.Container(namespace, name, "app").Write("done")
	prod.Logs.Container(namespace, name, "sidecar")
	prod.SetPod(t, 0, func(*corev1.Pod) {})
	u := start(t, m)
	owner := func(gvr, kind string) []any {
		id := u.client.nth(gvr, 0)
		return []any{map[string]any{"apiVersion": "batch/v1", "kind": kind, "name": id.Name, "uid": prod.API.UID(gvr, 0)}}
	}
	u.client.patch(jobs, map[string]any{"metadata": map[string]any{"ownerReferences": owner(cronJobs, "CronJob")}, "spec": map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"job-name": "it"}}}})
	u.client.patch(synthetic.GVRPods, map[string]any{"metadata": map[string]any{"labels": map[string]any{"job-name": "it"}, "ownerReferences": owner(jobs, "Job")}})
	u.click("item", "prod")
	for gvr, what := range map[string]string{cronJobs: "cronjob ", jobs: "job "} {
		id := u.client.nth(gvr, 0)
		u.client.sh.OpenObject(id)
		u.sees("tab", "Logs")
		u.click("tab", "Logs")
		u.reads("textarea", "Logs of "+what+id.Name, "1 line, following. A 0000000 app     | done")
	}
}

// The menu of a workload in its list opens its logs in the bottom panel.
func TestLogsFromTheMenuOfAWorkload(t *testing.T) {
	u, _, of := workload(t, 2)
	of(0, "app").Write("a line")
	u.clickWith(gui.MouseRight, "item", web)
	u.click("menuitem", "Logs in the bottom panel")
	u.isAt("textarea", webLogs)
	u.reads("textarea", webLogs, "1 line, following")
	u.sees("tab", "Logs of "+web+", 2 pods, prod")
}

// A line that is JSON is opened and folded by the keyboard, and one switch turns
// all that knows formats off.
func TestFieldsOfALine(t *testing.T) {
	u, _, of := workload(t, 1)
	of(0, "app").Write("plain", `{"level":"error","msg":"no route","status":502}`)
	u.press("Alt+L")
	u.isAt("textarea", webLogs)
	u.reads("textarea", webLogs, "Enter opens its fields")
	u.press("Enter")
	u.reads("textarea", webLogs, "Its fields are open")
	log := u.client.logs.view.Model.Log
	testza.AssertEqual(t, 5, visibleRows(log.Rows()))
	u.press("Enter")
	u.reads("textarea", webLogs, "Enter opens its fields")
	u.press("Ctrl+Up")
	u.reads("textarea", webLogs, "| plain")
	u.click("checkbox", "Formats")
	testza.AssertFalse(t, log.Formats())
	u.click("textarea", webLogs)
	u.press("Ctrl+Down", "Ctrl+Down", "Enter")
	testza.AssertEqual(t, 2, visibleRows(log.Rows()))
}

// The whole log goes into a file, also what is not on screen, and one that takes
// long can be stopped.
func TestDownloadOfALog(t *testing.T) {
	u, prod, of := workload(t, 2)
	for i := range 3000 {
		of(i%2, "app").Write(fmt.Sprint("line ", i))
	}
	u.press("Alt+L")
	u.isAt("textarea", webLogs)
	u.click("button", "Download the log")
	u.click("menuitem", "The whole log")
	said := u.wait("group", "Saved to ~/Downloads/…", "in view", func(h thing) bool { return !h.hidden }).Label
	path, much, _ := strings.Cut(strings.TrimPrefix(said, "Saved to ~"), ": ")
	testza.AssertTrue(t, strings.HasPrefix(much, "3,000 lines, ") && strings.HasPrefix(filepath.Base(path), web), said)
	text, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), path))
	must(t, err)
	testza.AssertTrue(t, strings.HasPrefix(string(text), "[pod-0000000/app] line 0\n[pod-0000001/app] line 1\n"))
	testza.AssertEqual(t, 3000, strings.Count(string(text), "\n"))

	// Only the lines that are there to see: line 299 was not read.
	u.press("Ctrl+F")
	u.types("line 299")
	u.click("button", "Show only the lines that match")
	u.click("button", "Download the log")
	u.click("menuitem", "Lines shown here: 10")
	part := u.wait("group", "Saved to ~/Downloads/…", "for the second file", func(h thing) bool { return !h.hidden && h.Label != said }).Label
	text, err = os.ReadFile(filepath.Join(os.Getenv("HOME"), strings.TrimPrefix(part, "Saved to ~")))
	must(t, err)
	testza.AssertEqual(t, 10, strings.Count(string(text), "\n"))
	testza.AssertContains(t, string(text), "line 2999\n")
	u.click("button", "Close the search")

	// From the palette; it is held up, and stopped in the status bar.
	held, free := prod.Hold(func(r *http.Request) bool {
		return strings.HasSuffix(r.URL.Path, "/log") && r.URL.Query().Get("follow") == ""
	})
	defer free()
	u.press("Ctrl+K")
	u.types("download the whole")
	u.press("Enter")
	<-held
	files := len(downloads(t))
	u.click("link", "Stop the download of "+web+".log")
	u.sees("group", "The download of "+web+".log was stopped")
	u.until("that the part is gone", func() bool { return len(downloads(t)) == files-1 })
	testza.AssertLen(t, u.client.saves, 0)
}

func visibleRows(rows []logview.Row) (n int) {
	for _, r := range rows {
		if r.Line != nil {
			n++
		}
	}
	return n
}

func downloads(t testing.TB) []os.DirEntry {
	files, err := os.ReadDir(filepath.Join(os.Getenv("HOME"), "Downloads"))
	must(t, err)
	return files
}
