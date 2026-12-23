package shell

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
)

// Cursor is a place in a list that is filtered while the user types.
type Cursor struct{ At int }

// Move moves it by a number of rows, around the ends if by one.
func (c *Cursor) Move(by, rows int) {
	if rows == 0 {
		c.At = 0
		return
	}
	switch to := c.At + by; {
	case by == 1 && to >= rows:
		c.At = 0
	case by == -1 && to < 0:
		c.At = rows - 1
	default:
		c.At = min(max(to, 0), rows-1)
	}
}

// ColumnPicker chooses the columns of a list.
type ColumnPicker struct {
	Cursor
	filter string
	// first are the columns that showed when it was opened. They come first
	// all the time: no row moves when it is chosen.
	first []string
}

// OpenColumns is a picker of the columns of l.
func OpenColumns(l *list.Layout) *ColumnPicker {
	p := &ColumnPicker{}
	for _, c := range l.Shown {
		p.first = append(p.first, c.ID)
	}
	return p
}

// ColumnRow is a row of the column picker.
type ColumnRow struct {
	list.Column
	Shown bool
}

func (p *ColumnPicker) Filter() string { return p.filter }

// SetFilter filters by a part of the title, and goes to the first match. A
// space chooses, as in the NamespacePicker.
func (p *ColumnPicker) SetFilter(s string) {
	if s = strings.TrimSpace(s); s != p.filter {
		p.filter, p.At = s, 0
	}
}

// Rows are the columns that match.
func (p *ColumnPicker) Rows(l *list.Layout) []ColumnRow {
	var out []ColumnRow
	add := func(cols []list.Column, shown bool) {
		for _, c := range cols {
			if strings.Contains(strings.ToLower(c.Title), strings.ToLower(p.filter)) {
				out = append(out, ColumnRow{c, shown})
			}
		}
	}
	add(l.Shown, true)
	add(l.Hidden, false)
	at := func(r ColumnRow) int {
		if i := slices.Index(p.first, r.ID); i >= 0 {
			return i
		}
		return len(p.first)
	}
	slices.SortStableFunc(out, func(a, b ColumnRow) int { return at(a) - at(b) })
	return out
}

// NamespaceRow is a row of the namespace picker.
type NamespaceRow struct {
	// Name is "" for all namespaces.
	Name     string
	Label    string
	Selected bool
	// Note is something to know about it: that it is gone.
	Note string
	// Favorite is one of the user's favourites.
	Favorite bool
}

// NamespacePicker chooses the namespaces of the active context.
type NamespacePicker struct {
	Cursor
	filter string
	// first are the namespaces that come first, as they were when it was
	// opened: the selected ones, the favourites, the last used.
	first  []string
	recent []string
}

// OpenNamespaces is a picker of those of the active context.
func (s *Shell) OpenNamespaces() *NamespacePicker {
	p := &NamespacePicker{recent: slices.Clone(s.recent[s.Snapshot().Active])}
	for _, name := range slices.Concat(s.Snapshot().Selected, s.Favorites(), p.recent) {
		if !slices.Contains(p.first, name) {
			p.first = append(p.first, name)
		}
	}
	return p
}

// Favorites are the favourite namespaces of the active context.
func (s *Shell) Favorites() []string { return s.b.Settings(s.Snapshot().Active).FavoriteNS }

// ToggleFavorite makes a namespace a favourite, or no longer.
func (s *Shell) ToggleFavorite(name string) {
	favorites := s.Favorites()
	if i := slices.Index(favorites, name); i >= 0 {
		favorites = slices.Delete(favorites, i, i+1)
	} else {
		favorites = append(favorites, name)
	}
	s.b.SaveFavorites(s.Snapshot().Active, favorites)
	s.opt.Changed()
}

func (p *NamespacePicker) Filter() string { return p.filter }

// SetFilter filters by a part of the name, and goes to the first match. A space
// is in no name: it selects, and is not a change.
func (p *NamespacePicker) SetFilter(s string) {
	if s = strings.TrimSpace(s); s != p.filter {
		p.filter, p.At = s, 0
	}
}

// Rows are the namespaces that match. A name that is not listed can be chosen
// where the namespaces cannot be known.
func (p *NamespacePicker) Rows(known backend.Namespaces, selected, favorites []string) []NamespaceRow {
	filter := strings.ToLower(p.filter)
	var out []NamespaceRow
	if filter == "" {
		out = append(out, NamespaceRow{Label: "All namespaces", Selected: len(selected) == 0})
	}
	complete := known.Status.State == realtime.StateLive || known.Status.State == realtime.StatePolling
	add := func(name string) {
		if !strings.Contains(strings.ToLower(name), filter) {
			return
		}
		r := NamespaceRow{Name: name, Label: name, Selected: slices.Contains(selected, name), Favorite: slices.Contains(favorites, name)}
		if _, there := slices.BinarySearch(known.Names, name); !there && complete {
			r.Note = "not in the cluster"
		} else if r.Favorite {
			r.Note = "favourite"
		} else if slices.Contains(p.recent, name) {
			r.Note = "used last"
		}
		out = append(out, r)
	}
	first := p.first
	for _, name := range selected {
		if _, there := slices.BinarySearch(known.Names, name); !there && !slices.Contains(first, name) {
			first = append(slices.Clone(first), name)
		}
	}
	for _, name := range first {
		add(name)
	}
	for _, name := range known.Names {
		if !slices.Contains(first, name) {
			add(name)
		}
	}
	if filter != "" {
		// The name itself before those it is a part of.
		slices.SortStableFunc(out, func(a, b NamespaceRow) int { return cmp.Compare(rank(a.Name, filter), rank(b.Name, filter)) })
		if !complete && !slices.ContainsFunc(out, func(r NamespaceRow) bool { return r.Name == p.filter }) {
			out = append(out, NamespaceRow{Name: p.filter, Label: "Use “" + p.filter + "”", Note: "the namespaces are not known"})
		}
	}
	return out
}

func rank(name, filter string) int {
	switch name = strings.ToLower(name); {
	case name == filter:
		return 0
	case strings.HasPrefix(name, filter):
		return 1
	}
	return 2
}

// ToggleNamespace adds a namespace to the selection or takes it out; "" selects
// all.
func (s *Shell) ToggleNamespace(name string) {
	selected := s.Snapshot().Selected
	switch {
	case name == "":
		selected = nil
	case slices.Contains(selected, name):
		selected = slices.DeleteFunc(slices.Clone(selected), func(n string) bool { return n == name })
	default:
		selected = append(slices.Clone(selected), name)
	}
	s.SelectNamespaces(selected...)
}

// keptRecent is how many namespaces the user finds again as used last.
const keptRecent = 5

// SelectNamespaces selects these alone, none for all.
func (s *Shell) SelectNamespaces(names ...string) {
	snap := s.Snapshot()
	recent := s.recent[snap.Active]
	for _, name := range names {
		if !slices.Contains(snap.Selected, name) {
			recent = append([]string{name}, slices.DeleteFunc(slices.Clone(recent), func(n string) bool { return n == name })...)
		}
	}
	if recent = recent[:min(len(recent), keptRecent)]; snap.Active != "" && !slices.Equal(recent, s.recent[snap.Active]) {
		s.recent[snap.Active] = recent
		s.b.SaveRecent(snap.Active, recent)
	}
	s.Store.SelectNamespaces(names...)
	s.show()
	s.opt.Changed()
}
