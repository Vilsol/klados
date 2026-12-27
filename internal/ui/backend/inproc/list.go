package inproc

import (
	"context"
	"reflect"
	"slices"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// list is a backend.List. A View belongs to the goroutine that hold runs on,
// which lets go of it when the View's own ctx ends, so none is left behind
// whether or not its answer was ever taken. The fields belong to the UI
// goroutine.
type list struct {
	b       *Backend
	ctx     context.Context
	id      cluster.ContextID
	gvr     string
	changed func()

	query backend.Query
	desc  *resource.Descriptor
	// view is what is shown; drop lets go of it. status stands in for a view
	// that could not be.
	view   realtime.View
	drop   context.CancelFunc
	status realtime.Status
	// next ends the attempt to answer query; nil when view is the answer.
	next context.CancelFunc
	// details: LoadDetails was called while next was under way.
	details bool
	// asked ends the last Facets.
	asked context.CancelFunc
}

func (b *Backend) OpenList(ctx context.Context, id cluster.ContextID, gvr string, q backend.Query, changed func()) backend.List {
	l := &list{b: b, ctx: ctx, id: id, gvr: gvr, changed: changed}
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		// Told by the Projector, so the columns change with the cells.
		defer b.rt.Columns.OnColumnsChanged(func(of string) {
			if of == gvr {
				p.poke()
			}
		})()
		p.poke()
		follow(ctx, b, p, func() *resource.Descriptor { return b.shown(gvr) }, deepEqual, func(d *resource.Descriptor) {
			l.desc = d
			l.changed()
		})
	})
	l.ask(q)
	return l
}

// shown is the descriptor of a kind with the columns a list shows, as the
// frontend has them: its own but for the cells of templates, or the ones every
// kind has, the controller before the age, and those of the user.
func (b *Backend) shown(gvr string) *resource.Descriptor {
	d := b.rt.Descriptor(gvr)
	has := func(id string) func(resource.Column) bool {
		return func(c resource.Column) bool { return c.ColumnID() == id }
	}
	out := resource.Descriptor{Columns: resource.FallbackColumns}
	if d != nil {
		out = *d
	} else if parsed, err := resource.ParseGVR(gvr); err == nil {
		out.Group, out.Version, out.Resource = parsed.Group, parsed.Version, parsed.Resource
	}
	out.Columns = slices.DeleteFunc(slices.Clone(out.Columns), func(c resource.Column) bool { return c.TemplateOf != "" })
	owner := resource.ControlledByColumn
	if !slices.ContainsFunc(out.Columns, has(owner.ColumnID())) {
		at := slices.IndexFunc(out.Columns, func(c resource.Column) bool { return c.RenderType == resource.RenderAge })
		if at < 0 {
			at = len(out.Columns)
		}
		out.Columns = slices.Insert(out.Columns, at, owner)
	}
	for _, c := range b.rt.UserColumns(gvr) {
		if id := c.ColumnID(); id != "" && !slices.ContainsFunc(out.Columns, has(id)) {
			out.Columns = append(out.Columns, c)
		}
	}
	return &out
}

func (l *list) SetQuery(q backend.Query) {
	if l.b.alive(l.ctx) && !reflect.DeepEqual(q, l.query) {
		l.ask(q)
	}
}

func (l *list) ask(q backend.Query) {
	q.Namespaces, q.Filter.Terms = slices.Clone(q.Namespaces), slices.Clone(q.Filter.Terms)
	l.query = q
	if l.next != nil {
		l.next()
	}
	ctx, cancel := context.WithCancel(l.ctx)
	l.next = cancel
	replaces := l.view != nil
	l.b.watch(ctx, func(ctx context.Context) { l.hold(ctx, cancel, q, replaces) })
}

// hold acquires the View of q, hands it to the list, and keeps it until ctx
// ends. A View that replaces another is handed over once it has an answer; the
// other is let go of only then, so the Stores they share stay.
func (l *list) hold(ctx context.Context, cancel context.CancelFunc, q backend.Query, replaces bool) {
	view, release, err := l.b.views.Acquire(l.b.ctx, viewQuery(l.id, l.gvr, q))
	if err != nil {
		l.b.deliver(ctx, func() { l.take(nil, cancel, failed(err)) })
		<-ctx.Done()
		return
	}
	defer release()
	p := newPoker()
	defer view.Subscribe(p.poke)()
	// The rows change their places once, when the order is there, and not to that
	// in which they arrived before.
	unsorted := func() bool {
		return view.Version() == 0 || metrics.HasUsage(l.gvr) && metrics.IsUsage(q.Sort.ColumnID) && view.Window(realtime.WindowRequest{}).Provisional
	}
	for replaces && unsorted() {
		select {
		case <-ctx.Done():
			return
		case <-p:
		}
	}
	l.b.deliver(ctx, func() { l.take(view, cancel, realtime.Status{}) })
	news := newest[struct{}]{b: l.b, ctx: ctx, fn: func(struct{}) { l.changed() }}
	for {
		select {
		case <-ctx.Done():
			return
		case <-p:
			news.give(struct{}{})
		}
	}
}

func (l *list) take(view realtime.View, drop context.CancelFunc, status realtime.Status) {
	if l.drop != nil {
		l.drop()
	}
	l.view, l.drop, l.status, l.next = view, drop, status, nil
	if view != nil && l.details {
		view.Upgrade()
	}
	l.details = false
	l.changed()
}

// current is the View to answer from, nil for none.
func (l *list) current() realtime.View {
	if !l.b.alive(l.ctx) {
		return nil
	}
	return l.view
}

func (l *list) Query() backend.Query { return l.query }

func (l *list) Pending() bool { return l.next != nil && l.b.alive(l.ctx) }

func (l *list) Descriptor() *resource.Descriptor { return l.desc }

func (l *list) Window(req realtime.WindowRequest) realtime.WindowResult {
	if v := l.current(); v != nil {
		return v.Window(req)
	}
	return realtime.WindowResult{}
}

func (l *list) Keys(offset, limit int) ([]realtime.ObjectKey, int, uint64) {
	if v := l.current(); v != nil {
		return v.Keys(offset, limit)
	}
	return nil, 0, 0
}

func (l *list) Status() realtime.Status {
	if v := l.current(); v != nil {
		return v.Status()
	}
	return l.status
}

func (l *list) LoadDetails() {
	if v := l.current(); v != nil {
		v.Upgrade()
	}
	l.details = l.Pending()
}

func (l *list) Facets(reqs []realtime.FacetRequest, fn func([]realtime.FacetResult)) {
	if l.asked != nil {
		l.asked()
	}
	ctx, cancel := context.WithCancel(l.ctx)
	l.asked = cancel
	view, reqs := l.current(), slices.Clone(reqs)
	once(ctx, l.b, func(context.Context) []realtime.FacetResult {
		if view != nil {
			// The first request for a facet reads every object.
			return view.Facets(reqs)
		}
		out := make([]realtime.FacetResult, len(reqs))
		for i, r := range reqs {
			out[i] = realtime.FacetResult{Kind: r.Kind, Key: r.Key}
		}
		return out
	}, func(out []realtime.FacetResult) {
		cancel()
		fn(out)
	})
}
