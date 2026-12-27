package app

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// observer is a user at the list of pods of a cluster with a Prometheus that
// knows two containers of each.
func observer(t *testing.T) (u *user, prom *uitest.Prometheus, pod string) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(3)})
	prom = uitest.NewPrometheus(t, "app", "sidecar")
	u = start(t, m)
	prod := m.Clusters["prod"]
	prod.UsePrometheus(t, u.client.svc, prom)
	u.click("item", "prod")
	_, pod = prod.Pod(0)
	u.sees("item", pod)
	return u, prom, pod
}

// said is what a screen reader has to say of a chart.
func said(u *user, chart string) string {
	u.Helper()
	return u.wait("image", chart, "there", func(thing) bool { return true }).Description
}

// The metrics of a pod without a mouse: its tab, the values at a time, another
// range, a zoom, a table.
func TestMetricsByKeyboard(t *testing.T) {
	u, prom, pod := observer(t)
	u.click("item", pod)
	u.click("tab", "Metrics")
	u.reads("image", "CPU Usage", "app: ")
	u.reads("image", "Memory Usage", "Limit app: 512 MiB.")
	u.sees("text", "prometheus")
	testza.AssertEqual(t, []string{"900"}, prom.Ranges())

	u.check("the values at a time", func(u *user) {
		u.press("Tab")
		u.isAt("button", "Show the last 15m")
		for u.at() != "CPU Usage" {
			u.press("Tab")
		}
		u.press("Left")
		last := said(u, "CPU Usage")
		testza.AssertRegexp(u, `^\d\d:\d\d:\d\d, app [\d.]+m, sidecar [\d.]+m$`, last)
		u.press("Left")
		before := said(u, "CPU Usage")
		testza.AssertTrue(u, isEarlier(before, last), before, last)
		u.press("Home")
		testza.AssertTrue(u, isEarlier(said(u, "CPU Usage"), before))
	})
	u.check("a zoom of all charts", func(u *user) {
		all := said(u, "Memory Usage")
		u.types("+")
		u.sees("button", "Reset zoom of Memory Usage")
		testza.AssertNotEqual(u, all, said(u, "Memory Usage"))
		u.press("Escape")
		u.misses("button", "Reset zoom of Memory Usage")
		u.sees("tab", "Metrics")
	})
	u.check("a table", func(u *user) {
		u.press("Shift+Tab")
		u.isAt("button", "Show CPU Usage as a table")
		u.press("Enter")
		u.reads("grid", "CPU Usage", "rows, the newest first")
		u.isAt("button", "Show CPU Usage as a chart")
		u.press("Enter")
		u.sees("image", "CPU Usage")
	})
	u.check("another range", func(u *user) {
		u.click("button", "Show the last 6h")
		u.until("6 hours", func() bool { return prom.Ranges()[len(prom.Ranges())-1] == "21600" })
		u.wait("button", "Show the last 6h", "chosen", func(h thing) bool { return h.State.Has(gui.AccessStateSelected) })
	})
	u.check("the next pod keeps the tab and the range", func(u *user) {
		u.press("Escape", "Down", "Enter")
		u.reads("image", "CPU Usage", "app: ")
		testza.AssertEqual(u, "21600", prom.Ranges()[len(prom.Ranges())-1])
	})
}

// isEarlier compares the times that two texts begin with, also around midnight.
func isEarlier(a, b string) bool {
	from, errA := time.Parse(time.TimeOnly, a[:len(time.TimeOnly)])
	to, errB := time.Parse(time.TimeOnly, b[:len(time.TimeOnly)])
	ago := (to.Sub(from) + 24*time.Hour) % (24 * time.Hour)
	return errA == nil && errB == nil && ago > 0 && ago < 12*time.Hour
}

// A Prometheus that takes its time holds nothing up, and nobody asks it for what
// nobody looks at.
func TestMetrics_SlowAndHidden(t *testing.T) {
	u, prom, pod := observer(t)
	left, release := prom.Slow()
	defer release()
	u.click("item", pod)
	u.click("tab", "Metrics")
	u.sees("group", "Loading metrics…")
	gone := func() bool {
		select {
		case <-left:
			return true
		default:
			return false
		}
	}
	u.click("tab", "Overview")
	u.until("nobody to wait for the answer", gone)
	u.sees("text", pod)
	asked := len(prom.Ranges())
	u.settle()
	testza.AssertLen(t, prom.Ranges(), asked)
	u.click("tab", "Metrics")
	u.until("another question", func() bool { return len(prom.Ranges()) > asked })
	u.press("Escape") // closes the object
	u.until("nobody to wait for the answer", gone)
	release()
	u.click("item", pod)
	u.reads("image", "CPU Usage", "app: ")
}

