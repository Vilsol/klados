package editor

import (
	"strings"

	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

// YAML editing helpers: auto-indent on Enter, Tab and Shift+Tab over the
// lines a selection touches (as the current editor's indentMore and
// indentLess do), and line comments.

// newlineIndent is the indentation for a line opened after before (the
// current line's text up to the caret).
func (d *Doc) newlineIndent(before string) string {
	ind := before[:text.Indent(before)]
	rest := strings.TrimRight(before[len(ind):], " \t")
	// Inside a sequence item, continue at the item's content column.
	if strings.HasPrefix(rest, "- ") || rest == "-" {
		ind += "  "
		rest = strings.TrimSpace(rest[1:])
	}
	if c := stripComment(rest); strings.HasSuffix(c, ":") || isBlockScalarHeader(c) {
		ind += d.IndentUnit
	}
	return ind
}

// stripComment drops a trailing " # comment" outside quotes.
func stripComment(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return strings.TrimRight(s[:i], " \t")
		}
	}
	return s
}

// isBlockScalarHeader: "key: |", "key: >-", "- |2".
func isBlockScalarHeader(s string) bool {
	i := strings.LastIndexAny(s, "|>")
	if i < 0 || (i > 0 && s[i-1] != ' ') {
		return false
	}
	for _, c := range s[i+1:] {
		if !strings.ContainsRune("+-0123456789", c) {
			return false
		}
	}
	return true
}

// Newline replaces each selection with a newline and the indentation the
// YAML structure suggests: the current line's, one level more after
// "key:" or a block scalar header, and the item's content column inside a
// "- " item. Trailing blanks before the caret are dropped.
func (d *Doc) Newline() {
	edits := make([]edit, len(d.sels))
	for i, s := range d.sels {
		_, start, ln := d.lineAt(s.From())
		before := ln[:s.From()-start]
		from := start + len(strings.TrimRight(before, " \t"))
		if strings.TrimSpace(before) == "" {
			from = s.From() // a blank line keeps its indentation
		}
		ins := "\n" + d.newlineIndent(before)
		edits[i] = edit{from: from, to: s.To(), text: ins, anchor: len(ins), head: len(ins), keepGoal: -1}
	}
	d.transact(edits, "newline")
}

// selectedLines returns the first and last line each selection touches,
// once each (a selection ending at column 0 does not take that line).
func (d *Doc) selectedLines() [][2]int {
	var out [][2]int
	for _, s := range d.sels {
		a := d.text.LineOf(s.From())
		b := d.text.LineOf(s.To())
		if b > a && s.To() == d.text.LineStart(b) {
			b--
		}
		if len(out) > 0 && out[len(out)-1][1] >= a {
			out[len(out)-1][1] = max(out[len(out)-1][1], b)
			continue
		}
		out = append(out, [2]int{a, b})
	}
	return out
}

// lineEdit changes whole lines and keeps every selection on its text.
func (d *Doc) lineEdit(kind string, fn func(line int, s string) (from, to int, ins string, ok bool)) {
	type rep struct {
		from, to int
		ins      string
	}
	var reps []rep
	for _, r := range d.selectedLines() {
		for l := r[0]; l <= r[1]; l++ {
			if from, to, ins, ok := fn(l, d.text.Line(l)); ok {
				start := d.text.LineStart(l)
				reps = append(reps, rep{start + from, start + to, ins})
			}
		}
	}
	if len(reps) == 0 {
		return
	}
	// Map each selection end through the replacements.
	mapPos := func(p int) int {
		delta := 0
		for _, r := range reps {
			switch {
			case p >= r.to:
				delta += len(r.ins) - (r.to - r.from)
			case p > r.from:
				return r.from + delta + len(r.ins)
			}
		}
		return p + delta
	}
	sels := make([]Selection, len(d.sels))
	for i, s := range d.sels {
		sels[i] = Selection{Anchor: mapPos(s.Anchor), Head: mapPos(s.Head), Goal: -1}
	}
	old, before := d.text, d.sels
	r := old
	for i := len(reps) - 1; i >= 0; i-- {
		r = r.Replace(reps[i].from, reps[i].to, reps[i].ins)
	}
	last := reps[len(reps)-1]
	delta := r.Len() - old.Len()
	c := Change{From: reps[0].from, OldTo: last.to, NewTo: last.to + delta}
	d.text = r
	d.sels, d.primary = normalize(sels, d.primary)
	d.hist.record(step{before: old, after: r, selsBefore: before, selsAfter: d.sels, change: c, kind: kind, at: d.Now()})
	d.bump(true)
	d.notify(old, c)
}

