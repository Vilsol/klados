package list

import (
	"slices"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// NameID is the id of the column every kind has, which holds the row's health
// and stays on screen when the others scroll sideways.
const NameID = "Name"

// MinColumnWidth is how narrow the user can make a column.
const MinColumnWidth = 40

// Column is a column of a Table.
type Column struct {
	ID    string
	Title string
	Type  resource.RenderType
	Align resource.AlignType
	// Width in pixels at the usual text size (Table.SetScale); 0 is a default by Type.
	Width float32
	// Fixed: the user chose Width, so a wide window does not stretch it.
	Fixed bool
	// Pinned columns come first and do not scroll sideways.
	Pinned bool
	// Unsorted: there is no order by it. Why says why, where it is not plain.
	Unsorted bool
	Why      string
	// Restless: the order by it changes while the objects do not. The list stays
	// as it is for a moment after the user moved over it, and at its top it
	// stays at the top.
	Restless bool
	// From makes the cells of a column that a template describes; Type is not
	// used then.
	From Reader
	// Plugin is whose template that is.
	Plugin string
	// Grows: the room that is left in a wide window is for this column, while
	// it has no width of the user's.
	Grows bool
}

// Layout is the columns of a kind as the user has them, and the sort. The
// rules are those of the web list, and testdata/list-columns has them for both.
type Layout struct {
	// Shown are in order, the pinned ones first; Hidden in the kind's order.
	Shown, Hidden []Column
	Sort          realtime.Sort

	kind *resource.Descriptor
}

// Columns is the Layout of a kind, those of plugins among its columns, by the
// user's settings; nil are none.
func Columns(d *resource.Descriptor, prefs *config.GVRColumnPrefs) Layout {
	var ids, shown []string
	byID := map[string]Column{}
	hidden := map[string]bool{}
	for _, c := range d.Columns {
		id := c.ColumnID()
		col := Column{ID: id, Title: c.Name, Type: c.RenderType, Align: c.Align, Width: float32(c.Width)}
		if col.Align == "" && c.RenderType == resource.RenderAge {
			col.Align = resource.AlignRight
		}
		if prefs != nil {
			if w := prefs.Columns[id].Width; w > 0 {
				col.Width, col.Fixed = float32(max(w, MinColumnWidth)), true
			}
		}
		ids, byID[id], hidden[id] = append(ids, id), col, c.Hidden
	}

	pinned := []string{NameID}
	if prefs != nil {
		pinned = prefs.Pinned
	}
	if prefs != nil && len(prefs.Order) > 0 {
		for _, id := range prefs.Order {
			if _, ok := byID[id]; ok && !slices.Contains(shown, id) {
				shown = append(shown, id)
			}
		}
		// A column the settings never saw appears after its neighbour.
		for i, id := range ids {
			if hidden[id] || slices.Contains(prefs.KnownColumns, id) || slices.Contains(shown, id) {
				continue
			}
			at := 0
			for _, prev := range ids[:i] {
				if j := slices.Index(shown, prev); j >= 0 {
					at = j + 1
				}
			}
			shown = slices.Insert(shown, at, id)
		}
	} else {
		shown = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return hidden[id] })
	}

	l := Layout{kind: d}
	for _, id := range shown {
		c := byID[id]
		c.Pinned = slices.Contains(pinned, id)
		l.Shown = append(l.Shown, c)
	}
	slices.SortStableFunc(l.Shown, func(a, b Column) int { return rank(a, pinned) - rank(b, pinned) })
	for _, id := range ids {
		if !slices.Contains(shown, id) {
			l.Hidden = append(l.Hidden, byID[id])
		}
	}

	if prefs != nil && prefs.Sort != nil {
		l.Sort = realtime.Sort{ColumnID: prefs.Sort.Column, Descending: prefs.Sort.Direction == "desc"}
	} else if i := slices.IndexFunc(l.Shown, func(c Column) bool { return c.Type == resource.RenderAge }); i >= 0 {
		l.Sort = realtime.Sort{ColumnID: l.Shown[i].ID, Descending: true}
	}
	return l
}

func rank(c Column, pinned []string) int {
	if c.Pinned {
		return slices.Index(pinned, c.ID)
	}
	return len(pinned)
}

