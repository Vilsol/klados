package shell

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/state"
	"github.com/Vilsol/klados/internal/ui/usage"
)

// List is the list of one kind.
type List struct {
	GVR string
	// Table has the rows; nil for the first moment, until its columns are
	// known.
	Table *list.Table
	// Events is what else the page of the events has, nil for other kinds.
	Events *events.Stream

	src    source
	cancel context.CancelFunc
	desc   *resource.Descriptor
	// filter and top are for the Table, once there is one.
	filter string
	top    float64
	added  []panelview.PluginColumn
	// prefs are what the user set for its columns, nil for nothing.
	prefs *config.GVRColumnPrefs
	// usage is what the rows use, nil for a kind without.
	usage *usage.Rows
}

// place is what the next run is to come back to.
func (l *List) place() (filter string, top float64) {
	switch {
	case l.Events != nil:
		return l.Events.Filter().Text, 0
	case l.Table == nil:
		return l.filter, l.top
	}
	return l.Table.Filter(), l.Table.Place()
}

// Filter is the text of the filter box, which can be there before the Table.
func (l *List) Filter() string {
	filter, _ := l.place()
	return filter
}

// SetFilter puts a text into it.
func (l *List) SetFilter(text string) {
	switch {
	case l.Events != nil:
		l.FilterEvents(events.Filter{Text: text})
	case l.Table == nil:
		l.filter = text
	default:
		l.Table.SetFilter(text)
	}
}

// source is a backend.List that says so while its cluster is unreachable. A
// watch that nothing comes from any more does not know that it is dead, and one
// that was cut says only that.
type source struct {
	backend.List
	down *bool
}

func (s source) Status() realtime.Status {
	st := s.List.Status()
	switch st.State {
	case realtime.StateLive, realtime.StatePartial, realtime.StatePolling, realtime.StateRelisting, realtime.StateError:
		if *s.down {
			return realtime.Status{State: realtime.StateDisconnected, Details: st.Details}
		}
	}
	return st
}

func (s *Shell) openList(gvr string, snap *state.Snapshot) *List {
	ctx, cancel := context.WithCancel(snap.Scope)
	l := &List{GVR: gvr, cancel: cancel}
	l.src.down = &s.down
	if r := s.returning; r != nil && r.GVR == gvr {
		l.filter, l.top = r.Filter, r.Top
		s.returning = nil
	}
	l.usage = usage.NewRows(ctx, s.b, snap.Active, gvr, func() {
		if l.Table != nil {
			l.Table.Reformat()
			s.opt.Changed()
		}
	}, func() {
		if l.Table != nil {
			l.Table.SetLayout(s.layout(l, s.b.Settings(snap.Active)))
			s.opt.Changed()
		}
	})
	open := func(ctx context.Context, q backend.Query, changed func()) backend.List {
		return s.b.OpenList(ctx, snap.Active, gvr, q, changed)
	}
	options := list.Options{Gutter: s.opt.Gutter, Column: l.dress}
	changed := func() {
		d := l.src.Descriptor()
		if d == nil || d == l.desc {
			s.opt.News(l)
			return
		}
		l.desc = d
		prefs := s.b.Settings(snap.Active)
		columns := s.layout(l, prefs)
		if l.Table != nil {
			l.Table.SetLayout(columns)
		} else {
			options.Layout, options.RowHeight, options.Query, options.Top = columns, s.rowHeight(prefs.CompactRows), l.ask, l.top
			options.Save = func(p *config.GVRColumnPrefs) {
				if l.usage != nil {
					l.usage.Keep(p)
				}
				s.b.SaveColumns(snap.Active, gvr, p)
				l.prefs = s.b.Settings(snap.Active).ColumnPrefs[gvr]
			}
			if l.usage != nil {
				options.Seen = func(now time.Time, rows []realtime.ObjectKey) time.Time {
					if !l.Table.Sees(resource.RenderUsage) {
						return time.Time{}
					}
					return l.usage.See(now, rows)
				}
				options.Reading = l.usage.Sorted
			}
			l.Table = list.New(options)
			l.Table.OneNamespace(len(l.src.Query().Namespaces) == 1)
			l.ask(columns.Sort, realtime.Filter{})
			if l.filter != "" {
				l.Table.SetFilter(l.filter)
			}
		}
		s.opt.Changed()
	}
	q := backend.Query{Namespaces: snap.Selected}
	if gvr == events.GVR {
		options.Gutter, options.Picking, options.Follows, options.Column = 0, list.PickNone, true, events.Column
		q.Sort = events.Newest
		l.Events = events.Open(ctx, q, events.Options{Open: open, Post: s.post, Changed: changed})
		if l.filter != "" {
			l.Events.SetFilter(events.Filter{Text: l.filter})
		}
		l.src.List = l.Events
	} else {
		l.src.List = open(ctx, q, changed)
	}
	return l
}