// Indent adds one indent unit to every line the selections touch (Tab).
func (d *Doc) Indent() {
	d.lineEdit("indent", func(int, string) (int, int, string, bool) {
		return 0, 0, d.IndentUnit, true
	})
}

// Dedent removes up to one indent unit from each line (Shift+Tab).
func (d *Doc) Dedent() {
	unit := len(d.IndentUnit)
	d.lineEdit("dedent", func(_ int, s string) (int, int, string, bool) {
		n := 0
		for n < unit && n < len(s) && s[n] == ' ' {
			n++
		}
		if n == 0 && len(s) > 0 && s[0] == '\t' {
			n = 1
		}
		return 0, n, "", n > 0
	})
}

// ToggleComment comments the touched lines out with "# " at their common
// indentation, or uncomments them when every non-blank one is a comment.
func (d *Doc) ToggleComment() {
	allComments, minInd := true, -1
	for _, r := range d.selectedLines() {
		for l := r[0]; l <= r[1]; l++ {
			s := d.text.Line(l)
			ind := text.Indent(s)
			if ind == len(s) {
				continue
			}
			if !strings.HasPrefix(s[ind:], "#") {
				allComments = false
			}
			if minInd < 0 || ind < minInd {
				minInd = ind
			}
		}
	}
	if minInd < 0 {
		return
	}
	d.lineEdit("comment", func(_ int, s string) (int, int, string, bool) {
		ind := text.Indent(s)
		if ind == len(s) {
			return 0, 0, "", false
		}
		if allComments {
			n := 1
			if strings.HasPrefix(s[ind:], "# ") {
				n = 2
			}
			return ind, ind + n, "", true
		}
		return minInd, minInd, "# ", true
	})
}

// MoveLines moves the lines the selections touch one line up (dir < 0) or
// down (Alt+Up, Alt+Down), selections with them.
func (d *Doc) MoveLines(dir int) {
	ranges := d.selectedLines()
	a, b := ranges[0][0], ranges[len(ranges)-1][1]
	r := d.text
	if (dir < 0 && a == 0) || (dir > 0 && b >= r.Lines()-1) {
		return
	}
	block := r.Slice(r.LineStart(a), r.LineEnd(b))
	var from, to int
	var repl string
	var shift int
	if dir < 0 {
		prev := r.Line(a - 1)
		from, to = r.LineStart(a-1), r.LineEnd(b)
		repl = block + "\n" + prev
		shift = -(len(prev) + 1)
	} else {
		next := r.Line(b + 1)
		from, to = r.LineStart(a), r.LineEnd(b+1)
		repl = next + "\n" + block
		shift = len(next) + 1
	}
	sels := make([]Selection, len(d.sels))
	for i, s := range d.sels {
		sels[i] = Selection{Anchor: s.Anchor + shift, Head: s.Head + shift, Goal: s.Goal}
	}
	old, before := d.text, d.sels
	d.text = r.Replace(from, to, repl)
	d.sels, d.primary = normalize(sels, d.primary)
	c := Change{From: from, OldTo: to, NewTo: from + len(repl)}
	d.hist.record(step{before: old, after: d.text, selsBefore: before, selsAfter: d.sels, change: c, kind: "move-line", at: d.Now()})
	d.bump(true)
	d.notify(old, c)
}
