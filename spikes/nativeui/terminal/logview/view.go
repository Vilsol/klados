package logview

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
)

// Query is a filter or search query.
type Query struct {
	Text          string
	CaseSensitive bool
	Regex         bool
}

func (q Query) matcher() (func(string) [][2]int, error) {
	if q.Text == "" {
		return nil, nil
	}
	if q.Regex {
		expr := q.Text
		if !q.CaseSensitive {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return nil, err
		}
		return func(s string) [][2]int {
			var out [][2]int
			for _, m := range re.FindAllStringIndex(s, -1) {
				if m[1] > m[0] {
					out = append(out, [2]int{m[0], m[1]})
				}
			}
			return out
		}, nil
	}
	needle := q.Text
	fold := !q.CaseSensitive
	if fold {
		needle = strings.ToLower(needle)
	}
	return func(s string) [][2]int {
		hay := s
		if fold {
			hay = lowerASCII(s)
		}
		var out [][2]int
		for i := 0; ; {
			j := strings.Index(hay[i:], needle)
			if j < 0 {
				return out
			}
			out = append(out, [2]int{i + j, i + j + len(needle)})
			i += j + len(needle)
		}
	}, nil
}

// lowerASCII lowercases ASCII letters only, keeping byte offsets.
func lowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if c := b[j]; c >= 'A' && c <= 'Z' {
					b[j] = c + 32
				}
			}
			return string(b)
		}
	}
	return s
}

// Match is a search hit: bytes [From, To) of line Line's text.
type Match struct {
	Line     int64
	From, To int
}

// scan is a filter or search run over the store: a goroutine scans an
// immutable snapshot, and lines appended later are scanned as they arrive.
type scan struct {
	mu      sync.Mutex
	q       Query
	gen     int
	lines   []int64 // filter: matching lines
	matches []Match // search: hits
	upTo    int64   // scanned up to this absolute line
	done    bool
	err     error
	took    time.Duration
}

// View is what a log widget shows: the store's lines, or the filtered
// ones; follow mode; wrapping; timestamps; the search and the selection.
type View struct {
	S *Store

	Wrap       bool
	Timestamps bool // show the split-off timestamps
	Levels     bool // colour level words (error, warn, info, debug) in uncoloured lines
	Follow     bool
	Cols       int // width in cells (set by the widget)

	// position: the top row is subrow topSub of visible line topIdx
	topIdx  int
	topSub  int
	ScrollX int // first column when not wrapping

	filter scan
	search scan
	cur    int // current match, -1 none

	page    int // rows the widget shows
	sel     selection
	decoded map[int64]*decLine
	decCols int
}

// NewView shows a store, following its end.
func NewView(s *Store) *View {
	return &View{S: s, Follow: true, Timestamps: true, Levels: true, cur: -1, decoded: map[int64]*decLine{}}
}

// --- filter ---

// SetFilter shows only lines that match q (an empty query shows all). The
// scan runs on a goroutine; done is called (from it) when it finishes, so
// a widget can redraw.
func (v *View) SetFilter(q Query, done func()) error {
	return v.start(&v.filter, q, done, true)
}

// SetSearch finds q in the shown lines.
func (v *View) SetSearch(q Query, done func()) error {
	v.cur = -1
	return v.start(&v.search, q, done, false)
}

func (v *View) start(sc *scan, q Query, done func(), filter bool) error {
	m, err := q.matcher()
	sc.mu.Lock()
	sc.gen++
	gen := sc.gen
	sc.q, sc.lines, sc.matches, sc.done, sc.err = q, nil, nil, m == nil, err
	first, _ := v.S.Range()
	sc.upTo = first
	sc.mu.Unlock()
	if err != nil || m == nil {
		return err
	}
	snap := v.S.snapshot(first)
	var restrict []int64
	if !filter {
		restrict = v.FilteredLines()
	}
	go func() {
		start := time.Now()
		var lines []int64
		var matches []Match
		check := func(k int) {
			text := snap.text(k)
			ms := m(text)
			if len(ms) == 0 {
				return
			}
			n := snap.base + int64(k)
			if filter {
				lines = append(lines, n)
				return
			}
			for _, x := range ms {
				matches = append(matches, Match{n, x[0], x[1]})
			}
		}
		if restrict != nil {
			for _, n := range restrict {
				if k := int(n - snap.base); k >= 0 && k < len(snap.lines) {
					check(k)
				}
			}
		} else {
			for k := range snap.lines {
				if k&0xffff == 0 && k > 0 {
					sc.mu.Lock()
					stale := sc.gen != gen
					sc.mu.Unlock()
					if stale {
						return
					}
				}
				check(k)
			}
		}
		sc.mu.Lock()
		if sc.gen == gen {
			sc.lines, sc.matches, sc.done = lines, matches, true
			sc.upTo = snap.base + int64(len(snap.lines))
			sc.took = time.Since(start)
		}
		sc.mu.Unlock()
		if done != nil {
			done()
		}
	}()
	return nil
}

