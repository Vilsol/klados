package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	uitypes "github.com/Vilsol/klados/internal/plugin/ui/types"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/transport"
	"github.com/Vilsol/klados/internal/session/sessiontest"
)

type gateContexts struct {
	mu        sync.Mutex
	known     map[string]bool
	connected map[string]bool
}

func (c *gateContexts) isKnown(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.known[id]
}

type gateContextsView struct{ c *gateContexts }

func (v gateContextsView) known(id string) bool { return v.c.isKnown(id) }

func (v gateContextsView) connected(id string) bool {
	v.c.mu.Lock()
	defer v.c.mu.Unlock()
	return v.c.connected[id]
}

func (gateContextsView) displayName(id string) string { return "ctx-" + id }

func (c *gateContexts) set(id string, known, connected bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.known[id], c.connected[id] = known, connected
}

type gatePlugins struct {
	mu   sync.Mutex
	list []plugin.PluginInfo
}

func (p *gatePlugins) get() []plugin.PluginInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]plugin.PluginInfo(nil), p.list...)
}

func (p *gatePlugins) setStatus(name string, status plugin.PluginStatus) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.list {
		if p.list[i].Name == name {
			p.list[i].Status = string(status)
		}
	}
}

func (p *gatePlugins) setLoad(name string, load uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.list {
		if p.list[i].Name == name {
			p.list[i].Load, p.list[i].Reloading = load, false
		}
	}
}

func (p *gatePlugins) reloading(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.list {
		if p.list[i].Name == name {
			p.list[i].Reloading = true
		}
	}
}

func (p *gatePlugins) remove(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.list = slices.DeleteFunc(p.list, func(i plugin.PluginInfo) bool { return i.Name == name })
}

func gateFixture() (*PanelGate, *realtimetest.Panels, *gateContexts, *gatePlugins) {
	ctxs := &gateContexts{known: map[string]bool{}, connected: map[string]bool{}}
	ctxs.set("k1", true, true)
	ctxs.set("k2", true, true)
	ctxs.set("k3", true, false)
	dialogs := map[string]uitypes.Dialog{"edit": {}}
	set := &ui.Set{Templates: []*ui.Template{
		{Slot: "page", ID: "home"},
		{Slot: "command", ID: "sync"},
		{Slot: "contextMenu", ID: "menu", GVR: "core.v1.nodes", Doc: &uitypes.UiV1Json{Dialogs: &dialogs}},
		{Slot: "detailTab", ID: "tab", GVR: "core.v1.nodes"},
		{Slot: "contextMenu", ID: "any", GVR: "*"},
		{Slot: "statusBar", ID: "status"},
		{Slot: "listBanner", ID: "banner", GVR: "core.v1.nodes"},
		{Slot: "listColumn", ID: "col", GVR: "core.v1.nodes"},
	}}
	plugins := &gatePlugins{list: []plugin.PluginInfo{
		{Name: "p", Status: string(plugin.StatusActive), UI: set},
		{Name: "off", Status: string(plugin.StatusDisabled), UI: set},
		{Name: "broken", Status: string(plugin.StatusErrored), Error: "bad manifest"},
	}}
	fake := realtimetest.NewPanels()
	return newPanelGate(fake, plugins.get, gateContextsView{ctxs}), fake, ctxs, plugins
}

