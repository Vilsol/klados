package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// What may have changed, as the inputs are told.
const (
	changedFacts uint32 = 1 << iota
	changedSettings
	changedObject
	changedOutput
	changedData
	changedViews
	changedWindow // which windows there are, which show the panel, what one adds
	changedSwitch // the template was switched off
	changedRefresh
	changedAll = 1<<iota - 1
)

// inputs are what a panel reads, for all windows with equal requests: they
// share the goroutine (run) that owns the fields below asks, and what it
// follows. Each evaluation over them is for the windows that add the same.
type inputs struct {
	m      *Manager
	key    string
	req    realtime.PanelRequest
	plugin Plugin
	tmpl   *ui.Template
	dialog string
	deps   ui.Deps
	// What the template reads of its declared views, beside their size.
	tallies map[string]ui.Tallies
	params  map[string]any

	ctx    context.Context
	cancel context.CancelFunc
	// Under m.mu: the evaluations, that of the windows which add nothing, and
	// those whose last window has gone, for run to clear away.
	evals map[*evaluation]struct{}
	plain *evaluation
	gone  []*evaluation
	// The sources to run again, by name; "" for all.
	again map[string]bool

	changed atomic.Uint32
	wake    chan struct{}
	asks    chan ask

	cancels []func()
	host    ui.Host
	trouble string
	kinds   *askedKinds
	rights  *askedRights
	object  *reading                 // nil for a panel about no object
	fields  []resource.OverviewField // of the object, for a template that shows them
	offered map[string]bool          // of tallies, whose cells the engine has
	uid     string                   // the object's, "" while there is none
	output  ui.Output
	unwatch func() // the output of uid
	// What its data sources read, those in declared, and what its trees and graphs
	// walk through, by request key.
	data     map[string]*reading
	declared map[string]bool
	// The results of data functions by request key, and those keys by the name of
	// the source; whether some window shows the panel.
	fns    map[string]*function
	fnKeys map[string]string
	wants  bool
	// The answers to its queries by their identity, and which are of data sources, by
	// their name.
	metrics   map[string]*metricHold
	metricFor map[string]string
	counts    counts
	asked     []ask

	// What may have changed while no window showed the panel.
	noted uint32
	// rev counts the changes that the template can see, those that the
	// passing of time made until at too.
	rev uint64
	at  time.Time
	// When the last evaluation began, from when on what changes counts the time to
	// the next, and how long that may take.
	began time.Time
	last  time.Time
	room  time.Duration
	bound bound
}

// bound are the inputs of rev as expressions read them.
type bound struct {
	rev uint64 // 0 for none
	b   *ui.Bindings
	// What evaluating the arguments of data sources and views took of the time
	// that an evaluation has.
	spent    time.Duration
	declared map[string]bool // the views that expressions read, by query
	failed   error
}

// ask is somebody's question for the newest inputs of an evaluation (Now).
type ask struct {
	e      *evaluation
	answer chan<- *ui.Bindings
}

func newInputs(m *Manager, key string, req realtime.PanelRequest, p Plugin, tmpl *ui.Template, params map[string]any) *inputs {
	_, dialog, _ := strings.Cut(req.TemplateID, "#")
	return &inputs{
		m: m, key: key, req: req, plugin: p, tmpl: tmpl, dialog: dialog, deps: tmpl.Deps(), tallies: tmpl.Tallies(), params: params,
		evals: map[*evaluation]struct{}{}, wake: make(chan struct{}, 1), asks: make(chan ask), rev: 1, wants: true, room: Deadline,
	}
}

func (in *inputs) poke(what uint32) {
	in.changed.Or(what)
	signal(in.wake)
}

func (in *inputs) pokes(what uint32) func() { return func() { in.poke(what) } }

