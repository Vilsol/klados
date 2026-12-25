// Package panel is the panel manager (docs/PLUGIN_UI.md, task T11): it
// evaluates the templates of open plugin panels over live objects, plugin
// output and data sources, and hands the finished models to whoever shows
// them, the realtime Session and a client in this process (Local) alike.
//
// Panels with equal requests (realtime.PanelRequest.ShareKey) share their inputs,
// which have a goroutine that lives as long as somebody holds the panel. What the
// inputs come from only pokes it, naming the kind of input that changed. It then
// reads that input again, and evaluates only if what the template can see of it
// (ui.Template.Deps) differs. The windows share the evaluation too, but for one
// that adds something of its own (SetInput, a chosen tab): it has its own
// evaluation, with its state and strikes, over the shared inputs and on the same
// goroutine.
package panel

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

const (
	// MaxPanels bounds the evaluations that exist at once, for all windows.
	MaxPanels = 1000
	// Interval is the least time between two evaluations of a panel, and
	// Deadline the most one may take (docs/PLUGIN_UI.md 3.7 and 5.6). One that
	// ran out of time has twice as long the next time, up to maxRoom, and one
	// that needed more than Deadline is followed by a rest of restFor times as
	// long: so it is drawn, however busy the machine is, and still costs little.
	Interval = 50 * time.Millisecond
	Deadline = 20 * time.Millisecond
	maxRoom  = 32 * Deadline
	restFor  = 10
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
	// Functions has the results of data functions; nil for none.
	Functions *plugin.DataFunctions
	// Metrics answers queries; nil for none. It may wait.
	Metrics Metrics
	// Descriptors has the overview fields; nil for none.
	Descriptors Descriptors
	// Rights says what the user may do on a context's cluster, as far as it is
	// known without waiting, and Clusters.Watch when that may be another; nil for
	// anything.
	Rights func(context string) ui.Rights
}

// Descriptors is what klados and the plugins say of each kind.
type Descriptors interface {
	// Descriptor may be nil.
	Descriptor(gvr string) *resource.Descriptor
	// OnColumnsChanged calls fn with a kind whose descriptor changed.
	OnColumnsChanged(fn func(gvr string)) (cancel func())
	// Require has the engine compute cells until release.
	Require(gvr string, ids []string) (release func(), err error)
}

// Plugins is the plugin service as the manager needs it.
type Plugins interface {
	// Plugin is the active plugin of that name as it is loaded now.
	Plugin(name string) (Plugin, bool)
	// Settings are the plugin's settings (host.settings) but the secret ones, of
	// which secrets has the names of those that are saved.
	Settings(name string) (settings map[string]any, secrets []string)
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
	// Metrics: it may query the cluster's Prometheus.
	Metrics bool
	// Functions are the data functions that the manifest declares, by name.
	Functions map[string]types.DataFunction
	// SettingDefaults are those of the settings' schema.
	SettingDefaults map[string]any
}

func (p Plugin) function(name string) types.DataFunction {
	f := p.Functions[name]
	f.Name = name
	return f
}

// Clusters is what is known of a context's cluster, from memory.
type Clusters interface {
	Facts(context string) Facts
	// Kinds is what discovery found; nil until then.
	Kinds(context string) ui.Kinds
	// Watch calls fn after Facts, Kinds or Config.Rights may have changed.
	Watch(context string, fn func()) (cancel func())
}

// Facts are host.cluster of the expressions.
type Facts struct {
	Name         string
	ReadOnly     bool
	Version      string
	Capabilities []string
	// Measuring: klados has not found out yet whether there are metrics.
	Measuring bool
	Health    map[string]any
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
	meters  meters
	shown   shown
	own     ownCells
	// turns bounds the templates that compute at once, so that the lists keep
	// processors whatever they do.
	turns       chan struct{}
	evaluations atomic.Uint64

	mu      sync.Mutex
	inputs  map[string]*inputs // by ShareKey
	panels  int                // the evaluations over them
	plugins map[string]*pluginState
}

// pluginState is what the manager remembers of a plugin's newest load.
type pluginState struct {
	load uint64
	// A plugin evaluates one panel at a time, so one with slow templates only
	// holds up itself.
	turn chan struct{}
	// Why its templates that were switched off are, by templateKey.
	off map[string]string
	// The expressions that failed, by file, kind and source.
	failed map[string]*ui.Failure
}

var _ realtime.Panels = (*Manager)(nil)

// New returns a running manager; ctx carries the logger.
func New(ctx context.Context, cfg Config) *Manager {
	m := &Manager{cfg: cfg, inputs: map[string]*inputs{}, plugins: map[string]*pluginState{}, turns: make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2))}
	m.ctx, m.cancel = context.WithCancel(context.WithoutCancel(ctx))
	m.sources = sources{ctx: m.ctx, cfg: cfg, m: m, held: map[string]*source{}}
	m.meters = meters{m: m, held: map[meterKey]*meter{}}
	return m
}

