package app

import (
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The next start is where the last run ended.
func TestRestore(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(300), "staging": uitest.Pods(7)})
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "300 items, Live")
	u.types("/ns:ns-001 ")
	u.press("Escape")
	u.reads("grid", "Pods", "100 items, Live")
	u.w.SetFocus(listID + ":rows")
	u.press("Home", "PageDown", "PageDown", "PageDown")
	testza.AssertGreater(t, u.client.list.T.Top(), 500.0)
	name := u.items()[3]
	u.clickWith(gui.MouseRight, "item", name)
	u.click("menuitem", "Logs in the bottom panel")
	u.sees("tab", "Logs of "+name+", app, prod")
	u.click("item", name)
	u.sees("group", "Overview of Pod "+name)
	u.click("tab", "YAML")
	u.client.reads("yaml")
	u.press("Alt+Enter")
	place, top := u.client.sh.Place(), u.client.list.T.Top()
	testza.AssertTrue(t, place.Full)
	u.client.close()

	u = start(t, m)
	u.sees("textarea", "YAML of Pod "+name)
	testza.AssertEqual(t, place, u.client.sh.Place())
	u.sees("tab", "Logs of "+name+", app, prod")
	u.press("Alt+Enter")
	u.reads("grid", "Pods", "100 items, Live")
	u.settle()
	testza.AssertEqual(t, top, u.client.list.T.Top())
	u.press("Escape")
	u.isAt("grid", "Pods")

	u.check("no shell is started by itself", func(u *user) {
		u.click("item", name)
		u.click("tab", "Terminal")
		u.client.close()
		u = start(t, m)
		u.sees("group", "Overview of Pod "+name)
		u.until("the end of the shell from before", func() bool { return m.Clusters["prod"].Shells.Running() == 0 })
		u.settle()
		testza.AssertEqual(t, 0, m.Clusters["prod"].Shells.Running())
		u.client.close()
	})
}

// What was disconnected stays so.
func TestRestore_ConnectsNothingThatWasDisconnected(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.click("item", "pod-0000029")
	u.sees("group", "Overview of Pod pod-0000029")
	id := u.client.id("prod")
	u.client.b.Disconnect(id) // and it stays on screen
	u.sees("text", "prod is not connected")
	u.client.close()

	u = start(t, m)
	u.sees("text", "prod is not connected")
	testza.AssertEqual(t, shell.Place{Context: id, GVR: "core.v1.pods"}, u.client.sh.Place())
	kc, _ := u.client.sh.Snapshot().Context(id)
	testza.AssertEqual(t, cluster.StatusDisconnected, kc.Status)
	u.press("Enter")
	u.reads("grid", "Pods", "30 items, Live")
}