func nodeTab(plugin, context string) realtime.PanelRequest {
	return realtime.PanelRequest{
		Plugin: plugin, Slot: "detailTab", TemplateID: "tab", Context: context,
		Target: &realtime.PanelTarget{GVR: "core.v1.nodes", Name: "worker-a"}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
}

func TestPanelGateRefusesWhatIsNotInstalledEnabledOrLoaded(t *testing.T) {
	g, fake, _, _ := gateFixture()
	with := func(req realtime.PanelRequest, edit func(*realtime.PanelRequest)) realtime.PanelRequest {
		edit(&req)
		return req
	}
	page := func(params string) realtime.PanelRequest {
		return with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) {
			r.Slot, r.TemplateID, r.Target, r.Params = "page", "home", nil, []byte(params)
		})
	}
	type refused struct {
		req  realtime.PanelRequest
		code realtime.ErrorCode
		text string
	}
	table := func(of realtime.PanelTable, text string) refused {
		return refused{with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Host.Tables = map[string]realtime.PanelTable{"b0": of} }), realtime.CodeInvalidArgument, text}
	}
	for name, tc := range map[string]refused{
		"unknown context":       {nodeTab("p", "k9"), realtime.CodeNotFound, `unknown cluster context "k9"`},
		"not connected":         {nodeTab("p", "k3"), realtime.CodeUnavailable, "cluster ctx-k3 is not connected"},
		"not installed":         {nodeTab("nope", "k1"), realtime.CodeNotFound, `plugin "nope" is not installed`},
		"disabled":              {nodeTab("off", "k1"), realtime.CodePermissionDenied, `plugin "off" is disabled`},
		"failed to load":        {nodeTab("broken", "k1"), realtime.CodeUnavailable, `plugin "broken" is not running: bad manifest`},
		"undeclared template":   {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.TemplateID = "other" }), realtime.CodeNotFound, `no detailTab template "other"`},
		"other slot":            {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot = "overviewField" }), realtime.CodeNotFound, "no overviewField template"},
		"list column":           {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID, r.Target = "listColumn", "col", nil }), realtime.CodeInvalidArgument, "needs the object"},
		"other kind":            {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Target.GVR = "core.v1.pods" }), realtime.CodeInvalidArgument, "is for core.v1.nodes, not core.v1.pods"},
		"no object":             {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Target = nil }), realtime.CodeInvalidArgument, "needs the object"},
		"global with object":    {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID = "statusBar", "status" }), realtime.CodeInvalidArgument, "not about one object"},
		"kind but no object":    {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Target.Name = "" }), realtime.CodeInvalidArgument, "needs the object"},
		"object but no kind":    {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Target.GVR = "" }), realtime.CodeInvalidArgument, "without its kind"},
		"no kind":               {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID, r.Target = "listBanner", "banner", nil }), realtime.CodeInvalidArgument, "needs the kind"},
		"kind slot with object": {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID = "listBanner", "banner" }), realtime.CodeInvalidArgument, "not about one object"},
		"malformed kind": {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) {
			r.Slot, r.TemplateID, r.Target.GVR = "contextMenu", "any", "not a gvr"
		}), realtime.CodeInvalidArgument, `malformed kind "not a gvr"`},
		"malformed name":         {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Target.Name = "a/../b" }), realtime.CodeInvalidArgument, "malformed object name"},
		"malformed namespace":    {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Target.Namespace = "A b" }), realtime.CodeInvalidArgument, "malformed object name"},
		"params on a tab":        {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Params = []byte(`{"a":1}`) }), realtime.CodeInvalidArgument, "takes no params"},
		"params not JSON":        {page(`{"a":`), realtime.CodeInvalidArgument, "not a JSON object"},
		"params not an object":   {page(`null`), realtime.CodeInvalidArgument, "not a JSON object"},
		"params too large":       {page(`{"a":"` + strings.Repeat("x", 64<<10) + `"}`), realtime.CodeInvalidArgument, "more than 65536 bytes"},
		"no context":             {nodeTab("p", ""), realtime.CodeInvalidArgument, "needs a plugin, slot, template id and context"},
		"no model":               {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Caps.Model = "" }), realtime.CodeInvalidArgument, "model/1.N"},
		"newer model major":      {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Caps.Model = "model/2.0" }), realtime.CodeInvalidArgument, "this klados produces model/1.0"},
		"too many missing":       {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Caps.Missing = make([]string, realtime.MaxPanelMissing+1) }), realtime.CodeInvalidArgument, "caps.missing"},
		"malformed locale":       {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Host.Locale = "en_US; rm" }), realtime.CodeInvalidArgument, "language tag"},
		"malformed scope":        {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Host.Namespaces = []string{"ok", "Not A Namespace"} }), realtime.CodeInvalidArgument, "malformed name"},
		"too many namespaces":    {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Host.Namespaces = make([]string, realtime.MaxPanelNamespaces+1) }), realtime.CodeInvalidArgument, "5000 namespaces"},
		"undeclared dialog":      {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID = "contextMenu", "menu#other" }), realtime.CodeNotFound, `no contextMenu template "menu#other"`},
		"dialog without dialogs": {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.TemplateID = "tab#edit" }), realtime.CodeNotFound, `no detailTab template "tab#edit"`},
		"too many tabs": {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) {
			r.Host.Tabs = map[string]string{}
			for i := range realtime.MaxPanelTabs + 1 {
				r.Host.Tabs[fmt.Sprint(i)] = "a"
			}
		}), realtime.CodeInvalidArgument, "64 tabs"},
		"long tab": {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) {
			r.Host.Tabs = map[string]string{"b0": strings.Repeat("x", realtime.MaxPanelTabLen+1)}
		}), realtime.CodeInvalidArgument, "512 bytes"},
		"too many tables": {with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) {
			r.Host.Tables = map[string]realtime.PanelTable{}
			for i := range realtime.MaxPanelTables + 1 {
				r.Host.Tables[fmt.Sprint(i)] = realtime.PanelTable{}
			}
		}), realtime.CodeInvalidArgument, "32 tables"},
		"too many rows": table(realtime.PanelTable{Count: realtime.MaxPanelRows + 1}, "200 rows"),
		"row -1":        table(realtime.PanelTable{Offset: -1}, "200 rows"),
		"too many open": table(realtime.PanelTable{Expanded: make([]string, realtime.MaxPanelRows+1)}, "200 rows"),
		"long search":   table(realtime.PanelTable{Search: strings.Repeat("x", realtime.MaxPanelTabLen+1)}, "512 bytes"),
		"long row":      table(realtime.PanelTable{Expanded: []string{strings.Repeat("x", 5000)}}, "4096 for a row"),
	} {
		_, err := g.Open(context.Background(), tc.req, func() {})
		testza.AssertEqual(t, tc.code, realtime.CodeOf(err), name)
		testza.AssertContains(t, fmt.Sprint(err), tc.text, name)
	}
	opens, _ := fake.Counts()
	testza.AssertEqual(t, 0, opens, "the manager saw a refused request")

	for name, req := range map[string]realtime.PanelRequest{
		"object": nodeTab("p", "k1"),
		"any kind": with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) {
			r.Slot, r.TemplateID, r.Target.GVR = "contextMenu", "any", "apps.v1.deployments"
		}),
		"global":   with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID, r.Target = "statusBar", "status", nil }),
		"per kind": with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID, r.Target.Name = "listBanner", "banner", "" }),
		"params":   page(`{"tab": "a"}`),
		"command":  with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID, r.Target = "command", "sync", nil }),
		"picked":   with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) { r.Slot, r.TemplateID = "command", "sync" }),
		"dialog": with(nodeTab("p", "k1"), func(r *realtime.PanelRequest) {
			r.Slot, r.TemplateID, r.Params = "contextMenu", "menu#edit", []byte(`{"a":1}`)
		}),
	} {
		p, err := g.Open(context.Background(), req, func() {})
		testza.AssertNoError(t, err, name)
		p.Close()
	}
}