// Prefs are the settings that Columns makes this Layout of.
func (l *Layout) Prefs() *config.GVRColumnPrefs {
	p := &config.GVRColumnPrefs{Columns: map[string]config.ColumnSettings{}}
	for _, c := range l.Shown {
		p.Order = append(p.Order, c.ID)
		if c.Pinned {
			p.Pinned = append(p.Pinned, c.ID)
		}
	}
	for _, c := range slices.Concat(l.Shown, l.Hidden) {
		if c.Fixed {
			p.Columns[c.ID] = config.ColumnSettings{Width: int(c.Width)}
		}
	}
	for _, c := range l.kind.Columns {
		p.KnownColumns = append(p.KnownColumns, c.ColumnID())
	}
	if l.Sort.ColumnID != "" {
		p.Sort = &config.SortPrefs{Column: l.Sort.ColumnID, Direction: "asc"}
		if l.Sort.Descending {
			p.Sort.Direction = "desc"
		}
	}
	return p
}

const (
	// narrowName is how narrow Name gets before the other columns give way.
	narrowName = 200
	// looked is how many columns have to be in view of a kind without a status.
	looked = 4
)

// fit is how the columns stand in so much room, by the rules that the web list has,
// too (testdata/list-columns/fit.json). First Name gets narrower. Where they do not fit
// then, the namespace goes if it is the only one that the user selected, and the last
// ones scroll. Where not even the status would be in view, it comes right behind the
// name, and the namespace behind all others. Neither moves a column that is pinned, nor
// any of a user who ordered them.
//
// What pods and nodes use gives way first: if there is no room for such a column it is
// behind the others, which stand as if it was not there; the one that the list is
// sorted by comes behind the name.
func (l *Layout) fit(room float32, oneNamespace bool) []Column {
	name := l.index(NameID)
	if l.kind == nil || name < 0 || room <= 0 {
		return l.Shown
	}
	cols := slices.Clone(l.Shown)
	least := min(cols[name].base(), narrowName)
	if cols[name].Fixed {
		least = cols[name].base()
	}
	at := func(id string) int { return slices.IndexFunc(cols, func(c Column) bool { return c.ID == id }) }
	others := func(of []Column) (sum float32) {
		for _, c := range of {
			if c.ID != NameID {
				sum += c.base()
			}
		}
		return sum
	}
	take := func(id string) (c Column, ok bool) {
		i := at(id)
		if i < 0 || cols[i].Pinned {
			return c, false
		}
		c = cols[i]
		cols = slices.Delete(cols, i, i+1)
		return c, true
	}
	kinds := l.asTheKind()
	var last []Column
	for least+others(cols) > room && kinds {
		i := lastIndex(cols, func(c Column) bool {
			return c.Type == resource.RenderUsage && !c.Pinned && c.ID != l.Sort.ColumnID
		})
		if i < 0 {
			break
		}
		last = slices.Insert(last, 0, cols[i])
		cols = slices.Delete(cols, i, i+1)
	}
	if least+others(cols) > room && kinds {
		if i := at(l.Sort.ColumnID); i >= 0 && cols[i].Type == resource.RenderUsage {
			if c, ok := take(l.Sort.ColumnID); ok {
				cols = slices.Insert(cols, max(l.Pinned(), at(NameID)+1), c)
			}
		}
		if oneNamespace {
			take("Namespace")
		}
		inView := at("Status") + 1
		if inView == 0 {
			inView = min(len(cols), looked)
		}
		if least+others(cols[:inView]) > room {
			if c, ok := take("Namespace"); ok {
				cols = append(cols, c)
			}
			if c, ok := take("Status"); ok {
				cols = slices.Insert(cols, max(l.Pinned(), at(NameID)+1), c)
			}
		}
	}
	name = at(NameID)
	cols[name].Width = min(max(room-others(cols), least), cols[name].base())
	return append(cols, last...)
}

func lastIndex(cols []Column, is func(Column) bool) int {
	for i := len(cols) - 1; i >= 0; i-- {
		if is(cols[i]) {
			return i
		}
	}
	return -1
}