func (in *inputs) run() {
	defer in.cancel()
	defer in.end()
	// A bug here must not end klados: it ends the panel. The panic's value
	// may quote an object.
	defer func() {
		if r := recover(); r != nil {
			slox.Error(in.m.ctx, "plugin panel panicked", "plugin", in.req.Plugin, "file", in.tmpl.File, "panic", fmt.Sprintf("%T", r), "stack", string(debug.Stack()))
			in.m.mu.Lock()
			in.m.dropLocked(in)
			evals := slices.Collect(maps.Keys(in.evals))
			in.m.mu.Unlock()
			for _, e := range evals {
				e.publish(realtime.PanelState{Ended: errPanicked})
			}
		}
	}()
	in.watch()
	timer := time.NewTimer(0)
	defer timer.Stop()
	what := uint32(changedAll)
	for {
		next := in.step(what)
		var due <-chan time.Time
		if !next.IsZero() {
			timer.Reset(time.Until(next))
			due = timer.C
		}
		select {
		case <-in.ctx.Done():
			return
		case <-in.wake:
		case <-due:
		case a := <-in.asks:
			in.asked = append(in.asked, a)
		}
		// Who asks does not wait for the next turn of a panel that keeps
		// changing, nor what a user does for the rest after a long one.
		for len(in.asked) == 0 {
			from := in.last
			if in.changed.Load()&changedWindow != 0 {
				from = in.began
			}
			rest := time.Until(from.Add(Interval))
			if rest <= 0 {
				break
			}
			timer.Reset(rest)
			select {
			case <-in.ctx.Done():
				return
			case <-timer.C:
			case <-in.wake:
			case a := <-in.asks:
				in.asked = append(in.asked, a)
			}
		}
		what = in.changed.Swap(0)
	}
}

// end lets go of everything, once no window has the panel. States that are
// remembered a while longer keep in, to ask whether it is open.
func (in *inputs) end() {
	in.release()
	in.m.mu.Lock()
	evals := append(slices.Collect(maps.Keys(in.evals)), in.gone...)
	in.m.mu.Unlock()
	for _, e := range evals {
		e.retire()
	}
	in.output, in.kinds, in.bound, in.asked = ui.Output{}, nil, bound{}, nil
}

func (in *inputs) watch() {
	cfg := in.m.cfg
	in.cancels = append(in.cancels, cfg.Clusters.Watch(in.req.Context, in.pokes(changedFacts)))
	if in.readsSettings() {
		in.cancels = append(in.cancels, cfg.Plugins.WatchSettings(in.req.Plugin, in.pokes(changedSettings)))
	}
	in.host = ui.Host{
		ClusterID: in.req.Context, Namespaces: in.req.Host.Namespaces, Locale: in.req.Host.Locale,
		Plugin: in.req.Plugin, PluginVersion: in.plugin.Version, SettingDefaults: in.plugin.SettingDefaults,
	}
	if t := in.req.Target; t != nil {
		in.host.GVR = t.GVR
	}
	if in.deps.Overview && cfg.Descriptors != nil {
		in.cancels = append(in.cancels, cfg.Descriptors.OnColumnsChanged(func(gvr string) {
			if gvr == in.req.Target.GVR {
				in.poke(changedObject)
			}
		}))
	}
}

func (in *inputs) release() {
	for _, cancel := range in.cancels {
		cancel()
	}
	in.cancels = nil
	in.follow("")
	if in.object != nil {
		in.m.sources.stop(in.object)
		in.object = nil
	}
	for _, r := range in.data {
		in.m.sources.stop(r)
	}
	for _, f := range in.fns {
		f.watch.Close()
	}
	in.data, in.declared, in.fns, in.fnKeys, in.metricFor = nil, nil, nil, nil, nil
	in.keepMetrics(nil)
	in.counts.keep(nil)
}

