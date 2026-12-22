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
	// Width in pixels; 0 is a default by Type.
	Width float32
	// Fixed: the user chose Width, so a wide window does not stretch it.
	Fixed bool
	// Pinned columns come first and do not scroll sideways.
	Pinned bool
}

// Columns is what a kind's list shows and how it is sorted at first, as the
// web list has it: the descriptor's columns, changed by the user's settings.
// Nil prefs are no settings.
func Columns(d *resource.Descriptor, prefs *config.GVRColumnPrefs) ([]Column, realtime.Sort) {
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

	var out []Column
	for _, id := range shown {
		c := byID[id]
		c.Pinned = slices.Contains(pinned, id)
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b Column) int { return rank(a) - rank(b) })

	var sort realtime.Sort
	if prefs != nil && prefs.Sort != nil {
		sort = realtime.Sort{ColumnID: prefs.Sort.Column, Descending: prefs.Sort.Direction == "desc"}
	} else if i := slices.IndexFunc(out, func(c Column) bool { return c.Type == resource.RenderAge }); i >= 0 {
		sort = realtime.Sort{ColumnID: out[i].ID, Descending: true}
	}
	return out, sort
}

func rank(c Column) int {
	if c.Pinned {
		return 0
	}
	return 1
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

// Span is where a column is drawn: X from the left edge of its half, the
// pinned or the scrolled one.
type Span struct{ X, W float32 }

// Spans places the columns in the viewport. What is left of it goes to those
// without a width of the user's own, in proportion.
func (t *Table) Spans() []Span {
	if t.spans != nil {
		return t.spans
	}
	var total, loose float32
	for _, c := range t.cols {
		total += c.base()
		if !c.Fixed {
			loose += c.base()
		}
	}
	grow := float32(1)
	if extra := t.viewW - total; extra > 0 && loose > 0 {
		grow = 1 + extra/loose
	}
	t.spans = make([]Span, len(t.cols))
	t.pinnedW, t.mainW = 0, 0
	for i, c := range t.cols {
		w := c.base()
		if !c.Fixed {
			w *= grow
		}
		w = float32(int(w))
		if c.Pinned {
			t.spans[i] = Span{t.pinnedW, w}
			t.pinnedW += w
		} else {
			t.spans[i] = Span{t.mainW, w}
			t.mainW += w
		}
	}
	t.left = min(max(t.left, 0), t.maxLeft())
	return t.spans
}

// PinnedWidth is how much of the viewport the pinned columns take. In a window
// too narrow for them and something else they get at most two thirds.
func (t *Table) PinnedWidth() float32 {
	t.Spans()
	if t.mainW == 0 {
		return t.pinnedW
	}
	return min(t.pinnedW, float32(int(t.viewW*2/3)))
}

func (t *Table) maxLeft() float32 {
	pinned := t.pinnedW
	if t.mainW > 0 {
		pinned = min(pinned, float32(int(t.viewW*2/3)))
	}
	return max(0, t.mainW-(t.viewW-pinned))
}

// Left is how far the columns that are not pinned are scrolled.
func (t *Table) Left() float32 {
	t.Spans()
	return t.left
}

// ScrollLeft scrolls sideways by dx pixels.
func (t *Table) ScrollLeft(dx float32) {
	t.Spans()
	t.left = min(max(t.left+dx, 0), t.maxLeft())
}

// Resize gives column i a width of the user's. The others keep theirs as they
// are now: none jumps while one is dragged.
func (t *Table) Resize(i int, w float32) {
	for j, s := range t.Spans() {
		t.cols[j].Width, t.cols[j].Fixed = s.W, true
	}
	t.cols[i].Width = max(w, MinColumnWidth)
	t.spans = nil
}
