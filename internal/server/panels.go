package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sasha-s/go-deadlock"
	"k8s.io/apimachinery/pkg/api/validation/path"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// PanelGate is the realtime.Panels every consumer of plugin panels goes
// through (GatePanels, Deps.Panels): the Session, and a client in process. It
// brings requests into canonical form and lets a window open only panels of
// installed, enabled plugins, for a template the plugin declares in that slot,
// on a context that is loaded and connected, before the panel manager sees
// the request. It ends open panels whose context is disconnected or leaves
// the kubeconfig files, and whose plugin or template goes away; whoever opened
// them then closes them, the Session with a SubError. A panel whose plugin was
// loaded anew and still has the template goes on: the gate opens it again with
// the new load (PanelRequest.PluginLoad) and closes the old one. While the
// plugin is between two loads its panels are left alone; what the reload came
// to is announced.
type PanelGate struct {
	next     realtime.Panels
	plugins  func() []plugin.PluginInfo
	contexts panelContexts

	mu   deadlock.Mutex
	open map[*gatedPanel]struct{}
	// inputs is about how many bytes the forms of all panels hold.
	inputs atomic.Int64
}

// panelContexts is what the gate needs of the cluster Manager.
type panelContexts interface {
	known(id string) bool
	connected(id string) bool
	displayName(id string) string
}

type managerContexts struct{ m *cluster.Manager }

func (c managerContexts) known(id string) bool {
	_, ok := c.m.Resolve(id)
	return ok
}

func (c managerContexts) connected(id string) bool {
	_, err := c.m.GetConnection(id)
	return err == nil
}

func (c managerContexts) displayName(id string) string { return c.m.DisplayName(id) }

func newPanelGate(next realtime.Panels, plugins func() []plugin.PluginInfo, contexts panelContexts) *PanelGate {
	return &PanelGate{next: next, plugins: plugins, contexts: contexts, open: map[*gatedPanel]struct{}{}}
}

// GatePanels puts the gate in front of next and keeps it informed: a
// disconnect ends that context's panels at once; a kubeconfig load and a
// plugin change re-check every open panel on a goroutine of its own, since
// both are announced while their owners hold locks the checks take.
func GatePanels(ctx context.Context, hub *Hub, next realtime.Panels, mgr *cluster.Manager, plugins func() []plugin.PluginInfo) *PanelGate {
	g := newPanelGate(next, plugins, managerContexts{mgr})
	recheck := make(chan struct{}, 1)
	poke := func() {
		select {
		case recheck <- struct{}{}:
		default:
		}
	}
	mgr.OnDisconnect(g.disconnected)
	mgr.OnLoad(poke)
	// A plugin whose Wasm module degrades announces plugin:error only.
	loaded, failed := hub.On("plugins:loaded", func([]byte) { poke() }), hub.On("plugin:error", func([]byte) { poke() })
	go func() {
		defer loaded()
		defer failed()
		caught.Loop(ctx, "checking what plugins show", func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-recheck:
					g.recheck()
				}
			}
		})
	}()
	return g
}

func (g *PanelGate) Versions() []string { return g.next.Versions() }

func (g *PanelGate) Open(ctx context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	req, err := canonicalRequest(req, g.next.Versions())
	if err != nil {
		return nil, err
	}
	load, tmpl, err := g.check(req)
	if err != nil {
		return nil, err
	}
	p := &gatedPanel{g: g, ctx: context.WithoutCancel(ctx), req: req, host: req.Host, notify: notify, forms: map[string]ui.FormValues{}}
	if err := p.open(load, tmpl); err != nil {
		return nil, err
	}
	g.mu.Lock()
	g.open[p] = struct{}{}
	g.mu.Unlock()
	// A disconnect or plugin change between the check and the line above
	// did not see p.
	switch load, _, err = g.check(req); {
	case err == nil:
		p.reload(load)
	case !errors.Is(err, errReloading):
		p.Close()
		return nil, err
	}
	return p, nil
}

