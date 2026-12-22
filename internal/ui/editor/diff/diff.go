// Package diff compares two versions of a text as data, for the editor's
// side-by-side review and conflict views: a line diff (Myers' O(ND)
// algorithm after trimming the common head and tail, so a 20 MB document
// with a few changes costs a pass over the lines), rows aligned for two
// columns, and intra-line spans for lines changed in place.
package diff

import (
	"strings"
	"unicode"
)

// Op is what happened to a line or a span.
type Op uint8

// Operations.
const (
	Equal Op = iota
	Delete
	Insert
)

// Edit is a run of lines: Equal lines A[A0:A1] == B[B0:B1]; Delete removes
// A[A0:A1]; Insert adds B[B0:B1].
type Edit struct {
	Op     Op
	A0, A1 int
	B0, B1 int
}

// MaxCost bounds the edit distance Myers explores (its trace is
// O(MaxCost²) memory); beyond it the middle is reported as one replaced
// block (correct, not minimal), so two unrelated large texts stay fast.
const MaxCost = 1000

// Lines diffs two line lists.
func Lines(a, b []string) []Edit {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out []Edit
	add := func(e Edit) {
		if e.A1 == e.A0 && e.B1 == e.B0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Op == e.Op {
			out[n-1].A1, out[n-1].B1 = e.A1, e.B1
			return
		}
		out = append(out, e)
	}
	add(Edit{Op: Equal, A0: 0, A1: pre, B0: 0, B1: pre})
	for _, e := range myers(a[pre:len(a)-suf], b[pre:len(b)-suf]) {
		e.A0, e.A1, e.B0, e.B1 = e.A0+pre, e.A1+pre, e.B0+pre, e.B1+pre
		add(e)
	}
	add(Edit{Op: Equal, A0: len(a) - suf, A1: len(a), B0: len(b) - suf, B1: len(b)})
	return out
}

// myers is the greedy forward algorithm with a trace for backtracking.
func myers[T comparable](a, b []T) []Edit {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	if n == 0 || m == 0 {
		return []Edit{{Op: Delete, A0: 0, A1: n, B0: 0, B1: 0}, {Op: Insert, A0: n, A1: n, B0: 0, B1: m}}
	}
	maxD := min(n+m, MaxCost)
	off := maxD + 1
	v := make([]int, 2*maxD+3)
	var trace [][]int
	found := -1
	for d := 0; d <= maxD && found < 0; d++ {
		trace = append(trace, append([]int(nil), v[off-d-1:off+d+2]...))
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = v[off+k+1]
			} else {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = x
			if x >= n && y >= m {
				found = d
				break
			}
		}
	}
	if found < 0 {
		// Too different: one replaced block.
		return []Edit{{Op: Delete, A0: 0, A1: n}, {Op: Insert, A0: n, A1: n, B0: 0, B1: m}}
	}
	// Backtrack from (n, m): trace[d] is v before step d, holding
	// diagonals -d-1..d+1.
	var rev []Edit
	x, y := n, m
	for d := found; d > 0; d-- {
		vd := trace[d]
		at := func(k int) int { return vd[k+d+1] }
		k := x - y
		down := k == -d || (k != d && at(k-1) < at(k+1))
		pk := k - 1
		if down {
			pk = k + 1
		}
		px := at(pk)
		py := px - pk
		midX := px + 1
		if down {
			midX = px
		}
		if steps := x - midX; steps > 0 {
			x, y = x-steps, y-steps
			rev = append(rev, Edit{Op: Equal, A0: x, A1: x + steps, B0: y, B1: y + steps})
		}
		if down {
			rev = append(rev, Edit{Op: Insert, A0: px, A1: px, B0: py, B1: py + 1})
		} else {
			rev = append(rev, Edit{Op: Delete, A0: px, A1: px + 1, B0: py, B1: py})
		}
		x, y = px, py
	}
	if x > 0 {
		rev = append(rev, Edit{Op: Equal, A0: 0, A1: x, B0: 0, B1: y})
	}
	// Reverse and merge single steps into runs.
	var out []Edit
	for i := len(rev) - 1; i >= 0; i-- {
		e := rev[i]
		if n := len(out); n > 0 && out[n-1].Op == e.Op && out[n-1].A1 == e.A0 && out[n-1].B1 == e.B0 {
			out[n-1].A1, out[n-1].B1 = e.A1, e.B1
			continue
		}
		out = append(out, e)
	}
	return out
}

