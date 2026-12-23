package logview

import (
	"maps"
	"math"
	"slices"

	"github.com/Vilsol/klados/internal/ui/term"
)

// View is what is shown of a Store: all lines or only those that a search
// found, wrapped or not, from a row on that follows the end or stays where the
// user went.
type View struct {
	S *Store

	post    func(func())
	changed func()

	cols, page   int // the room, in cells and rows
	wrap, stamps bool
	// plain: neither formats nor levels are looked for, and no line opens.
	plain bool
	// origins are what the From of lines stands for, from 1 on.
	origins []Origin
	opened  map[int64]bool

	follow bool
	top    int64 // the line of the first row
	sub    int   // which of its rows that is
	left   int   // the first column, when lines are not wrapped
	unseen int64 // the lines from it on were not shown yet

	shown  rest
	search scan
	only   bool  // show only what the search found
	at     int64 // the line the search is at
	isAt   bool
	// steps were asked for before the lines were known: forward, less back.
	steps int

	sel     selection
	decoded map[int64]*decoded
	cells   int // in decoded
	rows    []Row
	// changes counts what makes the rows others than they were, but for new
	// lines and scrolling.
	changes uint64
}

// NewView shows the end of a store. post runs a function on the goroutine that
// both belong to; changed runs there when a search has found its lines.
func NewView(s *Store, post func(func()), changed func()) *View {
	return &View{S: s, post: post, changed: changed, follow: true, cols: 80, page: 24}
}

// Origin is where lines come from: what stands before them, in which colour.
type Origin struct {
	Label string
	Color term.Color
}

// AddOrigin is a new Line.From.
func (v *View) AddOrigin(o Origin) int {
	v.origins = append(v.origins, o)
	return len(v.origins)
}

// SetOrigin changes one, for the lines that are there too.
func (v *View) SetOrigin(from int, o Origin) {
	if v.origins[from-1] != o {
		v.origins[from-1], v.decoded = o, nil
		v.changes++
	}
}

func (v *View) origin(from int) Origin {
	if from == 0 {
		return Origin{}
	}
	return v.origins[from-1]
}

// Hide shows no lines of these.
func (v *View) Hide(from map[int]bool) {
	if maps.Equal(from, v.shown.hidden) {
		return
	}
	v.shown = rest{hidden: maps.Clone(from), upTo: math.MinInt64, older: v.S.older}
	v.Search(v.search.q)
	v.Sync()
}

// Merge puts lines among those that are there, as Store.Merge does, and returns
// how many had room. What the user looks at stays where it is.
func (v *View) Merge(lines []Line) int {
	room, at, to := v.S.Merge(lines)
	v.shown.move(at)
	v.search.move(at)
	if len(to) > 0 {
		for n := range v.decoded {
			if n >= at {
				delete(v.decoded, n)
			}
		}
		moved := func(n int64) int64 {
			if i := n - at; i >= 0 && i < int64(len(to)) {
				return to[i]
			}
			return n
		}
		for _, n := range []*int64{&v.top, &v.at, &v.unseen, &v.sel.a.Line, &v.sel.b.Line} {
			*n = moved(*n)
		}
		opened := make(map[int64]bool, len(v.opened))
		for n := range v.opened {
			opened[moved(n)] = true
		}
		v.opened = opened
		v.changes++
	}
	v.Sync()
	return room
}

// SetSize is the room there is, in cells.
func (v *View) SetSize(cols, rows int) {
	v.keepPlace(func() { v.cols, v.page = max(cols, 1), max(rows, 1) })
}

// keepPlace has what is at the top there again after rows are cut anew.
func (v *View) keepPlace(change func()) {
	if v.follow || v.Lines() == 0 {
		change()
		v.Sync()
		return
	}
	d := v.decode(v.top)
	at := d.starts[min(v.sub, len(d.starts)-1)] - d.prefix
	change()
	d = v.decode(v.top)
	i, on := slices.BinarySearch(d.starts, max(at, 0)+d.prefix)
	if v.sub = i; !on {
		v.sub--
	}
	v.Sync()
}

// Wrap says whether long lines go on in the next row.
func (v *View) Wrap() bool { return v.wrap }

func (v *View) SetWrap(on bool) {
	v.wrap, v.left, v.sub = on, 0, 0
	v.changes++
}

// Timestamps says whether each line begins with its time.
func (v *View) Timestamps() bool { return v.stamps }

