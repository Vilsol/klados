package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/fakecluster/podexec"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The checks of docs/NATIVE_PORT_PLAN.md 2.10, by their numbers there. The
// steps are those of a user (user_test.go); what happens in a cluster is done
// to it.

func pod(i int) string { return fmt.Sprintf("pod-%07d", i) }

func podsDown(i int) string { return pod(manyPods - 1 - i) }

// seesRows waits for the rows in view to be those from row at of a list, whose
// row i has the name name(i), without a gap.
func (u *user) seesRows(at int, name func(i int) string) {
	u.Helper()
	u.until(fmt.Sprintf("%s and those after it", name(at)), func() bool {
		rows := u.items()
		for i, row := range rows {
			if row != name(at+i) {
				return false
			}
		}
		return len(rows) > 10
	})
}

// seesTheEnd waits for the rows in view to be the last of n.
func (u *user) seesTheEnd(n int) {
	u.Helper()
	u.until("the end of the list", func() bool {
		rows := u.items()
		return len(rows) > 10 && rows[len(rows)-1] == pod(n-1)
	})
	u.seesRows(n-len(u.items()), pod)
}

func (u *user) counts(n int) {
	u.Helper()
	u.reads("grid", "Pods", " "+list.Count(n)+" items, Live") // 31 is not 1
}

func must(t testing.TB, err error) {
	t.Helper()
	testza.AssertNoError(t, err)
}

func TestChecks1To5(t *testing.T) {
	const pods, scroll = synthetic.GVRPods, "Scroll up and down"
	u := start(t, uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(manyPods)}))
	prod := u.client.m.Clusters["prod"].API

	u.check("1 the list has every pod", func(u *user) {
		u.patience *= 5
		u.click("item", "prod")
		u.counts(manyPods)
		testza.AssertGreater(u, len(u.items()), 10)
	})

	u.check("2 the middle and the end have real rows", func(u *user) {
		u.click("button", "Name")
		u.reads("button", "Name", "sorted upwards")
		u.seesRows(0, pod)
		u.drag("scrollbar", scroll, spot{0.5, 0.02}, spot{0.5, 0.5})
		var at int
		u.until("the middle", func() bool {
			rows := u.items()
			if len(rows) == 0 {
				return false
			}
			_, err := fmt.Sscanf(rows[0], "pod-%d", &at)
			return err == nil && at > manyPods*2/5 && at < manyPods*3/5
		})
		u.seesRows(at, pod)
		u.drag("scrollbar", scroll, spot{0.5, 0.5}, spot{0.5, 1.5})
		u.seesTheEnd(manyPods)
		u.isAt("grid", "Pods")
		u.press("Home")
		u.seesRows(0, pod)
		u.press("End")
		u.seesTheEnd(manyPods)
		u.press("Home")
	})

	u.check("3 sorted by name the other way, and by restarts", func(u *user) {
		u.click("button", "Name")
		u.reads("button", "Name", "sorted downwards")
		u.press("Home")
		u.seesRows(0, podsDown)
		for _, i := range []int{777, 777, 4242} {
			must(u, prod.Update(pods, i))
		}
		u.click("button", "Restarts")
		u.click("button", "Restarts")
		u.reads("button", "Restarts", "sorted downwards")
		u.press("Home")
		u.until("the pods that restarted", func() bool {
			rows := u.items()
			return len(rows) > 2 && rows[0] == pod(777) && rows[1] == pod(4242)
		})
		u.reads("item", pod(777), "Restarts 2")
		u.reads("item", pod(4242), "Restarts 1")
		u.click("button", "Name")
		u.press("Home")
		u.seesRows(0, pod)
	})

	u.check("4 a filter leaves the rows that match", func(u *user) {
		u.types("/")
		u.isAt("textbox", "Filter Pods")
		u.types("pod-000123")
		u.counts(10)
		u.until("the ten", func() bool { return strings.Join(u.items(), " ") == strings.Join(names(1230, 1240), " ") })
		u.click("button", "Clear")
		u.counts(manyPods)
		u.isAt("grid", "Pods")
	})

	u.check("5 pods that go and come at the source show by themselves", func(u *user) {
		u.press("Home")
		u.seesRows(0, pod)
		must(u, prod.Delete(pods, 1))
		u.counts(manyPods - 1)
		u.seesRows(0, func(i int) string { return pod(i + min(i, 1)) })
		must(u, prod.Create(pods, 1))
		u.seesRows(0, pod)
		must(u, prod.Create(pods, manyPods))
		u.counts(manyPods + 1)
		u.press("End")
		u.seesTheEnd(manyPods + 1)
		must(u, prod.Delete(pods, manyPods))
		u.seesTheEnd(manyPods)
		u.counts(manyPods)
	})
}

