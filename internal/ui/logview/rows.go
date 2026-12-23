package logview

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/ui/term"
)

const (
	stampLayout = "2006-01-02 15:04:05.000 "
	stampCols   = len(stampLayout)
	// Decoded lines that are kept: so many, with so many cells.
	keptLines, keptCells = 4096, 1 << 22
)

var (
	faint     = term.Indexed(8)
	noteStyle = []term.Run{{Fg: faint, Attr: term.AttrItalic}}
)

// decoded is a line as cells.
type decoded struct {
	Stored
	num      int64
	cells    []term.Cell
	clusters map[int]string
	starts   []int // the first cell of each row
	prefix   int   // cells before the text: its time, and where it is from
	cols     int
	wrap     bool
	stamps   bool
	plain    bool
	// opens: it is JSON that can be opened, and opened that it was. fields are
	// the first cells of its fields then, each in a row of its own.
	opens, opened bool
	fields        []int
}

func (v *View) decode(n int64) *decoded {
	if d := v.decoded[n]; d != nil && d.stamps == v.stamps && d.plain == v.plain && d.wrap == v.wrap && d.opened == v.opened[n] && (!v.wrap || d.cols == v.cols) {
		return d
	}
	if v.decoded == nil || len(v.decoded) > keptLines || v.cells > keptCells {
		v.decoded, v.cells = map[int64]*decoded{}, 0
	}
	l, _ := v.S.Line(n)
	d := &decoded{Stored: l, num: n, cols: v.cols, wrap: v.wrap, stamps: v.stamps, plain: v.plain, opened: v.opened[n], starts: []int{0}}
	runs := l.Runs
	switch {
	case l.Note:
		runs = noteStyle
	case runs == nil && !v.plain:
		runs = highlight(l.Text)
	}
	d.opens = !v.plain && !l.Note && isJSON(l.Text)
	if v.stamps && !l.Time.IsZero() {
		for _, r := range l.Time.Format(stampLayout) {
			d.cells = append(d.cells, term.Cell{R: r, Fg: faint})
		}
	}
	if o := v.origin(l.From); o.Label != "" {
		label := term.StyledLine{Text: o.Label, Runs: []term.Run{{Fg: o.Color}}}
		d.cells = label.Cells(d.cells, nil)
	}
	d.prefix = len(d.cells)
	if !l.ASCII || d.opened {
		d.clusters = map[int]string{}
	}
	styled := term.StyledLine{Text: l.Text, Runs: runs}
	d.cells = styled.Cells(d.cells, d.clusters)
	if v.wrap {
		d.breakRows(0, len(d.cells))
	}
	if d.opens && d.opened {
		for _, f := range fieldsOf(l.Text) {
			from := len(d.cells)
			d.starts, d.fields = append(d.starts, from), append(d.fields, from)
			d.cells = f.Cells(d.cells, d.clusters)
			if v.wrap {
				d.breakRows(from, len(d.cells))
			}
		}
	}
	v.decoded[n] = d
	v.cells += len(d.cells)
	return d
}

// breakRows wraps some cells of the line. Its further rows begin below its text,
// beside the time, if there is room.
func (d *decoded) breakRows(from, to int) {
	x := 0
	if from > 0 {
		x = d.indent()
	}
	for i := from; i < to; i++ {
		w := d.cells[i].Width()
		if x+w > d.cols && x > d.indent() {
			d.starts = append(d.starts, i)
			x = d.indent()
		}
		x += w
	}
}

// indent is where all rows of the line but the first begin.
func (d *decoded) indent() int {
	if d.prefix+20 > d.cols {
		return 0
	}
	return d.prefix
}

// shift is the column that a row begins in.
func (d *decoded) shift(sub int) int {
	if sub == 0 {
		return 0
	}
	return d.indent()
}

func (d *decoded) end(sub int) int {
	if sub+1 < len(d.starts) {
		return d.starts[sub+1]
	}
	return len(d.cells)
}

func (v *View) rowsOf(i int) int {
	n := v.line(i)
	if !v.wrap && !v.opened[n] {
		return 1
	}
	return len(v.decode(n).starts)
}