// asTheKind says whether the columns that are not pinned stand in the order of the kind.
func (l *Layout) asTheKind() bool {
	last := -1
	for _, c := range l.Shown {
		if c.Pinned {
			continue
		}
		at := slices.IndexFunc(l.kind.Columns, func(k resource.Column) bool { return k.ColumnID() == c.ID })
		if at < last {
			return false
		}
		last = at
	}
	return true
}

func (l *Layout) index(id string) int {
	return slices.IndexFunc(l.Shown, func(c Column) bool { return c.ID == id })
}

// Shows says whether a column does.
func (l *Layout) Shows(id string) bool { return l.index(id) >= 0 }

// Pinned is how many columns are.
func (l *Layout) Pinned() (n int) {
	for _, c := range l.Shown {
		if c.Pinned {
			n++
		}
	}
	return n
}

// CanHide: neither Name nor what is pinned can be hidden.
func (c Column) CanHide() bool { return c.ID != NameID && !c.Pinned }

// Show shows a column, behind the others, or hides it. Like all that change a
// Layout it says whether it did.
func (l *Layout) Show(id string, on bool) bool {
	if on {
		i := slices.IndexFunc(l.Hidden, func(c Column) bool { return c.ID == id })
		if i < 0 {
			return false
		}
		l.Shown = append(l.Shown, l.Hidden[i])
		l.Hidden = slices.Delete(l.Hidden, i, i+1)
		return true
	}
	i := l.index(id)
	if i < 0 || !l.Shown[i].CanHide() {
		return false
	}
	l.Hidden = append(l.Hidden, l.Shown[i])
	l.Shown = slices.Delete(l.Shown, i, i+1)
	at := func(c Column) int {
		return slices.IndexFunc(l.kind.Columns, func(k resource.Column) bool { return k.ColumnID() == c.ID })
	}
	slices.SortFunc(l.Hidden, func(a, b Column) int { return at(a) - at(b) })
	return true
}

// Pin pins a column behind those that are, or lets it scroll again, as the
// first that does. Name stays pinned.
func (l *Layout) Pin(id string, on bool) bool {
	i := l.index(id)
	if i < 0 || l.Shown[i].Pinned == on || (id == NameID && !on) {
		return false
	}
	c := l.Shown[i]
	c.Pinned = on
	l.Shown = slices.Delete(l.Shown, i, i+1)
	l.Shown = slices.Insert(l.Shown, l.Pinned(), c)
	return true
}

// Move puts a column that is not pinned at a place among those that are not.
func (l *Layout) Move(id string, to int) bool {
	i, first := l.index(id), l.Pinned()
	if i < 0 || l.Shown[i].Pinned {
		return false
	}
	to = min(max(first+to, first), len(l.Shown)-1)
	if to == i {
		return false
	}
	c := l.Shown[i]
	l.Shown = slices.Insert(slices.Delete(l.Shown, i, i+1), to, c)
	return true
}

// SetWidth gives a column that shows a width of the user's.
func (l *Layout) SetWidth(id string, w float32) {
	if i := l.index(id); i >= 0 {
		l.Shown[i].Width, l.Shown[i].Fixed = max(w, MinColumnWidth), true
	}
}

// Layout has the columns, also those that are hidden. Do not change it.
func (t *Table) Layout() *Layout { return &t.lay }

// SetLayout replaces the columns: a plugin's came or went. The sort stays.
func (t *Table) SetLayout(l Layout) {
	l.Sort = t.lay.Sort
	t.lay = t.own(l)
	if t.filterText != "" && t.filterAt.IsZero() {
		t.filterAt = t.clock() // it may name one of them
	}
	t.arrange()
}

// own is l with the columns as Options.Column has them.
func (t *Table) own(l Layout) Layout {
	for _, cols := range [][]Column{l.Shown, l.Hidden} {
		for i := range cols {
			if t.column != nil {
				t.column(&cols[i])
			}
		}
	}
	return l
}

func (t *Table) arrange() {
	t.spans, t.fitted = nil, nil
	t.reformat()
}

// refit has the columns stand as the room for them says now.
func (t *Table) refit() {
	was := t.cols()
	t.spans, t.fitted = nil, nil
	if !slices.EqualFunc(was, t.cols(), func(a, b Column) bool { return a.ID == b.ID }) {
		t.reformat()
	}
}