// Read on purpose otherwise than in the web app: the YAML never changes under
// the reader. It says that there is something newer, and they ask for it.
func TestCheck6(t *testing.T) {
	const pods = synthetic.GVRPods
	u := start(t, uitest.New(t, two()))
	prod := u.client.m.Clusters["prod"].API
	yaml := func() string {
		u.click("textarea", "YAML of Pod "+pod(5))
		u.press("Ctrl+A", "Ctrl+C")
		return u.desk.clipboard
	}

	u.click("item", "prod")
	u.click("button", "Name")
	u.click("item", pod(5))
	u.sees("group", "Pod "+pod(5))
	u.click("tab", "YAML")
	testza.AssertContains(t, yaml(), ":1.0.0")
	u.sees("text", "Read at…")

	must(t, prod.Update(pods, 5))
	u.reads("item", pod(5), "Restarts 1")
	u.sees("text", "Changed since it was read at…")
	testza.AssertContains(t, yaml(), ":1.0.0", "what is read stays")
	u.click("button", "Refresh")
	u.sees("text", "Read at…")
	testza.AssertContains(t, yaml(), ":1.1.0")

	must(t, prod.Delete(pods, 5))
	u.sees("text", "Deleted from the cluster. Read at…")
	u.misses("item", pod(5))
	testza.AssertContains(t, yaml(), ":1.1.0", "what is gone can still be read")
	must(t, prod.Create(pods, 5))
	u.sees("text", "Deleted and created again since it was read at…")
	u.sees("item", pod(5))
	u.press("Escape", "Escape") // the selection, the object
	u.misses("group", "Pod "+pod(5))
	u.isAt("grid", "Pods")
}

func names(from, to int) []string {
	var out []string
	for ; from < to; from++ {
		out = append(out, pod(from))
	}
	return out
}

func TestCheck7(t *testing.T) {
	m := uitest.New(t, two())
	m.Clusters["prod"].WriteEvents(uitest.Event{Name: "other.1", Reason: "Killing", Object: "Pod/other", UID: "another", Message: "not of this pod"})
	u := start(t, m)
	u.click("item", "prod")
	u.counts(30)
	u.click("button", "Name")
	u.click("item", pod(3))
	u.sees("group", "Overview of Pod "+pod(3))
	key, _ := u.client.list.T.SelectedInList()
	m.Clusters["prod"].WriteEvents(uitest.Event{Name: "mine.1", Type: "Warning", Reason: "BackOff", Object: "Pod/" + pod(3), UID: key.UID, Message: "restarting failed container"})
	u.click("tab", "Events")
	u.sees("text", "restarting failed container")
	testza.AssertNotContains(t, u.outline(), "not of this pod")

	u.click("button", "Namespaces: All namespaces")
	for _, ns := range []string{"ns-000", "ns-001", "ns-002"} {
		u.sees("item", ns)
	}
}

