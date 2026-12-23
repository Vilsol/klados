package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// The twins: two contexts called prod, each of a cluster of its own. The one of
// work.yaml has a pod more, onlyOnTwin.
const (
	first      = "prod · config"
	twin       = "prod · work.yaml"
	onlyOnTwin = 30
)

// twins is a machine with them, and "other" in work.yaml. The cluster of the twin
// is that called "twin".
func twins(t *testing.T) *uitest.Machine {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30), "twin": uitest.Pods(31), "other": uitest.Pods(5)})
	m.WriteKubeconfig(t, "prod")
	work := filepath.Join(filepath.Dir(m.Kubeconfig), "work.yaml")
	writeWork(t, m, map[string]string{"prod": "twin", "other": "other"})
	t.Setenv("KUBECONFIG", m.Kubeconfig+string(os.PathListSeparator)+work)
	return m
}

// writeWork replaces work.yaml by one with these contexts and their clusters.
func writeWork(t *testing.T, m *uitest.Machine, contexts map[string]string) {
	urls := map[string]string{}
	for name, c := range contexts {
		urls[name] = m.Clusters[c].Net.URL()
	}
	must(t, os.Rename(clustertest.Kubeconfig(t, "{}", urls), filepath.Join(filepath.Dir(m.Kubeconfig), "work.yaml")))
}

var anID = regexp.MustCompile(`\bk[0-9a-f]{10}\b`)

// noID: what is on screen, or read out, names contexts by what the user calls
// them.
func (u *user) noID() {
	u.Helper()
	testza.AssertEqual(u, "", anID.FindString(u.outline()+strings.Join(u.client.texts(), "\n")), "an id is on screen")
}

func (u *user) isIn(name string) {
	u.Helper()
	u.sees("button", "Cluster "+name+", connected. Switch cluster")
}

func TestChecks47To60(t *testing.T) {
	m := twins(t)
	m.AllowWrites = true
	m.Clusters["twin"].WriteEvents(uitest.Event{Name: "web.1", Reason: "Pulled", Object: "Pod/web-1", Message: "seen by the twin"})
	u := start(t, m)

	u.check("47 both are listed, told apart by their file and never by id", func(u *user) {
		for _, name := range []string{first, twin, "other"} {
			u.reads("item", name, "not connected")
		}
		u.noID()
	})

	u.check("48 the palette connects the one that was picked by its name, and only it", func(u *user) {
		u.press("Ctrl+K")
		u.types("prod work")
		u.sees("item", twin+", Cluster not connected")
		u.press("Enter")
		u.isIn(twin)
		u.counts(31)
		u.press("Alt+Home")
		u.reads("item", twin, "connected")
		u.reads("item", first, "not connected")
	})

	u.check("49 each opens from the list of clusters and has its own pods", func(u *user) {
		for name, n := range map[string]int{twin: 31, first: 30} {
			u.press("Alt+Home")
			u.click("item", name)
			u.isIn(name)
			u.counts(n)
			u.noID()
		}
	})

	u.check("50 the twin's own pod opens, and is not there under the other", func(u *user) {
		u.press("Alt+C")
		u.types("work.yaml")
		u.press("Enter")
		u.isIn(twin)
		u.counts(31)
		u.types("/" + pod(onlyOnTwin))
		u.counts(1)
		u.click("item", pod(onlyOnTwin))
		u.sees("group", "Overview of Pod "+pod(onlyOnTwin))
		u.noID()
		u.press("Alt+Enter") // the whole page
		u.isIn(twin)
		u.noID()
		u.press("Alt+Enter")
		u.click("button", "Clear")
		u.press("Alt+C")
		u.types(first)
		u.press("Enter")
		u.isIn(first)
		u.counts(30)
		u.types("/" + pod(onlyOnTwin))
		u.counts(0)
		u.click("button", "Clear")
		u.counts(30)
	})

	u.check("51 a pod deleted in the one is still there in the other", func(u *user) {
		u.press("Alt+C")
		u.types("work.yaml")
		u.press("Enter")
		u.isIn(twin)
		u.counts(31)
		u.types("/" + pod(7))
		u.counts(1)
		u.press("Enter", "Space", "Delete")
		u.sees("dialog", "Delete "+pod(7))
		u.sees("text", "Deletes ns-001/"+pod(7)+" in cluster "+twin+". This cannot be undone.")
		u.click("button", "Delete")
		u.sees("group", "Deleting "+pod(7)+" in "+twin+": 1 done")
		testza.AssertEqual(u, []string{pod(7)}, deleted(u.client.m.Clusters["twin"]))
		testza.AssertLen(u, u.client.m.Clusters["prod"].Writes(), 0)
		u.counts(0)
		must(u, u.client.m.Clusters["twin"].API.Create(pods, 7))
		u.counts(1)
		u.click("button", "Clear")
		u.counts(31)
	})

	u.check("52 a tab of the bottom panel names its twin", func(u *user) {
		u.click("item", pod(onlyOnTwin))
		u.click("tab", "Logs")
		u.sees("textarea", "Log of pod "+pod(onlyOnTwin))
		u.press("Alt+J")
		u.sees("tab", "Logs of "+pod(onlyOnTwin)+", app, "+twin)
		u.clickWith(gui.MouseRight, "item", pod(29))
		u.click("menuitem", "View YAML in the bottom panel")
		u.sees("tab", "YAML of "+pod(29)+", Pod, "+twin)
		u.sees("textarea", "YAML of Pod "+pod(29))
		u.noID()
	})

	u.check("55 the page of the events shows no id", func(u *user) {
		u.press("Ctrl+K")
		u.types("event stream")
		u.press("Enter")
		u.isIn(twin)
		u.reads("grid", "Event Stream", " 1 items, Live")
		u.sees("item", "web.1")
		u.noID()
		u.press("Alt+Left")
		u.counts(31)
	})

	u.check("59 a manifest is not applied to a twin that left, nor to the other", func(u *user) {
		u.press("Ctrl+O")
		u.sees("dialog", "Apply a manifest to "+twin)
		u.desk.clipboard = twoObjects
		u.press("Ctrl+V", "Ctrl+Enter")
		u.sees("group", "Apply 2 objects to "+twin+"?")
		before := len(u.client.m.Clusters["twin"].Writes())
		writeWork(t, u.client.m, map[string]string{"other": "other"})
		u.sees("text", "Nothing can be sent: the cluster went away.")
		u.off("button", "Apply 2 objects")
		testza.AssertLen(u, u.client.m.Clusters["prod"].Writes(), 0)
		testza.AssertLen(u, u.client.m.Clusters["twin"].Writes(), before)
		u.press("Escape")
		u.click("button", "Discard")
		u.sees("group", "The cluster you were looking at is not in your kubeconfigs any more.")
		u.reads("item", "prod", "") // alone now, it needs no file
		u.misses("item", twin)
		for _, tab := range []string{"Logs of " + pod(onlyOnTwin) + ", app, ", "YAML of " + pod(29) + ", Pod, "} {
			u.sees("tab", tab+twin+" (not in your kubeconfigs any more)")
		}
	})

	u.check("60 a context that its file drops while its list is open is not listed any more", func(u *user) {
		u.click("item", "other")
		u.counts(5)
		writeWork(t, u.client.m, map[string]string{"third": "other"})
		u.sees("group", "The cluster you were looking at is not in your kubeconfigs any more.")
		u.misses("grid", "Pods")
		u.misses("item", "other")
		u.sees("item", "prod")
		u.sees("item", "third")
		u.noID()
	})
}