func TestPanelGateEndsPanelsWhoseContextOrPluginGoesAway(t *testing.T) {
	g, fake, ctxs, plugins := gateFixture()
	var notified atomic.Int32
	open := func(name, ctxID string) realtime.Panel {
		t.Helper()
		p, err := g.Open(context.Background(), nodeTab(name, ctxID), func() { notified.Add(1) })
		testza.AssertNoError(t, err)
		return p
	}
	onK1, onK2 := open("p", "k1"), open("p", "k2")

	g.disconnected("k1")
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(onK1.Current().Ended))
	testza.AssertContains(t, onK1.Current().Ended.Error(), "ctx-k1 was disconnected")
	testza.AssertNil(t, onK2.Current().Ended)
	testza.AssertEqual(t, int32(1), notified.Load())
	// The Session closes an ended panel; that releases the manager's.
	onK1.Close()
	testza.AssertEqual(t, 0, fake.Holders(realtimetest.PanelKey(nodeTab("p", "k1"))))

	ctxs.set("k2", false, false)
	g.recheck()
	testza.AssertEqual(t, realtime.CodeNotFound, realtime.CodeOf(onK2.Current().Ended))
	testza.AssertContains(t, onK2.Current().Ended.Error(), "no longer in the kubeconfig files")
	onK2.Close()

	ctxs.set("k2", true, true)
	again := open("p", "k2")
	plugins.setStatus("p", plugin.StatusDisabled)
	g.recheck()
	testza.AssertEqual(t, realtime.CodePermissionDenied, realtime.CodeOf(again.Current().Ended))
	again.Close()
	testza.AssertEqual(t, 0, len(g.snapshot()))
	testza.AssertEqual(t, 0, len(fake.Keys()))

	// An ended panel stays ended and notifies once; a closed one never.
	plugins.setStatus("p", plugin.StatusActive)
	last := open("p", "k2")
	before := notified.Load()
	last.Close()
	g.disconnected("k2")
	testza.AssertEqual(t, before, notified.Load())
}

