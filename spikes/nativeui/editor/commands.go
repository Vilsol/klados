package editor

import (
	"strings"
	"unicode/utf8"

	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

// Motion is a cursor movement.
type Motion int

// The motions keyboard navigation uses.
const (
	Left Motion = iota
	Right
	WordLeft
	WordRight
	Up
	Down
	LineStart // smart: first non-blank, then column 0
	LineEnd
	DocStart
	DocEnd
	PageUp
	PageDown
)

// lineAt returns the line containing off, its start and its text.
func (d *Doc) lineAt(off int) (line, start int, s string) {
	line = d.text.LineOf(off)
	start = d.text.LineStart(line)
	return line, start, d.text.Line(line)
}

// DisplayCol is off's display column within its line.
func (d *Doc) DisplayCol(off int) int {
	_, start, s := d.lineAt(off)
	return text.DisplayCol(s, off-start, d.Tab)
}

// OffsetAt is the offset at a line and display column (a click).
func (d *Doc) OffsetAt(line, col int) int {
	line = max(0, min(line, d.text.Lines()-1))
	return d.text.LineStart(line) + text.OffsetOfCol(d.text.Line(line), col, d.Tab)
}

// moveOne computes where one selection's head goes.
func (d *Doc) moveOne(s Selection, m Motion, page int) (head, goal int) {
	h := s.Head
	line, start, ln := d.lineAt(h)
	col := h - start
	goal = -1
	switch m {
	case Left:
		if col > 0 {
			return start + text.PrevGrapheme(ln, col), -1
		}
		return max(0, h-1), -1
	case Right:
		if col < len(ln) {
			return start + text.NextGrapheme(ln, col), -1
		}
		return min(d.text.Len(), h+1), -1
	case WordLeft:
		if col == 0 {
			return max(0, h-1), -1
		}
		return start + text.WordStart(ln, col), -1
	case WordRight:
		if col == len(ln) {
			return min(d.text.Len(), h+1), -1
		}
		return start + text.WordEnd(ln, col), -1
	case Up, Down, PageUp, PageDown:
		g := s.Goal
		if g < 0 {
			g = text.DisplayCol(ln, col, d.Tab)
		}
		target := line
		switch m {
		case Up:
			target--
		case Down:
			target++
		case PageUp:
			target -= page
		case PageDown:
			target += page
		}
		if target < 0 {
			return 0, g
		}
		if target >= d.text.Lines() {
			return d.text.Len(), g
		}
		return d.OffsetAt(target, g), g
	case LineStart:
		ind := text.Indent(ln)
		if col == ind || ind == len(ln) {
			return start, -1
		}
		return start + ind, -1
	case LineEnd:
		return start + len(ln), -1
	case DocStart:
		return 0, -1
	case DocEnd:
		return d.text.Len(), -1
	}
	return h, goal
}

// Move moves every selection's head; extend keeps anchors (Shift). Without
// extend, Left and Right on a range collapse it to its start or end.
func (d *Doc) Move(m Motion, extend bool, page int) {
	out := make([]Selection, len(d.sels))
	for i, s := range d.sels {
		if !extend && !s.Empty() && (m == Left || m == Right) {
			p := s.From()
			if m == Right {
				p = s.To()
			}
			out[i] = Caret(p)
			continue
		}
		h, g := d.moveOne(s, m, page)
		if extend {
			out[i] = Selection{Anchor: s.Anchor, Head: h, Goal: g}
		} else {
			out[i] = Selection{Anchor: h, Head: h, Goal: g}
		}
	}
	d.SetSelections(out, d.primary)
}

// SetCursor puts a single caret at off, or extends the primary selection
// to it (Shift+click).
func (d *Doc) SetCursor(off int, extend bool) {
	if extend {
		d.SetSelections([]Selection{{Anchor: d.Primary().Anchor, Head: off, Goal: -1}}, 0)
		return
	}
	d.SetSelections([]Selection{Caret(off)}, 0)
}

// AddCursor adds a caret at off (Alt+click) and makes it primary.
func (d *Doc) AddCursor(off int) {
	sels := append(cloneSels(d.sels), Caret(off))
	d.SetSelections(sels, len(sels)-1)
}

// CollapseToPrimary drops all but the primary selection, as a caret when
// it already is one (Escape).
func (d *Doc) CollapseToPrimary() {
	p := d.Primary()
	if len(d.sels) == 1 && !p.Empty() {
		p = Caret(p.Head)
	}
	d.SetSelections([]Selection{p}, 0)
}

func cloneSels(s []Selection) []Selection { return append([]Selection(nil), s...) }

// SelectAll selects the whole text.
func (d *Doc) SelectAll() {
	d.SetSelections([]Selection{{Anchor: 0, Head: d.text.Len(), Goal: -1}}, 0)
}

// WordRange is the word (or run of punctuation or spaces) around off.
func (d *Doc) WordRange(off int) (int, int) {
	_, start, ln := d.lineAt(off)
	a, b := text.WordAt(ln, off-start)
	return start + a, start + b
}

// LineRange is off's line including its newline.
func (d *Doc) LineRange(off int) (int, int) {
	line := d.text.LineOf(off)
	end := d.text.LineEnd(line)
	if end < d.text.Len() {
		end++
	}
	return d.text.LineStart(line), end
}

// SelectRange selects [anchor, head) as the only selection.
func (d *Doc) SelectRange(anchor, head int) {
	d.SetSelections([]Selection{{Anchor: anchor, Head: head, Goal: -1}}, 0)
}

// SelectedText is the text of every selection, joined by newlines.
func (d *Doc) SelectedText() string {
	parts := make([]string, 0, len(d.sels))
	for _, s := range d.sels {
		if !s.Empty() {
			parts = append(parts, d.text.Slice(s.From(), s.To()))
		}
	}
	return strings.Join(parts, "\n")
}

// Copy returns what a copy takes: the selections' text, or with only
// carets, their whole lines (as CodeMirror does).
func (d *Doc) Copy() string {
	if t := d.SelectedText(); t != "" {
		return t
	}
	var b strings.Builder
	last := -1
	for _, s := range d.sels {
		a, e := d.LineRange(s.Head)
		if a == last {
			continue
		}
		last = a
		b.WriteString(d.text.Slice(a, e))
		if e == d.text.Len() && (e == a || d.text.ByteAt(e-1) != '\n') {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// Cut returns what Copy would and deletes it.
func (d *Doc) Cut() string {
	t := d.Copy()
	if d.SelectedText() != "" {
		d.replaceSelections(func(Selection) string { return "" }, "cut")
		return t
	}
	edits := make([]edit, 0, len(d.sels))
	for _, s := range d.sels {
		a, e := d.LineRange(s.Head)
		edits = append(edits, edit{from: a, to: e, keepGoal: -1})
	}
	d.transact(edits, "cut")
	return t
}

// replaceSelections replaces each selection with fn's text, caret after.
func (d *Doc) replaceSelections(fn func(Selection) string, kind string) {
	edits := make([]edit, len(d.sels))
	for i, s := range d.sels {
		t := fn(s)
		edits[i] = edit{from: s.From(), to: s.To(), text: t, anchor: len(t), head: len(t), keepGoal: -1}
	}
	d.transact(edits, kind)
}

// Paste inserts t at every selection; when t has one line per selection,
// each selection gets its own line (as multi-cursor copy produced them).
func (d *Doc) Paste(t string) {
	lines := strings.Split(strings.TrimSuffix(t, "\n"), "\n")
	if len(d.sels) > 1 && len(lines) == len(d.sels) {
		i := 0
		d.replaceSelections(func(Selection) string { i++; return lines[i-1] }, "paste")
		return
	}
	d.replaceSelections(func(Selection) string { return t }, "paste")
}

var closers = map[string]string{"[": "]", "{": "}", "(": ")", `"`: `"`, "'": "'"}

// Type inserts typed text at every selection. A single typed character
// groups with the previous ones for undo; with AutoClose, an opening
// bracket or quote gets its closer, and typing a closer that is already
// next steps over it.
func (d *Doc) Type(t string) {
	if t == "" {
		return
	}
	if t == "\n" {
		d.Newline()
		return
	}
	if !d.AutoClose || utf8.RuneCountInString(t) != 1 {
		d.replaceSelections(func(Selection) string { return t }, "type")
		return
	}
	edits := make([]edit, len(d.sels))
	for i, s := range d.sels {
		next := ""
		if s.Empty() && s.Head < d.text.Len() {
			next = string(d.text.ByteAt(s.Head))
		}
		switch closer, opens := closers[t]; {
		case s.Empty() && next == t && strings.Contains(`]})"'`, t):
			edits[i] = edit{from: s.Head, to: s.Head, anchor: 1, head: 1, keepGoal: -1} // step over
		case opens && s.Empty() && (next == "" || strings.Contains(" \t\n]}),", next)) && !(isQuote(t) && d.wordBefore(s.Head)):
			edits[i] = edit{from: s.Head, to: s.Head, text: t + closer, anchor: 1, head: 1, keepGoal: -1}
		default:
			edits[i] = edit{from: s.From(), to: s.To(), text: t, anchor: len(t), head: len(t), keepGoal: -1}
		}
	}
	d.transact(edits, "type")
}

func isQuote(s string) bool { return s == `"` || s == "'" }

// wordBefore: an apostrophe after a letter (don't) is not an opening quote.
func (d *Doc) wordBefore(off int) bool {
	if off == 0 {
		return false
	}
	_, start, ln := d.lineAt(off)
	if off == start {
		return false
	}
	p := text.PrevGrapheme(ln, off-start)
	r, _ := utf8.DecodeRuneInString(ln[p:])
	return r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r >= 0x80
}

// Backspace deletes each selection, or the grapheme before each caret (an
// empty auto-closed pair goes as a whole).
func (d *Doc) Backspace() {
	edits := make([]edit, len(d.sels))
	for i, s := range d.sels {
		if !s.Empty() {
			edits[i] = edit{from: s.From(), to: s.To(), keepGoal: -1}
			continue
		}
		h, _ := d.moveOne(s, Left, 0)
		to := s.Head
		if d.AutoClose && h == s.Head-1 && s.Head < d.text.Len() {
			if c, ok := closers[string(d.text.ByteAt(h))]; ok && string(d.text.ByteAt(s.Head)) == c {
				to++
			}
		}
		edits[i] = edit{from: h, to: to, keepGoal: -1}
	}
	d.transact(edits, "delete")
}

// DeleteForward deletes each selection, or the grapheme after each caret.
func (d *Doc) DeleteForward() { d.deleteBy(Right, "delete") }

// DeleteWordBackward deletes to the previous word start (Ctrl+Backspace).
func (d *Doc) DeleteWordBackward() { d.deleteBy(WordLeft, "delete-word") }

// DeleteWordForward deletes to the next word end (Ctrl+Delete).
func (d *Doc) DeleteWordForward() { d.deleteBy(WordRight, "delete-word") }

func (d *Doc) deleteBy(m Motion, kind string) {
	edits := make([]edit, len(d.sels))
	for i, s := range d.sels {
		if !s.Empty() {
			edits[i] = edit{from: s.From(), to: s.To(), keepGoal: -1}
			continue
		}
		h, _ := d.moveOne(s, m, 0)
		edits[i] = edit{from: min(h, s.Head), to: max(h, s.Head), keepGoal: -1}
	}
	d.transact(edits, kind)
}

// DeleteLine deletes the lines the selections touch (Ctrl+Shift+K).
func (d *Doc) DeleteLine() {
	edits := make([]edit, 0, len(d.sels))
	for _, s := range d.sels {
		a, _ := d.LineRange(s.From())
		_, e := d.LineRange(max(s.From(), s.To()-boolInt(!s.Empty() && s.To() > s.From())))
		if e == d.text.Len() && a > 0 && (e == a || d.text.ByteAt(e-1) != '\n') {
			a-- // last line: take the newline before it
		}
		edits = append(edits, edit{from: a, to: e, keepGoal: -1})
	}
	d.transact(edits, "delete-line")
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
