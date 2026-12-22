// Package editor is the toolkit-agnostic core of klados' native YAML
// editor: a document (text, selections, undo history) with the editing
// commands a code editor offers, plus YAML-aware helpers. It knows nothing
// about windows, fonts or events; a widget (internal/native/widgets/editor for
// go-gui) maps input to these commands and draws what Doc and the
// highlighter report.
//
// Positions are byte offsets into the UTF-8 text. Motions move by grapheme
// cluster, vertical motion keeps a display column (tabs and wide characters
// counted), and every edit is one transaction over all selections, so
// multiple cursors are supported by the model (the widget adds them with
// Alt+click and Ctrl+D).
//
// Doc is not safe for concurrent use; it belongs to the UI thread. Its
// Text() is an immutable snapshot that any goroutine may read.
package editor

import (
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// Selection is a range with a moving end (Head) and a fixed end (Anchor).
// An empty selection is a caret.
type Selection struct {
	Anchor, Head int
	// Goal is the display column vertical motion aims for; -1 when unset.
	Goal int
}

// Caret is an empty selection at off.
func Caret(off int) Selection { return Selection{Anchor: off, Head: off, Goal: -1} }

// From is the smaller end.
func (s Selection) From() int { return min(s.Anchor, s.Head) }

// To is the larger end.
func (s Selection) To() int { return max(s.Anchor, s.Head) }

// Empty reports whether s is a caret.
func (s Selection) Empty() bool { return s.Anchor == s.Head }

// Change describes an edit as one envelope: bytes [From, OldTo) of the old
// text became [From, NewTo) of the new one. A transaction over several
// selections, or an undo of a group of edits, is reported as the envelope
// of all its parts.
type Change struct{ From, OldTo, NewTo int }

// Delta is the change in length.
func (c Change) Delta() int { return c.NewTo - c.OldTo }

// Inverse turns a change from old to new into one from new to old.
func (c Change) Inverse() Change { return Change{From: c.From, OldTo: c.NewTo, NewTo: c.OldTo} }

// Then composes c (T0 to T1) with next (T1 to T2) into one envelope.
func (c Change) Then(next Change) Change {
	from := min(c.From, next.From)
	end1 := max(c.NewTo, next.OldTo)
	return Change{From: from, OldTo: end1 - c.Delta(), NewTo: end1 + next.Delta()}
}

// Observer learns about every text change, after it happened. It runs on
// the caller's goroutine (the UI thread) and must be quick.
type Observer func(old, new text.Rope, c Change)

// Doc is an editable document.
type Doc struct {
	text    text.Rope
	sels    []Selection
	primary int
	hist    history
	clean   text.Rope
	version uint64
	textVer uint64
	obs     []Observer
	flat    flatCache // the text as one string, for searches

	// Tab is the display width of a tab character.
	Tab int
	// IndentUnit is inserted by Indent and auto-indent.
	IndentUnit string
	// AutoClose pairs brackets and quotes as they are typed.
	AutoClose bool
	// Now is the clock for grouping undo steps (tests replace it).
	Now func() time.Time
}

// NewDoc returns a document holding s with the caret at the start.
func NewDoc(s string) *Doc {
	d := &Doc{Tab: 4, IndentUnit: "  ", AutoClose: true, Now: time.Now}
	d.Load(s)
	return d
}

// Load replaces the text, clears history and marks the document clean.
func (d *Doc) Load(s string) {
	old := d.text
	d.text = text.New(s)
	d.clean = d.text
	d.sels = []Selection{Caret(0)}
	d.primary = 0
	d.hist = history{}
	d.bump(true)
	d.notify(old, Change{From: 0, OldTo: old.Len(), NewTo: d.text.Len()})
}

// Observe registers fn for every later text change.
func (d *Doc) Observe(fn Observer) { d.obs = append(d.obs, fn) }

func (d *Doc) notify(old text.Rope, c Change) {
	for _, fn := range d.obs {
		fn(old, d.text, c)
	}
}

func (d *Doc) bump(textChanged bool) {
	d.version++
	if textChanged {
		d.textVer++
	}
}

// Text is the current text, an immutable snapshot.
func (d *Doc) Text() text.Rope { return d.text }

// Version changes on every text or selection change (for redraw caching).
func (d *Doc) Version() uint64 { return d.version }

// TextVersion changes on every text change.
func (d *Doc) TextVersion() uint64 { return d.textVer }

// Selections are sorted by position and never overlap.
func (d *Doc) Selections() []Selection { return d.sels }

// Primary is the selection keyboard motion and scrolling follow.
func (d *Doc) Primary() Selection { return d.sels[d.primary] }

// Dirty reports whether the text differs from the last Load or MarkClean
// version (undoing back to it makes the document clean again).
func (d *Doc) Dirty() bool { return !d.text.Same(d.clean) }

// MarkClean records the current text as saved.
func (d *Doc) MarkClean() { d.clean = d.text }

// Begin has the history start with the current text, which is clean.
func (d *Doc) Begin() {
	d.hist = history{}
	d.MarkClean()
}

// SetSelections replaces the selections (sorted and merged here); primary
// indexes sels.
func (d *Doc) SetSelections(sels []Selection, primary int) {
	n := d.text.Len()
	out := make([]Selection, len(sels))
	for i, s := range sels {
		out[i] = Selection{Anchor: clamp(s.Anchor, n), Head: clamp(s.Head, n), Goal: s.Goal}
	}
	d.sels, d.primary = normalize(out, primary)
	d.hist.breakGroup()
	d.bump(false)
}

func clamp(v, n int) int { return max(0, min(v, n)) }

// normalize sorts selections and merges overlapping ones, tracking primary.
func normalize(sels []Selection, primary int) ([]Selection, int) {
	if len(sels) == 1 {
		return sels, 0
	}
	p := sels[min(primary, len(sels)-1)]
	slices.SortStableFunc(sels, func(a, b Selection) int { return a.From() - b.From() })
	out := sels[:1]
	for _, s := range sels[1:] {
		last := &out[len(out)-1]
		if s.From() < last.To() || (s.From() == last.To() && (s.Empty() || last.Empty())) {
			from, to := min(last.From(), s.From()), max(last.To(), s.To())
			if last.Head < last.Anchor {
				*last = Selection{Anchor: to, Head: from, Goal: -1}
			} else {
				*last = Selection{Anchor: from, Head: to, Goal: -1}
			}
			continue
		}
		out = append(out, s)
	}
	idx := 0
	for i, s := range out {
		if s.From() <= p.Head && p.Head <= s.To() {
			idx = i
			break
		}
	}
	return out, idx
}

// edit is one replacement in a transaction, in old coordinates, with the
// selection to leave behind, relative to from in the new text.
type edit struct {
	from, to int
	text     string
	anchor   int // relative to from, in the new text
	head     int
	keepGoal int
}

// transact applies non-overlapping edits (one per selection, in selection
// order) as one undoable step of the given kind.
func (d *Doc) transact(edits []edit, kind string) {
	slices.SortStableFunc(edits, func(a, b edit) int { return a.from - b.from })
	// Drop edits that overlap an earlier one (two cursors deleting the same
	// character); their selections collapse into the survivor's.
	kept := edits[:0]
	for _, e := range edits {
		if len(kept) > 0 && e.from < kept[len(kept)-1].to {
			continue
		}
		kept = append(kept, e)
	}
	edits = kept
	if len(edits) == 0 {
		return
	}
	old := d.text
	r := old
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		if e.from != e.to || e.text != "" {
			r = r.Replace(e.from, e.to, e.text)
		}
	}
	if r.Same(old) {
		// Only selections moved.
		sels := make([]Selection, len(edits))
		for i, e := range edits {
			sels[i] = Selection{Anchor: e.from + e.anchor, Head: e.from + e.head, Goal: e.keepGoal}
		}
		d.SetSelections(sels, d.primary)
		return
	}
	sels := make([]Selection, 0, len(edits))
	delta := 0
	for _, e := range edits {
		start := e.from + delta
		sels = append(sels, Selection{Anchor: start + e.anchor, Head: start + e.head, Goal: e.keepGoal})
		delta += len(e.text) - (e.to - e.from)
	}
	first, last := edits[0], edits[len(edits)-1]
	c := Change{From: first.from, OldTo: last.to, NewTo: last.to + delta}
	before := d.sels
	d.text = r
	d.sels, d.primary = normalize(sels, d.primary)
	d.hist.record(step{before: old, after: r, selsBefore: before, selsAfter: d.sels, change: c, kind: kind, at: d.Now()})
	d.bump(true)
	d.notify(old, c)
}

