package panel

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
)

// What RunAction needs of the panels (services.ActionPanels; docs/PLUGIN_UI.md
// 4.10.5): the inputs that a state was drawn from, and the newest ones.

const (
	// remembered is how long a state is known after another one took its
	// place: a window may still show it.
	remembered = 30 * time.Second
	// Of the states that were replaced, the oldest are forgotten earlier when
	// there are more than this, or when their inputs take more memory.
	maxReplaced      = 10_000
	maxReplacedBytes = 64 << 20
	// decodedSize is about how much memory a byte of JSON takes decoded.
	decodedSize = 4
	// rowTime bounds how long a row's view and output are waited for.
	rowTime = 5 * time.Second
)

var _ services.ActionPanels = (*Manager)(nil)

// Shown implements services.ActionPanels. Only a state that has a model of its
// own is one to act on: not one that is loading, or that shows the last model
// with an error.
func (m *Manager) Shown(revision uint64) (services.ShownPanel, bool) {
	m.shown.mu.Lock()
	defer m.shown.mu.Unlock()
	s := m.shown.states[revision]
	if s == nil {
		return services.ShownPanel{}, false
	}
	return s.panel, true
}

// shown are the states that somebody may act on: the newest of every panel, and
// those that were replaced not long ago.
type shown struct {
	mu       sync.Mutex
	states   map[uint64]*shownState // by revision
	replaced []*shownState          // the oldest first
	bytes    int                    // of replaced
	timer    *time.Timer
}

type shownState struct {
	revision uint64
	panel    services.ShownPanel
	size     int
	// A Secret's output, or a data function's result, may hold what the plugin
	// read in it. It is not kept longer than the panel shows it, as
	// plugin.Enrichment does not either.
	secret bool
	until  time.Time
}

func (s *shown) add(st *shownState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.states == nil {
		s.states = map[uint64]*shownState{}
	}
	s.states[st.revision] = st
}

// replace starts st's last 30 seconds.
func (s *shown) replace(st *shownState) {
	if st == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.secret {
		delete(s.states, st.revision)
		return
	}
	st.until = time.Now().Add(remembered)
	s.replaced = append(s.replaced, st)
	s.bytes += st.size
	s.forgetLocked()
}

func (s *shown) forgetLocked() {
	now, n := time.Now(), 0
	for _, st := range s.replaced {
		if len(s.replaced)-n <= maxReplaced && s.bytes <= maxReplacedBytes && now.Before(st.until) {
			break
		}
		delete(s.states, st.revision)
		s.bytes -= st.size
		n++
	}
	clear(s.replaced[:n])
	s.replaced = s.replaced[n:]
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	if len(s.replaced) > 0 {
		s.timer = time.AfterFunc(s.replaced[0].until.Sub(now), func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.forgetLocked()
		})
	}
}

func (s *shown) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.states, s.replaced, s.timer = nil, nil, nil
}

func (e *evaluation) toActOn(s realtime.PanelState) bool {
	return (s.Status == realtime.PanelLive || s.Status == realtime.PanelStale) && e.drawn != nil
}

// remember keeps what the state with that revision was drawn from, and starts
// the end of the one before.
func (e *evaluation) remember(s realtime.PanelState) {
	was := e.remembered
	e.remembered = nil
	if in := e.in; e.toActOn(s) {
		e.remembered = &shownState{
			revision: s.Revision, size: in.size() + formsSize(e.drawn.Forms) + tabsSize(e.drawn.Tabs) + tabsSize(e.result.Texts) + e.drawn.Kept.Size(), secret: (in.deps.Output || len(in.fns) > 0) && in.req.Target != nil && in.req.Target.GVR == "core.v1.secrets",
			panel: services.ShownPanel{Request: in.req, TargetUID: s.TargetUID, Template: in.tmpl, Then: withoutSecrets(in, given(e.drawn)), Texts: e.result.Texts, Secrets: e.result.Secrets, Live: e},
		}
		in.m.shown.add(e.remembered)
	}
	e.in.m.shown.replace(was)
}

// given is b for others: the inputs' goroutine goes on using what notes b's
// questions to discovery.
func given(b *ui.Bindings) *ui.Bindings {
	out := *b
	out.Spent = 0
	if k, ok := b.Kinds.(*askedKinds); ok {
		out.Kinds = k.Kinds
	}
	out.Rights = nil // the cluster says so itself
	return &out
}

// withoutSecrets takes the values of sensitive inputs out of b, which is kept a
// while: a submit brings its values itself.
func withoutSecrets(in *inputs, b *ui.Bindings) *ui.Bindings {
	forms := make(map[string]ui.FormValues, len(b.Forms))
	for id, f := range b.Forms {
		forms[id] = ui.FormValues{Rev: f.Rev, Values: in.tmpl.WithoutSecrets(in.dialog, id, f.Values)}
	}
	b.Forms = forms
	return b
}

func formsSize(forms map[string]ui.FormValues) (n int) {
	for _, f := range forms {
		n += valueSize(f.Values)
	}
	return n
}

// size is about how much memory the inputs take. States share most of
// them, so together they take less.
func (in *inputs) size() int {
	n := valueSize(in.output.Value) + valueSize(in.params) + len(in.req.Params) + valueSize(in.host.Settings)
	for _, ns := range in.req.Host.Namespaces {
		n += 2 * (16 + len(ns)) // here, and in the key
	}
	add := func(r *reading) {
		for _, rec := range r.recs {
			n += rec.Object.Len() * decodedSize
		}
	}
	if in.object != nil {
		add(in.object)
	}
	for _, r := range in.data {
		add(r)
	}
	for _, f := range in.fns {
		n += f.got.Bytes
	}
	return n
}