// errReloading is check's answer while the plugin is between two loads: a new
// panel is refused, an open one waits for the outcome.
var errReloading = realtime.Errorf(realtime.CodeUnavailable, "the plugin is being reloaded; try again")

// check refuses what can never be served as asked, and returns the load of
// the plugin that serves the rest, with its template.
func (g *PanelGate) check(req realtime.PanelRequest) (load uint64, tmpl *ui.Template, err error) {
	if aboutNoCluster(req) {
		return g.checkTemplate(req)
	}
	if !g.contexts.known(req.Context) {
		return 0, nil, realtime.Errorf(realtime.CodeNotFound, "unknown cluster context %q", req.Context)
	}
	if !g.contexts.connected(req.Context) {
		return 0, nil, realtime.Errorf(realtime.CodeUnavailable, "cluster %s is not connected", g.contexts.displayName(req.Context))
	}
	return g.checkTemplate(req)
}

// aboutNoCluster: a plugin's settings are the same for all.
func aboutNoCluster(req realtime.PanelRequest) bool {
	return req.Slot == "settings"
}

func (g *PanelGate) checkTemplate(req realtime.PanelRequest) (load uint64, tmpl *ui.Template, err error) {
	plugins := g.plugins()
	i := slices.IndexFunc(plugins, func(p plugin.PluginInfo) bool { return p.Name == req.Plugin })
	if i < 0 {
		return 0, nil, realtime.Errorf(realtime.CodeNotFound, "plugin %q is not installed", req.Plugin)
	}
	if plugins[i].Reloading {
		return 0, nil, errReloading
	}
	switch info := plugins[i]; plugin.PluginStatus(info.Status) {
	case plugin.StatusActive:
	case plugin.StatusDisabled:
		return 0, nil, realtime.Errorf(realtime.CodePermissionDenied, "plugin %q is disabled", req.Plugin)
	default:
		return 0, nil, realtime.Errorf(realtime.CodeUnavailable, "plugin %q is not running: %s", req.Plugin, info.Error)
	}
	// A template's dialog is a panel of its own, "<template>#<dialog>".
	id, dialog, isDialog := strings.Cut(req.TemplateID, "#")
	tmpl = plugins[i].UI.TemplateFor(req.Slot, id, req.Kind())
	if tmpl == nil || (isDialog && !hasDialog(tmpl, dialog)) {
		return 0, nil, realtime.Errorf(realtime.CodeNotFound, "plugin %q has no %s template %q", req.Plugin, req.Slot, req.TemplateID)
	}
	return plugins[i].Load, tmpl, checkShape(req, tmpl.GVR, isDialog)
}

func hasDialog(t *ui.Template, id string) bool {
	if t.Doc == nil || t.Doc.Dialogs == nil {
		return false
	}
	_, ok := (*t.Doc.Dialogs)[id]
	return ok
}

// What a panel of each slot is about (docs/PLUGIN_UI.md, 4.11): one object,
// a kind, or neither. A command may be about an object the user picked.
const (
	slotGlobal = iota
	slotKind
	slotObject
	slotAny
)

var slotTargets = map[string]int{
	"sidebarEntry": slotGlobal, "page": slotGlobal, "overviewCard": slotGlobal, "statusBar": slotGlobal,
	"headerWidget": slotGlobal, "settings": slotGlobal,
	"listBanner": slotKind, "createForm": slotKind,
	"detailTab": slotObject, "detailBanner": slotObject, "overviewField": slotObject, "contextMenu": slotObject, "objectAction": slotObject,
	// The cells need no panel: this is one that was clicked.
	"listColumn": slotObject,
	"command":    slotAny,
}

// maxPanelParams bounds the params of a page or dialog.
const maxPanelParams = 64 << 10

