package app

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The use of CPU and memory in the lists of pods and nodes: asked for once for
// all rows in view, and only while they are.
func TestUsageInTheLists(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(300)})
	prom := uitest.NewPrometheus(t)
	u := start(t, m)
	m.Clusters["prod"].UsePrometheus(t, u.client.svc, prom)
	u.click("item", "prod")
	u.counts(300)
	testza.AssertFalse(t, slices.Contains(u.titles(), "CPU"))
	testza.AssertLen(t, prom.Rows(), 0)

	u.press("Alt+O")
	u.types("cpu")
	u.click("item", "CPU, hidden")
	u.press("Escape")
	u.until("the use of a pod", func() bool { return len(prom.Rows()) == 1 })
	u.reads("item", pod(299), "CPU ")
	first := prom.Rows()[0]
	testza.AssertEqual(t, u.items(), first[:len(u.items())], "one question about what is in view")
	testza.AssertTrue(t, len(first) <= len(u.items())+1)

	u.check("the rows scrolled to are asked about once", func(u *user) {
		u.isAt("grid", "Pods")
		u.press("End")
		u.reads("item", pod(0), "CPU ")
		testza.AssertLen(u, prom.Rows(), 2)
	})
	u.check("no question while something else is there", func(u *user) {
		list := u.client.sh.List().Table
		now := u.client.now()
		u.client.sh.OpenKind(synthetic.GVRDeployments)
		u.sees("grid", "Deployments")
		testza.AssertTrue(u, list.Wake().IsZero() || list.Wake().After(now))
		testza.AssertLen(u, prom.Rows(), 2)
	})
	u.check("nor without a source", func(u *user) {
		u.client.close()
		u = start(u, uitest.New(u, two()))
		u.click("item", "prod")
		u.counts(30)
		u.press("Alt+O")
		u.types("mem")
		u.click("item", "Memory, hidden")
		u.press("Escape")
		table := u.client.sh.List().Table
		u.until("why there is nothing", func() bool { return strings.Contains(table.Tip(0, len(table.Columns())-1), "No metrics sources") })
	})
}

// How they look (NATIVE_SCREENSHOTS).
func TestScreensOfUsage(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(300)})
			settings(t, `{"theme":"`+theme+`","columnPrefs":{"core.v1.pods":{"order":["Name","Status","usage:cpu","usage:memory","Age"],"pinned":["Name"],"knownColumns":["Namespace","Ready","Containers","Restarts","Controlled By"]}}}`)
			u := start(t, m)
			m.Clusters["prod"].UsePrometheus(t, u.client.svc, uitest.NewPrometheus(t))
			u.click("item", "prod")
			u.reads("item", pod(299), "CPU ")
			u.client.shot("usage-"+theme, 1)
		})
	}
}
