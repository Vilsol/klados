// Package panel is the panel manager (docs/PLUGIN_UI.md, task T11): it
// evaluates the templates of open plugin panels over live objects, plugin
// output and data sources, and hands the finished models to whoever shows
// them, the realtime Session and a client in this process (Local) alike.
//
// Panels that need the same evaluation (realtime.PanelRequest.ShareKey) share
// one, on a goroutine that lives as long as somebody holds it. It owns the
// evaluation's inputs: what they come from only pokes it, naming the kind of
// input that changed. It then reads that input again, and evaluates only if
// what the template can see of it (ui.Template.Deps) differs.
package panel

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

const (
	// MaxPanels bounds the evaluations that exist at once, for all windows.
	MaxPanels = 1000
	// Interval is the least time between two evaluations of a panel, and
	// Deadline the most one may take (docs/PLUGIN_UI.md 3.7 and 5.6).
	Interval = 50 * time.Millisecond
	Deadline = 20 * time.Millisecond
	// maxStrikes evaluations in a row that are too expensive switch the
	// template off until its plugin is loaded anew.
	maxStrikes = 3
)

// Config is what the manager reads. None of it may wait for a cluster, a
// plugin or a file, and every callback follows the rules of package realtime.
type Config struct {
	Plugins  Plugins
	Clusters Clusters
	Outputs  Outputs
	Objects  realtime.Objects
	Views    realtime.Views
}

// Plugins is the plugin service as the manager needs it.
type Plugins interface {
	// Plugin is the active plugin of that name as it is loaded now.
	Plugin(name string) (Plugin, bool)
	// Settings are the plugin's settings (host.settings).
	Settings(name string) map[string]any
	// WatchSettings calls fn after they changed.
	WatchSettings(name string, fn func()) (cancel func())
	// Warn shows text on the plugin's page.
	Warn(name, text string)
}

type Plugin struct {
	Version string
	UI      *ui.Set
	// Allows is what the manifest declares.
	Allows ui.Permissions
	// Enriches tells whether its module has output for objects of a kind, once
	// it runs.
	Enriches func(gvr string) bool
}

// Clusters is what is known of a context's cluster, from memory.
type Clusters interface {
	Facts(context string) Facts
	// Kinds is what discovery found; nil until then.
	Kinds(context string) ui.Kinds
	// Watch calls fn after Facts or Kinds may have changed.
	Watch(context string, fn func()) (cancel func())
}

// Facts are host.cluster of the expressions.
type Facts struct {
	Name         string
	ReadOnly     bool
	Version      string
	Capabilities []string
	Health       map[string]any
	// Trouble is why nothing new comes from the cluster now (it is
	// unreachable, the login expired), for the user; empty when it does.
	Trouble string
}

// Outputs is plugin.Enrichment.
type Outputs interface {
	Output(ref plugin.OutputRef) plugin.Output
	WatchOutput(ref plugin.OutputRef, fn func()) (cancel func())
}

// Manager implements realtime.Panels. Every method may be called from any
// goroutine and none waits, but for Close.
type Manager struct {
	cfg     Config
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	sources sources
	shown   shown
	// turns bounds the evaluations that run at once, so that the lists keep
	// processors whatever templates do.
	turns       chan struct{}
	evaluations atomic.Uint64

	mu      sync.Mutex
	evals   map[string]*evaluation // by ShareKey
	plugins map[string]*pluginState
}

// pluginState is what the manager remembers of a plugin's newest load.
type pluginState struct {
	load uint64
	// A plugin evaluates one panel at a time, so one with slow templates only
	// holds up itself.
	turn chan struct{}
	// Why its templates that were switched off are, by templateKey.
	off    map[string]string
	logged map[string]bool
}

var _ realtime.Panels = (*Manager)(nil)

