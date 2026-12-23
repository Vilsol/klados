package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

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
