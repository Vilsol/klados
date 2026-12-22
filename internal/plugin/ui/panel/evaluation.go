package panel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// What may have changed, as an evaluation is told.
const (
	changedFacts uint32 = 1 << iota
	changedSettings
	changedObject
	changedOutput
	changedData
	changedViews
	changedSight  // whether some window shows the panel
	changedSwitch // the template was switched off
	changedRefresh
	changedAll = 1<<iota - 1
)

// An evaluation that ran out of time is tried again after lateRetry, then after
// twice as long each time, whatever changes meanwhile. So a template that is
// always late costs next to nothing, and one that a busy machine held up is
// back soon.
const (
	lateRetry    = time.Second
	maxLateRetry = time.Minute
	// slowAfter such evaluations in a row the panel says that it is slow.
	slowAfter = 3
)

// evaluation is one panel, evaluated for every window that shows it. Its
// goroutine (run) owns the fields below asks.
type evaluation struct {
	m      *Manager
	key    string
	req    realtime.PanelRequest
	plugin Plugin
	tmpl   *ui.Template
	dialog string
	deps   ui.Deps
	params map[string]any

	ctx    context.Context
	cancel context.CancelFunc
	// Under m.mu.
	holders map[*handle]struct{}

	state   atomic.Pointer[realtime.PanelState]
	shown   atomic.Bool
	changed atomic.Uint32
	wake    chan struct{}
	tables  atomic.Pointer[map[string]ui.ViewTable]
	// Who asks for the inputs (Now) is answered on the channel sent.
	asks chan chan<- *ui.Bindings

	cancels []func()
	host    ui.Host
	trouble string
	kinds   *askedKinds
	object  *reading // nil for a panel about no object
	uid     string   // the object's, "" while there is none
	output  ui.Output
	unwatch func()              // the output of uid
	data    map[string]*reading // by request key
	counts  counts

	// What may have changed while no window showed the panel, and whether the
	// inputs differ from those of the last evaluation.
	noted   uint32
	differs bool
	// The newest inputs; the last result for the object with uid, and what it
	// was drawn from.
	bindings *ui.Bindings
	result   *ui.Result
	drawn    *ui.Bindings
	last     time.Time
	left     time.Duration // of the evaluation's Deadline
	// The last model that could be drawn, and of which object it is.
	model    []byte
	modelUID string
	strikes  int
	late     int       // evaluations in a row that ran out of time
	retry    time.Time // set after such a one
	asked    []chan<- *ui.Bindings
	// What the manager keeps of the state now shown.
	remembered *shownState
}

func newEvaluation(m *Manager, key string, req realtime.PanelRequest, p Plugin, tmpl *ui.Template, params map[string]any) *evaluation {
	_, dialog, _ := strings.Cut(req.TemplateID, "#")
	e := &evaluation{
		m: m, key: key, req: req, plugin: p, tmpl: tmpl, dialog: dialog, deps: tmpl.Deps(), params: params,
		holders: map[*handle]struct{}{}, wake: make(chan struct{}, 1), asks: make(chan chan<- *ui.Bindings),
	}
	e.state.Store(&realtime.PanelState{Revision: realtime.NextVersion(), Status: realtime.PanelLoading})
	return e
}

func (e *evaluation) poke(what uint32) {
	e.changed.Or(what)
	signal(e.wake)
}

func (e *evaluation) pokes(what uint32) func() { return func() { e.poke(what) } }

// showLocked follows whether some holder shows the panel. m.mu held.
func (e *evaluation) showLocked() {
	shown := false
	for h := range e.holders {
		shown = shown || !h.req.Host.Hidden
	}
	if e.shown.Swap(shown) != shown {
		e.poke(changedSight)
	}
}

