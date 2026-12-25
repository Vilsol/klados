package shell

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/ui/backend"
	query "github.com/Vilsol/klados/internal/ui/search"
)

// Filter is a saved filter of the kind on screen.
type Filter struct {
	backend.Filter
	// Query is what it puts into the filter box.
	Query string
}

// Kept says where it is, and for which clusters.
func (f Filter) Kept() string {
	switch {
	case !f.Own && f.Everywhere:
		return "all clusters, in config.json"
	case !f.Own:
		return "this cluster, in config.json"
	case f.Everywhere:
		return "all clusters"
	}
	return "this cluster"
}

func (f Filter) same(o Filter) bool {
	return f.Name == o.Name && f.Own == o.Own && f.Everywhere == o.Everywhere
}

// Filters are those saved for the kind on screen.
func (s *Shell) Filters() []Filter {
	l := s.List()
	if l == nil {
		return nil
	}
	return s.filtersOf(l.GVR)
}

func (s *Shell) filtersOf(gvr string) (out []Filter) {
	for _, f := range s.b.Filters(s.Place().Context, gvr) {
		out = append(out, Filter{f, query.Saved(f.SavedFilter)})
	}
	return out
}

// own are the filters that the user has of the kind, for all contexts or for
// this one, and the id they are kept under.
func (s *Shell) own(everywhere bool) (cluster.ContextID, []config.SavedFilter) {
	var id cluster.ContextID
	if !everywhere {
		id = s.Place().Context
	}
	var out []config.SavedFilter
	for _, f := range s.Filters() {
		if f.Own && f.Everywhere == everywhere {
			out = append(out, f.SavedFilter)
		}
	}
	return id, out
}

func indexOf(filters []config.SavedFilter, name string) int {
	return slices.IndexFunc(filters, func(f config.SavedFilter) bool { return f.Name == name })
}

// SaveFilter keeps a query under a name, in place of the one that has it.
func (s *Shell) SaveFilter(name, text string, everywhere bool) {
	id, filters := s.own(everywhere)
	f := config.SavedFilter{Name: name, Search: strings.TrimSpace(text)}
	if i := indexOf(filters, name); i >= 0 {
		filters[i] = f
	} else {
		filters = append(filters, f)
	}
	s.b.SaveFilters(id, s.List().GVR, filters)
	s.Say("Saved the filter “" + name + "”")
}

// RenameFilter gives one of the user's own another name, unless another has it.
func (s *Shell) RenameFilter(f Filter, name string) bool {
	id, filters := s.own(f.Everywhere)
	i := indexOf(filters, f.Name)
	if i < 0 || name == "" || s.FilterTaken(f, name) {
		return false
	}
	filters[i].Name = name
	s.b.SaveFilters(id, s.List().GVR, filters)
	return true
}

// FilterTaken: another filter, kept where f is, has the name.
func (s *Shell) FilterTaken(f Filter, name string) bool {
	_, filters := s.own(f.Everywhere)
	return name != f.Name && indexOf(filters, name) >= 0
}

// DeleteFilter deletes one of the user's own.
func (s *Shell) DeleteFilter(f Filter) {
	id, filters := s.own(f.Everywhere)
	s.b.SaveFilters(id, s.List().GVR, slices.DeleteFunc(filters, func(o config.SavedFilter) bool { return o.Name == f.Name }))
	s.Say("Deleted the filter “" + f.Name + "”")
}

// FilterPicker chooses, saves, renames and deletes the filters of a list.
type FilterPicker struct {
	Cursor
	text string
	// Query is in the filter box, to be saved.
	Query string
	// Naming: the text is the name to save Query under.
	Naming bool
	// Renamed is the filter that the text is the new name of, nil for none.
	Renamed *Filter
	// shown are the rows as they were shown last, for the text shownFor.
	shown    []FilterRow
	shownFor string
}

// OpenFilters is a picker of the filters of the list on screen.
func (s *Shell) OpenFilters() *FilterPicker {
	return &FilterPicker{Query: strings.TrimSpace(s.List().Table.Filter())}
}

func (p *FilterPicker) Text() string { return p.text }

// SetText looks for filters, or is a name.
func (p *FilterPicker) SetText(text string) {
	if text != p.text {
		p.text = text
		if !p.Naming {
			p.At = 0
		}
	}
}

// Name asks for the name to save the query under.
func (p *FilterPicker) Name() { p.Naming, p.At = true, 0 }

// Rename asks for another name of f.
func (p *FilterPicker) Rename(f Filter) { p.Renamed, p.text = &f, f.Name }

// Return goes back to the filters, and reports whether it had to.
func (p *FilterPicker) Return() bool {
	if !p.Naming && p.Renamed == nil {
		return false
	}
	p.Naming, p.Renamed, p.text, p.At = false, nil, "", 0
	return true
}

// FilterRow is a filter, or, with Save, a place for the query: without a Name,
// it is to be asked for.
type FilterRow struct {
	Filter
	Save bool
	// Replaces: there is a filter of that name.
	Replaces bool
}

// Show is for the rows that are shown now: the cursor stays at its filter, which has
// another place if another klados saved or deleted one.
func (p *FilterPicker) Show(rows []FilterRow) {
	if p.At < len(p.shown) && p.text == p.shownFor {
		was := p.shown[p.At]
		if at := slices.IndexFunc(rows, func(r FilterRow) bool { return r.same(was.Filter) && r.Save == was.Save }); at >= 0 {
			p.At = at
		}
	}
	p.shown, p.shownFor = rows, p.text
	p.Move(0, len(rows))
}

// Rows are the filters whose name or query has the text in it, those named
// like it first, and the way to save what is in the filter box. While that is
// named they are where it can go, and while a filter is renamed there are none.
func (p *FilterPicker) Rows(filters []Filter) []FilterRow {
	text := strings.TrimSpace(p.text)
	var out []FilterRow
	switch {
	case p.Renamed != nil:
	case p.Naming:
		for _, everywhere := range []bool{false, true} {
			f := Filter{Query: p.Query, Filter: backend.Filter{Own: true, Everywhere: everywhere, SavedFilter: config.SavedFilter{Name: text}}}
			out = append(out, FilterRow{Filter: f, Save: true, Replaces: slices.ContainsFunc(filters, f.same)})
		}
	default:
		text = strings.ToLower(text)
		for _, f := range filters {
			if strings.Contains(strings.ToLower(f.Name), text) || strings.Contains(strings.ToLower(f.Query), text) {
				out = append(out, FilterRow{Filter: f})
			}
		}
		if text != "" {
			slices.SortStableFunc(out, func(a, b FilterRow) int { return cmp.Compare(rank(a.Name, text), rank(b.Name, text)) })
		}
		if p.Query != "" {
			out = append(out, FilterRow{Filter: Filter{Query: p.Query, Filter: backend.Filter{Own: true}}, Save: true})
		}
	}
	return out
}