// Replace replaces [from, to) with s as one undoable step, leaving a caret
// after the inserted text. Used for programmatic edits (search and
// replace, completion, rebasing on Refresh).
func (d *Doc) Replace(from, to int, s, kind string) {
	n := d.text.Len()
	from, to = clamp(from, n), clamp(to, n)
	d.transact([]edit{{from: from, to: max(from, to), text: s, anchor: len(s), head: len(s), keepGoal: -1}}, kind)
}

// ReplaceMany replaces several non-overlapping ranges as one undoable step
// (replace all), leaving the selections where they map to.
func (d *Doc) ReplaceMany(ranges [][2]int, texts []string, kind string) {
	edits := make([]edit, len(ranges))
	for i, r := range ranges {
		edits[i] = edit{from: r[0], to: r[1], text: texts[i], anchor: len(texts[i]), head: len(texts[i]), keepGoal: -1}
	}
	d.transact(edits, kind)
}

// SetText replaces the whole text as one undoable step and keeps the
// primary caret on the same line and column where it still exists (the
// conflict Refresh, a Format).
func (d *Doc) SetText(s, kind string) {
	line, col := d.text.Pos(d.Primary().Head)
	n, ver := d.text.Len(), d.textVer
	d.transact([]edit{{from: 0, to: n, text: s, anchor: 0, head: 0, keepGoal: -1}}, kind)
	if d.textVer != ver {
		off := d.text.Offset(line, col)
		d.sels, d.primary = []Selection{Caret(off)}, 0
		d.bump(false)
	}
}

// Undo reverts the last group of edits; false when there is none.
func (d *Doc) Undo() bool {
	s, ok := d.hist.undo()
	if !ok {
		return false
	}
	old := d.text
	d.text = s.before
	d.sels, d.primary = s.selsBefore, 0
	d.bump(true)
	d.notify(old, s.change.Inverse())
	return true
}

// Redo re-applies the last undone group; false when there is none.
func (d *Doc) Redo() bool {
	s, ok := d.hist.redo()
	if !ok {
		return false
	}
	old := d.text
	d.text = s.after
	d.sels, d.primary = s.selsAfter, 0
	d.bump(true)
	d.notify(old, s.change)
	return true
}

// CanUndo and CanRedo say whether Undo and Redo would do anything.
func (d *Doc) CanUndo() bool { return len(d.hist.done) > 0 }

// CanRedo reports whether Redo would do anything.
func (d *Doc) CanRedo() bool { return len(d.hist.undone) > 0 }