func (e *evaluation) run() {
	defer e.cancel()
	defer func() {
		e.release()
		e.m.shown.replace(e.remembered)
		e.forget()
	}()
	// A bug here must not end klados: it ends the panel. The panic's value
	// may quote an object.
	defer func() {
		if r := recover(); r != nil {
			slox.Error(e.m.ctx, "plugin panel panicked", "plugin", e.req.Plugin, "file", e.tmpl.File, "panic", fmt.Sprintf("%T", r), "stack", string(debug.Stack()))
			e.m.mu.Lock()
			e.m.dropLocked(e)
			e.m.mu.Unlock()
			e.publish(realtime.PanelState{Ended: errPanicked})
		}
	}()
	e.watch()
	timer := time.NewTimer(0)
	defer timer.Stop()
	what := uint32(changedAll)
	for {
		next := e.step(what)
		e.answer()
		var due <-chan time.Time
		if !next.IsZero() {
			timer.Reset(time.Until(next))
			due = timer.C
		}
		select {
		case <-e.ctx.Done():
			return
		case <-e.wake:
		case <-due:
		case ask := <-e.asks:
			e.asked = append(e.asked, ask)
		}
		// Who asks does not wait for the next turn of a panel that keeps
		// changing.
		if rest := time.Until(e.last.Add(Interval)); rest > 0 && len(e.asked) == 0 {
			timer.Reset(rest)
			select {
			case <-e.ctx.Done():
				return
			case <-timer.C:
			case ask := <-e.asks:
				e.asked = append(e.asked, ask)
			}
		}
		what = e.changed.Swap(0)
	}
}

func (e *evaluation) watch() {
	cfg := e.m.cfg
	e.cancels = append(e.cancels, cfg.Clusters.Watch(e.req.Context, e.pokes(changedFacts)))
	if e.deps.ReadsHost("settings") {
		e.cancels = append(e.cancels, cfg.Plugins.WatchSettings(e.req.Plugin, e.pokes(changedSettings)))
	}
	e.host = ui.Host{
		ClusterID: e.req.Context, Namespaces: e.req.Host.Namespaces, Locale: e.req.Host.Locale,
		Plugin: e.req.Plugin, PluginVersion: e.plugin.Version,
	}
	if t := e.req.Target; t != nil {
		e.host.GVR = t.GVR
	}
}

func (e *evaluation) release() {
	for _, cancel := range e.cancels {
		cancel()
	}
	e.cancels = nil
	e.follow("")
	if e.object != nil {
		e.m.sources.stop(e.object)
		e.object = nil
	}
	for _, r := range e.data {
		e.m.sources.stop(r)
	}
	e.data = nil
	e.counts.keep(nil)
}

// forget lets go of what takes memory, once nobody shows the panel: a state
// that is remembered a while longer keeps e, to ask it whether it is open.
func (e *evaluation) forget() {
	e.bindings, e.drawn, e.result, e.model, e.kinds, e.output, e.remembered = nil, nil, nil, nil, nil, ui.Output{}, nil
	e.tables.Store(nil)
	last := *e.state.Load()
	last.Model = nil
	e.state.Store(&last)
}

// step takes in what changed, evaluates if the template can see it, and
// returns when to look again though nothing is announced; zero for never. While
// every window hides the panel it only notes the change, unless an action asks
// for the inputs.
func (e *evaluation) step(what uint32) (next time.Time) {
	if why := e.m.switchedOff(e.req); why != "" {
		e.release()
		e.bindings, e.drawn = nil, nil
		e.publish(realtime.PanelState{Status: realtime.PanelError, Message: why})
		return time.Time{}
	}
	e.noted |= what
	if !e.shown.Load() && len(e.asked) == 0 {
		return time.Time{}
	}
	what, e.noted = e.noted, 0
	e.differs = e.refresh(what) || e.differs
	if e.aboutObject() && (e.object == nil || len(e.object.recs) == 0 || e.object.failure(e.req.Target.GVR) != nil) {
		e.bindings, e.result, e.drawn, e.differs = nil, nil, nil, true
		e.publish(e.withoutObject())
		return time.Time{}
	}
	now := time.Now()
	next, due := e.due(now)
	wants, held := e.differs || !e.retry.IsZero(), now.Before(e.retry)
	if due || wants && (!held || len(e.asked) > 0) {
		if !e.evaluate() {
			return time.Time{}
		}
		if e.strikes >= maxStrikes {
			e.m.switchOff(e.req, e.tmpl.File)
		}
		next, _ = e.due(time.Now())
	}
	e.publish(e.show())
	return next
}