// OneNamespace says whether the rows are of one namespace that the user selected.
func (t *Table) OneNamespace(is bool) {
	if is != t.oneNamespace {
		t.oneNamespace = is
		t.version++
		t.refit()
	}
}

// changed has the user's change of the columns drawn and kept, if it was one.
func (t *Table) changed(is bool) {
	if is {
		t.arrange()
		t.keep()
	}
}

func (t *Table) keep() {
	if t.save != nil {
		t.save(t.lay.Prefs())
	}
}

// ShowColumn and PinColumn are the user's changes, by the rules of Layout.
func (t *Table) ShowColumn(id string, on bool) { t.changed(t.lay.Show(id, on)) }
func (t *Table) PinColumn(id string, on bool)  { t.changed(t.lay.Pin(id, on)) }

// MoveColumn moves among the columns as they stand now, which are the user's then.
func (t *Table) MoveColumn(id string, to int) {
	was := t.lay.Shown
	shown := slices.Clone(t.cols())
	for i, c := range shown {
		shown[i] = was[t.lay.index(c.ID)]
	}
	for _, c := range was {
		if !slices.ContainsFunc(shown, func(s Column) bool { return s.ID == c.ID }) {
			shown = append(shown, c)
		}
	}
	t.lay.Shown = shown
	if is := t.lay.Move(id, to); is {
		t.changed(is)
	} else {
		t.lay.Shown = was
	}
}

// ResetColumns goes back to the columns and the sort of the kind.
func (t *Table) ResetColumns() {
	was := t.lay.Sort
	t.lay = t.own(Columns(t.lay.kind, nil))
	t.arrange()
	if t.save != nil {
		t.save(nil)
	}
	if t.lay.Sort != was {
		t.ask()
	}
}

// base is the width a column has before a wide window stretches it.
func (c Column) base() float32 {
	switch {
	case c.Width > 0:
		return c.Width
	case c.ID == NameID:
		return 340
	case c.Type == resource.RenderAge:
		return 80
	}
	return 150
}

// Span is where a column is drawn: X from the left edge of its half, the one
// that is Held in place or the one that scrolls. In a window too narrow for all
// pinned columns, the last of them scroll.
type Span struct {
	X, W float32
	Held bool
}

// Spans places the columns in the viewport. What is left of it goes to the one
// that Grows, or else to all without a width of the user's own, in proportion.
func (t *Table) Spans() []Span {
	if t.spans != nil {
		return t.spans
	}
	grows := slices.ContainsFunc(t.cols(), func(c Column) bool { return c.Grows && !c.Fixed })
	isLoose := func(c Column) bool { return !c.Fixed && (c.Grows || !grows) }
	total, loose := t.gutter, float32(0)
	for _, c := range t.cols() {
		total += c.base() * t.scale
		if isLoose(c) {
			loose += c.base() * t.scale
		}
	}
	room, grow := t.viewW+t.under, float32(1)
	if extra := room - total; extra > 0 && loose > 0 {
		grow = 1 + extra/loose
	}
	t.spans = make([]Span, len(t.cols()))
	t.pinnedW, t.mainW = t.gutter, 0
	t.pinnedRoom = room
	if total > room && t.lay.Pinned() < len(t.cols()) {
		t.pinnedRoom = float32(int(room * 2 / 3))
	}
	for i, c := range t.cols() {
		w := c.base() * t.scale
		if isLoose(c) {
			w *= grow
		}
		w = float32(int(w + 0.01)) // what Resize had divided is whole again
		if c.Pinned && (i == 0 || (t.mainW == 0 && t.pinnedW+w <= t.pinnedRoom)) {
			t.spans[i] = Span{t.pinnedW, w, true}
			t.pinnedW += w
		} else {
			t.spans[i] = Span{t.mainW, w, false}
			t.mainW += w
		}
	}
	t.left = min(max(t.left, 0), t.maxLeft())
	return t.spans
}

// Cover says that so much of the list lies under something, at its right end, which
// the width of Frame is without. The columns stand as if it did not, and all of them
// can be scrolled to where they are in view.
func (t *Table) Cover(width float32) {
	if width != t.under {
		t.under = width
		t.version++
		t.refit()
	}
}

