package panel

import (
	"bytes"
	"context"
	"maps"
	"reflect"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// An evaluation that ran out of time is tried again after lateRetry, then after
// twice as long each time, whatever changes meanwhile. So a template that is
// always late costs next to nothing, and one that a busy machine held up is
// back soon.
const (
	lateRetry    = 100 * time.Millisecond
	maxLateRetry = time.Minute
	// slowAfter such evaluations in a row the panel says that it is slow: the
	// last of them had maxRoom.
	slowAfter = 6
)

// own is what one window adds to the inputs: the values of its forms, by form
// id, its chosen tabs, and what it shows of tables.
type own struct {
	forms map[string]ui.FormValues
	// typed is another number for each change of forms.
	typed  uint64
	tabs   map[string]string
	tables map[string]realtime.PanelTable
}

func (o *own) equal(p *own) bool {
	return o == p || o != nil && p != nil && o.typed == p.typed && maps.Equal(o.tabs, p.tabs) && maps.EqualFunc(o.tables, p.tables, realtime.PanelTable.Equal)
}

// bind puts what the window adds into b.
func (o *own) bind(b *ui.Bindings) {
	if o != nil {
		b.Forms, b.Tabs = o.forms, o.tabs
	}
}

// evaluation is the template drawn over a panel's inputs, for all windows that
// add nothing to them, or for one with what it adds. It lives as long as they
// do, so that what it keeps of the last one, strikes above all, outlives every
// change. The goroutine of the inputs owns the fields below tablesOf.
type evaluation struct {
	in     *inputs
	ctx    context.Context
	cancel context.CancelFunc
	// Under m.mu.
	holders map[*handle]struct{}

	own      atomic.Pointer[own] // nil for the windows that add nothing
	state    atomic.Pointer[realtime.PanelState]
	shown    atomic.Bool
	tablesOf atomic.Pointer[map[string]ui.ViewTable]

	// next is what a window went on with that added something of its own. A click
	// on a state of this one, when nobody holds it any more, is about that.
	next atomic.Pointer[evaluation]
	// The evaluation its window had before, until it is adopted.
	from *evaluation
	// Which inputs it was last made with, rev 0 for none.
	saw    uint64
	sawOwn *own
	// The paged tables as they were drawn, and what they keep of the inputs with
	// this window's forms.
	windows map[string]ui.TableState
	kept    *ui.Kept
	tables  map[string]string // the views of its tables that it counts
	// The queries of its charts, by their identity.
	queries map[string]ui.MetricQuery
	drew    map[string]string // ui.Result.Drew
	// What its trees and graphs walk through, by request key.
	reads map[string]ui.SourceRequest
	uid   string
	// The newest inputs; the last result for the object with uid, and what it
	// was drawn from.
	bindings *ui.Bindings
	result   *ui.Result
	drawn    *ui.Bindings
	// The last model that could be drawn, and of which object it is.
	model    []byte
	modelUID string
	strikes  int
	late     int       // evaluations in a row that ran out of time
	retry    time.Time // set after such a one
	// What the manager keeps of the state now shown.
	remembered *shownState
}

// newEvaluationLocked adds an evaluation to in. m.mu held.
func (in *inputs) newEvaluationLocked(o *own) *evaluation {
	e := &evaluation{in: in, holders: map[*handle]struct{}{}}
	e.ctx, e.cancel = context.WithCancel(in.ctx)
	e.own.Store(o)
	e.state.Store(&realtime.PanelState{Revision: realtime.NextVersion(), Status: realtime.PanelLoading})
	in.evals[e] = struct{}{}
	in.m.panels++
	return e
}

// showLocked follows whether some holder shows the panel. m.mu held.
func (e *evaluation) showLocked() {
	shown := false
	for h := range e.holders {
		shown = shown || !h.req.Host.Hidden
	}
	if e.shown.Swap(shown) != shown {
		e.in.poke(changedWindow)
	}
}

// adopt goes on from the evaluation that e's window had before.
func (e *evaluation) adopt() {
	if from := e.from; from != nil {
		e.uid, e.model, e.modelUID, e.result, e.drawn = from.uid, from.model, from.modelUID, from.result, from.drawn
		e.strikes, e.late, e.retry, e.tables, e.queries, e.drew, e.reads = from.strikes, from.late, from.retry, from.tables, from.queries, from.drew, from.reads
		if o := e.own.Load(); from.sawOwn != nil && o != nil && from.saw == e.in.rev && from.sawOwn.typed == o.typed {
			e.kept, e.saw, e.sawOwn = from.kept, from.saw, from.sawOwn
		}
		e.windows = from.windows
		e.from = nil
	}
}

// retire lets go of what e keeps, once no window has it: a state that is
// remembered a while longer keeps e, to ask it whether it is open.
func (e *evaluation) retire() {
	e.in.m.shown.replace(e.remembered)
	e.bindings, e.drawn, e.result, e.model, e.remembered, e.from, e.tables, e.queries, e.reads = nil, nil, nil, nil, nil, nil, nil, nil, nil
	e.sawOwn, e.windows, e.kept, e.drew = nil, nil, nil, nil
	e.own.Store(nil)
	e.tablesOf.Store(nil)
	last := *e.state.Load()
	last.Model = nil
	e.state.Store(&last)
}

// turnTo drops the result for another object than that with uid, "" for none.
func (e *evaluation) turnTo(uid string) {
	if e.uid == uid {
		return
	}
	e.uid, e.result, e.drawn = uid, nil, nil
	if uid != "" && uid != e.modelUID {
		e.model = nil
	}
}

// none makes s the state of a panel that has nothing to evaluate over.
func (e *evaluation) none(s realtime.PanelState) {
	e.bindings, e.result, e.drawn, e.saw = nil, nil, nil, 0
	e.publish(s)
}

// step evaluates the template if the inputs are others than the last time, and
// returns when to try again after an evaluation that was late.
func (e *evaluation) step() (retry time.Time) {
	in, o := e.in, e.own.Load()
	e.turnTo(in.uid)
	if e.saw != in.rev || e.sawOwn != o || !e.retry.IsZero() {
		// What changes does not hurry a template that was late.
		if !time.Now().Before(e.retry) || in.askedFor(e) {
			if !e.evaluate(o) {
				return time.Time{}
			}
			in.trim()
			// What one window typed must not take the template from the others. More
			// of a list that is too expensive never comes here (ui.MaxShown).
			if e.strikes >= maxStrikes && (o == nil || len(o.forms) == 0) {
				in.m.switchOff(in.req, in.tmpl.File)
			}
		}
	}
	e.publish(e.show())
	return e.retry
}

// evaluate evaluates the template over the inputs and what the window adds;
// false when it was closed meanwhile.
func (e *evaluation) evaluate(o *own) bool {
	in, m := e.in, e.in.m
	done, ok := m.takeTurn(e.ctx, in.req)
	if !ok {
		return false
	}
	defer done()
	m.evaluations.Add(1)
	in.last = time.Now()
	in.began = in.last
	if e.saw != in.rev || o != nil && (e.sawOwn == nil || e.sawOwn.typed != o.typed) {
		e.kept = nil
	}
	was := e.sawOwn
	e.saw, e.sawOwn = in.rev, o
	shared, ok := in.bind(e)
	b := *shared.b
	b.Host.Now = in.last
	o.bind(&b)
	if o != nil && len(o.forms) > 0 {
		if e.kept == nil {
			e.kept = &ui.Kept{}
		}
		b.Kept = e.kept
	}
	tables := e.asked(was, o)
	var res *ui.Result
	switch {
	case shared.failed != nil:
		res = &ui.Result{Status: ui.StatusError, Message: shared.failed.Error()}
	case ok:
		left := in.room - shared.spent
		for done := -1; res == nil || res.Late && b.Kept.Progress() > done && e.ctx.Err() == nil; left = max(left, Deadline) {
			done = b.Kept.Progress()
			if !m.compute(e.ctx, &left, func(ctx context.Context) { res = e.draw(ctx, &b, tables, shared.declared) }) && res == nil {
				break
			}
		}
	}
	if e.ctx.Err() != nil {
		return false
	}
	e.bindings = &b
	if res == nil || res.Late {
		e.wasLate()
		return true
	}
	e.late, e.retry = 0, time.Time{}
	if took := time.Since(in.last); took > Deadline {
		in.last = in.last.Add(restFor * took)
	} else if took < Deadline/2 {
		in.room = Deadline
	}
	if res.TooExpensive {
		e.strikes++
	} else {
		e.strikes = 0
	}
	m.logFailures(in.req, res.Diagnostics)
	e.windows = res.Windows
	for k, w := range res.Windows {
		w.Keys = nil // for an action it stays where it is
		b.Tables[k] = w
	}
	e.result, e.drawn = res, &b
	e.tablesOf.Store(&res.Tables)
	return true
}

func (e *evaluation) wasLate() {
	now := time.Now()
	if now.Before(e.retry) {
		return // an action asked for the inputs meanwhile
	}
	e.retry = now.Add(min(lateRetry<<min(e.late, 10), maxLateRetry))
	e.late++
	e.in.room = min(2*e.in.room, maxRoom)
}

// asked are the tables as o has them. A window that the user has not moved goes
// with its rows.
func (e *evaluation) asked(was, o *own) map[string]ui.TableState {
	if o == nil {
		return nil
	}
	out := map[string]ui.TableState{}
	for k, t := range o.tables {
		st := ui.TableState{Offset: t.Offset, Count: t.Count, Sort: t.Sort, Search: t.Search, Expanded: t.Expanded}
		if drawn, ok := e.windows[k]; ok && was != nil && t.Offset > 0 {
			if old := was.tables[k]; old.Offset == t.Offset && old.Count == t.Count && old.Sort == t.Sort && old.Search == t.Search && old.Again == t.Again {
				st.Offset, st.Keys = drawn.Offset, drawn.Keys
			}
		}
		out[k] = st
	}
	return out
}

// draw evaluates the template, with the sizes of the view tables it shows.
func (e *evaluation) draw(ctx context.Context, b *ui.Bindings, tables map[string]ui.TableState, declared map[string]bool) *ui.Result {
	in := e.in
	walk := steps{in}
	b.Reads = map[string]ui.DataResult{}
	for key, req := range e.reads {
		b.Reads[key] = ui.Resolve(ctx, req, walk, in.plugin.Allows)
	}
	evaluate := func() *ui.Result {
		return ui.WithReads(ctx, b, walk, in.plugin.Allows, func() *ui.Result {
			if in.dialog != "" {
				return ui.EvaluateDialog(ctx, in.tmpl, in.dialog, b)
			}
			return ui.Evaluate(ctx, in.tmpl, b)
		})
	}
	totals := in.counts.totals(e.tables)
	b.Tables, b.Metrics, b.Drew = with(totals, tables), in.answers(), e.drew
	res := evaluate()
	if res.Late {
		return res
	}
	now := maps.Clone(declared)
	e.tables = map[string]string{}
	for table, v := range res.Tables {
		in.offerTable(v.Query)
		if v.Total {
			if key := in.count(v.Query, now); key != "" {
				e.tables[table] = key
			}
		}
	}
	e.queries, e.reads = res.Metrics, res.Reads
	known := false
	for key, q := range e.queries {
		if h := in.metrics[key]; h == nil {
			in.measure(q)
			known = known || in.metrics[key].got != nil
		} else if !h.wants {
			h.want(true) // it was only kept, for a chart
		}
	}
	// The model names the views and the queries; what is open elsewhere is known already.
	if t := in.counts.totals(e.tables); res.Model != nil && (known || !reflect.DeepEqual(t, totals)) {
		b.Tables, b.Metrics = with(t, tables), in.answers()
		res = evaluate()
		e.reads = res.Reads
	}
	if !res.Late {
		e.drew = res.Drew
	}
	return res
}

func with(totals, tables map[string]ui.TableState) map[string]ui.TableState {
	out := map[string]ui.TableState{}
	maps.Copy(out, tables)
	maps.Copy(out, totals)
	return out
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
	return "This view takes too long to draw" + ui.OfPlugin(e.in.req.Plugin) + ". klados goes on trying, but not often."
}

// behind is why the model is of inputs older than they should be, or "".
func (e *evaluation) behind() string {
	if e.late > 0 {
		return e.slow()
	}
	if e.in.trouble != "" && (e.in.object != nil || len(e.in.data) > 0 || len(e.in.fns) > 0 || len(e.in.metrics) > 0 || len(e.in.counts.views) > 0) {
		return e.in.trouble
	}
	if e.in.object != nil {
		if st := e.in.object.st; st.State == realtime.StateError || st.State == realtime.StateDisconnected {
			return "The cluster does not tell about changes of the object: " + st.Message
		}
	}
	if since := e.in.output.StaleSince; e.in.output.State == ui.OutputStale && e.drawn.Host.Now.Sub(since) >= ui.StaleAfter {
		return "The plugin is still computing its values for this object"
	}
	for _, r := range e.in.data {
		if since := r.outdatedSince(); !since.IsZero() && e.drawn.Host.Now.Sub(since) >= ui.StaleAfter {
			return "Some of the data is being read again"
		}
	}
	for _, key := range slices.Sorted(maps.Keys(e.in.fns)) {
		if since := e.in.fns[key].outdatedSince(); !since.IsZero() && e.drawn.Host.Now.Sub(since) >= ui.StaleAfter {
			return e.in.fns[key].trouble()
		}
	}
	for _, key := range slices.Sorted(maps.Keys(e.in.metrics)) {
		h := e.in.metrics[key]
		if since := h.outdatedSince(); !since.IsZero() && e.drawn.Host.Now.Sub(since) >= ui.StaleAfter {
			return "The metrics are not up to date: " + h.got.Error
		}
	}
	return ""
}

// publish makes s the panel's state and tells the windows, if it is another.
// An answer to a window's input is, by the inputRev in its model. So is the first
// of a window that adds something, also if that changes nothing: the one before is
// forgotten with the evaluation that drew it.
func (e *evaluation) publish(s realtime.PanelState) {
	old := e.state.Load()
	same := bytes.Equal(old.Model, s.Model)
	if same && s.Ended == nil && old.Status == s.Status && old.Message == s.Message && old.TargetUID == s.TargetUID && (e.remembered != nil || !e.toActOn(s)) {
		return
	}
	if same {
		s.Model = old.Model
	}
	s.Revision = realtime.NextVersion()
	e.remember(s)
	e.state.Store(&s)
	e.in.m.mu.Lock()
	notify := make([]func(), 0, len(e.holders))
	for h := range e.holders {
		notify = append(notify, h.notify)
	}
	e.in.m.mu.Unlock()
	for _, fn := range notify {
		fn()
	}
}