// due is when the passing of time alone changes the model: a tick, an input
// that turns stale. After an evaluation that was late it is the next try.
func (e *evaluation) due(now time.Time) (next time.Time, due bool) {
	if !e.retry.IsZero() {
		return e.retry, !now.Before(e.retry)
	}
	at := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	if e.deps.Tick > 0 && !e.last.IsZero() {
		at(e.last.Add(e.deps.Tick))
	}
	for _, since := range e.outdated() {
		// Once an evaluation was after that moment, the values are marked.
		if t := since.Add(ui.StaleAfter); e.last.Before(t) {
			at(t)
		}
	}
	return next, !next.IsZero() && !now.Before(next)
}

// outdated is since when each input that is behind has been.
func (e *evaluation) outdated() []time.Time {
	var out []time.Time
	if e.output.State == ui.OutputStale {
		out = append(out, e.output.StaleSince)
	}
	for _, r := range e.data {
		if t := r.outdatedSince(); !t.IsZero() {
			out = append(out, t)
		}
	}
	return out
}

func (e *evaluation) aboutObject() bool { return e.req.Target != nil && e.req.Target.Name != "" }

// refresh reads the inputs that may have changed, and tells whether the
// template can see a difference.
func (e *evaluation) refresh(what uint32) bool {
	cfg, differs := e.m.cfg, false
	if what&changedFacts != 0 {
		f := cfg.Clusters.Facts(e.req.Context)
		host := e.host
		host.ClusterName, host.ReadOnly, host.Version, host.Capabilities, host.Health = f.Name, f.ReadOnly, f.Version, f.Capabilities, f.Health
		differs = !reflect.DeepEqual(e.visible(host), e.visible(e.host)) || e.kinds.changed(cfg.Clusters.Kinds(e.req.Context))
		e.host, e.trouble = host, f.Trouble
	}
	if what&changedSettings != 0 && e.deps.ReadsHost("settings") {
		s := cfg.Plugins.Settings(e.req.Plugin)
		differs = differs || !reflect.DeepEqual(s, e.host.Settings)
		e.host.Settings = s
	}
	if what&changedObject != 0 && e.aboutObject() {
		t := e.req.Target
		if e.object == nil {
			e.object = e.m.sources.object(ui.ObjectRef{Context: e.req.Context, GVR: t.GVR, Namespace: t.Namespace, Name: t.Name}, e.pokes(changedObject))
			differs = true
		} else {
			differs = e.object.look() || differs
		}
		uid := ""
		if len(e.object.recs) > 0 {
			uid = e.object.recs[0].UID
		}
		e.follow(uid)
		// The change of the object made the output stale.
		what |= changedOutput
	}
	if what&changedOutput != 0 && e.unwatch != nil {
		o := e.readOutput(e.outputRef())
		differs = differs || !reflect.DeepEqual(o, e.output)
		e.output = o
	}
	if what&changedData != 0 {
		for _, r := range e.data {
			differs = r.look() || differs
		}
	}
	if what&changedViews != 0 {
		differs = e.counts.look() || differs
	}
	return differs || what&changedRefresh != 0 || what&changedSight != 0 && e.deps.Tick > 0 && e.shown.Load()
}

// visible is what of the facts the template can see.
func (e *evaluation) visible(h ui.Host) ui.Host {
	v := ui.Host{ReadOnly: h.ReadOnly}
	if h.ReadOnly || e.deps.ReadsHost("cluster.name") {
		v.ClusterName = h.ClusterName
	}
	if e.deps.ReadsHost("cluster.version") {
		v.Version = h.Version
	}
	if e.deps.ReadsHost("cluster.capabilities") {
		v.Capabilities = h.Capabilities
	}
	if e.deps.ReadsHost("cluster.health") {
		v.Health = h.Health
	}
	return v
}