// checkShape refuses a request that names something else than its slot is
// about, or that is malformed: nothing of it reaches the panel manager. gvr
// is the template's, "*" for every kind.
func checkShape(req realtime.PanelRequest, gvr string, dialog bool) error {
	refuse := func(format string, args ...any) error {
		return realtime.Errorf(realtime.CodeInvalidArgument, "%s template %q "+format, append([]any{req.Slot, req.TemplateID}, args...)...)
	}
	if req.Slot == "settings" && req.Context != "" {
		return refuse("is about no cluster")
	}
	about := slotTargets[req.Slot]
	t := req.Target
	if t == nil {
		t = &realtime.PanelTarget{}
	}
	switch {
	case t.GVR == "" && (t.Name != "" || t.Namespace != ""):
		return refuse("got an object without its kind")
	case t.GVR != "" && !store.ValidGVR(t.GVR):
		return refuse("got a malformed kind %q", t.GVR)
	case t.Name != "" && len(path.IsValidPathSegmentName(t.Name)) > 0,
		t.Namespace != "" && len(validation.IsDNS1123Label(t.Namespace)) > 0:
		return refuse("got a malformed object name")
	case t.Name == "" && t.Namespace != "":
		return refuse("got a namespace without an object")
	case t.Name != "" && (about == slotGlobal || about == slotKind):
		return refuse("is not about one object")
	case about == slotObject && t.Name == "":
		return refuse("needs the object it is about")
	case about == slotKind && t.GVR == "":
		return refuse("needs the kind it is about")
	case gvr != "" && gvr != "*" && t.GVR != "" && gvr != t.GVR:
		return refuse("is for %s, not %s", gvr, t.GVR)
	}
	if len(req.Params) == 0 {
		return nil
	}
	var params map[string]json.RawMessage
	switch {
	case req.Slot != "page" && !dialog:
		return refuse("takes no params")
	case len(req.Params) > maxPanelParams:
		return refuse("got more than %d bytes of params", maxPanelParams)
	case json.Unmarshal(req.Params, &params) != nil || params == nil:
		return refuse("got params that are not a JSON object")
	}
	return nil
}

// disconnected ends the panels of context id. Manager hook: it only marks
// and notifies.
func (g *PanelGate) disconnected(id string) {
	for _, p := range g.snapshot() {
		if p.req.Context == id {
			p.end(realtime.Errorf(realtime.CodeUnavailable, "cluster %s was disconnected", g.contexts.displayName(id)))
		}
	}
}

// recheck ends the panels whose context left the kubeconfig files or whose
// plugin or template went away, and has those whose plugin was loaded anew
// opened again.
func (g *PanelGate) recheck() {
	for _, p := range g.snapshot() {
		if !aboutNoCluster(p.req) && !g.contexts.known(p.req.Context) {
			p.end(realtime.Errorf(realtime.CodeNotFound, "cluster context %q is no longer in the kubeconfig files", p.req.Context))
			continue
		}
		switch load, _, err := g.checkTemplate(p.req); {
		case err == nil:
			p.reload(load)
		case errors.Is(err, errReloading):
		default:
			p.end(err)
		}
	}
}

func (g *PanelGate) snapshot() []*gatedPanel {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]*gatedPanel, 0, len(g.open))
	for p := range g.open {
		out = append(out, p)
	}
	return out
}

// gatedPanel is one window's panel behind the gate. Once ended it reports
// only that, until it is closed, which closes the manager's panel. The manager
// is only ever called from the goroutine of the consumer, which stops its
// panics: the gate's own calls, end and reload, mark and notify.
type gatedPanel struct {
	g      *PanelGate
	ctx    context.Context
	req    realtime.PanelRequest
	notify func()
	ended  atomic.Pointer[error]
	closed atomic.Bool
	once   sync.Once
	// The load inner is of, and whether the plugin has another now.
	load  atomic.Uint64
	stale atomic.Bool

	// The consumer's goroutine only.
	host  realtime.PanelHost
	inner realtime.Panel
	tmpl  *ui.Template
	// What the user has put into the forms, by form id: a panel that is opened
	// again for another load gets it. size is its part of PanelGate.inputs.
	forms map[string]ui.FormValues
	size  int64
}