// step takes in what changed, and has those evaluations made that a window
// shows or an action asks for, if the template can see a difference. It returns
// when to look again though nothing is announced; zero for never. While every
// window hides the panel it only notes what changed.
func (in *inputs) step(what uint32) (next time.Time) {
	evals := in.windows()
	if why := in.m.switchedOff(in.req); why != "" {
		in.release()
		in.bound = bound{}
		for _, e := range evals {
			e.none(realtime.PanelState{Status: realtime.PanelError, Message: why})
			in.answer(e, false)
		}
		in.asked = nil
		return time.Time{}
	}
	in.noted |= what
	evals = slices.DeleteFunc(evals, func(e *evaluation) bool { return !e.shown.Load() && !in.askedFor(e) })
	in.wantFunctions(len(evals) > 0)
	in.wantMetrics(evals)
	if len(evals) == 0 {
		in.asked = nil
		return time.Time{}
	}
	what, in.noted = in.noted, 0
	if in.refresh(what) {
		in.rev++
	}
	gone := in.aboutObject() && (in.object == nil || len(in.object.recs) == 0 || in.object.failure(in.req.Target.GVR) != nil)
	if gone {
		in.bound = bound{}
	} else if now, at := time.Now(), in.passing(); !at.IsZero() && !now.Before(at) {
		in.rev++
		in.at = now
	}
	for _, e := range evals {
		if gone {
			e.turnTo(in.uid)
			e.none(in.withoutObject(e))
		} else if retry := e.step(); next.IsZero() || !retry.IsZero() && retry.Before(next) {
			next = retry
		}
		in.answer(e, true)
	}
	in.asked = nil // what is left is of windows that have closed
	if at := in.passing(); !gone && (next.IsZero() || !at.IsZero() && at.Before(next)) {
		next = at
	}
	return next
}

// windows are the evaluations there are now. Those that nobody holds any more
// are cleared away.
func (in *inputs) windows() []*evaluation {
	in.m.mu.Lock()
	evals, gone := slices.Collect(maps.Keys(in.evals)), in.gone
	in.gone = nil
	in.m.mu.Unlock()
	for _, e := range evals {
		e.adopt()
	}
	for _, e := range gone {
		e.retire()
	}
	if len(gone) > 0 {
		in.trim()
	}
	return evals
}

func (in *inputs) askedFor(e *evaluation) bool {
	return slices.ContainsFunc(in.asked, func(a ask) bool { return a.e == e })
}

// passing is when the passing of time alone changes the model next, by a tick or
// an input that turns stale; zero for never.
func (in *inputs) passing() (next time.Time) {
	at := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	if in.deps.Tick > 0 {
		at(in.at.Add(in.deps.Tick))
	}
	for _, since := range in.outdated() {
		// Once an evaluation was after that moment, the values are marked.
		if t := since.Add(ui.StaleAfter); in.at.Before(t) {
			at(t)
		}
	}
	return next
}

// outdated is since when each input that is behind has been.
func (in *inputs) outdated() []time.Time {
	var out []time.Time
	if in.output.State == ui.OutputStale {
		out = append(out, in.output.StaleSince)
	}
	for _, r := range in.data {
		if t := r.outdatedSince(); !t.IsZero() {
			out = append(out, t)
		}
	}
	for _, f := range in.fns {
		if t := f.outdatedSince(); !t.IsZero() {
			out = append(out, t)
		}
	}
	for _, h := range in.metrics {
		if t := h.outdatedSince(); !t.IsZero() {
			out = append(out, t)
		}
	}
	return out
}

func (in *inputs) readsSettings() bool {
	return in.req.Slot == "settings" || in.deps.ReadsHost("settings")
}

func (in *inputs) aboutObject() bool { return in.req.Target != nil && in.req.Target.Name != "" }