func (e *evaluation) outputRef() plugin.OutputRef {
	return plugin.OutputRef{ObjectID: plugin.ObjectID{Context: e.req.Context, GVR: e.req.Target.GVR, UID: e.uid}, Plugin: e.req.Plugin}
}

// follow watches the plugin's output for the object with uid, if the template
// reads it.
func (e *evaluation) follow(uid string) {
	if uid == e.uid {
		return
	}
	e.uid, e.output = uid, ui.Output{}
	e.result, e.drawn = nil, nil
	if uid != "" && uid != e.modelUID {
		e.model = nil
	}
	if e.unwatch != nil {
		e.unwatch()
		e.unwatch = nil
	}
	if uid != "" && e.deps.Output {
		e.unwatch = e.m.cfg.Outputs.WatchOutput(e.outputRef(), e.pokes(changedOutput))
	}
}

var outputStates = map[plugin.OutputState]ui.OutputState{
	plugin.OutputAbsent: ui.OutputAbsent, plugin.OutputPending: ui.OutputPending, plugin.OutputFresh: ui.OutputFresh,
	plugin.OutputStale: ui.OutputStale, plugin.OutputError: ui.OutputError, plugin.OutputUnavailable: ui.OutputUnavailable,
}

func (e *evaluation) readOutput(ref plugin.OutputRef) ui.Output {
	o := e.m.cfg.Outputs.Output(ref)
	out := ui.Output{State: outputStates[o.State], Value: o.Value, StaleSince: o.StaleSince, Reason: o.Reason}
	if o.State == plugin.OutputUnavailable && e.plugin.Enriches(ref.GVR) {
		// Its module is still starting; a plugin whose module failed has no
		// panels.
		out.State = ui.OutputPending
	}
	return out
}

// evaluate evaluates the template over the inputs; false when the panel was
// closed meanwhile.
func (e *evaluation) evaluate() bool {
	done, ok := e.m.takeTurn(e.ctx, e.req)
	if !ok {
		return false
	}
	defer done()
	e.m.evaluations.Add(1)
	e.last, e.differs, e.left = time.Now(), false, Deadline
	b := &ui.Bindings{Host: e.host, Output: e.output, Params: e.params, Missing: e.req.Caps.Missing}
	b.Host.Now = e.last
	if e.object != nil {
		objs, err := e.object.src.objects(e.ctx, e.object.recs)
		if err != nil {
			e.bindings, e.drawn, e.result = nil, nil, &ui.Result{Status: ui.StatusError, Message: err.Error()}
			return true
		}
		b.Object = objs[0]
	}
	if e.kinds = askKinds(e.m.cfg.Clusters.Kinds(e.req.Context)); e.kinds != nil {
		b.Kinds = e.kinds
	}
	var res *ui.Result
	if len(e.deps.Data) == 0 || e.readData(b) {
		e.compute(func(ctx context.Context) { res = e.draw(ctx, b) })
	}
	if e.ctx.Err() != nil {
		return false
	}
	e.bindings = b
	if res == nil || res.Late {
		e.wasLate()
		return true
	}
	e.late, e.retry = 0, time.Time{}
	if res.TooExpensive {
		e.strikes++
	} else {
		e.strikes = 0
	}
	e.m.logFailures(e.req, res.Diagnostics)
	e.result, e.drawn = res, b
	e.tables.Store(&res.Tables)
	return true
}

// compute runs fn, which evaluates something of the template, in one of the
// turns that all plugins share, for what is left of Deadline. false: that was
// too short, or the panel is closed.
func (e *evaluation) compute(fn func(ctx context.Context)) bool {
	select {
	case e.m.turns <- struct{}{}:
	case <-e.ctx.Done():
		return false
	}
	defer func() { <-e.m.turns }()
	start := time.Now()
	ctx, cancel := context.WithTimeout(e.ctx, e.left)
	defer cancel()
	fn(ctx)
	e.left -= time.Since(start)
	return ctx.Err() == nil
}