// A plugin loaded anew with the same template keeps its panels, but not
// their evaluation: the manager is asked again, for the new load and with the
// window's current inputs, before it is told to close the old one.
func TestPanelsFollowTheirPluginsLoad(t *testing.T) {
	g, fake, _, plugins := gateFixture()
	plugins.setLoad("p", 7)
	var notified atomic.Int32
	req := nodeTab("p", "k1")
	key := realtimetest.PanelKey(req)
	p, err := g.Open(context.Background(), req, func() { notified.Add(1) })
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, uint64(7), fake.Requests(key)[0].PluginLoad)
	fake.Echo(key)
	before := p.Current()
	p.Update(realtime.PanelHost{Namespaces: []string{"a"}, Locale: "de"})

	g.recheck()
	testza.AssertEqual(t, uint64(7), fake.Requests(key)[0].PluginLoad)
	notified.Store(0)
	plugins.setLoad("p", 9)
	g.recheck()
	testza.AssertEqual(t, int32(1), notified.Load(), "the Session is asked to look")
	st := p.Current()
	testza.AssertNil(t, st.Ended)
	testza.AssertEqual(t, realtime.PanelLoading, st.Status)
	testza.AssertTrue(t, st.Revision > before.Revision)
	reqs := fake.Requests(key)
	testza.AssertEqual(t, 1, len(reqs))
	testza.AssertEqual(t, uint64(9), reqs[0].PluginLoad)
	testza.AssertEqual(t, realtime.PanelHost{Namespaces: []string{"a"}, Locale: "de"}, reqs[0].Host)

	// Refused by the manager, the reopened panel ends, for good.
	fake.Refuse("p", realtime.Errorf(realtime.CodeUnavailable, "no"))
	plugins.setLoad("p", 10)
	g.recheck()
	for range 2 {
		testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(p.Current().Ended))
	}
	fake.Refuse("p", nil)
	plugins.setLoad("p", 11)
	g.recheck()
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(p.Current().Ended))
	p.Close()
	testza.AssertEqual(t, 0, len(fake.Keys()))
}

// A client in process hands the gate what it has, as the Session hands it what
// a window sent: equal inputs share an evaluation however they are spelled.
func TestPanelGateBringsRequestsIntoOneForm(t *testing.T) {
	g, fake, _, _ := gateFixture()
	open := func(edit func(*realtime.PanelRequest)) realtime.Panel {
		t.Helper()
		req := nodeTab("p", "k1")
		edit(&req)
		p, err := g.Open(context.Background(), req, func() {})
		testza.AssertNoError(t, err)
		return p
	}
	key := realtimetest.PanelKey(nodeTab("p", "k1"))
	namespaces := []string{"b", "a", "b"}
	a := open(func(r *realtime.PanelRequest) {
		r.Host.Namespaces, r.Caps.Missing = namespaces, []string{"graph", "chart", "graph"}
	})
	b := open(func(r *realtime.PanelRequest) {
		r.Host = realtime.PanelHost{Namespaces: []string{"a", "b"}, Locale: "en"}
		r.Caps.Missing = []string{"chart", "graph"}
	})
	reqs := fake.Requests(key)
	testza.AssertEqual(t, 1, len(reqs))
	testza.AssertEqual(t, realtime.PanelHost{Namespaces: []string{"a", "b"}, Locale: "en"}, reqs[0].Host)
	testza.AssertEqual(t, []string{"chart", "graph"}, reqs[0].Caps.Missing)
	testza.AssertEqual(t, []string{"b", "a", "b"}, namespaces, "the caller's own list")

	a.Update(realtime.PanelHost{Namespaces: []string{"c", "a"}, Locale: "de-CH"})
	testza.AssertEqual(t, 2, len(fake.Requests(key)))
	b.Update(realtime.PanelHost{Namespaces: []string{"a", "c", "c"}, Locale: "de-CH"})
	testza.AssertEqual(t, 1, len(fake.Requests(key)))

	// A later minor is fine: the host substitutes what it lacks.
	c := open(func(r *realtime.PanelRequest) { r.Caps.Model = "model/1.7" })

	// A host that would be refused at Open ends the panel, for good.
	a.Update(realtime.PanelHost{Locale: "?"})
	testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(a.Current().Ended))
	a.Update(realtime.PanelHost{Locale: "de"})
	testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(a.Current().Ended))
	testza.AssertNil(t, b.Current().Ended)
	for _, p := range []realtime.Panel{a, b, c} {
		p.Close()
	}
	testza.AssertEqual(t, 0, len(fake.Keys()))
}