// layout is that of the kind with the columns of plugins, as the user has them.
func (s *Shell) layout(l *List, prefs config.ResolvedPrefs) list.Layout {
	l.added = nil
	if s.opt.Columns != nil {
		l.added = s.opt.Columns(l.GVR)
	}
	d := l.desc
	if len(l.added) > 0 {
		more := *d
		more.Columns = slices.Clone(d.Columns)
		for _, c := range l.added {
			more.Columns = append(slices.DeleteFunc(more.Columns, func(o resource.Column) bool { return o.ColumnID() == c.ID }), c.Column)
		}
		d = &more
	}
	l.prefs = prefs.ColumnPrefs[l.GVR]
	if l.usage != nil {
		d = l.usage.Columns(d, l.prefs)
	}
	return list.Columns(d, l.prefs)
}

// dress completes a column whose cells are not the server's.
func (l *List) dress(c *list.Column) {
	if l.usage != nil {
		l.usage.Dress(c)
	}
	if p, ok := l.PluginColumn(c.ID); ok {
		p.Dress(c)
	}
}

// PluginsChanged takes in that plugins add other columns now.
func (s *Shell) PluginsChanged() {
	for _, l := range s.lists {
		if l.Table != nil && l.Events == nil && !reflect.DeepEqual(l.added, s.opt.Columns(l.GVR)) {
			l.Table.SetLayout(s.layout(l, s.b.Settings(s.Snapshot().Active)))
		}
	}
}

// ColumnsOf is the plugin that chose the columns of the list, "" for klados.
func (l *List) ColumnsOf() string {
	if l.desc == nil || l.desc.KladosColumns {
		return ""
	}
	return l.desc.Plugin
}

// PluginColumn is the one of that ID in the list, if a plugin added it.
func (l *List) PluginColumn(id string) (panelview.PluginColumn, bool) {
	i := slices.IndexFunc(l.added, func(c panelview.PluginColumn) bool { return c.ID == id })
	if i < 0 {
		return panelview.PluginColumn{}, false
	}
	return l.added[i], true
}

func (s *Shell) rowHeight(compact bool) float32 {
	if compact {
		return s.opt.CompactRowHeight
	}
	return s.opt.RowHeight
}

// SetRowHeights is for larger or smaller text.
func (s *Shell) SetRowHeights(row, compact float32) {
	s.opt.RowHeight, s.opt.CompactRowHeight = row, compact
	s.SettingsChanged()
}

// SettingsChanged takes in what is set for the rows and the columns of the lists.
func (s *Shell) SettingsChanged() {
	prefs := s.b.Settings(s.Snapshot().Active)
	for _, l := range s.lists {
		if l.Table == nil {
			continue
		}
		l.Table.SetRowHeight(s.rowHeight(prefs.CompactRows))
		if !reflect.DeepEqual(l.prefs, prefs.ColumnPrefs[l.GVR]) {
			l.Table.SetLayout(s.layout(l, prefs))
		}
	}
}

// Reopen has the open list of a kind begin anew, with what is set for it now.
func (s *Shell) Reopen(gvr string) {
	for i, l := range s.lists {
		if l.GVR == gvr {
			l.cancel()
			s.lists = slices.Delete(slices.Clone(s.lists), i, i+1)
			break
		}
	}
	s.show()
	s.opt.Changed()
}

// Compact says whether the rows of the lists are the lower ones.
func (s *Shell) Compact() bool {
	l := s.List()
	return l != nil && l.Table != nil && l.Table.RowHeight() == s.opt.CompactRowHeight
}

// SetCompact changes the rows of every list.
func (s *Shell) SetCompact(compact bool) {
	s.b.SaveCompactRows(s.Snapshot().Active, compact)
	s.SettingsChanged()
	s.opt.Changed()
}

func (l *List) ask(sort realtime.Sort, filter realtime.Filter) {
	q := l.src.Query()
	// The engine knows the columns of templates by their cells.
	if c, ok := l.PluginColumn(sort.ColumnID); ok {
		sort.ColumnID = c.Sort
	}
	for i, t := range filter.Terms {
		if c, ok := l.PluginColumn(t.Key); ok && t.Field == realtime.FilterCell {
			filter.Terms = slices.Clone(filter.Terms)
			filter.Terms[i].Key = c.Cell.Parts[c.Cell.Main]
		}
	}
	q.Sort, q.Filter = sort, filter
	l.src.SetQuery(q)
	l.Table.SetSource(l.src)
}

func (l *List) setNamespaces(selected []string) {
	q := l.src.Query()
	if slices.Equal(q.Namespaces, selected) {
		return
	}
	q.Namespaces = selected
	l.src.SetQuery(q)
	if l.Table != nil {
		l.Table.OneNamespace(len(selected) == 1)
		l.Table.SetSource(l.src)
		l.Table.Unpick()
	}
}

// FilterEvents changes what the page of the events shows. The rows of the old
// filter stay until there is an answer to the new one.
func (l *List) FilterEvents(f events.Filter) {
	l.Events.SetFilter(f)
	if l.Table != nil {
		l.Table.SetSource(l.src)
	}
}

// ShowEvents says whether the list on screen can be seen: the page of the events
// holds a View only then.
func (s *Shell) ShowEvents(shown bool) {
	for i, l := range s.lists {
		if l.Events != nil && l.Events.Show(shown && i == 0) && l.Table != nil {
			l.Table.Resume(l.src)
		}
	}
}