func (e *evaluation) wasLate() {
	now := time.Now()
	if now.Before(e.retry) {
		return // an action asked for the inputs meanwhile
	}
	e.retry = now.Add(min(lateRetry<<min(e.late, 10), maxLateRetry))
	e.late++
}

// draw evaluates the template, with the sizes of the views it shows; nil when
// the time was over before that.
func (e *evaluation) draw(ctx context.Context, b *ui.Bindings) *ui.Result {
	evaluate := func() *ui.Result {
		if e.dialog != "" {
			return ui.EvaluateDialog(ctx, e.tmpl, e.dialog, b)
		}
		return ui.Evaluate(ctx, e.tmpl, b)
	}
	declared, now := map[string]string{}, map[string]bool{}
	views := ui.Views(ctx, e.tmpl, b, e.deps.Views)
	if ctx.Err() != nil {
		return nil
	}
	for _, v := range views {
		if key := e.count(v.Query, now); key != "" {
			declared[v.Name] = key
		}
	}
	b.Views, b.Tables = e.counts.summaries(e.deps.Views, declared), e.counts.totals(e.counts.tables)
	res := evaluate()
	tables := map[string]string{}
	for table, v := range res.Tables {
		if v.Total {
			if key := e.count(v.Query, now); key != "" {
				tables[table] = key
			}
		}
	}
	e.counts.tables = tables
	// The model names the views; one that is open elsewhere has a size already.
	if t := e.counts.totals(tables); res.Model != nil && !reflect.DeepEqual(t, b.Tables) {
		b.Tables = t
		res = evaluate()
	}
	e.counts.keep(now)
	return res
}

func (e *evaluation) count(query map[string]any, now map[string]bool) (key string) {
	return e.counts.open(e.m.ctx, e.m.cfg.Views, query, now, e.pokes(changedViews))
}

// readData follows what the data sources that the template reads name now, and
// binds their results; false when there was no time to find out. Decoding what
// they read may take long, and holds up no other plugin.
func (e *evaluation) readData(b *ui.Bindings) bool {
	var reqs []ui.SourceRequest
	if !e.compute(func(ctx context.Context) { reqs = ui.Sources(ctx, e.tmpl, b) }) {
		return false
	}
	reqs = slices.DeleteFunc(reqs, func(r ui.SourceRequest) bool { return !slices.Contains(e.deps.Data, r.Name) })
	was, lookups := e.data, 0
	e.data = map[string]*reading{}
	for _, r := range reqs {
		if r.Key == "" || r.Failed != nil || r.Skip || e.data[r.Key] != nil || !e.mayRead(r) {
			continue
		}
		if r.Kind == "lookup" {
			if lookups++; lookups > ui.MaxLookups {
				continue
			}
		}
		switch old := was[r.Key]; {
		case old != nil:
			e.data[r.Key] = old
		case r.Kind == "lookup":
			e.data[r.Key] = e.m.sources.object(r.Lookup, e.pokes(changedData))
		default:
			e.data[r.Key] = e.m.sources.list(r, e.pokes(changedData))
		}
	}
	for key, r := range was {
		if e.data[key] != r {
			e.m.sources.stop(r)
		}
	}
	out := ui.ResolveSources(e.ctx, reqs, readings(e.data), e.plugin.Allows)
	for _, r := range reqs {
		if r.Kind == "fn" || r.Kind == "metric" {
			out[r.Name] = ui.DataResult{State: ui.DataUnavailable, Error: "this klados has no " + r.Kind + " sources yet"}
		} else if from := e.data[r.Key]; from != nil {
			res := out[r.Name]
			res.Since = from.outdatedSince()
			out[r.Name] = res
		}
	}
	b.Data = out
	return true
}

