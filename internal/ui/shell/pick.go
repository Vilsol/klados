package shell

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/keys"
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
// space chooses, and is not a change.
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

// NamespaceRow is a row of the list of namespaces.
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

// NamespacePicker is the list below the field of the namespaces in the header, and
// what was typed into that. The rules are those of the web app's Combobox: a name
// that is chosen joins the others or leaves them, and the list stays open.
type NamespacePicker struct {
	Cursor
	// text is in the field. typed: the user wrote it, and it filters.
	text  string
	typed bool
	// first are the namespaces that come first, as they were when it was
	// opened: the selected ones, the favourites, the last used.
	first  []string
	recent []string
}

// OpenNamespaces opens the list for the active context, at the first that is
// selected.
func (s *Shell) OpenNamespaces() *NamespacePicker {
	snap := s.Snapshot()
	p := &NamespacePicker{text: s.NamespaceText(), recent: slices.Clone(s.recent[snap.Active])}
	for _, name := range slices.Concat(snap.Selected, s.Favorites(), p.recent) {
		if !slices.Contains(p.first, name) {
			p.first = append(p.first, name)
		}
	}
	p.At = min(len(snap.Selected), 1)
	return p
}

// NamespaceText is what is in the field, to be edited: the name of the one
// namespace on screen. Selection says what it is if there is none, or several.
func (s *Shell) NamespaceText() string {
	if selected := s.Snapshot().Selected; len(selected) == 1 {
		return selected[0]
	}
	return ""
}

// NamespaceRows are the rows of the list now.
func (s *Shell) NamespaceRows(p *NamespacePicker) []NamespaceRow {
	snap := s.Snapshot()
	return p.Rows(snap.Namespaces, snap.Selected, s.Favorites())
}

// NamespaceNote is what to know of the names in the list, "" for nothing.
func (s *Shell) NamespaceNote() string {
	switch known := s.Snapshot().Namespaces; {
	case complete(known):
		return ""
	case known.Status.State == realtime.StateForbidden:
		return "You may not list the namespaces: type the name of one"
	case slices.Contains([]realtime.SourceState{realtime.StateUnspecified, realtime.StateSyncing, realtime.StateRelisting}, known.Status.State):
		return "Reading the namespaces…"
	case len(known.Names) > 0:
		return "These were the namespaces when the cluster last answered"
	}
	return "The namespaces are not known: type the name of one"
}

func complete(known backend.Namespaces) bool {
	return known.Status.State == realtime.StateLive || known.Status.State == realtime.StatePolling
}

// NamespaceKey does what a key is for while the list is open, with page rows in
// view. took is false for one that is left to the text and to the window; closes
// says that the list closes.
func (s *Shell) NamespaceKey(p *NamespacePicker, key keys.Chord, page int) (took, closes bool) {
	rows := s.NamespaceRows(p)
	p.Move(0, len(rows))
	switch key {
	case keys.Chord{Key: "ArrowUp"}:
		p.Move(-1, len(rows))
	case keys.Chord{Key: "ArrowDown"}:
		p.Move(1, len(rows))
	case keys.Chord{Key: "PageUp"}:
		p.Move(-page, len(rows))
	case keys.Chord{Key: "PageDown"}:
		p.Move(page, len(rows))
	case keys.Chord{Key: "Enter"}, keys.Chord{Key: "Enter", Shift: true}:
		return true, p.At < len(rows) && s.ChooseNamespace(p, rows[p.At], key.Shift)
	case keys.Chord{Key: "Escape"}:
		return true, true
	case keys.Chord{Key: "Tab"}, keys.Chord{Key: "Tab", Shift: true}:
		return false, true
	default:
		return false, false
	}
	return true, false
}

// ChooseNamespace takes a row of the list: the namespace joins those on screen or
// leaves them, or is there alone from now on. closes says that the list closes.
func (s *Shell) ChooseNamespace(p *NamespacePicker, r NamespaceRow, alone bool) (closes bool) {
	if !p.typed {
		p.text = ""
	}
	switch {
	case r.Name == "":
		s.SelectNamespaces()
	case alone:
		s.SelectNamespaces(r.Name)
	default:
		s.ToggleNamespace(r.Name)
		return false
	}
	return true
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

// Text is what is in the field.
func (p *NamespacePicker) Text() string { return p.text }

// Type puts what the user has written into the field, and goes to the first name
// that has it.
func (p *NamespacePicker) Type(text string) {
	was := p.filter()
	p.text, p.typed = text, true
	if p.filter() != was {
		p.At = p.lowest()
	}
}

func (p *NamespacePicker) filter() string {
	if !p.typed {
		return ""
	}
	return strings.TrimSpace(p.text)
}

// lowest is the first row for the keys. While something is typed that is a name:
// Enter after one that is not there must not choose them all.
func (p *NamespacePicker) lowest() int {
	if p.filter() != "" {
		return 1
	}
	return 0
}

// Move moves the cursor by a number of rows, past the last one if there is none
// for it.
func (p *NamespacePicker) Move(by, rows int) {
	low := p.lowest()
	p.At = max(p.At-low, 0)
	p.Cursor.Move(by, rows-low)
	p.At += low
}

// Rows are all namespaces, and then those that match. A name that is not listed
// can be chosen where the namespaces cannot be known.
func (p *NamespacePicker) Rows(known backend.Namespaces, selected, favorites []string) []NamespaceRow {
	typed := p.filter()
	filter := strings.ToLower(typed)
	out := []NamespaceRow{{Label: "All namespaces", Selected: len(selected) == 0}}
	complete := complete(known)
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
		slices.SortStableFunc(out[1:], func(a, b NamespaceRow) int { return cmp.Compare(rank(a.Name, filter), rank(b.Name, filter)) })
		if !complete && !slices.ContainsFunc(out, func(r NamespaceRow) bool { return r.Name == typed }) {
			out = append(out, NamespaceRow{Name: typed, Label: "Use “" + typed + "”", Note: "the namespaces are not known"})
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
