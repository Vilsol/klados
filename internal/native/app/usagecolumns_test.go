package app

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The use of CPU and memory in the lists of pods and nodes: asked for once for
// all rows in view, and only while they are.
func TestUsageInTheLists(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(300)})
	prom := uitest.NewPrometheus(t)
	u := start(t, m)
	u.client.resize(1700, 800)
	m.Clusters["prod"].UsePrometheus(t, u.client.svc, prom)
	u.click("item", "prod")
	u.counts(300)
	u.until("the columns, which nobody had to choose", func() bool { return slices.Contains(u.titles(), "CPU") && slices.Contains(u.titles(), "Memory") })
	// Before that it may have been asked about rows that are there while the list fills.
	var asked [][]string
	u.until("the use of a pod", func() bool {
		asked = slices.DeleteFunc(slices.Clone(prom.Rows()), func(rows []string) bool { return !slices.Contains(rows, pod(299)) })
		return len(asked) > 0
	})
	u.reads("item", pod(299), "CPU ")
	first := asked[0]
	testza.AssertEqual(t, u.items(), first[:len(u.items())], "one question about what is in view")
	testza.AssertTrue(t, len(first) <= len(u.items())+1)
	n := len(prom.Rows())

	u.check("the rows scrolled to are asked about once", func(u *user) {
		u.isAt("grid", "Pods")
		u.press("End")
		u.until("another question", func() bool { return len(prom.Rows()) > n })
		u.reads("item", pod(0), "CPU ")
		testza.AssertLen(u, prom.Rows(), n+1)
	})
	u.check("no question while something else is there", func(u *user) {
		list := u.client.sh.List().Table
		now := u.client.now()
		u.client.sh.OpenKind(synthetic.GVRDeployments)
		u.sees("grid", "Deployments")
		testza.AssertTrue(u, list.Wake().IsZero() || list.Wake().After(now))
		testza.AssertLen(u, prom.Rows(), n+1)
	})
	u.check("nor without a source", func(u *user) {
		u.client.close()
		u = start(u, uitest.New(u, two()))
		u.client.resize(1700, 800)
		u.click("item", "prod")
		u.counts(30)
		u.press("Alt+O")
		u.types("mem")
		u.click("item", "Memory, hidden")
		u.press("Escape")
		table := u.client.sh.List().Table
		u.until("why there is nothing", func() bool { return strings.Contains(table.Tip(0, len(table.Columns())-1), "No metrics sources") })
		u.reads("text", "Memory", "cannot be sorted. No metrics sources available. Install")
		u.point("text", "Memory")
		u.sees("group", "No metrics sources available.…")
	})
}

// The pod that uses most is on top, wherever it was.
func TestSortByUse(t *testing.T) {
	config := uitest.Pods(300)
	config.Metrics = true
	m := uitest.New(t, map[string]synthetic.Config{"prod": config})
	api := m.Clusters["prod"].API
	for i := range 300 {
		api.Uses(pod(i), 0.001, 64<<20)
	}
	api.Uses(pod(7), 3.5, 100<<20)
	api.Uses(pod(150), 1.25, 200<<20)
	api.Uses(pod(299), 0.75, 3<<30)
	api.Uses(pod(5), -1, 0)
	u := start(t, m)
	u.client.resize(1700, 800)
	u.click("item", "prod")
	u.counts(300)

	u.check("the most first, with a click", func(u *user) {
		u.click("button", "CPU")
		u.until("the order", func() bool {
			at := u.items()
			return len(at) > 3 && slices.Equal(at[:3], []string{pod(7), pod(150), pod(299)})
		})
		u.reads("button", "CPU", "sorted downwards")
		u.reads("item", pod(7), "CPU 3.5")
		u.reads("item", pod(150), "CPU 1.25")
		u.reads("item", pod(150), "Memory 200 MiB")
	})
	u.check("and the least with the next", func(u *user) {
		u.click("button", "CPU")
		u.until("the order", func() bool { return len(u.items()) > 0 && u.items()[0] != pod(7) })
		u.reads("button", "CPU", "sorted upwards")
		u.isAt("grid", "Pods")
		u.press("End")
		u.until("the last ones", func() bool { at := u.items(); return at[len(at)-1] == pod(5) && at[len(at)-2] == pod(7) })
		testza.AssertFalse(u, strings.Contains(u.wait("item", pod(5), "", func(thing) bool { return true }).Description, "CPU"))
	})
	u.check("by memory with the keyboard", func(u *user) {
		u.w.SetFocus(listID + ":col:" + metrics.CPUColumn)
		u.press("Right", "Enter")
		u.until("the order", func() bool { at := u.items(); return len(at) > 2 && at[0] == pod(299) && at[1] == pod(150) })
		u.reads("button", "Memory", "sorted downwards")
		u.reads("item", pod(299), "Memory 3 GiB")
	})
	u.check("in a narrow window it stays in view", func(u *user) {
		u.client.resize(700, 800)
		u.until("the columns", func() bool {
			at := u.titles()
			return len(at) > 3 && slices.Equal(at[:3], []string{"Name", "Status", "Memory"}) && at[len(at)-1] == "CPU"
		})
	})
	testza.AssertTrue(t, api.Measured() < 8, "one question for the list and its rows: %d", api.Measured())
}

// How they look (NATIVE_SCREENSHOTS).
func TestScreensOfUsage(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(300)})
			settings(t, `{"theme":"`+theme+`"}`)
			u := start(t, m)
			m.Clusters["prod"].UsePrometheus(t, u.client.svc, uitest.NewPrometheus(t))
			u.client.resize(1700, 800)
			u.click("item", "prod")
			u.reads("item", pod(299), "CPU ")
			u.client.shot("usage-"+theme, 1)
			for _, by := range metrics.UsageColumns {
				u.client.resize(1700, 800)
				u.click("button", by.Name)
				u.client.resize(1280, 800)
				u.reads("button", by.Name, "sorted downwards")
				u.until("the order, and the lines", func() bool {
					table, lines := u.client.sh.List().Table, 0
					table.Rows(func(_ int, _ float32, r *list.Row) {
						if r != nil && slices.ContainsFunc(r.Cells, func(c list.Cell) bool { return len(c.Line) > 0 }) {
							lines++
						}
					})
					says, _ := table.Order()
					return says == "" && lines > 10
				})
				u.settle()
				u.client.shot("by-"+strings.ToLower(by.Name)+"-1280-"+theme, 1)
				u.client.resize(700, 800)
				u.settle()
				u.client.shot("by-"+strings.ToLower(by.Name)+"-700-"+theme, 1)
			}
		})
	}
}