// refresh reads the inputs that may have changed, and tells whether the
// template can see a difference.
func (in *inputs) refresh(what uint32) bool {
	cfg, differs := in.m.cfg, false
	if what&changedFacts != 0 {
		f := cfg.Clusters.Facts(in.req.Context)
		host := in.host
		host.ClusterName, host.ReadOnly, host.Version, host.Capabilities, host.Health = f.Name, f.ReadOnly, f.Version, f.Capabilities, f.Health
		differs = !reflect.DeepEqual(in.visible(host), in.visible(in.host)) || in.kinds.changed(cfg.Clusters.Kinds(in.req.Context)) || in.rights.changed()
		in.host, in.trouble = host, f.Trouble
	}
	if what&changedSettings != 0 && in.readsSettings() {
		s, secrets := cfg.Plugins.Settings(in.req.Plugin)
		differs = differs || !reflect.DeepEqual(s, in.host.Settings) || !slices.Equal(secrets, in.host.SecretsSaved)
		in.host.Settings, in.host.SecretsSaved = s, secrets
	}
	if what&changedObject != 0 && in.aboutObject() {
		t, fields := in.req.Target, in.overviewFields()
		if in.object == nil || !slices.Equal(fields, in.fields) {
			before := in.object
			in.object = in.m.sources.object(ui.ObjectRef{Context: in.req.Context, GVR: t.GVR, Namespace: t.Namespace, Name: t.Name}, fieldCells(fields), in.pokes(changedObject))
			in.object.own = fieldCells(slices.DeleteFunc(slices.Clone(fields), func(f resource.OverviewField) bool { return f.Plugin != "" }))
			in.fields, differs = fields, true
			if before != nil {
				in.m.sources.stop(before)
			}
		} else {
			differs = in.object.look() || differs
		}
		uid := ""
		if len(in.object.recs) > 0 {
			uid = in.object.recs[0].UID
		}
		in.follow(uid)
		// The change of the object made the output stale.
		what |= changedOutput
	}
	if what&changedOutput != 0 && in.unwatch != nil {
		o := in.readOutput(in.outputRef())
		differs = differs || !reflect.DeepEqual(o, in.output)
		in.output = o
	}
	if what&changedData != 0 {
		for _, r := range in.data {
			differs = r.look() || differs
		}
		for _, f := range in.fns {
			differs = f.look() || differs
		}
		for _, h := range in.metrics {
			differs = h.look() || differs
		}
	}
	if what&changedRefresh != 0 {
		in.askAgain()
	}
	if what&changedViews != 0 {
		differs = in.counts.look() || differs
	}
	return differs || what&changedRefresh != 0
}

// visible is what of the facts the template can see.
func (in *inputs) visible(h ui.Host) ui.Host {
	v := ui.Host{ReadOnly: h.ReadOnly}
	if h.ReadOnly || in.deps.ReadsHost("cluster.name") {
		v.ClusterName = h.ClusterName
	}
	if in.deps.ReadsHost("cluster.version") {
		v.Version = h.Version
	}
	if in.deps.ReadsHost("cluster.capabilities") {
		v.Capabilities = h.Capabilities
	}
	if in.deps.ReadsHost("cluster.health") {
		v.Health = h.Health
	}
	return v
}

func (in *inputs) outputRef() plugin.OutputRef {
	return plugin.OutputRef{ObjectID: plugin.ObjectID{Context: in.req.Context, GVR: in.req.Target.GVR, UID: in.uid}, Plugin: in.req.Plugin}
}

// follow watches the plugin's output for the object with uid, if the template
// reads it.
func (in *inputs) follow(uid string) {
	if uid == in.uid {
		return
	}
	in.uid, in.output = uid, ui.Output{}
	if in.unwatch != nil {
		in.unwatch()
		in.unwatch = nil
	}
	if uid != "" && in.deps.Output {
		in.unwatch = in.m.cfg.Outputs.WatchOutput(in.outputRef(), in.pokes(changedOutput))
	}
}

var outputStates = map[plugin.OutputState]ui.OutputState{
	plugin.OutputAbsent: ui.OutputAbsent, plugin.OutputPending: ui.OutputPending, plugin.OutputFresh: ui.OutputFresh,
	plugin.OutputStale: ui.OutputStale, plugin.OutputError: ui.OutputError, plugin.OutputUnavailable: ui.OutputUnavailable,
}