// Check 56: what is set for one twin is not for the other.
func TestCheck56(t *testing.T) {
	m := twins(t)
	m.AllowWrites = true
	u := start(t, m)
	u.press("Ctrl+,")
	u.click("button", "Settings of: All clusters")
	u.types(first)
	u.press("Enter")
	u.click("button", "Read-only: On")
	u.noID()
	u.click("button", "Settings of: "+first)
	u.types(twin)
	u.press("Enter")
	u.sees("button", "Settings of: "+twin)
	u.reads("group", "Read-only", "As for all clusters")
	u.noID()
	u.press("Escape")

	u.click("item", first)
	u.counts(30)
	u.press("Alt+N")
	u.types("ns-002")
	u.press("Ctrl+D")
	u.reads("item", "ns-002 favourite", "")
	u.press("Escape", "Escape")
	u.isAt("grid", "Pods")
	u.press("Ctrl+A", "Delete")
	u.sees("group", "Nothing was changed: cluster "+first+" is read-only in your settings")

	u.press("Alt+C")
	u.types("work.yaml")
	u.press("Enter")
	u.counts(31)
	u.press("Alt+N")
	u.sees("item", "ns-002") // and no more
	u.press("Escape")
	u.press("Down", "Space", "Delete")
	u.sees("dialog", "Delete…")
	u.press("Escape")
}

// Check 54: a plugin's command is about the twin on screen, and says so.
func TestCheck54(t *testing.T) {
	m := installed(t, twins(t), map[string]pluginFiles{"kit": kit})
	m.AllowWrites = true
	u := start(t, m)
	// Both are connected, the other one first.
	for _, name := range []string{first, twin} {
		u.press("Alt+Home")
		u.click("item", name)
		u.isIn(name)
		u.reads("grid", "Pods", "Live")
	}
	u.press("Ctrl+K")
	u.types("mark a pod")
	u.sees("item", "Mark a pod…, Plugin Plugin kit  ·  "+twin)
	u.press("Enter")
	u.isAt("textbox", "Choose the Pod that this is about")
	u.types(pod(onlyOnTwin))
	u.press("Enter")
	u.until("the change", func() bool { return patched(m.Clusters["twin"]) == 1 })
	testza.AssertLen(t, m.Clusters["prod"].Writes(), 0)
}