// Row is a row as it is drawn.
type Row struct {
	Line *decoded // nil past the end
	Sub  int      // which row of the line it is
	term.RowView
	// from and to are the cells of the line on it, and shift what is added to
	// one of them for its column.
	from, to, shift int
}

// Number is that of the row's line.
func (r *Row) Number() int64 { return r.Line.num }

// Rows are those in view, until the next call.
func (v *View) Rows() []Row {
	for len(v.rows) < v.page {
		v.rows = append(v.rows, Row{})
	}
	v.rows = v.rows[:v.page]
	i, sub, lines := v.index(v.top), v.sub, v.Lines()
	for k := range v.rows {
		r := &v.rows[k]
		r.Line, r.Clusters = nil, nil
		if i >= lines {
			continue
		}
		d := v.decode(v.line(i))
		r.Line, r.Sub, r.from, r.to, r.shift = d, sub, d.starts[sub], d.end(sub), d.shift(sub)-d.starts[sub]-v.left
		r.from = max(r.from, -r.shift)
		r.to = min(r.to, v.cols-r.shift)
		r.Cells = append(r.Cells[:0], make([]term.Cell, max(r.to+r.shift, 0))...) // no more, as each costs
		if r.from < r.to {
			copy(r.Cells[r.from+r.shift:], d.cells[r.from:r.to])
			r.Clusters = d.clusters
			if r.shift != 0 && len(d.clusters) > 0 {
				r.Clusters = map[int]string{}
				for x := r.from; x < r.to; x++ {
					if s, ok := d.clusters[x]; ok {
						r.Clusters[x+r.shift] = s
					}
				}
			}
		}
		if sub++; sub == len(d.starts) {
			i, sub = i+1, 0
		}
	}
	return v.rows
}

// cut is what of the cells [from, to) of its line is on the row, in columns.
func (r *Row) cut(from, to int) (int, int, bool) {
	from, to = max(from, r.from), min(to, r.to)
	return from + r.shift, to + r.shift, from < to
}

// Marks are the columns [from, to) of a row in which the query is, and whether
// the search is at its line.
func (v *View) Marks(r *Row) (at [][2]int, now bool) {
	if r.Line == nil || v.search.match == nil {
		return nil, false
	}
	text, cell, off := r.Line.Text, r.Line.prefix, 0
	upTo := func(byteOff int) int {
		if r.Line.ASCII {
			return r.Line.prefix + byteOff
		}
		cell += cellsIn(text[off:byteOff])
		off = byteOff
		return cell
	}
	for _, m := range v.search.match(text, false) {
		a, b := upTo(m[0]), upTo(m[1])
		if a >= r.to {
			break
		}
		if from, to, ok := r.cut(a, b); ok {
			at = append(at, [2]int{from, to})
		}
	}
	return at, v.isAt && v.at == r.Line.num
}

func cellsIn(text string) int {
	line := term.StyledLine{Text: text}
	return len(line.Cells(nil, nil))
}

// Pos is a cell of a line, its time included when that is shown.
type Pos struct {
	Line int64
	Cell int
}

func (a Pos) before(b Pos) bool { return a.Line < b.Line || a.Line == b.Line && a.Cell < b.Cell }

// toTheEnd is a cell past those of any line.
const toTheEnd = 1 << 30

// Unit is what a selection goes by.
type Unit int

const (
	Cells Unit = iota
	Words
	WholeLines
)

type selection struct {
	active bool
	lines  bool
	a, b   Pos // from the first to the last cell of it, both in it, in any order
}

// PosAt is the place at a column of a row, or the end if the row is past it.
func (v *View) PosAt(r *Row, col int) Pos {
	if r.Line == nil {
		return Pos{v.lastShown(), toTheEnd}
	}
	return Pos{r.Line.num, max(col-r.shift, r.Line.starts[r.Sub])}
}