// catchUp scans lines appended since a finished scan (follow mode with a
// filter or a search). Called by Sync.
func (v *View) catchUp(sc *scan, filter bool) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if !sc.done || sc.q.Text == "" || sc.err != nil {
		return
	}
	m, _ := sc.q.matcher()
	_, end := v.S.Range()
	for n := sc.upTo; n < end; n++ {
		l, ok := v.S.Line(n)
		if !ok {
			continue
		}
		ms := m(l.Text)
		if len(ms) == 0 {
			continue
		}
		if filter {
			sc.lines = append(sc.lines, n)
		} else if v.inFilter(n) {
			for _, x := range ms {
				sc.matches = append(sc.matches, Match{n, x[0], x[1]})
			}
		}
	}
	sc.upTo = end
}

// inFilter reports whether line n is shown (always, without a filter).
func (v *View) inFilter(n int64) bool {
	fl := v.FilteredLines()
	if fl == nil {
		return true
	}
	_, ok := slices.BinarySearch(fl, n)
	return ok
}

// FilteredLines returns the filter's lines, or nil when no filter is set.
func (v *View) FilteredLines() []int64 {
	v.filter.mu.Lock()
	defer v.filter.mu.Unlock()
	if v.filter.q.Text == "" || v.filter.err != nil {
		return nil
	}
	if v.filter.lines == nil {
		return []int64{}
	}
	return v.filter.lines
}

// FilterState reports the filter: active, finished, its error, how long
// the scan took.
func (v *View) FilterState() (active, done bool, err error, took time.Duration) {
	v.filter.mu.Lock()
	defer v.filter.mu.Unlock()
	return v.filter.q.Text != "", v.filter.done, v.filter.err, v.filter.took
}

// SearchState reports the search: the matches, whether finished, the
// current match index, its error and scan time.
func (v *View) SearchState() (matches []Match, done bool, cur int, err error, took time.Duration) {
	v.search.mu.Lock()
	defer v.search.mu.Unlock()
	return v.search.matches, v.search.done, v.cur, v.search.err, v.search.took
}

// Sync brings the view up to date with the store: scans new lines for the
// filter and the search, and in follow mode moves to the end. Call it once
// per frame before reading rows.
func (v *View) Sync() {
	v.catchUp(&v.filter, true)
	v.catchUp(&v.search, false)
	if v.Follow {
		v.toEnd()
	}
}

// --- visible lines ---

// VisibleLen is the number of lines shown (all, or the filtered ones).
func (v *View) VisibleLen() int {
	if fl := v.FilteredLines(); fl != nil {
		return len(fl)
	}
	first, end := v.S.Range()
	return int(end - first)
}

// visibleAt maps a visible index to an absolute line number.
func (v *View) visibleAt(k int) int64 {
	if fl := v.FilteredLines(); fl != nil {
		return fl[k]
	}
	first, _ := v.S.Range()
	return first + int64(k)
}

// visibleIndex maps an absolute line to its visible index (or the next).
func (v *View) visibleIndex(n int64) int {
	if fl := v.FilteredLines(); fl != nil {
		i, _ := slices.BinarySearch(fl, n)
		return i
	}
	first, _ := v.S.Range()
	return int(n - first)
}

// --- rows ---

type decLine struct {
	cells    []terminal.Cell
	clusters map[int]string
	starts   []int // row start cell indexes (wrapping)
	prefix   int   // cells of the timestamp prefix
	stamp    bool
	wrap     bool
	levels   bool
}

// tsPrefixCols is the width of a shown timestamp: "2006-01-02 15:04:05.000 ".
const tsPrefixCols = 24

var tsColor = terminal.Indexed(8)

func (v *View) decode(n int64) *decLine {
	if v.decCols != v.Cols || len(v.decoded) > 4096 {
		v.decoded = map[int64]*decLine{}
		v.decCols = v.Cols
	}
	if d, ok := v.decoded[n]; ok && d.stamp == v.Timestamps && d.wrap == v.Wrap && d.levels == v.Levels {
		return d
	}
	l, ok := v.S.Line(n)
	d := &decLine{clusters: map[int]string{}, stamp: v.Timestamps, wrap: v.Wrap, levels: v.Levels}
	if ok && l.Runs == nil && v.Levels {
		l.Runs = levelRuns(l.Text)
	}
	if ok {
		if v.Timestamps && !l.TS.IsZero() {
			for _, r := range l.TS.Format("2006-01-02 15:04:05.000 ") {
				d.cells = append(d.cells, terminal.Cell{R: r, Fg: tsColor})
			}
			d.prefix = len(d.cells)
		}
		sl := terminal.StyledLine{Text: l.Text, Runs: l.Runs}
		d.cells = sl.Cells(d.cells, nil)
		if !l.ASCII {
			// Clusters are indexed from the start of the text cells.
			clusters := map[int]string{}
			sl.Cells(nil, clusters)
			for k, s := range clusters {
				d.clusters[k+d.prefix] = s
			}
		}
	}
	d.starts = []int{0}
	if v.Wrap && v.Cols > d.prefix+4 {
		width := v.Cols
		x := 0
		for i := 0; i < len(d.cells); i++ {
			c := d.cells[i]
			if c.Attr&terminal.AttrWideCont != 0 {
				continue
			}
			w := c.Width()
			if x+w > width && x > 0 {
				d.starts = append(d.starts, i)
				// Continuation rows are indented under the text.
				x = d.prefix
				width = v.Cols
			}
			x += w
		}
	}
	v.decoded[n] = d
	return d
}