func (in *inputs) readOutput(ref plugin.OutputRef) ui.Output {
	o := in.m.cfg.Outputs.Output(ref)
	out := ui.Output{State: outputStates[o.State], Value: o.Value, StaleSince: o.StaleSince, Reason: o.Reason}
	if o.State == plugin.OutputUnavailable && in.plugin.Enriches(ref.GVR) {
		// Its module is still starting; a plugin whose module failed has no
		// panels.
		out.State = ui.OutputPending
	}
	return out
}

// bind gives the inputs of rev, which every evaluation over them shares, for e,
// whose window and time finding them out is for. false: the time was over
// before that, and b has what is known; or e is closed.
func (in *inputs) bind(e *evaluation) (bound, bool) {
	if in.bound.rev == in.rev {
		return in.bound, true
	}
	in.at = time.Now()
	b := &ui.Bindings{Host: in.host, Output: in.output, Params: in.params, Missing: in.req.Caps.Missing, Kept: &ui.Kept{}}
	b.Host.Now = in.at
	out, left := bound{rev: in.rev, b: b, declared: map[string]bool{}}, in.room
	if in.object != nil {
		objs, err := in.object.src.objects(e.ctx, in.object.recs)
		if err != nil {
			out.failed = err
			return out, e.ctx.Err() == nil
		}
		b.Object, b.Overview = objs[0], overviewOf(in.object.recs[0], in.fields)
	}
	if in.kinds = askKinds(in.m.cfg.Clusters.Kinds(in.req.Context)); in.kinds != nil {
		b.Kinds = in.kinds
	}
	if in.m.cfg.Rights != nil {
		in.rights = &askedRights{Rights: in.m.cfg.Rights(in.req.Context), said: map[[4]string]string{}}
		b.Rights = in.rights
	}
	if len(in.deps.Data) > 0 && !in.readData(e.ctx, b, &left) {
		return out, false
	}
	if e.ctx.Err() != nil {
		return out, false
	}
	if len(in.deps.Views) > 0 {
		var views []ui.ViewRequest
		if !in.m.compute(e.ctx, &left, func(ctx context.Context) { views = ui.Views(ctx, in.tmpl, b, in.deps.Views) }) {
			return out, false
		}
		keys := map[string]string{}
		for _, v := range views {
			if key := in.count(v.Query, out.declared); key != "" {
				keys[v.Name] = key
				in.offer(v)
				in.counts.views[key].tally(in.tallies[v.Name])
			}
		}
		b.Views = in.counts.summaries(in.deps.Views, keys, in.tallies, in.req.Plugin == ui.App)
	}
	out.spent = in.room - left
	in.bound = out
	return out, true
}

func (in *inputs) count(query map[string]any, now map[string]bool) (key string) {
	return in.counts.open(in.m.ctx, in.m.cfg.Views, query, now, in.pokes(changedViews))
}

// trim lets go of the views that no evaluation counts any more, and of the queries
// and what is read that none has.
func (in *inputs) trim() {
	now, asked, read := map[string]bool{}, in.sourceQueries(), map[string]bool{}
	maps.Copy(read, in.declared)
	maps.Copy(now, in.bound.declared)
	in.m.mu.Lock()
	defer in.m.mu.Unlock()
	for e := range in.evals {
		for ; e != nil; e = e.from { // what a new one is still to adopt
			for _, key := range e.tables {
				now[key] = true
			}
			for key := range e.queries {
				asked[key] = true
			}
			for _, key := range e.drew {
				asked[key] = true
			}
			for key, r := range e.reads {
				read[key] = true
				if r.Kind == "health" && r.Beside >= listedFrom {
					read[healthList(r.Lookup).Key] = true
				}
			}
		}
	}
	for key, r := range in.data {
		if !read[key] {
			in.m.sources.stop(r)
			delete(in.data, key)
		}
	}
	in.counts.keep(now)
	in.keepMetrics(asked)
}

