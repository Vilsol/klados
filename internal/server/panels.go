package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sasha-s/go-deadlock"
	"k8s.io/apimachinery/pkg/api/validation/path"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/store"
)

// panelGate is the realtime.Panels the Session sees. It lets a window open
// only panels of installed, enabled plugins, for a template the plugin
// declares in that slot, on a context that is loaded and connected, before
// the panel manager (Deps.Panels) sees the request. It ends open panels
// whose context is disconnected or leaves the kubeconfig files, and whose
// plugin or template goes away; the Session then closes them with a
// SubError.
type panelGate struct {
	next     realtime.Panels
	plugins  func() []plugin.PluginInfo
	contexts panelContexts

	mu   deadlock.Mutex
	open map[*gatedPanel]struct{}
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

func newPanelGate(next realtime.Panels, plugins func() []plugin.PluginInfo, contexts panelContexts) *panelGate {
	return &panelGate{next: next, plugins: plugins, contexts: contexts, open: map[*gatedPanel]struct{}{}}
}

// gatePanels puts the gate in front of next and keeps it informed: a
// disconnect ends that context's panels at once; a kubeconfig load and a
// plugin change re-check every open panel on a goroutine of its own, since
// both are announced while their owners hold locks the checks take.
func gatePanels(ctx context.Context, hub *Hub, next realtime.Panels, mgr *cluster.Manager, plugins func() []plugin.PluginInfo) *panelGate {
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
		for {
			select {
			case <-ctx.Done():
				return
			case <-recheck:
				g.recheck()
			}
		}
	}()
	return g
}

func (g *panelGate) Versions() []string { return g.next.Versions() }

func (g *panelGate) Open(ctx context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	if err := g.check(req); err != nil {
		return nil, err
	}
	p := &gatedPanel{g: g, req: req, notify: notify}
	inner, err := g.next.Open(ctx, req, func() {
		if !p.closed.Load() {
			notify()
		}
	})
	if err != nil {
		return nil, err
	}
	p.inner = inner
	g.mu.Lock()
	g.open[p] = struct{}{}
	g.mu.Unlock()
	// A disconnect or plugin change between the check and the line above
	// did not see p.
	if err := g.check(req); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// check refuses what can never be served as asked.
func (g *panelGate) check(req realtime.PanelRequest) error {
	if !g.contexts.known(req.Context) {
		return realtime.Errorf(realtime.CodeNotFound, "unknown cluster context %q", req.Context)
	}
	if !g.contexts.connected(req.Context) {
		return realtime.Errorf(realtime.CodeUnavailable, "cluster %s is not connected", g.contexts.displayName(req.Context))
	}
	return g.checkTemplate(req)
}

func (g *panelGate) checkTemplate(req realtime.PanelRequest) error {
	plugins := g.plugins()
	i := slices.IndexFunc(plugins, func(p plugin.PluginInfo) bool { return p.Name == req.Plugin })
	if i < 0 {
		return realtime.Errorf(realtime.CodeNotFound, "plugin %q is not installed", req.Plugin)
	}
	switch info := plugins[i]; plugin.PluginStatus(info.Status) {
	case plugin.StatusActive:
	case plugin.StatusDisabled:
		return realtime.Errorf(realtime.CodePermissionDenied, "plugin %q is disabled", req.Plugin)
	default:
		return realtime.Errorf(realtime.CodeUnavailable, "plugin %q is not running: %s", req.Plugin, info.Error)
	}
	if req.Slot == "listColumn" {
		return realtime.Errorf(realtime.CodeInvalidArgument, "listColumn templates are list cells, not panels")
	}
	// A template's dialog is a panel of its own, "<template>#<dialog>".
	id, dialog, isDialog := strings.Cut(req.TemplateID, "#")
	tmpl := plugins[i].UI.Template(req.Slot, id)
	if tmpl == nil || (isDialog && !hasDialog(tmpl, dialog)) {
		return realtime.Errorf(realtime.CodeNotFound, "plugin %q has no %s template %q", req.Plugin, req.Slot, req.TemplateID)
	}
	return checkShape(req, tmpl.GVR, isDialog)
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
	"detailTab": slotObject, "overviewField": slotObject, "contextMenu": slotObject, "objectAction": slotObject,
	"command": slotAny,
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
func (g *panelGate) disconnected(id string) {
	for _, p := range g.snapshot() {
		if p.req.Context == id {
			p.end(realtime.Errorf(realtime.CodeUnavailable, "cluster %s was disconnected", g.contexts.displayName(id)))
		}
	}
}

// recheck ends the panels whose context left the kubeconfig files or whose
// plugin or template went away.
func (g *panelGate) recheck() {
	for _, p := range g.snapshot() {
		if !g.contexts.known(p.req.Context) {
			p.end(realtime.Errorf(realtime.CodeNotFound, "cluster context %q is no longer in the kubeconfig files", p.req.Context))
			continue
		}
		if err := g.checkTemplate(p.req); err != nil {
			p.end(err)
		}
	}
}

func (g *panelGate) snapshot() []*gatedPanel {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]*gatedPanel, 0, len(g.open))
	for p := range g.open {
		out = append(out, p)
	}
	return out
}

// gatedPanel is one window's panel behind the gate. Once ended it reports
// only that; the Session then closes it, which closes the manager's panel.
type gatedPanel struct {
	g      *panelGate
	req    realtime.PanelRequest
	inner  realtime.Panel
	notify func()
	ended  atomic.Pointer[error]
	closed atomic.Bool
	once   sync.Once
}

func (p *gatedPanel) Current() realtime.PanelState {
	if err := p.ended.Load(); err != nil {
		return realtime.PanelState{Ended: *err}
	}
	return p.inner.Current()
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
		p.inner.Close()
	})
}