// SetTimestamps shows the times or not. What is selected stays selected.
func (v *View) SetTimestamps(on bool) {
	if on == v.stamps {
		return
	}
	v.keepPlace(func() { v.stamps = on })
	by := stampCols
	if !on {
		by = -by
	}
	for _, p := range []*Pos{&v.sel.a, &v.sel.b} {
		if l, ok := v.S.Line(p.Line); ok && !l.Time.IsZero() && !v.sel.lines {
			p.Cell = max(p.Cell+by, 0)
		}
	}
	v.changes++
}

// Formats says whether lines have the colours of their format and level, if none
// of their own, and those that are JSON can be opened.
func (v *View) Formats() bool { return !v.plain }

func (v *View) SetFormats(on bool) {
	v.keepPlace(func() { v.plain = !on })
	v.changes++
}

// Search looks for q, whose lines are there when changed runs. They are marked,
// and with SetOnly the only ones shown.
func (v *View) Search(q Query) {
	v.search.ask(v.S, q, v.shown.hidden, v.post, v.found)
	v.isAt, v.steps = false, 0
	v.changes++
}

func (v *View) found() {
	v.changes++
	for n := v.steps; n != 0; n -= max(min(n, 1), -1) {
		v.Step(n < 0)
	}
	v.steps = 0
	v.changed()
}

// Query is what is looked for, and Err what is wrong with it.
func (v *View) Query() Query { return v.search.q }
func (v *View) Err() error   { return v.search.err }

// Found is how many lines the query is in, and which of them, from 1, the
// search is at: 0 for none. Busy means that it is still being looked for.
func (v *View) Found() (at, lines int, busy bool) {
	if v.isAt {
		if i, ok := slices.BinarySearch(v.search.lines, v.at); ok {
			at = i + 1
		}
	}
	return at, len(v.search.lines), v.search.busy
}

// Only says whether only lines with the query are shown, while there is one.
func (v *View) Only() bool { return v.only }

func (v *View) SetOnly(on bool) {
	v.only = on
	v.changes++
}

// Step goes to the next line that the search found, or the one before, and
// after the last one to the first. While they are being looked for it waits.
func (v *View) Step(back bool) {
	if v.search.busy {
		if v.steps++; back {
			v.steps -= 2
		}
		return
	}
	lines := v.search.lines
	if len(lines) == 0 {
		return
	}
	from := v.at
	if !v.isAt {
		from = v.top
		if back {
			_, from = v.S.Range()
		}
	}
	i, on := slices.BinarySearch(lines, from)
	switch {
	case back:
		i--
	case on && v.isAt:
		i++
	}
	v.at, v.isAt = lines[(i+len(lines))%len(lines)], true
	v.Reveal(v.at)
	v.changes++
}

// Sync takes in what became of the store: call it before reading rows, and
// after anything that changes the store or the view.
func (v *View) Sync() {
	maps.DeleteFunc(v.opened, func(n int64, _ bool) bool { return n < v.S.base })
	v.shown.catchUp(v.S)
	v.search.catchUp(v.S, v.post, v.found)
	n := v.Lines()
	if v.follow {
		v.toEnd()
	} else if i := min(v.index(v.top), max(n-1, 0)); n > 0 && v.line(i) != v.top {
		v.top, v.sub = v.line(i), 0 // it was dropped, or is not shown any more
	}
	if last := v.lastShown(); last >= v.unseen {
		v.unseen = last + 1
	}
}

// filtered are the lines shown, nil for all.
func (v *View) filtered() ([]int64, bool) {
	if v.only && v.search.known {
		return v.search.lines, true
	}
	return v.shown.lines, len(v.shown.hidden) > 0
}

// Lines is how many there are to see.
func (v *View) Lines() int {
	if lines, ok := v.filtered(); ok {
		return len(lines)
	}
	return v.S.Len()
}

// line is the number of the i-th line there is to see, and index the place of a
// line, or of the next one that is there.
func (v *View) line(i int) int64 {
	if lines, ok := v.filtered(); ok {
		return lines[i]
	}
	return v.S.base + int64(i)
}

func (v *View) index(n int64) int {
	if lines, ok := v.filtered(); ok {
		i, _ := slices.BinarySearch(lines, n)
		return i
	}
	return min(max(int(n-v.S.base), 0), v.S.Len())
}

