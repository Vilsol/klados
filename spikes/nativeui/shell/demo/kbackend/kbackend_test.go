package kbackend

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/spikes/nativeui/core"
	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// The shell's client core over klados' real services: contexts with ids
// and display names, connect, namespaces, descriptors and discovery, and
// config.json and session.json written to the engine's temporary XDG tree.
func TestShellOverKlados(t *testing.T) {
	ctx := logging.Setup()
	eng, err := core.StartWith(ctx, "pods=300,deployments=20,churn=0", core.Options{Kubeconfigs: ExtraContexts})
	testza.AssertNoError(t, err)
	defer eng.Close()
	be := Backend{E: eng}

	posted := make(chan func(), 64)
	a, err := shell.New(be, func(fn func()) { posted <- fn }, func() {})
	testza.AssertNoError(t, err)
	a.RegisterDefaults()
	run := func(cond func() bool) {
		t.Helper()
		deadline := time.After(60 * time.Second)
		for !cond() {
			select {
			case fn := <-posted:
				fn()
			case <-deadline:
				t.Fatal("timed out")
			}
		}
	}

	byName := map[string][]shell.ContextInfo{}
	for _, c := range a.Contexts {
		testza.AssertTrue(t, strings.HasPrefix(c.ID, "k"), c.ID)
		byName[c.Name] = append(byName[c.Name], c)
	}
	testza.AssertLen(t, a.Contexts, 4)
	testza.AssertLen(t, byName[core.FakeContext], 2)
	// Two files define the same name: the display name tells them apart.
	testza.AssertNotEqual(t, byName[core.FakeContext][0].DisplayName, byName[core.FakeContext][1].DisplayName)
	testza.AssertContains(t, byName[core.FakeContext][0].DisplayName+byName[core.FakeContext][1].DisplayName, "staging.yaml")

	a.Navigate(shell.Route{Kind: shell.RouteList, Context: eng.Context, GVR: "core.v1.pods"})
	run(func() bool { return a.Conn(eng.Context).State != shell.Connecting })
	c := a.Conn(eng.Context)
	testza.AssertEqual(t, shell.Connected, c.State, c.Err)
	testza.AssertGreater(t, len(c.Namespaces), 1)
	testza.AssertEqual(t, "Pods", a.TabTitle(a.Route()))
	testza.AssertEqual(t, "Workloads", c.Sidebar[0].Name)
	testza.AssertEqual(t, shell.SidebarItem{GVR: "core.v1.pods", Title: "Pods", Enabled: true}, c.Sidebar[0].Items[0])

	off := byName["offline-cluster"][0].ID
	a.Navigate(shell.Route{Kind: shell.RouteCluster, Context: off})
	run(func() bool { return a.Conn(off).State != shell.Connecting })
	testza.AssertEqual(t, shell.ConnError, a.Conn(off).State)

	// Namespace selection goes to session.json through SwitchNamespace.
	a.Navigate(shell.Route{Kind: shell.RouteCluster, Context: eng.Context})
	a.SetNamespaces([]string{c.Namespaces[1]})
	testza.AssertEqual(t, c.Namespaces[1], be.ActiveNamespace(eng.Context))

	// Settings go to config.json.
	for _, f := range a.SettingsFields() {
		switch f.ID {
		case "theme":
			testza.AssertNoError(t, a.SetField(f, "light"))
		case "fontSize":
			testza.AssertNoError(t, a.SetField(f, "15"))
		case "fullSweep":
			testza.AssertNoError(t, a.SetField(f, "onDemand"))
		}
	}
	cfgPath, err := xdg.ConfigFile(filepath.Join("klados", "config.json"))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.HasPrefix(cfgPath, os.Getenv("XDG_CONFIG_HOME")), "config in the engine's temporary tree")
	var onDisk struct {
		Theme    string `json:"theme"`
		FontSize int    `json:"fontSize"`
		Realtime struct {
			Loading struct {
				FullSweep string `json:"fullSweep"`
			} `json:"loading"`
		} `json:"realtime"`
	}
	raw, err := os.ReadFile(cfgPath)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(raw, &onDisk))
	testza.AssertEqual(t, "light", onDisk.Theme)
	testza.AssertEqual(t, 15, onDisk.FontSize)
	testza.AssertEqual(t, "onDemand", onDisk.Realtime.Loading.FullSweep)

	// Tabs, sidebar and window geometry go to session.json and come back.
	a.OpenTab(shell.Route{Kind: shell.RouteDetail, Context: eng.Context, GVR: "core.v1.pods", Namespace: "ns-000", Name: "pod-0"})
	a.OpenTab(shell.Route{Kind: shell.RouteSettings})
	a.SetSidebarWidth(300)
	a.SetWindow(shell.Geometry{X: 5, Y: 6, W: 1500, H: 950})
	testza.AssertNoError(t, be.Flush())
	b, err := shell.New(be, func(func()) {}, func() {})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, len(a.Tabs), len(b.Tabs))
	for i := range a.Tabs {
		testza.AssertEqual(t, a.Tabs[i].Route, b.Tabs[i].Route)
	}
	testza.AssertEqual(t, a.ActiveTab, b.ActiveTab)
	testza.AssertEqual(t, 300, b.SidebarWidth)
	testza.AssertEqual(t, shell.Geometry{X: 5, Y: 6, W: 1500, H: 950}, b.Window)
	testza.AssertEqual(t, eng.Context, b.Active)
	stPath, _ := xdg.StateFile(filepath.Join("klados", "session.json"))
	raw, err = os.ReadFile(stPath)
	testza.AssertNoError(t, err)
	testza.AssertContains(t, string(raw), `"width": 1500`)
}
