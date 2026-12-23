package yamledit

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor/diff"
)

// Merge puts an edit on top of a newer version of what it was made from: base
// with the changes that lead to newer and those that lead to mine. Where both
// changed the same lines, mine stays as it was typed, and clashes counts these
// places.
func Merge(base, newer, mine string) (merged string, clashes int) {
	lines := strings.Split(base, "\n")
	theirs, ours := hunks(lines, newer), hunks(lines, mine)
	var out []string
	at := 0
	for len(theirs)+len(ours) > 0 {
		// What touches the first of them, and what touches that.
		from, to := first(theirs, ours)
		var a, b []hunk
		for grown := true; grown; {
			grown = false
			for _, side := range []struct{ from, to *[]hunk }{{&theirs, &a}, {&ours, &b}} {
				for len(*side.from) > 0 && (*side.from)[0].touches(from, to) {
					h := (*side.from)[0]
					*side.from, *side.to = (*side.from)[1:], append(*side.to, h)
					to, grown = max(to, h.to), true
				}
			}
		}
		out = append(out, lines[at:from]...)
		at = to
		x, y := apply(lines, from, to, a), apply(lines, from, to, b)
		switch {
		case len(b) == 0:
			out = append(out, x...)
			continue
		case len(a) > 0 && !slices.Equal(x, y):
			clashes++
		}
		out = append(out, y...)
	}
	return strings.Join(append(out, lines[at:]...), "\n"), clashes
}

// hunk replaces the lines from up to to of a text.
type hunk struct {
	from, to int
	lines    []string
}

// touches reports whether h changes one of the lines from up to to, or puts
// lines where others are put.
func (h hunk) touches(from, to int) bool {
	return h.from < to && from < h.to || h.from == from && h.to == to
}

func first(a, b []hunk) (from, to int) {
	if len(b) == 0 || len(a) > 0 && (a[0].from < b[0].from || a[0].from == b[0].from && a[0].to < b[0].to) {
		return a[0].from, a[0].to
	}
	return b[0].from, b[0].to
}

func hunks(base []string, now string) []hunk {
	lines := strings.Split(now, "\n")
	var out []hunk
	for _, e := range diff.Lines(base, lines) {
		if e.Op == diff.Equal {
			continue
		}
		if n := len(out); n > 0 && out[n-1].to == e.A0 {
			out[n-1].to = e.A1
			out[n-1].lines = append(out[n-1].lines, lines[e.B0:e.B1]...)
			continue
		}
		out = append(out, hunk{e.A0, e.A1, slices.Clone(lines[e.B0:e.B1])})
	}
	return out
}

// apply is the lines from up to to with the changes in them.
func apply(lines []string, from, to int, changes []hunk) []string {
	var out []string
	for _, h := range changes {
		out = append(append(out, lines[from:h.from]...), h.lines...)
		from = h.to
	}
	return append(out, lines[from:to]...)
}

// Line is a line of a comparison: one that both versions have, one that only
// the old or the new one has, or, with neither number, a gap.
type Line struct {
	// Old and New are its numbers, from 1, in the versions that have it.
	Old, New int
	Text     string
	// Same is how many lines that both have are left out at a gap.
	Same int
}

// around is how many lines that are the same show beside one that is not.
const around = 3

// Compare lists what changed from old to now, with some lines around it, or if
// whole with all lines. It is nil if nothing did.
func Compare(old, now string, whole bool) []Line {
	a, b := linesOf(old), linesOf(now)
	edits := diff.Lines(a, b)
	if len(edits) == 1 && edits[0].Op == diff.Equal {
		return nil
	}
	var out []Line
	for i, e := range edits {
		switch e.Op {
		case diff.Delete:
			for n := e.A0; n < e.A1; n++ {
				out = append(out, Line{Old: n + 1, Text: a[n]})
			}
		case diff.Insert:
			for n := e.B0; n < e.B1; n++ {
				out = append(out, Line{New: n + 1, Text: b[n]})
			}
		case diff.Equal:
			head, tail := around, around
			if i == 0 {
				head = 0
			}
			if i == len(edits)-1 {
				tail = 0
			}
			size := e.A1 - e.A0
			for n := range size {
				if whole || n < head || n >= size-tail || size <= head+tail+1 {
					out = append(out, Line{Old: e.A0 + n + 1, New: e.B0 + n + 1, Text: a[e.A0+n]})
				} else if n == head {
					out = append(out, Line{Same: size - head - tail})
				}
			}
		}
	}
	return out
}

// Whole has all lines of an object, as one that is compared with nothing.
func Whole(obj map[string]any) ([]Line, error) {
	text, err := Encode(obj)
	var out []Line
	for i, line := range linesOf(text) {
		out = append(out, Line{Old: i + 1, New: i + 1, Text: line})
	}
	return out, err
}

func linesOf(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// Sign is '+' for a line that only the new version has, '-' for one that only the
// old one has, ' ' for one that both have, and 0 for a gap.
func (l Line) Sign() byte {
	switch {
	case l.Old != 0 && l.New != 0:
		return ' '
	case l.New != 0:
		return '+'
	case l.Old != 0:
		return '-'
	}
	return 0
}

// Unified writes a comparison as diff -u does, for other programs to read.
func Unified(lines []Line) string {
	var out strings.Builder
	for len(lines) > 0 {
		if lines[0].Sign() == 0 {
			lines = lines[1:]
			continue
		}
		size := slices.IndexFunc(lines, func(l Line) bool { return l.Sign() == 0 })
		if size < 0 {
			size = len(lines)
		}
		var from, count [2]int
		var body strings.Builder
		for _, l := range lines[:size] {
			for side, n := range [2]int{l.Old, l.New} {
				if n != 0 {
					count[side]++
				}
				if from[side] == 0 {
					from[side] = n
				}
			}
			fmt.Fprintf(&body, "%c%s\n", l.Sign(), l.Text)
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n%s", from[0], count[0], from[1], count[1], body.String())
		lines = lines[size:]
	}
	return out.String()
}

// Fields names what changed from old to now, two levels deep: "spec.replicas".
// What every write changes in metadata does not count.
func Fields(old, now string) []string {
	a, b := strings.Split(old, "\n"), strings.Split(now, "\n")
	var out []string
	add := func(lines []string, from, to int) {
		for n := from; n < to; n++ {
			if f := fieldOf(lines, n); f != "" && !slices.Contains(out, f) && !everyWrite[f] {
				out = append(out, f)
			}
		}
	}
	for _, e := range diff.Lines(a, b) {
		if e.Op != diff.Equal {
			add(a, e.A0, e.A1)
			add(b, e.B0, e.B1)
		}
	}
	return slices.DeleteFunc(out, func(f string) bool {
		top, _, nested := strings.Cut(f, ".")
		return nested && slices.Contains(out, top)
	})
}

var everyWrite = map[string]bool{"metadata.resourceVersion": true, "metadata.generation": true, "metadata.managedFields": true}

// fieldOf is the field that a line of a text as klados writes it is in.
func fieldOf(lines []string, n int) string {
	inner := ""
	for ; n >= 0; n-- {
		switch s := lines[n]; {
		case s == "" || s[0] == '-' || s[0] == '#':
		case s[0] != ' ':
			if inner != "" {
				return key(s) + "." + inner
			}
			return key(s)
		case inner == "" && len(s) > 2 && s[1] == ' ' && s[2] != ' ' && s[2] != '-':
			inner = key(s[2:])
		}
	}
	return ""
}

func key(s string) string {
	k, _, _ := strings.Cut(s, ": ")
	return strings.Trim(strings.TrimSuffix(k, ":"), `"'`)
}