// Of many containers the first are shown, and the others when they are wanted.
func TestMetrics_OfManyContainers(t *testing.T) {
	u, prom, pod := observer(t)
	for i := range 23 {
		prom.Names = append(prom.Names, fmt.Sprint("worker-", i))
	}
	u.click("item", pod)
	u.click("tab", "Metrics")
	u.reads("image", "CPU Usage", "app: ")
	there := func(name string) bool { return u.count(name) > 0 }
	testza.AssertTrue(t, there("CPU of worker-7") && !there("CPU of worker-8"))
	testza.AssertTrue(t, there("worker-9") && !there("worker-10"), "the legend of the first chart")
	more := u.client.page.open[detail.Metrics].FocusID() + ":more"
	for range 2 {
		testza.AssertNoError(t, u.w.TestFocus(more))
		u.press("Enter")
	}
	testza.AssertTrue(t, there("CPU of worker-22"))
	testza.AssertFalse(t, there("Show 10 more of 25"))
}

func TestMetrics_AnOutage(t *testing.T) {
	u, _, pod := observer(t)
	u.click("item", pod)
	u.click("tab", "Metrics")
	u.reads("image", "CPU Usage", "app: ")
	net := u.client.m.Clusters["prod"].Net
	net.Refuse()
	u.until("the page to say so", func() bool { return u.client.shows("last known state") })
	u.reads("image", "CPU Usage", "app: ")
	u.click("button", "Show the last 1h")
	u.misses("text", "Loading…")
	testza.AssertFalse(t, u.client.shows("Failed to fetch"))
	net.Restore()
	u.until("the cluster", func() bool { return !u.client.shows("last known state") })
}

func TestMetrics_WithoutSources(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(3)})
	u := start(t, m)
	u.click("item", "prod")
	_, pod := m.Clusters["prod"].Pod(0)
	u.click("item", pod)
	u.click("tab", "Metrics")
	u.sees("group", "No metrics sources available Install metrics-server or configure a Prometheus endpoint to enable metrics.")
	u.misses("button", "Show the last 1h")
}

func TestMetrics_OfMetricsServer(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(3)})
	m.Clusters["prod"].ServeMetrics("app")
	u := start(t, m)
	u.click("item", "prod")
	_, pod := m.Clusters["prod"].Pod(0)
	u.click("item", pod)
	u.click("tab", "Metrics")
	u.reads("image", "CPU Usage", "app: 250m at the end")
	u.sees("text", "metrics-server (live only)")
	u.misses("button", "Show the last 1h")
	u.click("button", "The axes begin at zero")
	u.sees("button", "The axes are as narrow as the values")
}

func TestScreensOfMetrics(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	for _, s := range []struct {
		name          string
		theme         gui.Theme
		width, height int
		full          bool
		scale         float32
		sources       string
	}{
		{"dark", look.ThemeDark, 1500, 1300, true, 1, "prometheus"}, {"light", look.ThemeLight, 1500, 1300, true, 1, "prometheus"}, {"beside", look.ThemeDark, 1280, 1000, false, 1, "prometheus"},
		{"sharp", look.ThemeLight, 700, 500, true, 2, "prometheus"}, {"live", look.ThemeLight, 900, 800, true, 1, "metrics-server"}, {"none", look.ThemeDark, 1280, 600, false, 1, ""},
	} {
		m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(3)})
		r := open(t, m, s.width, s.height)
		r.w.SetTheme(s.theme)
		_, err := soft.NewRenderer(r.w, s.scale)
		testza.AssertNoError(t, err)
		switch s.sources {
		case "prometheus":
			m.Clusters["prod"].UsePrometheus(t, r.svc, uitest.NewPrometheus(t, "app", "sidecar"))
		case "metrics-server":
			m.Clusters["prod"].ServeMetrics("app")
		}
		r.sh.OpenCluster(r.id("prod"))
		r.rows(3)
		r.chosen[synthetic.GVRPods] = detail.Metrics
		r.sh.OpenObject(r.nth(synthetic.GVRPods, 0))
		r.reads(detail.Metrics)
		r.sh.SetFull(s.full)
		r.shot("metrics-"+s.name, s.scale)
	}
}