var levelColors = []struct {
	words []string
	color terminal.Color
	attr  terminal.Attr
}{
	{[]string{"panic", "fatal", "error", "err"}, terminal.Indexed(9), terminal.AttrBold},
	{[]string{"warning", "warn"}, terminal.Indexed(11), 0},
	{[]string{"info"}, terminal.Indexed(10), 0},
	{[]string{"debug", "trace"}, terminal.Indexed(14), 0},
}

// levelRuns colours the first level word in the first 160 bytes of a line
// (as today's panel's level highlighting does): "level=error", "ERROR",
// `"level":"warn"`.
func levelRuns(text string) []terminal.Run {
	head := text[:min(len(text), 160)]
	lower := lowerASCII(head)
	best, bestEnd := -1, 0
	var col terminal.Color
	var attr terminal.Attr
	for _, lc := range levelColors {
		for _, w := range lc.words {
			for i := 0; ; {
				j := strings.Index(lower[i:], w)
				if j < 0 {
					break
				}
				a, b := i+j, i+j+len(w)
				if (a == 0 || !isWordByte(lower[a-1])) && (b == len(lower) || !isWordByte(lower[b])) {
					if best < 0 || a < best {
						best, bestEnd, col, attr = a, b, lc.color, lc.attr
					}
					break
				}
				i = b
			}
		}
	}
	if best < 0 {
		return nil
	}
	runs := []terminal.Run{{Off: 0}}
	if best == 0 {
		runs = runs[:0]
	}
	runs = append(runs, terminal.Run{Off: uint32(best), Fg: col, Attr: attr}, terminal.Run{Off: uint32(bestEnd)})
	return runs
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'
}

// rowsOf is how many rows visible line k takes.
func (v *View) rowsOf(k int) int {
	if !v.Wrap {
		return 1
	}
	return len(v.decode(v.visibleAt(k)).starts)
}

// Row is one drawn row.
type Row struct {
	Line   int64 // absolute line number, -1 past the end
	Sub    int   // row within a wrapped line
	Start  int   // first cell of the line on this row
	Indent int   // blank cells before it (continuation rows)
	View   terminal.RowView
}

// Rows fills rows from the top of the view, Cols cells each.
func (v *View) Rows(dst []Row, n int) []Row {
	dst = dst[:0]
	vis := v.VisibleLen()
	k, sub := v.topIdx, v.topSub
	for len(dst) < n {
		if k >= vis {
			dst = append(dst, Row{Line: -1})
			continue
		}
		num := v.visibleAt(k)
		d := v.decode(num)
		if sub >= len(d.starts) {
			k, sub = k+1, 0
			continue
		}
		r := Row{Line: num, Sub: sub, Start: d.starts[sub]}
		e := len(d.cells)
		if sub+1 < len(d.starts) {
			e = d.starts[sub+1]
		}
		cells := make([]terminal.Cell, v.Cols)
		s := r.Start
		off := 0
		if sub > 0 {
			r.Indent = d.prefix
			off = d.prefix
		} else if !v.Wrap {
			s += v.ScrollX
		}
		for i := s; i < e && off+i-s < v.Cols; i++ {
			cells[off+i-s] = d.cells[i]
		}
		r.View = terminal.RowView{Cells: cells}
		if len(d.clusters) > 0 {
			r.View.Clusters = map[int]string{}
			for x, cl := range d.clusters {
				if x >= s && x < e && off+x-s < v.Cols {
					r.View.Clusters[off+x-s] = cl
				}
			}
		}
		dst = append(dst, r)
		sub++
	}
	return dst
}

// --- scrolling ---