// open opens the manager's panel for load, whose template is tmpl, then closes
// the one before. It returns errReloading for a refusal of a load that is no
// longer the newest.
func (p *gatedPanel) open(load uint64, tmpl *ui.Template) error {
	req := p.req
	req.PluginLoad, req.Host = load, p.host
	inner, err := p.g.next.Open(p.ctx, req, func() {
		if !p.closed.Load() {
			p.notify()
		}
	})
	if err != nil {
		if now, _, gone := p.g.check(p.req); errors.Is(gone, errReloading) || gone == nil && now != load {
			return errReloading
		}
		return err
	}
	old := p.inner
	p.inner, p.tmpl = inner, tmpl
	p.load.Store(load)
	was := p.forms
	p.g.inputs.Add(-p.size)
	p.forms, p.size = map[string]ui.FormValues{}, 0
	for id, f := range was {
		p.setForm(id, f.Rev, f.Values)
	}
	if old != nil {
		old.Close()
	}
	return nil
}

// reload has the panel opened again if load is not the one it is of.
func (p *gatedPanel) reload(load uint64) {
	if p.load.Load() == load {
		return
	}
	p.stale.Store(true)
	if !p.closed.Load() {
		p.notify()
	}
}

func (p *gatedPanel) Current() realtime.PanelState {
	if p.ended.Load() == nil && p.stale.Swap(false) {
		load, tmpl, err := p.g.check(p.req)
		if err == nil && load != p.load.Load() {
			err = p.open(load, tmpl)
		}
		if err != nil && !errors.Is(err, errReloading) {
			p.ended.CompareAndSwap(nil, &err)
		}
	}
	if err := p.ended.Load(); err != nil {
		return realtime.PanelState{Ended: *err}
	}
	return p.inner.Current()
}

func (p *gatedPanel) Update(host realtime.PanelHost) {
	host, err := canonicalHost(host)
	if err != nil {
		p.end(err)
	}
	if p.ended.Load() != nil {
		return
	}
	p.host = host
	p.inner.Update(host)
}

// maxPanelInputs bounds what the forms of all panels hold.
const maxPanelInputs = 64 << 20

func (p *gatedPanel) SetInput(in realtime.PanelInput) {
	if p.ended.Load() == nil && !p.closed.Load() {
		p.setForm(in.Form, in.Rev, in.Values)
	}
}

// setForm adds what a window put into a form to what it holds already, as the
// template takes it, and passes the whole on.
func (p *gatedPanel) setForm(id string, rev uint32, values map[string]any) {
	_, dialog, _ := strings.Cut(p.req.TemplateID, "#")
	f, ok := p.tmpl.UpdateForm(dialog, id, p.forms[id], rev, values)
	if !ok {
		return
	}
	p.forms[id] = f
	size := int64(0)
	for _, f := range p.forms {
		size += celenv.SizeOf(f.Values, realtime.MaxPanelInputBytes+1)
	}
	total := p.g.inputs.Add(size - p.size)
	p.size = size
	switch {
	case size > realtime.MaxPanelInputBytes:
		p.end(realtime.Errorf(realtime.CodeInvalidArgument, "the forms' values are larger than %d MiB", realtime.MaxPanelInputBytes>>20))
	case total > maxPanelInputs:
		p.end(realtime.Errorf(realtime.CodeResourceExhausted, "the forms of all open views hold more than %d MiB", maxPanelInputs>>20))
	default:
		p.inner.SetInput(realtime.PanelInput{Form: id, Rev: rev, Values: f.Values})
	}
}

func (p *gatedPanel) end(err error) {
	if p.ended.CompareAndSwap(nil, &err) && !p.closed.Load() {
		p.notify()
	}
}

func (p *gatedPanel) Close() {
	p.once.Do(func() {
		p.closed.Store(true)
		p.g.mu.Lock()
		delete(p.g.open, p)
		p.g.mu.Unlock()
		p.g.inputs.Add(-p.size)
		p.forms, p.size = nil, 0
		p.inner.Close()
	})
}
