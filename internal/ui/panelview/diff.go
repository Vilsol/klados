package panelview

import "github.com/Vilsol/klados/internal/ui/editor/diff"

// RowKind is what a line of a drawn diff is.
type RowKind uint8

const (
	Same RowKind = iota
	Removed
	Added
	// Gap stands for Count unchanged lines.
	Gap
	// Blank is where the other side has a line and this one has none.
	Blank
)

// Row is a line of one side of a diff, or of both in one column.
type Row struct {
	Kind  RowKind
	Line  Line
	Count int
}

// context is how many unchanged lines stay around a change.
const context = 3

// Diff compares two texts by line. Both sides have as many rows, side by side;
// unified has the lines of a change after each other, the old ones first.
// Without all, unchanged lines far from a change are a Gap.
func Diff(left, right []Line, all bool) (before, after, unified []Row) {
	texts := func(lines []Line) []string {
		out := make([]string, len(lines))
		for i, l := range lines {
			out[i] = l.Text()
		}
		return out
	}
	edits := diff.Lines(texts(left), texts(right))
	put := func(r Row) {
		before, after, unified = append(before, r), append(after, r), append(unified, r)
	}
	for i := 0; i < len(edits); i++ {
		e := edits[i]
		if e.Op == diff.Equal {
			head, tail := context, context
			if i == 0 {
				head = 0
			}
			if i == len(edits)-1 {
				tail = 0
			}
			n := e.A1 - e.A0
			hide := 0
			if !all && n > head+tail+1 {
				hide = n - head - tail
			}
			for k := range n {
				switch {
				case hide > 0 && k == head:
					put(Row{Kind: Gap, Count: hide})
				case hide == 0 || k < head || k >= head+hide:
					put(Row{Line: left[e.A0+k]})
				}
			}
			continue
		}
		// A change is all the edits up to the next line that both have.
		var old, fresh []Line
		for ; i < len(edits) && edits[i].Op != diff.Equal; i++ {
			old = append(old, left[edits[i].A0:edits[i].A1]...)
			fresh = append(fresh, right[edits[i].B0:edits[i].B1]...)
		}
		i--
		row := func(lines []Line, k int, kind RowKind) Row {
			if k < len(lines) {
				return Row{Kind: kind, Line: lines[k]}
			}
			return Row{Kind: Blank}
		}
		for k := range max(len(old), len(fresh)) {
			before, after = append(before, row(old, k, Removed)), append(after, row(fresh, k, Added))
		}
		for k := range old {
			unified = append(unified, row(old, k, Removed))
		}
		for k := range fresh {
			unified = append(unified, row(fresh, k, Added))
		}
	}
	return before, after, unified
}