// Select selects from one place to another, both in it, in either order, by
// whole units.
func (v *View) Select(from, to Pos, unit Unit) {
	if to.before(from) {
		_, from.Cell = v.unitAt(from, unit)
		to.Cell, _ = v.unitAt(to, unit)
	} else {
		from.Cell, _ = v.unitAt(from, unit)
		_, to.Cell = v.unitAt(to, unit)
	}
	v.sel = selection{active: v.S.Len() > 0, lines: unit == WholeLines, a: from, b: to}
	v.changes++
}

// unitAt has the first and last cell of the unit at a place.
func (v *View) unitAt(p Pos, unit Unit) (int, int) {
	switch unit {
	case WholeLines:
		return 0, toTheEnd
	case Words:
		cells := v.decode(p.Line).cells
		if p.Cell >= len(cells) {
			return p.Cell, p.Cell
		}
		kind := wordKind(cells[p.Cell])
		from, to := p.Cell, p.Cell
		for from > 0 && wordKind(cells[from-1]) == kind {
			from--
		}
		for to+1 < len(cells) && wordKind(cells[to+1]) == kind {
			to++
		}
		return from, to
	}
	return p.Cell, p.Cell
}

func wordKind(c term.Cell) int {
	switch {
	case c.Attr&term.AttrWideCont != 0 || c.R >= utf8.RuneSelf || c.R == '-' || isWord(byte(c.R)|0x20) || c.R == '_':
		return 1
	case c.R == 0 || c.R == ' ':
		return 0
	}
	return 2
}

// SelectAll selects every line there is to see.
func (v *View) SelectAll() {
	if n := v.Lines(); n > 0 {
		v.Select(Pos{Line: v.line(0)}, Pos{Line: v.line(n - 1)}, WholeLines)
	}
}

// SelectLines moves the end of a selection by n lines, for the keyboard. A new
// one begins at the line that the search is at, if it is in view, or at the
// last one in view.
func (v *View) SelectLines(n int) {
	if v.Lines() == 0 {
		return
	}
	from, to := v.sel.a, v.sel.b
	if !v.sel.active {
		from = Pos{Line: v.Here()}
		to = from
	} else {
		to.Line = v.line(min(max(v.index(to.Line)+n, 0), v.Lines()-1))
	}
	v.Select(from, to, WholeLines)
	if to.Line < v.top || to.Line >= v.lastShown() {
		v.ScrollRows(n)
	}
}

// Selected says whether something is, and Unselect ends that.
func (v *View) Selected() bool { return v.sel.active }

func (v *View) Unselect() {
	v.sel = selection{}
	v.changes++
}

func (v *View) bounds() (Pos, Pos) {
	a, b := v.sel.a, v.sel.b
	if b.before(a) {
		a, b = b, a
	}
	if v.sel.lines {
		a.Cell, b.Cell = 0, toTheEnd
	}
	return a, b
}

// SelectedCols are the selected columns [from, to) of a row.
func (v *View) SelectedCols(r *Row) (from, to int, ok bool) {
	if !v.sel.active || r.Line == nil {
		return 0, 0, false
	}
	a, b := v.bounds()
	n := r.Line.num
	if n < a.Line || n > b.Line {
		return 0, 0, false
	}
	from, to = 0, r.Line.end(r.Sub)
	if n == a.Line {
		from = a.Cell
	}
	if n == b.Line {
		to = min(to, b.Cell+1)
	} else if len(r.Line.cells) == 0 {
		return 0, 1, true // an empty line in the middle
	}
	return r.cut(from, to)
}

// write writes a whole line.
func (v *View) write(out *strings.Builder, n int64) {
	l, _ := v.S.Line(n)
	if v.stamps && !l.Time.IsZero() {
		out.WriteString(l.Time.Format(stampLayout))
	}
	out.WriteString(v.origin(l.From).Label + l.Text)
}

// ShownText are all lines that there are to see, as they are shown: what was read,
// without the lines that are filtered out.
func (v *View) ShownText() string {
	var out strings.Builder
	for i := range v.Lines() {
		v.write(&out, v.line(i))
		out.WriteByte('\n')
	}
	return out.String()
}

