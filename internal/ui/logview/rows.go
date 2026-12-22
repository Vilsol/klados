package logview

import (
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
	prefix   int   // cells of the time
	cols     int
	wrap     bool
	stamps   bool
	levels   bool
}

func (v *View) decode(n int64) *decoded {
	if d := v.decoded[n]; d != nil && d.stamps == v.stamps && d.levels == v.levels && d.wrap == v.wrap && (!v.wrap || d.cols == v.cols) {
		return d
	}
	if v.decoded == nil || len(v.decoded) > keptLines || v.cells > keptCells {
		v.decoded, v.cells = map[int64]*decoded{}, 0
	}
	l, _ := v.S.Line(n)
	d := &decoded{Stored: l, num: n, cols: v.cols, wrap: v.wrap, stamps: v.stamps, levels: v.levels, starts: []int{0}}
	runs := l.Runs
	switch {
	case l.Note:
		runs = noteStyle
	case runs == nil && v.levels:
		runs = levelRuns(l.Text)
	}
	if v.stamps && !l.Time.IsZero() {
		for _, r := range l.Time.Format(stampLayout) {
			d.cells = append(d.cells, term.Cell{R: r, Fg: faint})
		}
		d.prefix = len(d.cells)
	}
	if !l.ASCII {
		d.clusters = map[int]string{}
	}
	styled := term.StyledLine{Text: l.Text, Runs: runs}
	d.cells = styled.Cells(d.cells, d.clusters)
	if v.wrap {
		d.breakRows()
	}
	v.decoded[n] = d
	v.cells += len(d.cells)
	return d
}

// breakRows wraps the line. Its further rows begin below its text, beside the
// time, if there is room.
func (d *decoded) breakRows() {
	x := 0
	for i := 0; i < len(d.cells); i++ {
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

func (d *decoded) end(sub int) int {
	if sub+1 < len(d.starts) {
		return d.starts[sub+1]
	}
	return len(d.cells)
}

// levelsOf are the words for levels, with their colours.
var levelsOf = []struct {
	word  string
	color term.Color
	attr  term.Attr
}{
	{"panic", term.Indexed(9), term.AttrBold}, {"fatal", term.Indexed(9), term.AttrBold}, {"error", term.Indexed(9), term.AttrBold}, {"err", term.Indexed(9), term.AttrBold},
	{"warning", term.Indexed(11), 0}, {"warn", term.Indexed(11), 0},
	{"info", term.Indexed(10), 0},
	{"debug", term.Indexed(14), 0}, {"trace", term.Indexed(14), 0},
}

// levelRuns colours the first word for a level near the start of a line:
// "level=error", "ERROR", `"level":"warn"`.
func levelRuns(text string) []term.Run {
	head := lowerASCII(text[:min(len(text), 160)])
	from, to := -1, 0
	var style term.Run
	for _, l := range levelsOf {
		for i := 0; ; {
			j := strings.Index(head[i:], l.word)
			if j < 0 {
				break
			}
			a, b := i+j, i+j+len(l.word)
			if (a == 0 || !isWord(head[a-1])) && (b == len(head) || !isWord(head[b])) {
				if from < 0 || a < from {
					from, to, style = a, b, term.Run{Fg: l.color, Attr: l.attr}
				}
				break
			}
			i = b
		}
	}
	if from < 0 {
		return nil
	}
	style.Off = uint32(from)
	runs := []term.Run{style, {Off: uint32(to)}}
	if from > 0 {
		runs = append([]term.Run{{}}, runs...)
	}
	return runs
}

func isWord(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' }

func (v *View) rowsOf(i int) int {
	if !v.wrap {
		return 1
	}
	return len(v.decode(v.line(i)).starts)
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
		r.Line, r.Sub, r.from, r.to, r.shift = d, sub, d.starts[sub], d.end(sub), -d.starts[sub]
		if sub > 0 {
			r.shift += d.indent()
		} else if !v.wrap {
			r.from, r.shift = v.left, -v.left
		}
		r.to = min(r.to, v.cols-r.shift)
		r.Cells = append(r.Cells[:0], make([]term.Cell, v.cols)...)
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
	return Pos{r.Line.num, max(col-r.shift, 0)}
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
		from = Pos{Line: v.lastShown()}
		if v.isAt && v.at >= v.top && v.at <= from.Line {
			from.Line = v.at
		}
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
			l, _ := v.S.Line(n)
			if v.stamps && !l.Time.IsZero() {
				out.WriteString(l.Time.Format(stampLayout))
			}
			out.WriteString(l.Text)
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
	l, _ := v.S.Line(v.at)
	return l.Text
}

// LastText is the text of the last row in view that has any.
func (v *View) LastText() string {
	if v.Lines() == 0 {
		return ""
	}
	return v.decode(v.lastShown()).Text
}