// Close ends every evaluation and returns once nothing of them runs.
func (m *Manager) Close() {
	m.mu.Lock()
	m.cancel()
	m.mu.Unlock()
	m.meters.close()
	m.wg.Wait()
	m.shown.close()
	m.own.release()
}

// Stats are counted for tests and measurements.
type Stats struct {
	// Panels are being evaluated now, Evaluations were made ever.
	Panels, Evaluations uint64
}

func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Stats{uint64(m.panels), m.evaluations.Load()}
}

func (m *Manager) Versions() []string { return []string{ui.ModelVersion, ui.Vocabulary} }

func (m *Manager) Open(_ context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	key := req.ShareKey()
	// Before the lock: every open panel would wait for the plugin service.
	made, err := m.newInputs(key, req)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	in := m.inputs[key]
	if in == nil {
		if m.panels >= MaxPanels {
			return nil, realtime.Errorf(realtime.CodeResourceExhausted, "at most %d plugin panels can be open", MaxPanels)
		}
		in = made
	}
	h := &handle{m: m, req: req, notify: notify}
	if len(req.Host.Tabs)+len(req.Host.Tables) > 0 {
		h.own = &own{tabs: req.Host.Tabs, tables: req.Host.Tables}
	}
	if err := h.joinLocked(in); err != nil {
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
	own *own        // nil until the window adds something
	ev  *evaluation // nil once closed or refused
	// Set when an Update could not be served.
	refused error
}

// joinLocked holds the evaluation over in for what h adds, and starts in if it
// is new. m.mu held.
func (h *handle) joinLocked(in *inputs) error {
	m := h.m
	if m.inputs[in.key] != in {
		if m.ctx.Err() != nil {
			return realtime.Errorf(realtime.CodeUnavailable, "klados is shutting down")
		}
		in.ctx, in.cancel = context.WithCancel(m.ctx)
		m.inputs[in.key] = in
		m.wg.Go(in.run)
	}
	e := in.sameLocked(h.own)
	if e == nil {
		e = in.newEvaluationLocked(h.own)
	}
	if h.own == nil {
		in.plain = e
	}
	h.holdLocked(e)
	return nil
}

// sameLocked is the evaluation for windows that add o. What somebody types is of
// one window. m.mu held.
func (in *inputs) sameLocked(o *own) *evaluation {
	if o == nil {
		return in.plain
	}
	for e := range in.evals {
		if o.typed == 0 && o.equal(e.own.Load()) {
			return e
		}
	}
	return nil
}

func (h *handle) holdLocked(e *evaluation) {
	e.holders[h] = struct{}{}
	h.ev = e
	e.showLocked()
}

// leaveLocked lets go of h's evaluation, which ends with its last holder. m.mu
// held.
func (h *handle) leaveLocked() {
	e := h.ev
	if e == nil {
		return
	}
	h.ev = nil
	delete(e.holders, h)
	if len(e.holders) > 0 {
		e.showLocked()
		return
	}
	in := e.in
	e.cancel()
	h.m.panels--
	delete(in.evals, e)
	in.gone = append(in.gone, e)
	if in.plain == e {
		in.plain = nil
	}
	if len(in.evals) == 0 {
		h.m.dropLocked(in)
		in.cancel()
		return
	}
	in.poke(changedWindow)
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
	if h.ev == nil {
		return
	}
	was := h.ev.in
	chose := !maps.Equal(h.req.Host.Tabs, host.Tabs) || !maps.EqualFunc(h.req.Host.Tables, host.Tables, realtime.PanelTable.Equal)
	h.req.Host = host
	key := h.req.ShareKey()
	if chose {
		var o own
		if h.own != nil {
			o = *h.own
		}
		o.tabs, o.tables = host.Tabs, host.Tables
		if key == was.key {
			h.addLocked(&o)
		} else {
			h.own = &o
		}
	}
	if key == was.key {
		h.ev.showLocked()
		return
	}
	// It has the plugin and template of was, which are of the same load, and
	// is not refused at MaxPanels: the window has the panel already.
	in := h.m.inputs[key]
	if in == nil {
		in = newInputs(h.m, key, h.req, was.plugin, was.tmpl, was.params)
	}
	h.leaveLocked()
	h.refused = h.joinLocked(in)
}

// SetInput replaces the values of a form in h's window, which the gate has
// checked against the template. From the first on the window has an evaluation of
// its own, over the inputs it goes on sharing.
func (h *handle) SetInput(in realtime.PanelInput) {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	if h.ev == nil {
		return
	}
	o := own{forms: map[string]ui.FormValues{}, typed: realtime.NextVersion()}
	if h.own != nil {
		maps.Copy(o.forms, h.own.forms)
		o.tabs, o.tables = h.own.tabs, h.own.tables
	}
	o.forms[in.Form] = ui.FormValues{Rev: in.Rev, Values: in.Values}
	h.addLocked(&o)
}

// addLocked makes o what the window adds. m.mu held.
func (h *handle) addLocked(o *own) {
	was := h.ev
	h.own = o
	e := was.in.sameLocked(o)
	switch {
	case e == was:
		return
	case e != nil:
	case was != was.in.plain && len(was.holders) == 1:
		was.own.Store(o)
		was.in.poke(changedWindow)
		return
	default:
		e = was.in.newEvaluationLocked(o)
		e.from = was
		e.state.Store(was.state.Load())
	}
	was.next.Store(e)
	h.leaveLocked()
	h.holdLocked(e)
}

func (h *handle) Close() {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	h.leaveLocked()
	h.own = nil
}

func (m *Manager) dropLocked(in *inputs) {
	if m.inputs[in.key] == in {
		delete(m.inputs, in.key)
	}
}

// newInputs resolves what req names, which the gate checked.
func (m *Manager) newInputs(key string, req realtime.PanelRequest) (*inputs, error) {
	p, ok := m.cfg.Plugins.Plugin(req.Plugin)
	id, _, _ := strings.Cut(req.TemplateID, "#")
	var tmpl *ui.Template
	if ok {
		tmpl = p.UI.TemplateFor(req.Slot, id, req.Kind())
	}
	if tmpl == nil {
		return nil, realtime.Errorf(realtime.CodeNotFound, "plugin %q has no %s template %q", req.Plugin, req.Slot, req.TemplateID)
	}
	params, err := decode(req.Params)
	if err != nil {
		return nil, realtime.Errorf(realtime.CodeInvalidArgument, "the params are not a JSON object")
	}
	return newInputs(m, key, req, p, tmpl, params), nil
}

// pluginLocked is the state of the plugin's load that req is for.
func (m *Manager) pluginLocked(req realtime.PanelRequest) *pluginState {
	p := m.plugins[req.Plugin]
	if p == nil || p.load < req.PluginLoad {
		p = &pluginState{load: req.PluginLoad, turn: make(chan struct{}, 1), off: map[string]string{}, failed: map[string]*ui.Failure{}}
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
		return func() { <-turn }, true
	case <-ctx.Done():
		return nil, false
	}
}

// compute runs fn, which evaluates something of a template, in one of the turns
// that all plugins share, for what is left of an evaluation's Deadline. false:
// that was too short, or ctx has ended.
func (m *Manager) compute(ctx context.Context, left *time.Duration, fn func(ctx context.Context)) bool {
	select {
	case m.turns <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-m.turns }()
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, *left)
	defer cancel()
	fn(ctx)
	*left -= time.Since(start)
	return ctx.Err() == nil
}