// readData follows what the data sources that the template reads name now, and
// binds their results; false when there was no time to find out. Decoding what
// they read may take long, and holds up no other plugin.
func (in *inputs) readData(ctx context.Context, b *ui.Bindings, left *time.Duration) bool {
	for level := in.tmpl.SourceLevels(); level > 0; level-- {
		if !in.readLevel(ctx, b, left, level == 1) {
			return false
		}
	}
	return true
}

// readLevel does it for the sources that read no others, or those whose results
// are in b. Those that still wait have no request; at the last level all are known.
func (in *inputs) readLevel(ctx context.Context, b *ui.Bindings, left *time.Duration, last bool) bool {
	var reqs []ui.SourceRequest
	if !in.m.compute(ctx, left, func(ctx context.Context) { reqs = ui.Sources(ctx, in.tmpl, b) }) {
		return false
	}
	reqs = slices.DeleteFunc(reqs, func(r ui.SourceRequest) bool { return !slices.Contains(in.deps.Data, ui.SourceOf(r.Name)) })
	in.declared = map[string]bool{}
	for _, r := range reqs {
		if r.Key != "" && r.Failed == nil && !r.Skip && in.mayRead(r) {
			in.declared[r.Key] = true
			in.read(r)
		}
	}
	in.followFunctions(reqs, last)
	in.metricFor = map[string]string{}
	out := ui.ResolveSources(ctx, reqs, readings(in.data), in.plugin.Allows)
	for _, r := range reqs {
		if r.Kind == "fn" || r.Kind == "metric" {
			switch f := in.fns[r.Key]; {
			case r.Failed != nil:
				if r.Failed.State != ui.DataPending {
					out[r.Name] = *r.Failed
				}
			case r.Skip:
				out[r.Name] = ui.DataResult{State: ui.DataReady}
			case r.Kind == "fn" && f != nil:
				out[r.Name] = f.result(in.req.Plugin)
			case r.Kind == "metric":
				in.metricFor[r.Name] = in.measure(r.Metric)
				out[r.Name] = in.metrics[r.Key].got.Result(r.Metric)
			default:
				out[r.Name] = ui.DataResult{State: ui.DataUnavailable, Error: "this klados has no data functions"}
			}
		} else if from := in.data[r.Key]; from != nil {
			res := out[r.Name]
			res.Since = from.outdatedSince()
			out[r.Name] = res
		}
	}
	b.Data = out
	return true
}

// read follows what r names, until trim finds that nothing needs it.
func (in *inputs) read(r ui.SourceRequest) {
	if in.data == nil {
		in.data = map[string]*reading{}
	}
	switch {
	case in.data[r.Key] != nil:
	case r.Kind == "lookup":
		in.data[r.Key] = in.m.sources.object(r.Lookup, nil, in.pokes(changedData))
	default:
		in.data[r.Key] = in.m.sources.list(in.req, r, in.pokes(changedData))
	}
}

// steps answers what trees and graphs walk through, which is followed from the
// first question on.
type steps struct{ in *inputs }

func (s steps) Get(ctx context.Context, ref ui.ObjectRef) (map[string]any, error) {
	s.in.read(ui.SourceRequest{Kind: "lookup", Lookup: ref, Key: objectKey(ref)})
	return readings(s.in.data).Get(ctx, ref)
}

func (s steps) List(ctx context.Context, q ui.ListQuery) ([]map[string]any, string, error) {
	r := ui.SourceRequest{Kind: "lookupAll", List: q}
	r.Key = r.Identity()
	s.in.read(r)
	return readings(s.in.data).List(ctx, q)
}

const healthCell = "Name:health"

// listedFrom is how many objects of one kind and namespace are read as a list, and
// not one by one: an inventory of hundred objects is a list for each of its kinds.
const listedFrom = 4