// While a plugin is between two loads nothing is known of its templates: a
// check that falls into that time, for whatever reason, leaves its panels
// alone. What the reload came to decides.
func TestPanelsOutliveACheckDuringAReload(t *testing.T) {
	g, fake, _, plugins := gateFixture()
	plugins.setLoad("p", 1)
	req := nodeTab("p", "k1")
	key := realtimetest.PanelKey(req)
	open := func() realtime.Panel {
		t.Helper()
		p, err := g.Open(context.Background(), req, func() {})
		testza.AssertNoError(t, err)
		return p
	}
	p := open()
	fake.Echo(key)
	live := p.Current()

	plugins.reloading("p")
	g.recheck()
	testza.AssertEqual(t, live, p.Current())
	_, err := g.Open(context.Background(), req, func() {})
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(err))
	testza.AssertContains(t, err.Error(), "reloaded")

	// The second of two reloads begins before the window looks.
	plugins.setLoad("p", 2)
	g.recheck()
	plugins.reloading("p")
	testza.AssertEqual(t, live, p.Current())
	plugins.setLoad("p", 3)
	g.recheck()
	testza.AssertNil(t, p.Current().Ended)
	testza.AssertEqual(t, uint64(3), fake.Requests(key)[0].PluginLoad)

	// It begins while the manager is asked, which then refuses.
	fake.Refuse("p", realtime.Errorf(realtime.CodeNotFound, "no such load"))
	plugins.setLoad("p", 4)
	g.recheck()
	fake.OnOpen(func() { plugins.reloading("p") })
	testza.AssertNil(t, p.Current().Ended)
	plugins.setLoad("p", 5)
	_, err = g.Open(context.Background(), req, func() {})
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(err))
	fake.OnOpen(nil)
	fake.Refuse("p", nil)
	plugins.setLoad("p", 6)
	g.recheck()
	testza.AssertNil(t, p.Current().Ended)
	testza.AssertEqual(t, uint64(6), fake.Requests(key)[0].PluginLoad)

	// A reload that fails ends the panel with the reason, as does a removal.
	plugins.reloading("p")
	g.recheck()
	plugins.setLoad("p", 6)
	plugins.setStatus("p", plugin.StatusErrored)
	g.recheck()
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(p.Current().Ended))
	p.Close()

	plugins.setStatus("p", plugin.StatusActive)
	p = open()
	plugins.remove("p")
	g.recheck()
	testza.AssertEqual(t, realtime.CodeNotFound, realtime.CodeOf(p.Current().Ended))
	p.Close()
	testza.AssertEqual(t, 0, len(fake.Keys()))
}

const panelPluginManifest = `{
  "schemaVersion": 1,
  "name": "panel-test",
  "version": "1.0.0",
  "displayName": "Panel Test",
  "minHostVersion": "0.1.0",
  "extensions": {"ui": ["ui/"]}
}`

const panelPluginTab = `schema: ui/1.0
slot: detailTab
id: node-info
label: Info
gvr: core.v1.nodes
blocks:
  - text: "Node ${metadata.name}"
`

// installPanelPlugin writes a plugin with one node tab into a fresh plugins
// directory, which Bootstrap then loads.
func installPanelPlugin(t *testing.T) {
	t.Helper()
	t.Cleanup(xdg.Reload)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	xdg.Reload()
	dir := filepath.Join(xdg.DataHome, "klados", "plugins", "panel-test")
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui"), 0o755))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(panelPluginManifest), 0o644))
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "ui", "node-info.yaml"), []byte(panelPluginTab), 0o644))
}

