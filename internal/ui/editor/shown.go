package editor

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// Shown is the text of a Session as somebody has it who hears it read: without
// the lines that are folded away. Its offsets count characters (runes), as
// screen readers do. It costs nothing until it is asked, and then no more than
// the ranges asked for; the characters of a text are counted once.
type Shown struct {
	s   *Session
	now shownText
	// told is what Changed gave last, and edits what became of the bytes since.
	told   shownText
	edits  Change
	edited bool
}

// shownText is a version of the text, and of what was folded in it.
type shownText struct {
	r    text.Rope
	hid  []hidden
	all  int    // characters in hid
	fold []fold // that hid is of
}

// hidden are the bytes [from, to), before which hides characters are folded
// away in other places, and in which chars are.
type hidden struct{ from, to, before, chars int }

// Shown gives the text to a screen reader. There is one for a Session.
func (s *Session) Shown() *Shown {
	if s.shown == nil {
		t := &Shown{s: s}
		s.Doc.Observe(func(_, _ text.Rope, c Change) {
			if t.edited {
				c = t.edits.Then(c)
			}
			t.edits, t.edited = c, true
		})
		t.told = *t.sync()
		s.shown = t
	}
	return s.shown
}

// sync looks at what is folded now.
func (t *Shown) sync() *shownText {
	r, folds := t.s.Doc.Text(), t.s.Rows.folds
	if t.now.r.Same(r) && slices.Equal(t.now.fold, folds) {
		return &t.now
	}
	now := shownText{r: r, fold: slices.Clone(folds)}
	last := -1
	for _, f := range folds {
		if f.line <= last {
			continue // inside another one
		}
		last = f.last
		h := hidden{from: r.LineStart(f.line + 1), to: r.Len(), before: now.all}
		if f.last < r.Lines()-1 {
			h.to = r.LineStart(f.last + 1)
		} else {
			h.from-- // the line break, as nothing comes after it
		}
		h.chars = r.RuneOf(h.to) - r.RuneOf(h.from)
		now.all += h.chars
		now.hid = append(now.hid, h)
	}
	t.now = now
	return &t.now
}

func (t *shownText) len() int { return t.r.RuneOf(t.r.Len()) - t.all }

// char is the character at byte off, which is that after a fold for one inside.
func (t *shownText) char(off int) int {
	i, _ := slices.BinarySearchFunc(t.hid, off, func(h hidden, off int) int {
		if h.to <= off {
			return -1
		}
		return 1
	})
	before := t.all
	if i < len(t.hid) {
		h := t.hid[i]
		off, before = min(off, h.from), h.before
	}
	return t.r.RuneOf(off) - before
}

// byte is where a character is: after what is folded before it.
func (t *shownText) byte(char int) int {
	char = max(0, min(char, t.len()))
	i, _ := slices.BinarySearchFunc(t.hid, char, func(h hidden, char int) int {
		if t.r.RuneOf(h.from)-h.before <= char {
			return -1
		}
		return 1
	})
	if i == 0 {
		return t.r.ByteOf(char)
	}
	h := t.hid[i-1]
	if h.to == t.r.Len() {
		return h.from
	}
	return t.r.ByteOf(char + h.before + h.chars)
}

func (t *shownText) slice(from, to int) string {
	a, b := t.byte(from), t.byte(to)
	if to <= from {
		return ""
	}
	var out strings.Builder
	for _, h := range t.hid {
		if h.from >= a && h.from < b {
			out.WriteString(t.r.Slice(a, h.from))
			a = h.to
		}
	}
	if out.Len() == 0 {
		return t.r.Slice(a, b)
	}
	out.WriteString(t.r.Slice(a, b))
	return out.String()
}

// Len is the number of characters.
func (t *Shown) Len() int { return t.sync().len() }

// Slice is the text from one character up to another.
func (t *Shown) Slice(from, to int) string { return t.sync().slice(from, to) }

// Char is the character at a byte of the document, Byte the other way round.
func (t *Shown) Char(off int) int  { return t.sync().char(off) }
func (t *Shown) Byte(char int) int { return t.sync().byte(char) }

// Row is the row that a character is on, with the line break at its end.
func (t *Shown) Row(char int) (from, to int) {
	now := t.sync()
	line, col := now.r.Pos(now.byte(char))
	r := t.s.Rows.At(t.s.Rows.Of(line, col))
	start := now.r.LineStart(r.Line)
	end := start + r.To
	if r.Last() && r.Line < now.r.Lines()-1 {
		end++
	}
	return now.char(start + r.From), now.char(end)
}

// Edit is a change of what is shown: the characters that were at At, and those
// that are there now. Old and New are no longer than what was asked for.
type Edit struct {
	At, Removed, Inserted int
	Old, New              string
}

// Changed is what became of the text since the last call, by edits, folding and
// unfolding, as one change; false for nothing. Old and New are cut at most
// characters.
func (t *Shown) Changed(most int) (Edit, bool) {
	was, now := t.told, *t.sync()
	edited, c := t.edited, t.edits
	t.told, t.edited = now, false
	if !edited {
		if slices.Equal(was.fold, now.fold) {
			return Edit{}, false
		}
		c = Change{From: now.r.Len(), OldTo: 0, NewTo: 0}
	}
	// The bytes before from, and the last tail of them, are the same and shown
	// the same.
	from, tail := c.From, now.r.Len()-c.NewTo
	a, b := was.hid, now.hid
	for len(a) > 0 && len(b) > 0 && a[0].from == b[0].from && a[0].to == b[0].to && a[0].to <= from {
		a, b = a[1:], b[1:]
	}
	oldLen, newLen := was.r.Len(), now.r.Len()
	for len(a) > 0 && len(b) > 0 {
		x, y := a[len(a)-1], b[len(b)-1]
		if oldLen-x.from != newLen-y.from || oldLen-x.to != newLen-y.to || oldLen-x.from > tail {
			break
		}
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	for i, rest := range [][]hidden{a, b} {
		if len(rest) > 0 {
			from = min(from, rest[0].from)
			tail = min(tail, []int{oldLen, newLen}[i]-rest[len(rest)-1].to)
		}
	}
	e := Edit{At: now.char(from)}
	oldTo, newTo := was.char(oldLen-tail), now.char(newLen-tail)
	e.Removed, e.Inserted = max(oldTo-e.At, 0), max(newTo-e.At, 0)
	if e.Removed == 0 && e.Inserted == 0 {
		return Edit{}, false
	}
	e.Old, e.New = was.slice(e.At, e.At+min(e.Removed, most)), now.slice(e.At, e.At+min(e.Inserted, most))
	return e, true
}
