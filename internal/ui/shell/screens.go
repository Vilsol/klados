package shell

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/state"
)

// List is the list of one kind.
type List struct {
	GVR string
	// Table has the rows; nil for the first moment, until its columns are
	// known.
	Table *list.Table

	src    source
	cancel context.CancelFunc
	desc   *resource.Descriptor
}

// source is a backend.List that is not live while its cluster is unreachable. A
// watch that nothing comes from any more does not know that it is dead.
type source struct {
	backend.List
	down *bool
}

func (s source) Status() realtime.Status {
	st := s.List.Status()
	switch st.State {
	case realtime.StateLive, realtime.StatePartial, realtime.StatePolling:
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
	l.src.List = s.b.OpenList(ctx, snap.Active, gvr, backend.Query{Namespaces: snap.Selected}, func() {
		d := l.src.Descriptor()
		if d == nil || d == l.desc {
			s.opt.News(l)
			return
		}
		l.desc = d
		prefs := s.b.Settings(snap.Active)
		columns := list.Columns(d, prefs.ColumnPrefs[gvr])
		if l.Table != nil {
			l.Table.SetLayout(columns)
		} else {
			l.Table = list.New(list.Options{Layout: columns, RowHeight: s.rowHeight(prefs.CompactRows), Gutter: s.opt.Gutter, Query: l.ask, Save: func(p *config.GVRColumnPrefs) {
				s.b.SaveColumns(snap.Active, gvr, p)
			}})
			l.ask(columns.Sort, realtime.Filter{})
		}
		s.opt.Changed()
	})
	return l
}

func (s *Shell) rowHeight(compact bool) float32 {
	if compact {
		return s.opt.CompactRowHeight
	}
	return s.opt.RowHeight
}

// Compact says whether the rows of the lists are the lower ones.
func (s *Shell) Compact() bool {
	l := s.List()
	return l != nil && l.Table != nil && l.Table.RowHeight() == s.opt.CompactRowHeight
}

// SetCompact changes the rows of every list.
func (s *Shell) SetCompact(compact bool) {
	s.b.SaveCompactRows(s.Snapshot().Active, compact)
	for _, l := range s.lists {
		if l.Table != nil {
			l.Table.SetRowHeight(s.rowHeight(compact))
		}
	}
	s.opt.Changed()
}

func (l *List) ask(sort realtime.Sort, filter realtime.Filter) {
	q := l.src.Query()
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
		l.Table.SetSource(l.src)
		l.Table.Unpick()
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

	cancel context.CancelFunc
	owners []owner
}

type owner struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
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
	s.b.WatchObject(ctx, o.Ref, func(now backend.Object) {
		if now.Record == nil {
			return
		}
		if owners := ownersOf(now.Record.Object); !slices.Equal(owners, o.owners) {
			o.owners = owners
			s.opt.Changed()
		}
	})
	return o
}

func ownersOf(object []byte) []owner {
	var o struct {
		Metadata struct {
			OwnerReferences []owner `json:"ownerReferences"`
		} `json:"metadata"`
	}
	if json.Unmarshal(object, &o) != nil {
		return nil // stored without its JSON
	}
	return o.Metadata.OwnerReferences
}

// Owners are those of the open object.
func (s *Shell) Owners() []Owner {
	o := s.Object()
	if o == nil {
		return nil
	}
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