// New returns a running manager; ctx carries the logger.
func New(ctx context.Context, cfg Config) *Manager {
	m := &Manager{cfg: cfg, evals: map[string]*evaluation{}, plugins: map[string]*pluginState{}, turns: make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2))}
	m.ctx, m.cancel = context.WithCancel(context.WithoutCancel(ctx))
	m.sources = sources{ctx: m.ctx, cfg: cfg, held: map[string]*source{}}
	return m
}

// Close ends every evaluation and returns once nothing of them runs.
func (m *Manager) Close() {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
	m.shown.close()
}

// Stats are counted for tests and measurements.
type Stats struct {
	// Panels are being evaluated now, Evaluations were made ever.
	Panels, Evaluations uint64
}

func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Stats{uint64(len(m.evals)), m.evaluations.Load()}
}

func (m *Manager) Versions() []string { return []string{ui.ModelVersion, ui.Vocabulary} }

func (m *Manager) Open(_ context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	key := req.ShareKey()
	// Before the lock: every open panel would wait for the plugin service.
	made, err := m.newEvaluation(key, req)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ev := m.evals[key]
	if ev == nil {
		if len(m.evals) >= MaxPanels {
			return nil, realtime.Errorf(realtime.CodeResourceExhausted, "at most %d plugin panels can be open", MaxPanels)
		}
		ev = made
	}
	h := &handle{m: m, req: req, notify: notify}
	if err := h.joinLocked(ev); err != nil {
		return nil, err
	}
	return h, nil
}

// handle is one window's hold on an evaluation.
type handle struct {
	m      *Manager
	notify func()

	// Under m.mu.
	req realtime.PanelRequest
	ev  *evaluation // nil once closed or refused
	// Set when an Update could not be served.
	refused error
}

// joinLocked holds ev, and starts it if it is new. m.mu held.
func (h *handle) joinLocked(ev *evaluation) error {
	m := h.m
	if m.evals[ev.key] != ev {
		if m.ctx.Err() != nil {
			return realtime.Errorf(realtime.CodeUnavailable, "klados is shutting down")
		}
		ev.ctx, ev.cancel = context.WithCancel(m.ctx)
		m.evals[ev.key] = ev
		m.wg.Go(ev.run)
	}
	ev.holders[h] = struct{}{}
	h.ev = ev
	ev.showLocked()
	return nil
}

// leaveLocked lets go of h's evaluation, which ends with its last holder. m.mu
// held.
func (h *handle) leaveLocked() {
	ev := h.ev
	if ev == nil {
		return
	}
	h.ev = nil
	delete(ev.holders, h)
	if len(ev.holders) == 0 {
		h.m.dropLocked(ev)
		ev.cancel()
		return
	}
	ev.showLocked()
}

func (h *handle) Current() realtime.PanelState {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	switch {
	case h.refused != nil:
		return realtime.PanelState{Ended: h.refused}
	case h.ev == nil:
		return realtime.PanelState{}
	}
	return *h.ev.state.Load()
}

func (h *handle) Update(host realtime.PanelHost) {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	was := h.ev
	if was == nil {
		return
	}
	h.req.Host = host
	key := h.req.ShareKey()
	if key == was.key {
		was.showLocked()
		return
	}
	// It has the plugin and template of was, which are of the same load, and
	// is not refused at MaxPanels: the window has the panel already.
	ev := h.m.evals[key]
	if ev == nil {
		ev = newEvaluation(h.m, key, h.req, was.plugin, was.tmpl, was.params)
	}
	h.leaveLocked()
	h.refused = h.joinLocked(ev)
}

func (h *handle) Close() {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	h.leaveLocked()
}

func (m *Manager) dropLocked(ev *evaluation) {
	if m.evals[ev.key] == ev {
		delete(m.evals, ev.key)
	}
}