// The whole path over the browser's WebSocket and the middleware: the gate
// in front of a scripted panel manager, a real plugin's template, a context
// the Manager knows.
func TestPanelsOverTheServer(t *testing.T) {
	installPanelPlugin(t)
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(func() {
		cancel()
		deps.Shutdown()
	})
	info := deps.Plugin.ListPlugins()
	testza.AssertEqual(t, 1, len(info))
	testza.AssertEqual(t, string(plugin.StatusActive), info[0].Status, info[0].Error)
	testza.AssertNotNil(t, info[0].UI.Template("detailTab", "node-info"), info[0].UI.Problems)

	panels := realtimetest.NewPanels()
	mgr := deps.App.ClusterManager()
	deps.Panels = GatePanels(ctx, hub, panels, mgr, deps.Plugin.ListPlugins)
	mgr.SetConnectionForTest("kpanel00001", cluster.NewTestConnection(nil, nil))
	srv := New(ctx, hub, deps, Options{
		Addr: "127.0.0.1:0", Capabilities: Capabilities{Mode: "server"}, Assets: testAssets,
		AllowedOrigins: []string{devOrigin}, LoopbackOnly: true, AuthToken: testToken,
	})
	testza.AssertNoError(t, srv.Start(ctx))
	t.Cleanup(func() { _ = srv.Stop() })

	tr := transport.NewClientTransport(fmt.Sprintf("ws://127.0.0.1:%d%s", srv.Port(), transport.Path), nil,
		http.Header{"Cookie": {tokenCookie(srv)}, "Origin": {devOrigin}})
	sctx, scancel := context.WithTimeout(ctx, 10*time.Second)
	defer scancel()
	stream, err := kladosv1connect.NewRealtimeServiceClient(connect.NewClient(tr)).Session(sctx)
	testza.AssertNoError(t, err)
	defer stream.Close()
	send := func(m *kladosv1.ClientMessage) { testza.AssertNoError(t, stream.Send(m)) }
	next := func() *kladosv1.ServerMessage {
		for {
			msg, err := stream.Receive()
			if err != nil {
				t.Fatalf("session ended: %v", err)
			}
			if msg.GetPing() == nil {
				return msg
			}
		}
	}
	open := func(id uint32, name, ctxID string) {
		send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_OpenPanel{OpenPanel: &kladosv1.OpenPanel{
			PanelId: id, Plugin: name, Slot: "detailTab", TemplateId: "node-info", Context: ctxID,
			Target: &kladosv1.PanelTarget{Gvr: "core.v1.nodes", Name: "worker-a"}, Caps: &kladosv1.RendererCaps{Model: "model/1.0"},
		}}})
	}

	send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_Hello{Hello: &kladosv1.Hello{ProtocolVersion: 1}}})
	testza.AssertContains(t, next().GetWelcome().GetFeatures(), "panels")

	open(1, "panel-test", "nowhere")
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_NOT_FOUND, next().GetSubError().GetCode())
	open(2, "other", "kpanel00001")
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_NOT_FOUND, next().GetSubError().GetCode())

	// Inputs of the window that would be refused at open end the panel.
	open(2, "panel-test", "kpanel00001")
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, next().GetPanelState().GetStatus())
	send(&kladosv1.ClientMessage{Msg: &kladosv1.ClientMessage_UpdatePanelHost{UpdatePanelHost: &kladosv1.UpdatePanelHost{PanelId: 2, Host: &kladosv1.PanelHost{Locale: "?"}}}})
	refused := next().GetSubError()
	testza.AssertEqual(t, uint32(2), refused.GetId())
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, refused.GetCode())

	open(3, "panel-test", "kpanel00001")
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, next().GetPanelState().GetStatus())
	key := panels.Keys()[0]
	panels.Echo(key)
	live := next().GetPanelState()
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LIVE, live.GetStatus())
	testza.AssertContains(t, string(live.GetModelJson()), "worker-a")

	// Reloaded with the same template, the plugin keeps its panel, evaluated
	// anew.
	load := panels.Requests(key)[0].PluginLoad
	testza.AssertNoError(t, deps.Plugin.ReloadPlugin("panel-test"))
	again := next().GetPanelState()
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, again.GetStatus())
	testza.AssertTrue(t, again.GetRevision() > live.GetRevision())
	testza.AssertTrue(t, panels.Requests(key)[0].PluginLoad > load)

	// Disabling the plugin ends the panel.
	testza.AssertNoError(t, deps.Plugin.DisablePlugin("panel-test"))
	e := next().GetSubError()
	testza.AssertEqual(t, kladosv1.SubKind_SUB_KIND_PANEL, e.GetKind())
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_PERMISSION_DENIED, e.GetCode())
	realtimetest.Eventually(t, "the manager's panel closed", func() bool { return len(panels.Keys()) == 0 })

	// So does a disconnect.
	testza.AssertNoError(t, deps.Plugin.EnablePlugin("panel-test"))
	open(4, "panel-test", "kpanel00001")
	testza.AssertEqual(t, kladosv1.PanelStatus_PANEL_STATUS_LOADING, next().GetPanelState().GetStatus())
	testza.AssertNoError(t, mgr.Disconnect("kpanel00001"))
	e = next().GetSubError()
	testza.AssertEqual(t, uint32(4), e.GetId())
	testza.AssertEqual(t, kladosv1.ErrorCode_ERROR_CODE_UNAVAILABLE, e.GetCode())
	realtimetest.Eventually(t, "the manager's panel closed", func() bool { return len(panels.Keys()) == 0 })
}