// Span is a byte range within a line, marked as changed.
type Span struct{ From, To int }

// Kind of an aligned row.
type Kind uint8

// Row kinds.
const (
	Same Kind = iota
	Changed
	Removed
	Added
)

// Row is one line of a two-column view: Left indexes the old lines and
// Right the new ones (-1 for a blank filler). Changed rows carry the
// changed spans on each side.
type Row struct {
	Kind        Kind
	Left, Right int
	LeftSpans   []Span
	RightSpans  []Span
}

// Result is a computed comparison.
type Result struct {
	A, B  []string
	Edits []Edit
	Rows  []Row
	// Hunks are the indexes of rows that start a run of changes.
	Hunks []int
	// Added and Removed count lines.
	Added, Removed int
}

// Compare diffs two texts by line and aligns them for a side-by-side view:
// a removed block next to an added one pairs up line by line as Changed
// rows with intra-line spans; the rest is padded with blank rows.
func Compare(oldText, newText string) *Result {
	a, b := split(oldText), split(newText)
	r := &Result{A: a, B: b, Edits: Lines(a, b)}
	r.Rows = make([]Row, 0, max(len(a), len(b))+16)
	for i := 0; i < len(r.Edits); i++ {
		e := r.Edits[i]
		switch e.Op {
		case Equal:
			for j := 0; j < e.A1-e.A0; j++ {
				r.Rows = append(r.Rows, Row{Kind: Same, Left: e.A0 + j, Right: e.B0 + j})
			}
			continue
		case Delete:
			r.Hunks = append(r.Hunks, len(r.Rows))
			r.Removed += e.A1 - e.A0
			// A following insertion pairs with it.
			var ins Edit
			if i+1 < len(r.Edits) && r.Edits[i+1].Op == Insert {
				ins = r.Edits[i+1]
				i++
				r.Added += ins.B1 - ins.B0
			}
			nd, ni := e.A1-e.A0, ins.B1-ins.B0
			for j := 0; j < max(nd, ni); j++ {
				row := Row{Kind: Changed, Left: -1, Right: -1}
				switch {
				case j < nd && j < ni:
					row.Left, row.Right = e.A0+j, ins.B0+j
					row.LeftSpans, row.RightSpans = Inline(a[row.Left], b[row.Right])
				case j < nd:
					row.Kind, row.Left = Removed, e.A0+j
				default:
					row.Kind, row.Right = Added, ins.B0+j
				}
				r.Rows = append(r.Rows, row)
			}
		case Insert:
			r.Hunks = append(r.Hunks, len(r.Rows))
			r.Added += e.B1 - e.B0
			for j := e.B0; j < e.B1; j++ {
				r.Rows = append(r.Rows, Row{Kind: Added, Left: -1, Right: j})
			}
		}
	}
	return r
}

func split(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// Inline diffs two lines by words (runs of letters and digits, single
// other characters), returning the changed byte spans on each side.
func Inline(a, b string) (as, bs []Span) {
	ta, tb := tokens(a), tokens(b)
	sa, sb := strs(a, ta), strs(b, tb)
	for _, e := range myers(sa, sb) {
		switch e.Op {
		case Delete:
			as = appendSpan(as, Span{ta[e.A0], end(a, ta, e.A1)})
		case Insert:
			bs = appendSpan(bs, Span{tb[e.B0], end(b, tb, e.B1)})
		}
	}
	return as, bs
}

func appendSpan(s []Span, sp Span) []Span {
	// Join spans one character apart ("1.4" to "1.5" as "4", not "4"
	// and "." and nothing).
	if n := len(s); n > 0 && sp.From-s[n-1].To <= 1 {
		s[n-1].To = sp.To
		return s
	}
	return append(s, sp)
}

// tokens returns token start offsets.
func tokens(s string) []int {
	var out []int
	word := false
	for i, r := range s {
		w := unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
		if !(w && word) {
			out = append(out, i)
		}
		word = w
	}
	return out
}

func strs(s string, starts []int) []string {
	out := make([]string, len(starts))
	for i, st := range starts {
		out[i] = s[st:end(s, starts, i+1)]
	}
	return out
}

func end(s string, starts []int, i int) int {
	if i < len(starts) {
		return starts[i]
	}
	return len(s)
}