// SelectedText is what is selected, as it is shown.
func (v *View) SelectedText() string {
	if !v.sel.active {
		return ""
	}
	a, b := v.bounds()
	var out strings.Builder
	first := v.index(a.Line)
	for i := first; i < v.Lines(); i++ {
		n := v.line(i)
		if n > b.Line {
			break
		}
		if i > first {
			out.WriteByte('\n')
		}
		if (n > a.Line || a.Cell == 0) && (n < b.Line || b.Cell == toTheEnd) {
			v.write(&out, n)
			continue
		}
		d := v.decode(n)
		from, to := 0, len(d.cells)
		if n == a.Line {
			from = min(a.Cell, to)
		}
		if n == b.Line {
			to = min(to, b.Cell+1)
		}
		row := term.RowView{Cells: d.cells, Clusters: d.clusters}
		for x := from; x < to; x++ {
			if _, on := slices.BinarySearch(d.fields, x); on && x > from {
				out.WriteByte('\n')
			}
			if d.cells[x].Attr&term.AttrWideCont == 0 {
				out.WriteString(row.Text(x))
			}
		}
	}
	return out.String()
}

// SelectedFrom is where the selection was begun.
func (v *View) SelectedFrom() (Pos, bool) { return v.sel.a, v.sel.active }

// FoundText is the text of the line that the search is at.
func (v *View) FoundText() string {
	return v.textOf(v.at)
}

// HereText is that of the line that the user is at.
func (v *View) HereText() string { return v.textOf(v.Here()) }

// textOf is a line with where it is from.
func (v *View) textOf(n int64) string {
	l, _ := v.S.Line(n)
	return v.origin(l.From).Label + l.Text
}

// LastText is the text of the last row in view that has any.
func (v *View) LastText() string {
	if v.Lines() == 0 {
		return ""
	}
	return v.textOf(v.lastShown())
}

// Here is the line that the user is at: the last one they selected, the one that
// the search is at, or the last one in view.
func (v *View) Here() int64 {
	switch {
	case v.sel.active:
		return v.sel.b.Line
	case v.isAt && v.at >= v.top && v.at <= v.lastShown():
		return v.at
	}
	return v.lastShown()
}

// Walk selects the line by lines after the one that the user is at, or that one
// if none was selected.
func (v *View) Walk(by int) {
	if v.Lines() == 0 {
		return
	}
	n := v.Here()
	if v.sel.active {
		n = v.line(min(max(v.index(n)+by, 0), v.Lines()-1))
	}
	v.Select(Pos{Line: n}, Pos{Line: n}, WholeLines)
	v.Reveal(n)
}

// Opens says whether a line can be opened, and whether it is.
func (v *View) Opens(n int64) (can, open bool) {
	if _, ok := v.S.Line(n); !ok || v.plain {
		return false, false
	}
	return v.decode(n).opens, v.opened[n]
}

// OpensAt is that of the line that begins in a row.
func (v *View) OpensAt(r *Row) (can, open bool) {
	return r.Sub == 0 && r.Line.opens, r.Line.opened
}

// Open shows the fields of a line that is JSON below it, or folds them again.
func (v *View) Open(n int64, open bool) {
	if can, is := v.Opens(n); !can || is == open {
		return
	}
	if v.changes++; !open {
		delete(v.opened, n)
		if n == v.top {
			v.sub = min(v.sub, len(v.decode(n).starts)-1)
		}
		v.Sync()
		return
	}
	if v.opened == nil {
		v.opened = map[int64]bool{}
	}
	v.opened[n], v.follow = true, false
	// As much of it is to be in view as there is room for.
	rows, last := -v.sub, v.index(n)
	for i := v.index(v.top); i < last; i++ {
		rows += v.rowsOf(i)
	}
	if by := min(rows, rows+v.rowsOf(last)-v.page); by > 0 {
		v.ScrollRows(by)
	}
	v.Sync()
}

// Fold folds all lines that were opened.
func (v *View) Fold() {
	v.opened, v.sub = nil, 0
	v.changes++
	v.Sync()
}

// Opened says whether any line is.
func (v *View) Opened() bool { return len(v.opened) > 0 }