// What the plugin service announces when a plugin's Wasm module degrades is
// plugin:error alone. The plugin's open panels end, as new ones are refused.
func TestADegradedPluginsPanelsEnd(t *testing.T) {
	_, fake, _, plugins := gateFixture()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub := NewHub(ctx)
	mgr := cluster.NewManager(func(string, any) {}, &config.Config{}, ctx)
	mgr.SetConnectionForTest("kpanel00001", cluster.NewTestConnection(nil, nil))
	g := GatePanels(ctx, hub, fake, mgr, plugins.get)
	p, err := g.Open(ctx, nodeTab("p", "kpanel00001"), func() {})
	testza.AssertNoError(t, err)
	plugins.setStatus("p", plugin.StatusErrored)
	hub.Emit("plugin:error", map[string]string{"name": "p", "error": "trap"})
	realtimetest.Eventually(t, "the open panel ended", func() bool { return p.Current().Ended != nil })
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(p.Current().Ended))
	_, err = g.Open(ctx, nodeTab("p", "kpanel00001"), func() {})
	testza.AssertEqual(t, realtime.CodeUnavailable, realtime.CodeOf(err))
}

// The plugin service reloading a plugin several times in a row, as saving its
// files does: the check after one reload runs into the next.
func TestPanelsSurviveReloadsInARow(t *testing.T) {
	installPanelPlugin(t)
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(func() { cancel(); deps.Shutdown() })
	mgr := deps.App.ClusterManager()
	mgr.SetConnectionForTest("kpanel00001", cluster.NewTestConnection(nil, nil))
	fake := realtimetest.NewPanels()
	g := GatePanels(ctx, hub, fake, mgr, deps.Plugin.ListPlugins)
	req := realtime.PanelRequest{Plugin: "panel-test", Slot: "detailTab", TemplateID: "node-info", Context: "kpanel00001",
		Target: &realtime.PanelTarget{GVR: "core.v1.nodes", Name: "worker-a"}, Caps: realtime.RendererCaps{Model: "model/1.0"}}
	for range 10 {
		p, err := g.Open(ctx, req, func() {})
		testza.AssertNoError(t, err)
		for range 3 {
			testza.AssertNoError(t, deps.Plugin.ReloadPlugin("panel-test"))
		}
		load := deps.Plugin.ListPlugins()[0].Load
		realtimetest.Eventually(t, "the panel is of the newest load", func() bool {
			if err := p.Current().Ended; err != nil {
				t.Fatalf("the panel ended: %v", err)
			}
			return fake.Requests(realtimetest.PanelKey(req))[0].PluginLoad == load
		})
		p.Close()
	}
}

// Panels opened while their plugin reloads, disables and enables: no data
// race, no panel left open for a plugin that is gone, no lock taken twice.
func TestPanelsOpenedWhileThePluginReloads(t *testing.T) {
	installPanelPlugin(t)
	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := config.Load()
	testza.AssertNoError(t, err)
	hub := NewHub(ctx)
	deps, err := Bootstrap(ctx, hub, cfg, sessiontest.Load(t), Capabilities{Mode: "server"})
	testza.AssertNoError(t, err)
	t.Cleanup(func() { cancel(); deps.Shutdown() })
	mgr := deps.App.ClusterManager()
	mgr.SetConnectionForTest("kpanel00001", cluster.NewTestConnection(nil, nil))
	fake := realtimetest.NewPanels()
	g := GatePanels(ctx, hub, fake, mgr, deps.Plugin.ListPlugins)
	req := realtime.PanelRequest{Plugin: "panel-test", Slot: "detailTab", TemplateID: "node-info", Context: "kpanel00001",
		Target: &realtime.PanelTarget{GVR: "core.v1.nodes", Name: "worker-a"}, Caps: realtime.RendererCaps{Model: "model/1.0"}}
	stop := make(chan struct{})
	done := make(chan struct{})
	var open []realtime.Panel
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if p, err := g.Open(ctx, req, func() {}); err == nil {
				open = append(open, p)
			}
			time.Sleep(100 * time.Microsecond)
		}
	}()
	for range 15 {
		testza.AssertNoError(t, deps.Plugin.ReloadPlugin("panel-test"))
		testza.AssertNoError(t, deps.Plugin.DisablePlugin("panel-test"))
		testza.AssertNoError(t, deps.Plugin.EnablePlugin("panel-test"))
	}
	testza.AssertNoError(t, deps.Plugin.DisablePlugin("panel-test"))
	close(stop)
	<-done
	realtimetest.Eventually(t, "every open panel ended", func() bool {
		for _, p := range open {
			if p.Current().Ended == nil {
				return false
			}
		}
		return true
	})
	for _, p := range open {
		p.Close()
	}
	testza.AssertEqual(t, 0, len(g.snapshot()))
	testza.AssertEqual(t, 0, len(fake.Keys()))
}