// Follow says whether new lines push the old ones up. It ends when the user
// scrolls away, and is back at the end.
func (v *View) Follow() bool { return v.follow }

// New is how many lines came that were not in view yet.
func (v *View) New() int {
	if v.follow {
		return 0
	}
	return v.Lines() - v.index(v.unseen)
}

// ToEnd goes to the end, and follows it.
func (v *View) ToEnd() {
	v.follow = true
	v.Sync()
}

// ToStart goes to the first line.
func (v *View) ToStart() { v.ScrollTo(0) }

// AtStart says whether the first row is in view.
func (v *View) AtStart() bool { return v.sub == 0 && v.index(v.top) == 0 }

func (v *View) toEnd() {
	n := v.Lines()
	i, rows := n, 0
	for i > 0 && rows < v.page {
		i--
		rows += v.rowsOf(i)
	}
	if n > 0 {
		v.top, v.sub = v.line(i), max(rows-v.page, 0)
	}
}

// atEnd reports whether the last row is in view.
func (v *View) atEnd() bool {
	rows := -v.sub
	for i := v.index(v.top); i < v.Lines(); i++ {
		if rows += v.rowsOf(i); rows > v.page {
			return false
		}
	}
	return true
}

// lastShown is the last line in view.
func (v *View) lastShown() int64 {
	i, n := v.index(v.top), v.Lines()
	if n == 0 {
		return v.S.base - 1
	}
	rows := v.rowsOf(i) - v.sub
	for i+1 < n && rows < v.page {
		i++
		rows += v.rowsOf(i)
	}
	return v.line(i)
}

// ScrollRows goes n rows down, or up. At the end it follows again.
func (v *View) ScrollRows(n int) {
	lines := v.Lines()
	if lines == 0 || (v.follow && n > 0) {
		return
	}
	i, sub := v.index(v.top), v.sub
	for ; n < 0 && (i > 0 || sub > 0); n++ {
		if sub--; sub < 0 {
			i--
			sub = v.rowsOf(i) - 1
		}
	}
	for ; n > 0 && (i < lines-1 || sub < v.rowsOf(i)-1); n-- {
		if sub++; sub >= v.rowsOf(i) {
			i, sub = i+1, 0
		}
	}
	v.goTo(i, sub)
}

// ScrollTo shows the i-th line at the top, or as near as there is.
func (v *View) ScrollTo(i int) {
	if n := v.Lines(); n > 0 {
		v.goTo(min(max(i, 0), n-1), 0)
	}
}

func (v *View) goTo(i, sub int) {
	v.top, v.sub = v.line(i), sub
	v.follow = v.atEnd()
	v.Sync()
}

// Reveal shows a line, in the upper part if it was not in view.
func (v *View) Reveal(n int64) {
	if i := v.index(n); n < v.top || n >= v.lastShown() || (n == v.top && v.sub > 0) {
		v.ScrollTo(i - v.page/3)
	}
}

// Left is the first column in view, and ScrollLeft moves it, when lines are not
// wrapped.
func (v *View) Left() int { return v.left }

func (v *View) ScrollLeft(left int) {
	if v.wrap {
		return
	}
	v.left = max(min(left, v.Width()-v.cols), 0)
	v.changes++
}

// Width is that of the longest line in view, in cells.
func (v *View) Width() int {
	width := v.cols
	for _, r := range v.Rows() {
		if r.Line != nil {
			width = max(width, r.Line.end(r.Sub)-r.Line.starts[r.Sub]+r.Line.shift(r.Sub))
		}
	}
	return max(width, v.left+v.cols)
}

// Place is where the view is, for a scroll bar: how many lines are in view, of
// how many, and which one is the first.
func (v *View) Place() (page, lines, first int) { return v.page, v.Lines(), v.index(v.top) }

// Drawn is all that the rows depend on: while it is the same, so are they.
type Drawn struct {
	changes             uint64
	top                 int64
	sub, left, shown    int
	cols, page          int
	stamps, wrap, plain bool
}

// Drawn is that of now.
func (v *View) Drawn() Drawn {
	return Drawn{
		changes: v.changes, top: v.top, sub: v.sub, left: v.left, shown: min(v.Lines()-v.index(v.top), v.page),
		cols: v.cols, page: v.page, stamps: v.stamps, wrap: v.wrap, plain: v.plain,
	}
}
