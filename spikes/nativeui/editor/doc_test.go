package editor

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/Vilsol/klados/spikes/nativeui/editor/internal/sample"
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

// fakeClock advances by step on every read, so grouping is deterministic.
type fakeClock struct {
	t    time.Time
	step time.Duration
}

func (c *fakeClock) now() time.Time { c.t = c.t.Add(c.step); return c.t }

func newTestDoc(s string) (*Doc, *fakeClock) {
	d := NewDoc(s)
	c := &fakeClock{t: time.Unix(0, 0), step: 10 * time.Millisecond}
	d.Now = c.now
	return d, c
}

// show renders the text with selections: [ ] around ranges, | for carets.
func show(d *Doc) string {
	s := d.Text().String()
	var b strings.Builder
	sels := d.Selections()
	j := 0
	for i := 0; i <= len(s); i++ {
		for j < len(sels) && sels[j].From() == i {
			if sels[j].Empty() {
				b.WriteByte('|')
			} else {
				b.WriteByte('[')
			}
			if !sels[j].Empty() {
				break
			}
			j++
		}
		if j < len(sels) && !sels[j].Empty() && sels[j].To() == i {
			b.WriteByte(']')
			j++
		}
		if i < len(s) {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// parse builds a doc from text with | carets.
func parse(t *testing.T, s string) *Doc {
	var sels []Selection
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '|' {
			sels = append(sels, Caret(b.Len()))
			continue
		}
		b.WriteByte(s[i])
	}
	d, _ := newTestDoc(b.String())
	if len(sels) > 0 {
		d.SetSelections(sels, 0)
	}
	return d
}

func TestMotionGraphemes(t *testing.T) {
	d := parse(t, "|e\u0301👋🏽x\n日本")
	d.Move(Right, false, 0)
	d.Move(Right, false, 0)
	if got := d.Primary().Head; got != len("e\u0301👋🏽") {
		t.Fatalf("two clusters right: %d", got)
	}
	d.Move(Right, false, 0)
	d.Move(Right, false, 0) // across the newline
	d.Move(Right, false, 0)
	if got := d.Primary().Head; got != len("e\u0301👋🏽x\n日") {
		t.Fatalf("into the next line: %d", got)
	}
	d.Move(Left, true, 0)
	d.Move(Left, true, 0)
	if p := d.Primary(); p.Head != len("e\u0301👋🏽x") || p.Anchor != len("e\u0301👋🏽x\n日") {
		t.Fatalf("shift-left: %+v", p)
	}
	d.Move(Left, false, 0) // collapses to the start
	if p := d.Primary(); !p.Empty() || p.Head != len("e\u0301👋🏽x") {
		t.Fatalf("collapse: %+v", p)
	}
}

func TestVerticalGoalColumn(t *testing.T) {
	d := parse(t, "abcdefgh|\nab\n\tx\n日本語です")
	d.Move(Down, false, 0)
	if d.Primary().Head != len("abcdefgh\nab") {
		t.Fatal("down clamps to a short line")
	}
	d.Move(Down, false, 0) // tab = 4 columns, x at column 4
	if got := d.DisplayCol(d.Primary().Head); got != 5 {
		t.Fatalf("goal kept across a tab: col %d", got)
	}
	d.Move(Down, false, 0) // goal 8: after 4 wide characters
	if got := d.Text().Slice(d.Text().LineStart(3), d.Primary().Head); got != "日本語で" {
		t.Fatalf("wide characters: %q", got)
	}
	d.Move(Up, false, 0)
	d.Move(Up, false, 0)
	d.Move(Up, false, 0)
	if d.Primary().Head != 8 {
		t.Fatalf("goal column restored: %d", d.Primary().Head)
	}
	d.Move(PageDown, false, 3)
	if d.Text().LineOf(d.Primary().Head) != 3 {
		t.Fatal("page down")
	}
	d.Move(DocStart, false, 0)
	d.Move(LineEnd, false, 0)
	d.Move(DocEnd, true, 0)
	if p := d.Primary(); p.Anchor != 8 || p.Head != d.Text().Len() {
		t.Fatal("doc end extends")
	}
}

func TestSmartHomeAndWords(t *testing.T) {
	d := parse(t, "    name: web-1|")
	d.Move(LineStart, false, 0)
	if d.Primary().Head != 4 {
		t.Fatal("home goes to the first non-blank")
	}
	d.Move(LineStart, false, 0)
	if d.Primary().Head != 0 {
		t.Fatal("home again goes to column 0")
	}
	d.Move(WordRight, false, 0)
	if d.Primary().Head != 8 {
		t.Fatalf("word right: %d", d.Primary().Head)
	}
	d.Move(WordRight, true, 0)
	d.Move(WordRight, true, 0)
	if d.SelectedText() != ": web" {
		t.Fatalf("word selection: %q", d.SelectedText())
	}
	a, b := d.WordRange(12)
	if d.Text().Slice(a, b) != "web" {
		t.Fatal("double-click word")
	}
	a, b = d.LineRange(3)
	if a != 0 || b != d.Text().Len() {
		t.Fatal("triple-click line")
	}
}

func TestTypingAndUndoGroups(t *testing.T) {
	d, clock := newTestDoc("")
	for _, c := range "name" {
		d.Type(string(c))
	}
	d.Type(":")
	d.Type(" ")
	clock.step = 2 * time.Second // a pause starts a new group
	d.Type("w")
	clock.step = 10 * time.Millisecond
	d.Type("e")
	d.Type("b")
	if d.Text().String() != "name: web" {
		t.Fatal(d.Text().String())
	}
	d.Undo()
	if d.Text().String() != "name: " {
		t.Fatalf("undo the group after the pause: %q", d.Text().String())
	}
	d.Undo()
	if d.Text().String() != "" || d.Dirty() {
		t.Fatalf("undo to empty, clean again: %q", d.Text().String())
	}
	d.Redo()
	d.Redo()
	if d.Text().String() != "name: web" || !d.Dirty() {
		t.Fatal("redo")
	}
	// A motion ends the group.
	d.Type("x")
	d.Move(Left, false, 0)
	d.Type("y")
	d.Undo()
	if d.Text().String() != "name: webx" {
		t.Fatalf("motion breaks the group: %q", d.Text().String())
	}
	// A newline is its own step.
	d.Move(DocEnd, false, 0)
	d.Type("a")
	d.Type("\n")
	d.Type("b")
	d.Undo()
	d.Undo()
	if d.Text().String() != "name: webxa" {
		t.Fatalf("newline step: %q", d.Text().String())
	}
	if d.CanRedo() != true || d.Redo() != true {
		t.Fatal("can redo")
	}
	d.Type("z")
	if d.CanRedo() {
		t.Fatal("an edit clears redo")
	}
}

func TestAutoClose(t *testing.T) {
	d := parse(t, "args: |")
	d.Type("[")
	d.Type("\"")
	d.Type("a")
	d.Type("\"")
	d.Type("]")
	if show(d) != `args: ["a"]|` {
		t.Fatalf("pairs and step-over: %s", show(d))
	}
	d = parse(t, "x: |")
	d.Type("{")
	d.Backspace()
	if show(d) != "x: |" {
		t.Fatalf("backspace removes an empty pair: %s", show(d))
	}
	d = parse(t, "don|")
	d.Type("'")
	if show(d) != "don'|" {
		t.Fatalf("apostrophe after a letter: %s", show(d))
	}
}

func TestNewlineIndent(t *testing.T) {
	cases := map[string]string{
		"spec:|":               "spec:\n  |",
		"  replicas: 3|":       "  replicas: 3\n  |",
		"  containers:|":       "  containers:\n    |",
		"    - name: app|":     "    - name: app\n      |",
		"    - env:|":          "    - env:\n        |",
		"  script: >-|":        "  script: >-\n    |",
		"  key: x   |":         "  key: x\n  |",
		"  key: # comment|":    "  key: # comment\n    |",
		"  a: 'b:'|":           "  a: 'b:'\n  |",
		"  |":                  "  \n  |",
		"spec:\n  a: 1|\nb: 2": "spec:\n  a: 1\n  |\nb: 2",
		"multi:|\nother:|":     "multi:\n  |\nother:\n  |",
		"  - |":                "  -\n    |",
	}
	for in, want := range cases {
		d := parse(t, in)
		d.Newline()
		if got := show(d); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestIndentDedentComment(t *testing.T) {
	d, _ := newTestDoc("a: 1\nb:\n  c: 2\n")
	d.SelectRange(2, 12)
	d.Indent()
	if d.Text().String() != "  a: 1\n  b:\n    c: 2\n" || d.SelectedText() != " 1\n  b:\n    c:" {
		t.Fatalf("indent: %q / %q", d.Text().String(), d.SelectedText())
	}
	d.Dedent()
	d.Dedent()
	if d.Text().String() != "a: 1\nb:\nc: 2\n" {
		t.Fatalf("dedent: %q", d.Text().String())
	}
	d.Undo()
	d.Undo()
	d.Undo()
	if d.Text().String() != "a: 1\nb:\n  c: 2\n" {
		t.Fatal("undo indent")
	}
	d.SelectAll()
	d.ToggleComment()
	if d.Text().String() != "# a: 1\n# b:\n#   c: 2\n" {
		t.Fatalf("comment: %q", d.Text().String())
	}
	d.ToggleComment()
	if d.Text().String() != "a: 1\nb:\n  c: 2\n" {
		t.Fatalf("uncomment: %q", d.Text().String())
	}
}

func TestClipboardAndMultiCursor(t *testing.T) {
	d := parse(t, "a: 1|\nb: 2|\nc: 3")
	if d.Copy() != "a: 1\nb: 2\n" {
		t.Fatalf("copy of carets copies lines: %q", d.Copy())
	}
	d.Type("0")
	if show(d) != "a: 10|\nb: 20|\nc: 3" {
		t.Fatalf("typing at two carets: %s", show(d))
	}
	d.Paste("x\ny")
	if show(d) != "a: 10x|\nb: 20y|\nc: 3" {
		t.Fatalf("one line per caret: %s", show(d))
	}
	d.Backspace()
	d.Backspace()
	d.Backspace()
	if show(d) != "a: |\nb: |\nc: 3" {
		t.Fatalf("backspace at two carets: %s", show(d))
	}
	d.Undo()
	if show(d) != "a: 10x|\nb: 20y|\nc: 3" {
		t.Fatalf("undo restores carets: %s", show(d))
	}
	d.CollapseToPrimary()
	if len(d.Selections()) != 1 {
		t.Fatal("escape collapses")
	}
	d.AddCursor(d.Text().Len())
	d.Move(LineEnd, false, 0)
	if len(d.Selections()) != 2 {
		t.Fatal("alt-click adds a caret")
	}
	d.Load("x\ny\nz")
	d.SetCursor(2, false)
	d.DeleteLine()
	if d.Text().String() != "x\nz" {
		t.Fatalf("delete line: %q", d.Text().String())
	}
	d.SetCursor(d.Text().Len(), false)
	d.DeleteLine()
	if d.Text().String() != "x" {
		t.Fatalf("delete last line: %q", d.Text().String())
	}
	d.SelectAll()
	if d.Cut() != "x" || d.Text().Len() != 0 {
		t.Fatal("cut")
	}
}

func TestChangeComposition(t *testing.T) {
	a := Change{From: 5, OldTo: 8, NewTo: 10} // replace 3 bytes with 5
	b := Change{From: 2, OldTo: 3, NewTo: 2}  // delete 1 byte before it
	c := a.Then(b)
	if c != (Change{From: 2, OldTo: 8, NewTo: 9}) {
		t.Fatalf("compose: %+v", c)
	}
	if c.Inverse().Inverse() != c {
		t.Fatal("inverse")
	}
}

// Every reported change must describe the edit: text before From and after
// OldTo/NewTo is unchanged.
func checkEnvelope(t *testing.T, old, new text.Rope, c Change) {
	t.Helper()
	if c.From < 0 || c.OldTo < c.From || c.NewTo < c.From || c.OldTo > old.Len() || c.NewTo > new.Len() {
		t.Fatalf("change out of range: %+v (old %d, new %d)", c, old.Len(), new.Len())
	}
	if old.Len()-c.OldTo != new.Len()-c.NewTo {
		t.Fatalf("change suffix lengths differ: %+v", c)
	}
	if old.Slice(0, c.From) != new.Slice(0, c.From) || old.Slice(c.OldTo, old.Len()) != new.Slice(c.NewTo, new.Len()) {
		t.Fatalf("change envelope does not cover the edit: %+v", c)
	}
}

// Random command sequences: selections stay valid, every change envelope
// is exact enough, and undoing everything returns the original text (redo
// returns the final one).
func TestRandomEditUndoRoundTrip(t *testing.T) {
	start := sample.Pods(4000)
	for seed := range uint64(6) {
		rng := rand.New(rand.NewPCG(seed, 7))
		d, clock := newTestDoc(start)
		d.Observe(func(old, new text.Rope, c Change) { checkEnvelope(t, old, new, c) })
		var texts []string
		for range 400 {
			if rng.IntN(5) == 0 {
				clock.step = 2 * time.Second
			} else {
				clock.step = 10 * time.Millisecond
			}
			randomCommand(rng, d)
			for i, s := range d.Selections() {
				if s.From() < 0 || s.To() > d.Text().Len() || (i > 0 && s.From() < d.Selections()[i-1].To()) {
					t.Fatalf("bad selections: %+v", d.Selections())
				}
			}
			texts = append(texts, d.Text().String())
		}
		for d.Redo() { // the top of the history, past any trailing undos
		}
		final := d.Text().String()
		for d.Undo() {
		}
		if d.Text().String() != start || d.Dirty() {
			t.Fatalf("seed %d: undo all did not return the original", seed)
		}
		for d.Redo() {
		}
		if d.Text().String() != final {
			t.Fatalf("seed %d: redo all did not return the final text", seed)
		}
		_ = texts
	}
}

func randomCommand(rng *rand.Rand, d *Doc) {
	n := d.Text().Len()
	switch rng.IntN(22) {
	case 0, 1, 2, 3:
		d.Type(string("ab:-é日👋\"[{ "[rng.IntN(13)]))
	case 4:
		d.Type([]string{"key: value", "é", "日本", "👋🏽", "\t"}[rng.IntN(5)])
	case 5:
		d.Newline()
	case 6:
		d.Backspace()
	case 7:
		d.DeleteForward()
	case 8:
		d.DeleteWordBackward()
	case 9:
		d.Move(Motion(rng.IntN(12)), rng.IntN(2) == 0, 5)
	case 10:
		d.SetCursor(rng.IntN(n+1), rng.IntN(3) == 0)
	case 11:
		d.AddCursor(rng.IntN(n + 1))
	case 12:
		d.Indent()
	case 13:
		d.Dedent()
	case 14:
		d.ToggleComment()
	case 15:
		d.Paste("pasted\nlines")
	case 16:
		d.Cut()
	case 17:
		d.DeleteLine()
	case 18:
		a := rng.IntN(n + 1)
		d.SelectRange(a, min(n, a+rng.IntN(200)))
	case 19:
		d.Undo()
	case 20:
		d.Redo()
	case 21:
		d.CollapseToPrimary()
	}
	// Positions from SetCursor may fall inside a rune; real input never
	// does, so snap them as a widget would.
	fixed := make([]Selection, 0, len(d.Selections()))
	for _, s := range d.Selections() {
		fixed = append(fixed, Selection{Anchor: snap(d, s.Anchor), Head: snap(d, s.Head), Goal: s.Goal})
	}
	d.sels, d.primary = normalize(fixed, d.primary)
}

func snap(d *Doc, off int) int {
	line, start, s := d.lineAt(off)
	_ = line
	return start + text.GraphemeStart(s, off-start)
}

// FuzzEditUndo drives random command sequences from the fuzzer's seed and
// checks the undo round trip and change envelopes.
func FuzzEditUndo(f *testing.F) {
	f.Add(uint64(1), uint8(50), "a: 1\nb:\n  - c\n")
	f.Add(uint64(2), uint8(200), "日本: 👋🏽\n\tx: 'y'\n")
	f.Fuzz(func(t *testing.T, seed uint64, steps uint8, start string) {
		start = strings.ToValidUTF8(start, "?")
		rng := rand.New(rand.NewPCG(seed, 3))
		d, _ := newTestDoc(start)
		d.Observe(func(old, new text.Rope, c Change) { checkEnvelope(t, old, new, c) })
		for range int(steps) {
			randomCommand(rng, d)
		}
		for d.Redo() { // the top of the history, past any trailing undos
		}
		final := d.Text().String()
		for d.Undo() {
		}
		if d.Text().String() != start {
			t.Fatal("undo all did not return the original")
		}
		for d.Redo() {
		}
		if d.Text().String() != final {
			t.Fatal("redo all did not return the final text")
		}
	})
}

func BenchmarkDocType20MB(b *testing.B) {
	d := NewDoc(sample.Pods(20 << 20))
	d.SetCursor(d.Text().Len()/2, false)
	for b.Loop() {
		d.Type("x")
	}
}

func BenchmarkDocNewline20MB(b *testing.B) {
	d := NewDoc(sample.Pods(20 << 20))
	d.SetCursor(d.Text().LineEnd(d.Text().Lines()/2), false)
	for b.Loop() {
		d.Newline()
	}
}

func TestMoveLines(t *testing.T) {
	d := parse(t, "a\nb|\nc")
	d.MoveLines(-1)
	if show(d) != "b|\na\nc" {
		t.Fatalf("up: %s", show(d))
	}
	d.MoveLines(-1) // at the top: nothing
	d.MoveLines(1)
	d.MoveLines(1)
	if show(d) != "a\nc\nb|" {
		t.Fatalf("down twice: %s", show(d))
	}
	d.Undo()
	if d.Text().String() != "a\nb\nc" {
		t.Fatalf("undo: %q", d.Text().String())
	}
}