// formSet is a plugin whose tab has a form of these inputs.
func formSet(inputs ...any) *ui.Set {
	return &ui.Set{Templates: []*ui.Template{{Slot: "detailTab", ID: "tab", GVR: "core.v1.nodes", Raw: map[string]any{
		"blocks": []any{map[string]any{"form": map[string]any{"id": "f", "inputs": inputs}}},
	}}}}
}

func formInput(id, typ string) map[string]any {
	return map[string]any{"id": id, "label": id, "type": typ}
}

func (p *gatePlugins) load(name string, load uint64, set *ui.Set) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.list {
		if p.list[i].Name == name {
			p.list[i].Load, p.list[i].UI = load, set
		}
	}
}

// The gate passes on what the template's form takes, all of it each time, and
// gives a plugin that was loaded anew what the user had typed, where its form
// still has the field.
func TestPanelGateKeepsWhatWasTyped(t *testing.T) {
	g, fake, _, plugins := gateFixture()
	secret := formInput("pw", "text")
	secret["sensitive"] = true
	plugins.load("p", 1, formSet(formInput("name", "text"), formInput("size", "number"), formInput("old", "text"), secret))
	p, err := g.Open(context.Background(), nodeTab("p", "k1"), func() {})
	testza.AssertNoError(t, err)
	last := func() realtime.PanelInput {
		in := fake.Inputs()
		return in[len(in)-1]
	}

	p.SetInput(realtime.PanelInput{Form: "f", Rev: 1, Values: map[string]any{"name": "a", "size": 5.0, "old": "x", "pw": "hunter2", "extra": "x"}})
	testza.AssertEqual(t, realtime.PanelInput{Form: "f", Rev: 1, Values: map[string]any{"name": "a", "size": int64(5), "old": "x", "pw": "hunter2"}}, last())
	p.SetInput(realtime.PanelInput{Form: "f", Rev: 2, Values: map[string]any{"name": "ab", "size": "five"}})
	testza.AssertEqual(t, realtime.PanelInput{Form: "f", Rev: 2, Values: map[string]any{"name": "ab", "size": int64(5), "old": "x", "pw": "hunter2"}}, last())
	p.SetInput(realtime.PanelInput{Form: "other", Rev: 1, Values: map[string]any{"name": "a"}})
	testza.AssertEqual(t, 2, len(fake.Inputs()))

	plugins.load("p", 2, formSet(formInput("name", "text"), formInput("size", "text"), secret))
	g.recheck()
	p.Current()
	testza.AssertEqual(t, realtime.PanelInput{Form: "f", Rev: 2, Values: map[string]any{"name": "ab", "pw": "hunter2"}}, last())

	// The window closed the form: of what it cannot be given back nothing stays.
	p.SetInput(realtime.PanelInput{Form: "f", Rev: 3})
	testza.AssertEqual(t, realtime.PanelInput{Form: "f", Rev: 3, Values: map[string]any{"name": "ab"}}, last())

	p.Close()
	p.SetInput(realtime.PanelInput{Form: "f", Rev: 4, Values: map[string]any{"name": "late"}})
	testza.AssertEqual(t, uint32(3), last().Rev)
	testza.AssertEqual(t, int64(0), g.inputs.Load())
}

// One panel may hold 8 MiB, and all of them 64: the one that asks for more ends.
func TestPanelGateBoundsWhatWasTyped(t *testing.T) {
	g, fake, _, plugins := gateFixture()
	plugins.load("p", 1, formSet(formInput("a", "code"), formInput("b", "code")))
	open := func() realtime.Panel {
		p, err := g.Open(context.Background(), nodeTab("p", "k1"), func() {})
		testza.AssertNoError(t, err)
		return p
	}
	half := strings.Repeat("x", realtime.MaxPanelInputBytes/2+1)
	p := open()
	p.SetInput(realtime.PanelInput{Form: "f", Rev: 1, Values: map[string]any{"a": half}})
	testza.AssertNil(t, p.Current().Ended)
	p.SetInput(realtime.PanelInput{Form: "f", Rev: 2, Values: map[string]any{"b": half}})
	testza.AssertEqual(t, realtime.CodeInvalidArgument, realtime.CodeOf(p.Current().Ended))
	testza.AssertEqual(t, 1, len(fake.Inputs()))
	p.Close()

	for i := range 16 {
		p := open()
		defer p.Close()
		p.SetInput(realtime.PanelInput{Form: "f", Rev: 1, Values: map[string]any{"a": half}})
		if i < 15 {
			testza.AssertNil(t, p.Current().Ended)
			continue
		}
		testza.AssertEqual(t, realtime.CodeResourceExhausted, realtime.CodeOf(p.Current().Ended))
	}
}
