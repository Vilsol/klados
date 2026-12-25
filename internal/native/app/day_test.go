package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// A day of work in one run of the client, as it comes: each step begins with what
// the ones before left open.
func TestAWorkingDay(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"kit": kit})
	m.AllowWrites = true
	settings(t, `{"schemaVersion":1}`)
	u := start(t, m)
	prod := m.Clusters["prod"]
	namespace, name := prod.Pod(1)
	app, side := prod.Logs.Container(namespace, name, "app"), prod.Logs.Container(namespace, name, "sidecar")
	n := 0
	shot := func(what string) { n++; u.client.shot(fmt.Sprintf("day-%02d-%s", n, what), 1) }
	log, bash := "Log of pod "+name, "bash in app of pod "+name

	u.check("a cluster, a pod, its state", func(u *user) {
		u.click("item", "prod")
		u.sees("group", "Kit notice")
		u.click("button", "Name")
		u.seesRows(0, pod)
		prod.SetPod(t, 1, func(*corev1.Pod) {})
		shot("list")
		u.click("item", name)
		u.sees("group", "Pod "+name)
		u.sees("tab", "Kit view")
		shot("pod")
	})
	u.check("logs of several containers", func(u *user) {
		for i := range 60 {
			app.Write(fmt.Sprintf("2026-07-23T10:12:%02dZ INFO request served path=/api/v1/things/%d status=200", i%60, i))
		}
		side.Write("sidecar says hello")
		u.press("Alt+L")
		u.reads("textarea", log, "60 lines")
		u.click("button", "Container: app")
		u.click("menuitem", "All containers")
		u.reads("textarea", log, "61 lines")
		u.press("Ctrl+F")
		u.types("hello")
		u.sees("text", "1 line")
		u.press("Escape")
		shot("logs")
		u.press("Alt+J")
		u.sees("tab", "Logs of "+name+", all containers, prod")
		u.isAt("textarea", log)
		shot("logs-below")
	})
	u.check("a shell beside them", func(u *user) {
		u.press("F6", "F6", "F6")
		u.press("Alt+T")
		u.sees("button", "Open bash in app")
		u.click("button", "Open bash in app")
		u.reads("terminal", bash, "$")
		u.types("echo works")
		u.press("Enter")
		u.writes("\nworks\n")
		u.press("Ctrl+Shift+M", "Alt+J")
		u.isAt("terminal", bash)
		shot("shell-below")
	})
	port := ""
	u.check("a forward to it", func(u *user) {
		srv := httptest.NewServer(http.NotFoundHandler())
		port = srv.URL[strings.LastIndex(srv.URL, ":")+1:]
		srv.Close()
		u.press("Ctrl+Shift+M", "Alt+P")
		shot("forwards")
		u.press("Alt+Left")
		u.sees("group", "Pod "+name)
		u.click("button", "Forward Port")
		u.sees("dialog", "Forward a port of Pod "+name)
		u.isAt("textbox", "Its port")
		u.press("Ctrl+A")
		u.types("8080")
		u.press("Tab")
		u.types(port)
		shot("forward")
		u.press("Enter")
		u.misses("dialog", "…")
	})
	u.check("its YAML is edited", func(u *user) {
		u.click("tab", "YAML")
		u.sees("textarea", "YAML of Pod "+name)
		u.press("Ctrl+E")
		u.sees("button", "Stop editing")
		u.press("Ctrl+End")
		u.types("# seen today")
		shot("edit")
		u.click("item", pod(3))
		u.sees("dialog", "Discard your changes?")
		shot("question")
		u.press("Escape")
		testza.AssertEqual(t, u.client.page.o.Seen.Record.UID, u.client.listOf.Table.Opened(), "the row of the open pod, not the clicked one")
		u.press("Ctrl+S")
		u.sees("text", "Saved at…")
		shot("saved")
	})
	u.check("a manifest is applied", func(u *user) {
		u.desk.clipboard = twoObjects
		u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
		u.sees("group", "Apply 2 objects to prod?")
		shot("apply")
		u.click("button", "Apply 2 objects")
		u.sees("group", "Applied in prod")
		shot("applied")
		u.press("Escape")
		u.misses("dialog", "…")
	})
	u.check("the events", func(u *user) {
		prod.WriteEvents(uitest.Event{Name: "one", Type: "Warning", Reason: "BackOff", Object: "Pod/" + name, Message: "Back-off restarting failed container"})
		u.click("treeitem", "Event Stream")
		u.reads("item", "one", "Reason BackOff")
		shot("events")
		u.press("Alt+Left")
		u.sees("grid", "Pods")
	})
	u.check("the page of a plugin", func(u *user) {
		u.click("treeitem", "Workloads, from plugins")
		u.click("treeitem", "Kit page. From the plugin kit")
		u.isAt("group", "Page Everything")
		shot("plugin")
	})
	var logs, shell *user
	u.check("log and shell in windows, over a page of a plugin", func(u *user) {
		u.click("tab", "Logs of "+name+", all containers, prod")
		u.press("Alt+W")
		logs = u.opened()
		u.click("tab", "Terminal of "+name+", app, prod")
		u.isAt("terminal", bash)
		u.press("Ctrl+Shift+M", "Alt+W")
		shell = u.opened()
		logs.TB, shell.TB = t, t // they go on in the next ones
		app.Write("later")
		logs.reads("textarea", log, "62 lines")
		shell.isAt("terminal", bash)
		shot("without-panel")
		logs.shot("day-window-logs")
		shell.shot("day-window-shell")
	})
	u.check("the cluster is away for a while", func(u *user) {
		prod.Net.Refuse()
		u.press("Alt+Left")
		u.sees("button", "Connection: unreachable. What can be done")
		u.sees("group", "The port-forward of Pod "+name+":8080 tries again: cluster \"prod\" is unreachable…")
		shot("outage")
		logs.shot("day-window-logs-outage")
		shell.shot("day-window-shell-outage")
		prod.Net.Restore()
		u.misses("button", "Connection: unreachable. What can be done")
		u.reads("grid", "Pods", "Live")
		app.Write("back")
		logs.reads("textarea", log, "63 lines")
		shot("back")
	})
	u.check("the desktop app makes it read-only", func(u *user) {
		shell.click("button", "Open it again") // the outage ended it
		shell.reads("terminal", "bash in app, 2 of pod "+name, "$")
		settings(t, `{"schemaVersion":1,"clusters":{"`+string(prod.ID)+`":{"readOnly":true}}}`)
		u.sees("group", "Not possible: cluster prod is read-only in your settings")
		shell.sees("button", "Open it again")
		u.until("the end of the shell", func() bool { return prod.Shells.Running() == 0 })
		shot("read-only")
		shell.shot("day-window-shell-read-only")
		u.click("item", pod(2))
		shot("read-only-pod")
	})
	u.check("the day is over", func(u *user) {
		logs.press("Alt+J")
		logs.shut()
		u.isAt("textarea", log)
		shell.press("Ctrl+W")
		shell.shut()
		gui.DispatchCloseRequest(u.w)
		shot("end")
		testza.AssertTrue(t, u.w.CloseRequested(), "nothing runs any more")
	})
}