// DetailsToLoad: the rows lack what is only read when asked for.
func (l *List) DetailsToLoad() bool {
	d := l.src.Status().Details
	return d.OnDemand && d.Pending > 0
}

// Facets has the values that the filter box offers.
func (l *List) Facets(reqs []realtime.FacetRequest, fn func([]realtime.FacetResult)) {
	l.src.Facets(reqs, fn)
}

// LoadDetails asks for it.
func (l *List) LoadDetails() { l.src.LoadDetails() }

// Object is an object that is open.
type Object struct {
	ID   ObjectID
	Ref  realtime.ObjectRef
	Kind string
	// Ctx ends when it is not on screen any more.
	Ctx context.Context
	// Seen is the object over time, and Detail what its page shows now: its
	// Record is the last there was. The Descriptor is nil for the first moment.
	Seen   detail.Followed
	Detail backend.Detail
	// About is the object that an event is about, once the event is known.
	About detail.Followed

	cancel context.CancelFunc
	owners []detail.OwnerRef
	about  bool // it is followed
}

// Owner is an object that owns another. Its ID is zero if the cluster does not
// serve its kind, or that is not known yet.
type Owner struct {
	Kind, Name string
	ID         ObjectID
}

func (s *Shell) openObject(id ObjectID) *Object {
	ctx, cancel := context.WithCancel(s.scope)
	o := &Object{ID: id, Ref: s.ref(id), Kind: s.KindOf(id.GVR), Ctx: ctx, cancel: cancel}
	s.b.WatchDetail(ctx, o.Ref, func(now backend.Detail) {
		o.Seen.See(now.Object)
		if o.Detail.Record != o.Seen.Record {
			o.owners = detail.MetaOf(o.Seen.Record).Owners
		}
		o.Detail = now
		o.Detail.Record = o.Seen.Record
		if d := now.Descriptor; d != nil && d.Kind != "" {
			o.Kind = d.Kind // at the start the kinds were not known yet
		}
		s.opt.Changed()
	})
	return o
}

// followAbout follows what an event is about.
func (s *Shell) followAbout(o *Object) {
	if o.about {
		return
	}
	if ref := detail.EventOf(o.Ref.Context, o.Seen.Record, s.served).About.Ref; ref.GVR != "" {
		o.about = true
		s.b.WatchObject(o.Ctx, ref, func(now backend.Object) {
			o.About.See(now)
			s.opt.Changed()
		})
	}
}

// Event is the model of the first tab of an event that is there. Ask again when
// o.About changed.
func (s *Shell) Event(o *Object) []byte {
	s.followAbout(o)
	return detail.EventModel(o.Ref, o.Seen.Record, o.About, s.served)
}

// PhaseOf says how it stands with an object, and what to tell the user of
// it, "" for nothing.
func (s *Shell) PhaseOf(o *Object) (detail.Phase, string) { return o.Seen.State(s.down) }

// Site is where the panels about an object of the cluster on screen stand, the
// zero one for those about none.
func (s *Shell) Site(about ObjectID) *detail.Site {
	return &detail.Site{Reads: s.b, Object: s.ref(about), Served: s.served, Down: func() bool { return s.down }}
}

// OwnersOf are those of an object that is or was open.
func (s *Shell) OwnersOf(o *Object) []Owner {
	var out []Owner
	for _, ref := range o.owners {
		own := Owner{Kind: ref.Kind, Name: ref.Name}
		if k, ok := s.served(ref.APIVersion, ref.Kind); ok {
			own.ID = ObjectID{GVR: k.GVR, Name: ref.Name}
			if k.Namespaced {
				own.ID.Namespace = o.ID.Namespace
			}
		}
		out = append(out, own)
	}
	return out
}

// OwnerOf is the controller of an object of the list on screen, if the cluster
// serves its kind.
func (s *Shell) OwnerOf(row realtime.ObjectKey) (Owner, bool) {
	ref, ok := s.List().Table.Owner(row.UID)
	if !ok {
		return Owner{}, false
	}
	k, ok := s.served(ref.APIVersion, ref.Kind)
	own := Owner{Kind: ref.Kind, Name: ref.Name, ID: ObjectID{GVR: k.GVR, Name: ref.Name}}
	if k.Namespaced {
		own.ID.Namespace = row.Namespace
	}
	return own, ok
}

// served finds a kind by what a reference says, in another version of its
// group if the one it names is not served.
func (s *Shell) served(apiVersion, name string) (backend.Kind, bool) {
	group, version, ok := strings.Cut(apiVersion, "/")
	if !ok {
		group, version = "core", apiVersion
	}
	var found backend.Kind
	for _, k := range s.Snapshot().Kinds {
		if k.Kind != name {
			continue
		}
		g, err := resource.ParseGVR(k.GVR)
		if err != nil || (g.Group != group && (g.Group != "" || group != "core")) {
			continue
		}
		if g.Version == version {
			return k, true
		}
		if found.GVR == "" {
			found = k
		}
	}
	return found, found.GVR != ""
}