// newEvaluation resolves what req names, which the gate checked.
func (m *Manager) newEvaluation(key string, req realtime.PanelRequest) (*evaluation, error) {
	p, ok := m.cfg.Plugins.Plugin(req.Plugin)
	id, _, _ := strings.Cut(req.TemplateID, "#")
	var tmpl *ui.Template
	if ok {
		tmpl = p.UI.Template(req.Slot, id)
	}
	if tmpl == nil {
		return nil, realtime.Errorf(realtime.CodeNotFound, "plugin %q has no %s template %q", req.Plugin, req.Slot, req.TemplateID)
	}
	params, err := decode(req.Params)
	if err != nil {
		return nil, realtime.Errorf(realtime.CodeInvalidArgument, "the params are not a JSON object")
	}
	return newEvaluation(m, key, req, p, tmpl, params), nil
}

// pluginLocked is the state of the plugin's load that req is for.
func (m *Manager) pluginLocked(req realtime.PanelRequest) *pluginState {
	p := m.plugins[req.Plugin]
	if p == nil || p.load < req.PluginLoad {
		p = &pluginState{load: req.PluginLoad, turn: make(chan struct{}, 1), off: map[string]string{}, logged: map[string]bool{}}
		m.plugins[req.Plugin] = p
	}
	return p
}

// takeTurn waits until req's plugin may evaluate a panel; false when ctx ended
// first.
func (m *Manager) takeTurn(ctx context.Context, req realtime.PanelRequest) (done func(), ok bool) {
	m.mu.Lock()
	turn := m.pluginLocked(req).turn
	m.mu.Unlock()
	select {
	case turn <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	select {
	case m.turns <- struct{}{}:
		return func() { <-m.turns; <-turn }, true
	case <-ctx.Done():
		<-turn
		return nil, false
	}
}

// templateKey names the template of one load: a window may still show that of
// the last one.
func templateKey(req realtime.PanelRequest) string {
	return fmt.Sprintf("%d/%s/%s", req.PluginLoad, req.Slot, req.TemplateID)
}

// switchedOff is why req's template is not evaluated any more, or "".
func (m *Manager) switchedOff(req realtime.PanelRequest) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pluginLocked(req).off[templateKey(req)]
}

// switchOff ends the evaluation of req's template until its plugin is loaded
// anew.
func (m *Manager) switchOff(req realtime.PanelRequest, file string) {
	why := "This view is switched off: it was too expensive to draw three times in a row (plugin " + req.Plugin + "). Reload the plugin to try again."
	m.mu.Lock()
	p, key := m.pluginLocked(req), templateKey(req)
	_, known := p.off[key]
	p.off[key] = why
	for _, ev := range m.evals {
		if ev.req.Plugin == req.Plugin && templateKey(ev.req) == key {
			ev.poke(changedSwitch)
		}
	}
	m.mu.Unlock()
	if !known {
		slox.Warn(m.ctx, "plugin template switched off: too expensive to draw", "plugin", req.Plugin, "file", file)
		m.cfg.Plugins.Warn(req.Plugin, file+": switched off until the plugin is reloaded, because it was too expensive to draw three times in a row")
	}
}

// logFailures logs each failure of a template once. The message stays out: it
// may quote the object.
func (m *Manager) logFailures(req realtime.PanelRequest, diags []ui.Diagnostic) {
	m.mu.Lock()
	p := m.pluginLocked(req)
	diags = slices.DeleteFunc(slices.Clone(diags), func(d ui.Diagnostic) bool {
		key := d.File + "\x00" + d.Kind + "\x00" + d.Expr
		seen := p.logged[key]
		p.logged[key] = true
		return seen
	})
	m.mu.Unlock()
	for _, d := range diags {
		slox.Warn(m.ctx, "plugin template expression failed", "plugin", req.Plugin, "file", d.File, "line", d.Line, "column", d.Column, "kind", d.Kind, "expr", d.Expr)
	}
}

var errPanicked = realtime.Errorf(realtime.CodeInternal, "klados hit a bug while evaluating the panel; the log has the details")