// mayRead tells whether r is worth following; ui.ResolveSources says why not.
func (e *evaluation) mayRead(r ui.SourceRequest) bool {
	switch r.Kind {
	case "lookup":
		return r.Lookup.Name != "" && e.plugin.Allows(r.Lookup.GVR, "get")
	case "lookupAll":
		return e.plugin.Allows(r.List.GVR, "list") && e.plugin.Allows(r.List.GVR, "watch")
	}
	return false
}

// withoutObject is the state while there is no object to evaluate over.
func (e *evaluation) withoutObject() realtime.PanelState {
	t := e.req.Target
	s := realtime.PanelState{Status: realtime.PanelError, Model: e.model}
	err := e.object.failure(t.GVR)
	switch {
	case err == nil:
		s.Message = fmt.Sprintf("%s %s does not exist", t.GVR, strings.TrimPrefix(t.Namespace+"/"+t.Name, "/"))
	case errors.Is(err, ui.ErrForbidden):
		e.model = nil
		s.Message, s.Model = "Not permitted: get on "+t.GVR, nil
	case e.trouble != "":
		s.Message = e.trouble
	case errors.Is(err, ui.ErrPending):
		s.Status = realtime.PanelLoading
	default:
		s.Message = err.Error()
	}
	return s
}

// show is the state for the last result.
func (e *evaluation) show() realtime.PanelState {
	s := realtime.PanelState{Status: realtime.PanelError, TargetUID: e.uid, Model: e.model}
	switch r := e.result; {
	case r == nil && e.late < slowAfter:
		s.Status = realtime.PanelLoading
	case r == nil:
		s.Message = e.slow()
	case r.Status == ui.StatusOK:
		e.model, e.modelUID = r.JSON, e.uid
		s.Status, s.Message, s.Model = realtime.PanelLive, e.behind(), e.model
		if s.Message != "" {
			s.Status = realtime.PanelStale
		}
	case r.Status == ui.StatusPending:
		s.Status = realtime.PanelLoading
	default:
		s.Message = r.Message
	}
	return s
}

// slow is why the last evaluation came to nothing: it ran out of time.
func (e *evaluation) slow() string {
	if e.late < slowAfter {
		return "klados is busy: this view is not up to date"
	}
	return "This view takes too long to draw (plugin " + e.req.Plugin + "). klados goes on trying, but not often."
}

// behind is why the model is of inputs older than they should be, or "".
func (e *evaluation) behind() string {
	if e.late > 0 {
		return e.slow()
	}
	if e.trouble != "" && (e.object != nil || len(e.data) > 0 || len(e.counts.views) > 0) {
		return e.trouble
	}
	if e.object != nil {
		if st := e.object.st; st.State == realtime.StateError || st.State == realtime.StateDisconnected {
			return "The cluster does not tell about changes of the object: " + st.Message
		}
	}
	if since := e.output.StaleSince; e.output.State == ui.OutputStale && e.last.Sub(since) >= ui.StaleAfter {
		return "The plugin is still computing its values for this object"
	}
	for _, r := range e.data {
		if since := r.outdatedSince(); !since.IsZero() && e.last.Sub(since) >= ui.StaleAfter {
			return "Some of the data is being read again"
		}
	}
	return ""
}

// publish makes s the panel's state and tells the windows, if it is another.
func (e *evaluation) publish(s realtime.PanelState) {
	old := e.state.Load()
	same := bytes.Equal(old.Model, s.Model)
	if same && s.Ended == nil && old.Status == s.Status && old.Message == s.Message && old.TargetUID == s.TargetUID {
		return
	}
	if same {
		s.Model = old.Model
	}
	s.Revision = realtime.NextVersion()
	e.remember(s)
	e.state.Store(&s)
	e.m.mu.Lock()
	notify := make([]func(), 0, len(e.holders))
	for h := range e.holders {
		notify = append(notify, h.notify)
	}
	e.m.mu.Unlock()
	for _, fn := range notify {
		fn()
	}
}