// turn runs fn in the turn of req's plugin and in one of those that all plugins
// share; false when ctx ended first.
func (m *Manager) turn(ctx context.Context, req realtime.PanelRequest, fn func()) bool {
	done, ok := m.takeTurn(ctx, req)
	if !ok {
		return false
	}
	defer done()
	select {
	case m.turns <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-m.turns }()
	fn()
	return true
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
	again := "Reload the plugin to try again."
	if req.Plugin == ui.App {
		again = "Restart klados to try again."
	}
	why := "This view is switched off: it was too expensive to draw three times in a row" + ui.OfPlugin(req.Plugin) + ". " + again
	m.mu.Lock()
	p, key := m.pluginLocked(req), templateKey(req)
	_, known := p.off[key]
	p.off[key] = why
	for _, in := range m.inputs {
		if in.req.Plugin == req.Plugin && templateKey(in.req) == key {
			in.poke(changedSwitch)
		}
	}
	m.mu.Unlock()
	if !known {
		slox.Warn(m.ctx, "plugin template switched off: too expensive to draw", "plugin", req.Plugin, "file", file)
		m.cfg.Plugins.Warn(req.Plugin, file+": switched off until the plugin is reloaded, because it was too expensive to draw three times in a row")
	}
}

// logFailures logs each failure of a template once, and counts it for the
// plugin's page. The message stays out: it may quote the object.
func (m *Manager) logFailures(req realtime.PanelRequest, diags []ui.Diagnostic) {
	m.mu.Lock()
	p := m.pluginLocked(req)
	diags = slices.DeleteFunc(slices.Clone(diags), func(d ui.Diagnostic) bool {
		key := d.File + "\x00" + d.Kind + "\x00" + d.Expr
		f := p.failed[key]
		if f == nil {
			f = &ui.Failure{File: d.File, Line: d.Line, Column: d.Column, Expr: d.Expr, Kind: d.Kind}
			p.failed[key] = f
		}
		f.Count++
		return f.Count > 1
	})
	m.mu.Unlock()
	for _, d := range diags {
		slox.Warn(m.ctx, "plugin template expression failed", "plugin", req.Plugin, "file", d.File, "line", d.Line, "column", d.Column, "kind", d.Kind, "expr", d.Expr)
	}
}

// Failures are the expressions that failed in panels of that load of a plugin,
// for its page.
func (m *Manager) Failures(name string, load uint64) []ui.Failure {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plugins[name]
	if p == nil || p.load != load {
		return nil
	}
	out := make([]ui.Failure, 0, len(p.failed))
	for _, f := range p.failed {
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b ui.Failure) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Kind, b.Kind))
	})
	return out
}

var errPanicked = realtime.Errorf(realtime.CodeInternal, "klados hit a bug while evaluating the panel; the log has the details")