func tabsSize(tabs map[string]string) int {
	n := 0
	for k, id := range tabs {
		n += 32 + len(k) + len(id)
	}
	return n
}

func valueSize(v any) int {
	n := 16
	switch v := v.(type) {
	case string:
		n += len(v)
	case []any:
		for _, x := range v {
			n += valueSize(x)
		}
	case map[string]any:
		for k, x := range v {
			n += 32 + len(k) + valueSize(x)
		}
	}
	return n
}

// Now implements services.LivePanel: the inputs with every change that was
// announced before the call, also those the panel waits a moment to draw. While
// there is no object they are without one.
func (e *evaluation) Now() (*ui.Bindings, bool) {
	answer := make(chan *ui.Bindings, 1)
	select {
	case e.in.asks <- ask{e, answer}:
	case <-e.ctx.Done():
		return e.nextNow()
	}
	select {
	case b := <-answer:
		return b, b != nil
	case <-e.ctx.Done():
		return e.nextNow()
	}
}

func (e *evaluation) nextNow() (*ui.Bindings, bool) {
	if next := e.next.Load(); next != nil {
		return next.Now()
	}
	return nil, false
}

// Refresh implements services.LivePanel. Lookups follow the cluster and have
// nothing to run again, data functions and metrics do.
func (e *evaluation) Refresh(sources []string) {
	in := e.in
	in.m.mu.Lock()
	if in.again == nil {
		in.again = map[string]bool{}
	}
	for _, name := range sources {
		in.again[name] = true
	}
	in.again[""] = in.again[""] || len(sources) == 0
	in.m.mu.Unlock()
	in.poke(changedRefresh)
}

var (
	errNoTable = errors.New("the view has no such table")
	errClosed  = errors.New("the view was closed")
)

// Row implements services.LivePanel. It asks the table's View, which is warm
// while a window shows the table.
func (e *evaluation) Row(ctx context.Context, table string, row services.ActionRow) (ui.Row, bool, error) {
	tables := e.tablesOf.Load()
	if e.ctx.Err() != nil {
		if next := e.next.Load(); next != nil {
			return next.Row(ctx, table, row)
		}
		return ui.Row{}, false, errClosed
	}
	if tables == nil || (*tables)[table].Query == nil {
		return ui.Row{}, false, errNoTable
	}
	ctx, cancel := context.WithTimeout(ctx, rowTime)
	defer cancel()
	q := viewQuery((*tables)[table].Query)
	v, release, err := e.in.m.cfg.Views.Acquire(e.in.m.ctx, q)
	if err != nil {
		return ui.Row{}, false, err
	}
	defer release()

	var rec *realtime.Record
	var why error
	err = wait(ctx, v.Subscribe, func() bool {
		// In this order: a row that comes meanwhile is there with its state.
		why = unreadable(v.Status())
		rec = v.Get(row.UID)
		return rec != nil || !errors.Is(why, ui.ErrPending)
	})
	switch {
	case err != nil:
		return ui.Row{}, false, err
	case rec == nil && why != nil:
		return ui.Row{}, false, why
	case rec == nil || rec.Name != row.Name || rec.Namespace != row.Namespace:
		return ui.Row{}, false, nil
	}
	obj, err := e.rowObject(ctx, ui.ObjectRef{Context: q.Context, GVR: q.GVR, Namespace: rec.Namespace, Name: rec.Name}, rec)
	if err != nil || obj == nil {
		return ui.Row{}, false, err
	}
	return ui.Row{Object: obj, Output: e.rowOutput(ctx, q.GVR, row.UID), Version: rec.Version}, true, nil
}

// rowObject is the whole object of rec; a Store of a large kind, or one that
// has only metadata yet, does not hold it. Nil when another object has the
// name by now.
func (e *evaluation) rowObject(ctx context.Context, ref ui.ObjectRef, rec *realtime.Record) (map[string]any, error) {
	if rec.Fidelity() == realtime.FidelityFull {
		return decode(rec.Object.JSON())
	}
	changed := make(chan struct{}, 1)
	r := e.in.m.sources.object(ref, nil, func() { signal(changed) })
	defer e.in.m.sources.stop(r)
	for {
		switch err := r.failure(ref.GVR); {
		case err != nil && !errors.Is(err, ui.ErrPending):
			return nil, err
		case err == nil && (len(r.recs) == 0 || r.recs[0].UID != rec.UID):
			return nil, nil
		case err == nil:
			return decode(r.recs[0].Object.JSON())
		}
		select {
		case <-changed:
			r.look()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// rowOutput is this plugin's output for a row, if the template reads any. It
// stays pending when it does not come in time.
func (e *evaluation) rowOutput(ctx context.Context, gvr, uid string) ui.Output {
	if !e.in.deps.Output {
		return ui.Output{}
	}
	ref := plugin.OutputRef{ObjectID: plugin.ObjectID{Context: e.in.req.Context, GVR: gvr, UID: uid}, Plugin: e.in.req.Plugin}
	var out ui.Output
	_ = wait(ctx, func(fn func()) func() { return e.in.m.cfg.Outputs.WatchOutput(ref, fn) }, func() bool {
		out = e.in.readOutput(ref)
		return out.State != ui.OutputAbsent && out.State != ui.OutputPending
	})
	return out
}

// wait returns once done is true, which is asked again after each change.
func wait(ctx context.Context, subscribe func(fn func()) (cancel func()), done func() bool) error {
	changed := make(chan struct{}, 1)
	defer subscribe(func() { signal(changed) })()
	for !done() {
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