// Sees says whether a column of this type is in the viewport, also partly.
func (t *Table) Sees(is resource.RenderType) bool {
	spans, room, left := t.Spans(), t.viewW-t.PinnedWidth(), t.Left()
	for i, c := range t.cols() {
		if s := spans[i]; c.Type == is && (s.Held || s.X < left+room && s.X+s.W > left) {
			return true
		}
	}
	return false
}

// PinnedWidth is how much of the viewport the pinned columns take: at most two
// thirds, unless there is room for all or nothing else shows. Of a list that is
// covered they take less the further it is scrolled, down to that.
func (t *Table) PinnedWidth() float32 {
	t.Spans()
	all, least := t.pinned()
	return max(all-t.left, least)
}

// pinned is how much they take of a list that is not scrolled, and at least.
func (t *Table) pinned() (all, least float32) {
	all = min(t.pinnedW, t.pinnedRoom)
	if t.under > 0 && t.mainW > 0 {
		return all, min(all, float32(int(t.viewW*2/3)))
	}
	return all, all
}

// Across is what scrolls sideways: how much of it is in view, how wide it is, and how
// far it is scrolled.
func (t *Table) Across() (size, content, at float32) {
	t.Spans()
	all, least := t.pinned()
	return t.viewW - least, t.mainW + all - least, t.left
}

func (t *Table) maxLeft() float32 {
	all, _ := t.pinned()
	return max(0, all+t.mainW-t.viewW)
}

// Left is how far the columns that are not pinned are scrolled behind those that are.
func (t *Table) Left() float32 {
	t.Spans()
	all, least := t.pinned()
	return max(t.left-(all-least), 0)
}

// ScrollLeft scrolls sideways by dx pixels.
func (t *Table) ScrollLeft(dx float32) {
	t.Spans()
	was := t.left
	if t.left = min(max(t.left+dx, 0), t.maxLeft()); t.left != was {
		t.version++
	}
}

// SetScale is for larger or smaller text, whose usual size is 1: the columns are so
// much wider, and the user's widths are kept as they would be at the usual size. gutter
// is the room before the first column now.
func (t *Table) SetScale(scale, gutter float32) {
	if scale == t.scale && gutter == t.gutter {
		return
	}
	t.scale, t.gutter = scale, gutter
	t.version++
	t.refit()
}

// Resize gives a column a width of the user's. The others keep theirs as they
// are now: none jumps while one is dragged. But one that is narrower for want of
// room is so only for as long as that is.
func (t *Table) Resize(id string, w float32) {
	cols := t.cols()
	for i, s := range t.Spans() {
		if of := cols[i]; of.base() >= t.lay.Shown[t.lay.index(of.ID)].base() {
			t.lay.SetWidth(of.ID, s.W/t.scale)
		}
	}
	t.lay.SetWidth(id, w/t.scale)
	t.version++
	t.refit()
	t.keep()
}

// Hold has every column stay in its place, whatever room there is, until it is off:
// while the user drags the edge of one.
func (t *Table) Hold(on bool) {
	t.held = nil
	if on {
		for _, c := range t.cols() {
			t.held = append(t.held, c.ID)
		}
	}
	t.version++
	t.refit()
}

// inPlace has the columns of Hold, with the widths that fit gave them.
func (t *Table) inPlace(fitted []Column) (out []Column) {
	for _, id := range t.held {
		if i := slices.IndexFunc(fitted, func(c Column) bool { return c.ID == id }); i >= 0 {
			out = append(out, fitted[i])
		} else if i := t.lay.index(id); i >= 0 {
			out = append(out, t.lay.Shown[i])
		}
	}
	return out
}

// RevealColumn scrolls sideways as little as it takes to have column i in view.
func (t *Table) RevealColumn(i int) {
	s := t.Spans()[i]
	if s.Held {
		return
	}
	all, least := t.pinned()
	first, last := s.X+all-least, all+s.X+s.W-t.viewW // where it begins and ends in view
	if first < t.left {
		t.ScrollLeft(first - t.left)
	} else if last > t.left {
		t.ScrollLeft(min(last, first) - t.left)
	}
}