// Check 15: nothing is loaded anew by these keys, and what has the keyboard gets
// them.
func TestCheck15(t *testing.T) {
	u, prod, name := operator(t)
	table, asked := u.client.list.T, len(prod.Asked())
	u.click("grid", "Pods")
	u.press("F5", "Ctrl+R")
	u.counts(3)
	testza.AssertTrue(t, table == u.client.list.T)
	for _, what := range prod.Asked()[asked:] {
		testza.AssertNotEqual(t, "GET /api/v1/pods", what)
	}
	prod.Shells.Run(func(s *podexec.Shell) int {
		in := make([]byte, 64)
		for {
			n, err := s.In.Read(in)
			if err != nil {
				return 0
			}
			fmt.Fprintf(s.Out, "got %q\r\n", in[:n])
		}
	})
	u.click("item", name)
	u.press("Alt+T")
	u.isAt("button", "Open bash in app")
	u.press("Enter")
	u.isAt("textarea", "bash in app of pod "+name)
	u.press("F5", "Ctrl+R")
	u.until("the keys to reach the program", func() bool {
		text := u.shellText()
		return strings.Contains(text, `\x1b[15~`) && strings.Contains(text, `\x12`)
	})
}

// Check 32: what failed is said in the words of the server.
func TestCheck32(t *testing.T) {
	u := start(t, uitest.New(t, two()))
	u.click("item", "prod")
	u.counts(30)
	u.click("button", "Name")
	// It is gone, and the list has not heard of it.
	must(t, u.client.m.Clusters["prod"].API.DeleteUnseen(pods, 3))
	u.clickWith(gui.MouseRight, "item", pod(3))
	u.click("menuitem", "Copy YAML")
	u.sees("group", "The YAML of "+pod(3)+" could not be read: …")
	said := u.wait("group", "The YAML of "+pod(3)+" could not be read: …", "in view", func(h thing) bool { return !h.hidden }).Label
	testza.AssertContains(t, said, `pods "`+pod(3)+`" not found`)
	testza.AssertEqual(t, "", u.desk.clipboard)
}

// Check 43: a pod that is opened is read alone.
func TestCheck43(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	configured(t, m, detailsWanted)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Details not loaded")
	u.click("item", pod(15))
	u.sees("group", "Overview of Pod "+pod(15))
	u.sees("group", "Node") // which the names alone do not say
	u.reads("grid", "Pods", "30 items, Details not loaded")
	u.reads("item", pod(14), "details not loaded")
}

// Checks 30 and 35: the YAML of a row stays in the bottom panel while the user goes
// elsewhere, and is only read there. That of a Secret has its values.
func TestChecks30And35(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{pods: 30, synthetic.GVRSecrets: 3}, Namespaces: 1}})
	m.AllowWrites = true
	u := start(t, m)
	u.click("item", "prod")
	u.counts(30)
	u.client.sh.OpenKind(synthetic.GVRSecrets)
	u.reads("grid", "Secrets", " 3 items, Live")
	secret := u.items()[0]
	u.clickWith(gui.MouseRight, "item", secret)
	u.click("menuitem", "View YAML in the bottom panel")
	u.isAt("textarea", "YAML of Secret "+secret)
	u.press("Ctrl+A", "Ctrl+C")
	testza.AssertContains(t, u.desk.clipboard, "kind: Secret")
	testza.AssertNotContains(t, u.desk.clipboard, "data: {}")
	u.off("button", "Edit: it is edited on the page of the object")

	u.client.sh.OpenKind(pods)
	u.counts(30)
	u.click("button", "Name")
	u.click("item", pod(3))
	u.press("Ctrl+K")
	u.types("yaml of the object in the bottom")
	u.press("Enter")
	u.isAt("textarea", "YAML of Pod "+pod(3))
	u.sees("tab", "YAML of "+secret+", Secret, prod")
	must(t, m.Clusters["prod"].API.Update(pods, 3))
	u.sees("text", "Changed since it was read at…")
	u.client.shot("bottom-yaml", 1)
	u.press("Ctrl+W")
	u.isAt("textarea", "YAML of Secret "+secret)
	u.press("Ctrl+W")
	u.misses("group", "Bottom panel")
}