// ScrollRows moves the view by n rows (negative: up); scrolling up leaves
// follow mode, reaching the end returns to it.
func (v *View) ScrollRows(n int, pageRows int) {
	if n < 0 {
		v.Follow = false
		for ; n < 0; n++ {
			if v.topSub > 0 {
				v.topSub--
			} else if v.topIdx > 0 {
				v.topIdx--
				v.topSub = v.rowsOf(v.topIdx) - 1
			} else {
				break
			}
		}
		return
	}
	vis := v.VisibleLen()
	for ; n > 0; n-- {
		if v.topSub+1 < v.rowsOf(min(v.topIdx, max(vis-1, 0))) {
			v.topSub++
		} else if v.topIdx+1 < vis {
			v.topIdx++
			v.topSub = 0
		} else {
			break
		}
	}
	if v.atEnd(pageRows) {
		v.Follow = true
		v.toEnd()
	}
}

// atEnd reports that the last line's last row is visible.
func (v *View) atEnd(pageRows int) bool {
	vis := v.VisibleLen()
	if vis == 0 {
		return true
	}
	rows := 0
	for k := v.topIdx; k < vis; k++ {
		rows += v.rowsOf(k)
		if k == v.topIdx {
			rows -= v.topSub
		}
		if rows > pageRows {
			return false
		}
	}
	return true
}

// toEnd shows the last page.
func (v *View) toEnd() {
	vis := v.VisibleLen()
	page := max(v.page, 1)
	k, rows := vis, 0
	for k > 0 && rows < page {
		k--
		rows += v.rowsOf(k)
	}
	v.topIdx = k
	v.topSub = max(rows-page, 0)
}

// SetPage tells the view how many rows it shows.
func (v *View) SetPage(rows int) { v.page = rows }

// ScrollToLine puts absolute line n near the top third and leaves follow.
func (v *View) ScrollToLine(n int64) {
	v.Follow = false
	v.topIdx = max(v.visibleIndex(n)-max(v.page/3, 0), 0)
	v.topSub = 0
}

// ScrollFraction jumps to a fraction of the visible lines (scrollbar).
func (v *View) ScrollFraction(f float64) {
	vis := v.VisibleLen()
	v.Follow = false
	v.topIdx = int(f * float64(vis))
	v.topIdx = min(max(v.topIdx, 0), max(vis-1, 0))
	v.topSub = 0
	if v.atEnd(v.page) {
		v.Follow = true
		v.toEnd()
	}
}

// Position is the top line's visible index and the number of visible
// lines (for a scrollbar).
func (v *View) Position() (top, total int) { return v.topIdx, v.VisibleLen() }

// --- search navigation ---

// SearchStep moves to the next (dir > 0) or previous match and scrolls it
// into view.
func (v *View) SearchStep(dir int) (Match, bool) {
	v.search.mu.Lock()
	ms := v.search.matches
	v.search.mu.Unlock()
	if len(ms) == 0 {
		return Match{}, false
	}
	if v.cur < 0 || v.cur >= len(ms) {
		top := v.visibleAt(min(v.topIdx, max(v.VisibleLen()-1, 0)))
		i, _ := slices.BinarySearchFunc(ms, top, func(m Match, n int64) int { return int(m.Line - n) })
		v.cur = i
		if dir < 0 {
			v.cur = i - 1
		}
	} else {
		v.cur += dir
	}
	v.cur = (v.cur%len(ms) + len(ms)) % len(ms)
	m := ms[v.cur]
	v.ScrollToLine(m.Line)
	return m, true
}

// MatchCells returns the cell spans of search matches on a row, and which
// is current.
func (v *View) MatchCells(r Row) [][3]int {
	if r.Line < 0 {
		return nil
	}
	v.search.mu.Lock()
	ms := v.search.matches
	v.search.mu.Unlock()
	i, _ := slices.BinarySearchFunc(ms, r.Line, func(m Match, n int64) int { return int(m.Line - n) })
	if i >= len(ms) || ms[i].Line != r.Line {
		return nil
	}
	l, ok := v.S.Line(r.Line)
	if !ok {
		return nil
	}
	d := v.decode(r.Line)
	var out [][3]int
	for ; i < len(ms) && ms[i].Line == r.Line; i++ {
		a, b := byteToCell(l.Text, ms[i].From)+d.prefix, byteToCell(l.Text, ms[i].To)+d.prefix
		// Onto this row.
		e := len(d.cells)
		if r.Sub+1 < len(d.starts) {
			e = d.starts[r.Sub+1]
		}
		a, b = max(a, r.Start), min(b, e)
		if b <= a {
			continue
		}
		shift := r.Indent - r.Start
		if !v.Wrap && r.Sub == 0 {
			shift = -r.Start - v.ScrollX
		}
		cur := 0
		if i == v.cur {
			cur = 1
		}
		out = append(out, [3]int{a + shift, b + shift, cur})
	}
	return out
}

// byteToCell counts the cells before byte offset off of a text.
func byteToCell(text string, off int) int {
	sl := terminal.StyledLine{Text: text[:off]}
	return len(sl.Cells(nil, nil))
}