// Health is the dot that the list of its kind has for an object.
func (s steps) Health(_ context.Context, ref ui.ObjectRef, beside int) (*ui.Health, error) {
	in, key := s.in, ui.SourceRequest{Kind: "health", Lookup: ref}.Identity()
	r := in.data[key]
	if r == nil {
		if beside >= listedFrom {
			// Once that list is there it has the object, and nothing more is asked.
			list := healthList(ref)
			in.read(list)
			if l := in.data[list.Key]; l.refused == nil && loadingFirst(l.st.State) {
				return nil, ui.ErrPending
			}
		}
		r = in.m.sources.object(ref, []string{healthCell}, in.pokes(changedData))
		if in.data == nil {
			in.data = map[string]*reading{}
		}
		in.data[key] = r
	}
	if err := r.failure(ref.GVR); err != nil {
		return nil, err
	}
	if len(r.recs) == 0 {
		return &ui.Health{Level: ui.Missing, Reason: "Does not exist"}, nil
	}
	cell, _ := r.recs[0].Cell(healthCell)
	switch cell.Kind() {
	case realtime.CellPending:
		return nil, ui.ErrPending
	case realtime.CellJSON:
		var h ui.Health
		if err := json.Unmarshal([]byte(cell.Str()), &h); err != nil || h.Level == "" {
			return nil, nil
		}
		return &h, nil
	}
	return nil, nil
}

// healthList is the list that holds ref, which is read for no more than being there.
func healthList(ref ui.ObjectRef) ui.SourceRequest {
	r := ui.SourceRequest{Kind: "lookupAll", List: ui.ListQuery{Context: ref.Context, GVR: ref.GVR, Namespace: ref.Namespace, Max: 1}}
	r.Key = r.Identity()
	return r
}

// mayRead tells whether r is worth following; ui.ResolveSources says why not.
func (in *inputs) mayRead(r ui.SourceRequest) bool {
	switch r.Kind {
	case "lookup":
		return r.Lookup.Name != "" && in.plugin.Allows(r.Lookup.GVR, "get")
	case "lookupAll":
		return in.plugin.Allows(r.List.GVR, "list") && in.plugin.Allows(r.List.GVR, "watch")
	}
	return false
}

// withoutObject is e's state while there is no object to evaluate over.
func (in *inputs) withoutObject(e *evaluation) realtime.PanelState {
	t := in.req.Target
	s := realtime.PanelState{Status: realtime.PanelError, Model: e.model}
	err := in.object.failure(t.GVR)
	switch {
	case err == nil:
		s.Message = fmt.Sprintf("%s %s does not exist", t.GVR, strings.TrimPrefix(t.Namespace+"/"+t.Name, "/"))
	case errors.Is(err, ui.ErrForbidden):
		e.model = nil
		s.Message, s.Model = "Not permitted: get on "+t.GVR, nil
		if t.GVR == helm.VirtualGVR {
			s.Message = "Not permitted: list on core.v1.secrets, where Helm keeps its releases"
		}
	case in.trouble != "":
		s.Message = in.trouble
	case errors.Is(err, ui.ErrPending):
		s.Status = realtime.PanelLoading
	default:
		s.Message = err.Error()
	}
	return s
}

// answer gives e's inputs to those who asked for them; nil when the template is
// switched off.
func (in *inputs) answer(e *evaluation, on bool) {
	in.asked = slices.DeleteFunc(in.asked, func(a ask) bool {
		if a.e != e {
			return false
		}
		var b *ui.Bindings
		switch {
		case e.bindings != nil:
			b = given(e.bindings)
		case on:
			b = &ui.Bindings{Host: in.host, Params: in.params, Missing: in.req.Caps.Missing, Kinds: in.m.cfg.Clusters.Kinds(in.req.Context)}
			b.Host.Now = time.Now()
			e.own.Load().bind(b)
		}
		a.answer <- b
		return true
	})
}
