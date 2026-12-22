package term

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

func newT(cols, rows int) *Terminal { return New(Options{Cols: cols, Rows: rows}) }

// allRows renders every kept row (scrollback and screen).
func allRows(t *Terminal) []string {
	t.Lock()
	defer t.Unlock()
	var out []string
	var rv RowView
	for r := t.FirstRow(); r < t.EndRow(); r++ {
		t.CopyRow(r, &rv)
		var b strings.Builder
		for x := range rv.Cells {
			if rv.Cells[x].Attr&AttrWideCont == 0 {
				b.WriteString(rv.Text(x))
			}
		}
		s := strings.TrimRight(b.String(), " ")
		if rv.Wrapped {
			s += "↩"
		}
		out = append(out, s)
	}
	return out
}

func TestScrollbackKeepsLinesAndStyles(t *testing.T) {
	term := newT(10, 3)
	term.WriteString("\x1b[31mred\x1b[0m one\r\ntwo\r\nthree\r\nfour\r\nfive")
	got := allRows(term)
	want := []string{"red one", "two", "three", "four", "five"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("rows %q", got)
	}
	term.Lock()
	var rv RowView
	term.CopyRow(term.FirstRow(), &rv)
	term.Unlock()
	if rv.Cells[0].Fg != Indexed(1) || rv.Cells[4].Fg != ColorDefault {
		t.Fatalf("styles lost: %+v %+v", rv.Cells[0], rv.Cells[4])
	}
	if term.ScrollbackLines() != 2 {
		t.Fatalf("scrollback lines %d", term.ScrollbackLines())
	}
}

func TestScrollbackBounded(t *testing.T) {
	term := New(Options{Cols: 20, Rows: 5, ScrollbackLines: 100})
	for i := range 1000 {
		fmt.Fprintf(term, "line %d\r\n", i)
	}
	if n := term.ScrollbackLines(); n != 100 {
		t.Fatalf("kept %d", n)
	}
	rows := allRows(term)
	if rows[0] != "line 896" {
		t.Fatalf("oldest kept %q", rows[0])
	}
	// Absolute numbering continues past evicted rows.
	term.Lock()
	first := term.FirstRow()
	term.Unlock()
	if first != 896 {
		t.Fatalf("first row %d", first)
	}
	byBytes := New(Options{Cols: 20, Rows: 5, ScrollbackBytes: 64 << 10})
	for i := range 100000 {
		fmt.Fprintf(byBytes, "line %d\r\n", i)
	}
	if b := byBytes.ScrollbackBytes(); b > 64<<10 {
		t.Fatalf("bytes %d over the limit", b)
	}
}

func TestSoftWrapJoinsIntoOneScrollbackLine(t *testing.T) {
	term := newT(5, 2)
	term.WriteString("abcdefghij\r\nx\r\ny")
	if got := strings.Join(allRows(term), "|"); got != "abcde↩|fghij|x|y" {
		t.Fatalf("rows %q", got)
	}
	if term.ScrollbackLines() != 1 {
		t.Fatalf("logical lines %d, want 1 (abcdefghij)", term.ScrollbackLines())
	}
}

func TestReflowNarrowAndBack(t *testing.T) {
	term := newT(10, 4)
	term.WriteString("0123456789abcdef\r\nshort\r\n$ ")
	term.Resize(5, 4)
	got := strings.Join(allRows(term), "|")
	if got != "01234↩|56789↩|abcde↩|f|short|$" {
		t.Fatalf("narrow: %q", got)
	}
	cur := term.Cursor()
	if cur.X != 2 || cur.Y != 3 {
		t.Fatalf("cursor %+v", cur)
	}
	term.Resize(20, 4)
	got = strings.Join(allRows(term), "|")
	if got != "0123456789abcdef|short|$|" {
		t.Fatalf("wide again: %q", got)
	}
	cur = term.Cursor()
	if cur.X != 2 || cur.Y != 2 {
		t.Fatalf("cursor after widening %+v", cur)
	}
	term.WriteString("typed")
	if rows := allRows(term); rows[2] != "$ typed" {
		t.Fatalf("typing after reflow: %q", rows)
	}
}

func TestReflowWideCharacters(t *testing.T) {
	term := newT(6, 3)
	term.WriteString("ab中文字x")
	term.Resize(5, 3)
	// 中 fits at 2-3, 文 would straddle 4-5: it moves to the next row.
	if got := strings.Join(allRows(term), "|"); got != "ab中↩|文字x|" {
		t.Fatalf("got %q", got)
	}
	term.Resize(10, 3)
	if got := strings.Join(allRows(term), "|"); got != "ab中文字x||" {
		t.Fatalf("back: %q", got)
	}
}

func TestShrinkHeightPushesAboveCursorAndGrowPullsBack(t *testing.T) {
	term := newT(10, 5)
	term.WriteString("1\r\n2\r\n3\r\n4\r\n5")
	term.Resize(10, 3)
	if got := strings.Join(allRows(term), "|"); got != "1|2|3|4|5" {
		t.Fatalf("all rows kept: %q", got)
	}
	if term.ScrollbackLines() != 2 || term.Cursor().Y != 2 {
		t.Fatalf("sb %d cursor %+v", term.ScrollbackLines(), term.Cursor())
	}
	term.Resize(10, 5)
	if term.ScrollbackLines() != 0 || term.Cursor().Y != 4 {
		t.Fatalf("grow did not pull back: sb %d cursor %+v", term.ScrollbackLines(), term.Cursor())
	}
	// Blank rows below the cursor go first.
	t2 := newT(10, 5)
	t2.WriteString("a\r\nb")
	t2.Resize(10, 2)
	if t2.ScrollbackLines() != 0 || t2.Cursor().Y != 1 {
		t.Fatalf("blank rows should have been dropped first: sb %d", t2.ScrollbackLines())
	}
}

func TestAltScreenNotInScrollbackAndReflowUnderneath(t *testing.T) {
	term := newT(10, 3)
	term.WriteString("prompt$ ")
	term.WriteString("\x1b[?1049h")
	for i := range 10 {
		fmt.Fprintf(term, "vim %d\r\n", i)
	}
	if term.ScrollbackLines() != 0 {
		t.Fatal("alternate screen leaked into the scrollback")
	}
	term.Resize(6, 3)
	term.WriteString("\x1b[?1049l")
	if got := allRows(term); got[0] != "prompt↩" || got[1] != "$" {
		t.Fatalf("main screen after resize in alt: %q", got)
	}
	if c := term.Cursor(); c.X != 2 || c.Y != 1 {
		t.Fatalf("restored cursor %+v", c)
	}
}

func TestSelectionModes(t *testing.T) {
	term := newT(12, 4)
	term.WriteString("hello world\r\nkubectl get pods -A\r\n")
	top := func() int64 { term.Lock(); defer term.Unlock(); return term.ScreenTop() }()
	term.StartSelection(Pos{top, 1}, SelectChar)
	term.ExtendSelection(Pos{top, 7})
	if s := term.SelectedText(); s != "ello wo" {
		t.Fatalf("char: %q", s)
	}
	term.StartSelection(Pos{top, 8}, SelectWord)
	if s := term.SelectedText(); s != "world" {
		t.Fatalf("word: %q", s)
	}
	// "kubectl get pods -A" wraps at 12 columns: a line selection takes
	// the whole logical line without a newline at the wrap.
	term.StartSelection(Pos{top + 2, 2}, SelectLine)
	if s := term.SelectedText(); s != "kubectl get pods -A" {
		t.Fatalf("line: %q", s)
	}
	// A word that crosses the soft wrap.
	term.StartSelection(Pos{top + 1, 9}, SelectWord)
	if s := term.SelectedText(); s != "get" {
		t.Fatalf("word near wrap: %q", s)
	}
	term.StartSelection(Pos{top, 0}, SelectBlock)
	term.ExtendSelection(Pos{top + 1, 4})
	if s := term.SelectedText(); s != "hello\nkubec" {
		t.Fatalf("block: %q", s)
	}
	term.SelectAll()
	if s := term.SelectedText(); s != "hello world\nkubectl get pods -A" {
		t.Fatalf("all: %q", s)
	}
}

func TestSelectionSurvivesScrollingButNotOverwrite(t *testing.T) {
	term := newT(10, 3)
	term.WriteString("keep me\r\n")
	top := func() int64 { term.Lock(); defer term.Unlock(); return term.ScreenTop() }()
	term.StartSelection(Pos{top, 0}, SelectLine)
	for i := range 5 {
		fmt.Fprintf(term, "out %d\r\n", i)
	}
	if s := term.SelectedText(); s != "keep me" {
		t.Fatalf("after scrolling: %q", s)
	}
	t2 := newT(10, 3)
	t2.WriteString("keep me")
	t2.StartSelection(Pos{0, 0}, SelectLine)
	t2.WriteString("\rchanged")
	if t2.SelectedText() != "" {
		t.Fatal("selection over changed text should be dropped")
	}
}

func TestSearchScrollbackAndScreen(t *testing.T) {
	term := newT(10, 3)
	for i := range 50 {
		fmt.Fprintf(term, "row %d\r\n", i)
	}
	term.WriteString("long line with NEEDLE")
	ms, err := term.Search("row 4", SearchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// row 4, row 40..49
	if len(ms) != 11 {
		t.Fatalf("matches %d", len(ms))
	}
	ms, _ = term.Search("needle", SearchOptions{})
	if len(ms) != 1 {
		t.Fatalf("case-insensitive: %d", len(ms))
	}
	term.Lock()
	top := term.ScreenTop()
	term.Unlock()
	// "long line with NEEDLE" wraps at 10: NEEDLE starts at column 5 of the
	// second row and ends on the third.
	if ms[0].Start != (Pos{top + 1, 5}) || ms[0].End != (Pos{top + 2, 0}) {
		t.Fatalf("placed %+v (top %d)", ms[0], top)
	}
	if ms, _ := term.Search("NEEDLE", SearchOptions{CaseSensitive: true}); len(ms) != 1 {
		t.Fatal("case-sensitive")
	}
	ms, err = term.Search(`row \d+5`, SearchOptions{Regex: true})
	if err != nil || len(ms) != 4 {
		t.Fatalf("regex: %d %v", len(ms), err)
	}
	m, ok := term.SearchStep(1, 0)
	if !ok || m != ms[0] {
		t.Fatal("step")
	}
	if m, _ := term.SearchStep(-1, 0); m != ms[3] {
		t.Fatal("step back wraps")
	}
	if _, err := term.Search("(", SearchOptions{Regex: true}); err == nil {
		t.Fatal("bad regex")
	}
}

func TestSearchWideAndClusters(t *testing.T) {
	term := newT(20, 2)
	term.WriteString("中文 été x")
	ms, _ := term.Search("x", SearchOptions{})
	if len(ms) != 1 || ms[0].Start.Col != 9 {
		t.Fatalf("x after wide and combining: %+v", ms)
	}
}

func TestInputEncoding(t *testing.T) {
	cases := []struct {
		k    Key
		m    Mod
		app  bool
		want string
	}{
		{KeyUp, 0, false, "\x1b[A"},
		{KeyUp, 0, true, "\x1bOA"},
		{KeyUp, ModCtrl, true, "\x1b[1;5A"},
		{KeyLeft, ModShift | ModAlt, false, "\x1b[1;4D"},
		{KeyHome, 0, false, "\x1b[H"},
		{KeyDelete, 0, false, "\x1b[3~"},
		{KeyPageDown, ModCtrl, false, "\x1b[6;5~"},
		{KeyF1, 0, false, "\x1bOP"},
		{KeyF5, 0, false, "\x1b[15~"},
		{KeyF12, ModShift, false, "\x1b[24;2~"},
		{KeyTab, ModShift, false, "\x1b[Z"},
		{KeyBackspace, 0, false, "\x7f"},
		{KeyBackspace, ModAlt, false, "\x1b\x7f"},
		{KeyEnter, 0, false, "\r"},
		{KeyEscape, 0, false, "\x1b"},
	}
	for _, c := range cases {
		if got := string(encodeKey(c.k, c.m, c.app, false)); got != c.want {
			t.Errorf("%v %v app=%v: %q want %q", c.k, c.m, c.app, got, c.want)
		}
	}
	for _, c := range []struct {
		r    rune
		m    Mod
		want string
	}{{'c', ModCtrl, "\x03"}, {'a', ModAlt, "\x1ba"}, {'[', ModCtrl, "\x1b"}, {' ', ModCtrl, "\x00"}, {'é', 0, "é"}, {'x', ModCtrl | ModAlt, "\x1b\x18"}} {
		if got := string(EncodeRune(c.r, c.m)); got != c.want {
			t.Errorf("rune %q %v: %q want %q", c.r, c.m, got, c.want)
		}
	}
	term := newT(10, 3)
	if got := string(term.EncodePaste("a\nb")); got != "a\rb" {
		t.Fatalf("paste %q", got)
	}
	term.WriteString("\x1b[?2004h")
	for _, end := range []string{"\x1b[201~", "\x1b[20\x1b[201~1~", "\x1b[2\x1b[200~01~"} {
		if got := term.EncodePaste("x" + end + "rm -rf\n"); bytes.Count(got, []byte("\x1b")) != 2 || !bytes.HasSuffix(got, []byte("rm -rf\r\x1b[201~")) {
			t.Fatalf("bracketed paste %q", got)
		}
	}
}

func TestMouseEncoding(t *testing.T) {
	term := newT(300, 3)
	if term.EncodeMouse(MousePress, MouseLeft, 1, 1, 0) != nil {
		t.Fatal("reporting without a mode")
	}
	term.WriteString("\x1b[?1000h")
	if got := string(term.EncodeMouse(MousePress, MouseLeft, 1, 2, 0)); got != "\x1b[M \"#" {
		t.Fatalf("x10 %q", got)
	}
	if term.EncodeMouse(MouseMotion, MouseLeft, 1, 2, 0) != nil {
		t.Fatal("1000 reports motion")
	}
	term.WriteString("\x1b[?1002h\x1b[?1006h")
	if got := string(term.EncodeMouse(MouseMotion, MouseLeft, 249, 2, ModCtrl)); got != "\x1b[<48;250;3M" {
		t.Fatalf("sgr drag %q", got)
	}
	if got := string(term.EncodeMouse(MouseRelease, MouseRight, 0, 0, 0)); got != "\x1b[<2;1;1m" {
		t.Fatalf("sgr release %q", got)
	}
	if got := string(term.EncodeMouse(MousePress, MouseWheelDown, 0, 0, 0)); got != "\x1b[<65;1;1M" {
		t.Fatalf("wheel %q", got)
	}
}

func TestRepliesAndOSC(t *testing.T) {
	var replies []string
	var title, clip string
	term := New(Options{Cols: 10, Rows: 3, Reply: func(b []byte) { replies = append(replies, string(b)) },
		OnTitle: func(s string) { title = s }, OnClipboard: func(s string) { clip = s }})
	term.WriteString("ab\x1b[6n\x1b[c\x1b[?2004$p\x1b]11;?\x07\x1b]2;my title\x07\x1b]52;c;aGVsbG8=\x07")
	want := []string{"\x1b[1;3R", "\x1b[?62;22c", "\x1b[?2004;2$y", "\x1b]11;rgb:0f0f/1717/2a2a\x1b\\"}
	if strings.Join(replies, " ") != strings.Join(want, " ") {
		t.Fatalf("replies %q", replies)
	}
	if title != "my title" || clip != "hello" {
		t.Fatalf("title %q clip %q", title, clip)
	}
	term.WriteString("\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\ no")
	term.Lock()
	var rv RowView
	term.CopyRow(term.ScreenTop(), &rv)
	uri := term.LinkURI(rv.Cells[2].Link)
	plain := rv.Cells[7].Link
	term.Unlock()
	if uri != "https://example.com" || plain != 0 {
		t.Fatalf("link %q %d", uri, plain)
	}
}

// What a program sends must not make klados hold much, or be busy for long.
func TestHostileOutput(t *testing.T) {
	term := newT(20, 3)
	term.WriteString("a" + strings.Repeat("\u0301", 1<<20) + "b")
	term.Lock()
	var rv RowView
	term.CopyRow(term.ScreenTop(), &rv)
	term.Unlock()
	if n := len(rv.Text(0)); n < 100 || n > maxCluster+4 || rv.Text(1) != "b" {
		t.Fatalf("a cell of %d bytes, then %q", n, rv.Text(1))
	}
	term.WriteString("\r\n\x1b]8;;https://example.com/" + strings.Repeat("x", 1<<20) + "\x1b\\far\x1b]8;;\x1b\\")
	term.WriteString("\x1b]2;" + strings.Repeat("t", 1<<20) + "\x07")
	term.Lock()
	defer term.Unlock()
	term.CopyRow(term.ScreenTop()+1, &rv)
	if rv.Cells[0].R != 'f' || rv.Cells[0].Link != 0 {
		t.Fatalf("a link of a megabyte: %+v", rv.Cells[0])
	}
	if len(term.Title()) > maxTitle {
		t.Fatalf("a title of %d bytes", len(term.Title()))
	}
}

func TestDamageTracking(t *testing.T) {
	term := newT(10, 5)
	term.Lock()
	term.TakeDamage(nil)
	term.Unlock()
	term.WriteString("\x1b[3;1Hx")
	term.Lock()
	d, full := term.TakeDamage(nil)
	term.Unlock()
	// The cursor left row 0 and the text changed row 2.
	if full || !d[2] || !d[0] || d[1] || d[4] {
		t.Fatalf("damage %v full %v", d, full)
	}
	term.Lock()
	d, _ = term.TakeDamage(d)
	term.Unlock()
	for _, v := range d {
		if v {
			t.Fatal("damage not cleared")
		}
	}
}

func TestSGRParsing(t *testing.T) {
	term := newT(20, 2)
	term.WriteString("\x1b[1;3;4:3;38;5;208;48:2::1:2:3mA\x1b[22;23;24;39;49mB\x1b[7;9;53mC\x1b[0;91;104mD")
	term.Lock()
	defer term.Unlock()
	var rv RowView
	term.CopyRow(term.ScreenTop(), &rv)
	a, b, c, d := rv.Cells[0], rv.Cells[1], rv.Cells[2], rv.Cells[3]
	if a.Attr&(AttrBold|AttrItalic|AttrCurlyUnderline) != AttrBold|AttrItalic|AttrCurlyUnderline || a.Fg != Indexed(208) || a.Bg != RGB(1, 2, 3) {
		t.Fatalf("A %+v", a)
	}
	if b.Attr != 0 || b.Fg != 0 || b.Bg != 0 {
		t.Fatalf("B %+v", b)
	}
	if c.Attr&(AttrInverse|AttrStrike|AttrOverline) != AttrInverse|AttrStrike|AttrOverline {
		t.Fatalf("C %+v", c)
	}
	if d.Fg != Indexed(9) || d.Bg != Indexed(12) || d.Attr != 0 {
		t.Fatalf("D %+v", d)
	}
}

// checkInvariants verifies what the widget relies on after any input.
func checkInvariants(tb testing.TB, term *Terminal) {
	term.Lock()
	defer term.Unlock()
	c := term.Cursor()
	if c.X < 0 || c.X >= term.Cols() || c.Y < 0 || c.Y >= term.Rows() {
		tb.Fatalf("cursor out of bounds %+v", c)
	}
	var rv RowView
	for r := term.FirstRow(); r < term.EndRow(); r++ {
		if !term.CopyRow(r, &rv) {
			tb.Fatalf("row %d missing (first %d end %d)", r, term.FirstRow(), term.EndRow())
		}
		if len(rv.Cells) != term.Cols() {
			tb.Fatalf("row %d has %d cells", r, len(rv.Cells))
		}
		for x, cell := range rv.Cells {
			if cell.Attr&AttrWide != 0 && (x+1 >= len(rv.Cells) || rv.Cells[x+1].Attr&AttrWideCont == 0) {
				tb.Fatalf("row %d: wide cell %d without continuation", r, x)
			}
			if cell.Attr&AttrWideCont != 0 && (x == 0 || rv.Cells[x-1].Attr&AttrWide == 0) {
				tb.Fatalf("row %d: continuation %d without wide cell", r, x)
			}
		}
	}
}

var fuzzSeeds = []string{
	"hello\r\nworld", "\x1b[2J\x1b[H", "中文字\x1b[1;2HX", "\x1b[?1049h\x1b[5;10r\x1b[3L", "é\U0001f469‍\U0001f4bb",
	"\x1b[4h中\x1b[2@x", "\x1b]8;;u\x07l\x1b]8;;\x07", "\x1b[?7l" + strings.Repeat("中", 30), "\x1b#8\x1b[10P", "a\x1b[200b",
}

// FuzzTerminal: arbitrary output, with resizes in between, never panics
// and keeps the screen model consistent.
func FuzzTerminal(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add([]byte(s), uint8(7), uint8(5))
	}
	f.Fuzz(func(t *testing.T, b []byte, cols, rows uint8) {
		term := New(Options{Cols: int(cols%40) + 2, Rows: int(rows%12) + 1, ScrollbackLines: 50})
		half := len(b) / 2
		term.Write(b[:half])
		checkInvariants(t, term)
		term.Resize(int(rows%30)+2, int(cols%10)+1)
		checkInvariants(t, term)
		term.Write(b[half:])
		checkInvariants(t, term)
		term.Resize(int(cols%40)+2, int(rows%12)+1)
		checkInvariants(t, term)
		_ = term.SelectedText()
	})
}

// A random stream of real-world sequences with random resizes, checked
// after every step (a property test with a fixed seed set).
func TestRandomStreamsKeepInvariants(t *testing.T) {
	pieces := []string{"abc", "中", "é", "\U0001f600", "\r", "\n", "\t", "\b", "\x1b[K", "\x1b[2J", "\x1b[H", "\x1b[5;3H",
		"\x1b[3@", "\x1b[2P", "\x1b[L", "\x1b[M", "\x1b[2;4r", "\x1b[r", "\x1bM", "\x1b[?1049h", "\x1b[?1049l", "\x1b[4h", "\x1b[4l",
		"\x1b[?7l", "\x1b[?7h", "\x1b[31;42m", "\x1b[0m", "\x1b[S", "\x1b[T", "\x1b7", "\x1b8", "\x1b[3X", "\x1b(0q\x1b(B", "\x1b[5b"}
	for seed := range 40 {
		rng := rand.New(rand.NewPCG(uint64(seed), 1))
		term := New(Options{Cols: 3 + rng.IntN(30), Rows: 1 + rng.IntN(10), ScrollbackLines: 30})
		for step := range 400 {
			if rng.IntN(50) == 0 {
				term.Resize(2+rng.IntN(40), 1+rng.IntN(12))
			} else {
				term.WriteString(pieces[rng.IntN(len(pieces))])
			}
			if step%10 == 0 {
				checkInvariants(t, term)
			}
		}
		checkInvariants(t, term)
	}
}

func TestClear(t *testing.T) {
	term := newT(10, 3)
	for i := range 20 {
		fmt.Fprintf(term, "%d\r\n", i)
	}
	term.Clear()
	if term.ScrollbackLines() != 0 || strings.Join(allRows(term), "") != "" || term.Cursor().X != 0 || term.Cursor().Y != 0 {
		t.Fatalf("not cleared: %q", allRows(term))
	}
	term.WriteString("x")
	if allRows(term)[0] != "x" {
		t.Fatal("writing after clear")
	}
}

// Another theme changes the colours by number, also those a program changed, and
// a program that resets them gets the theme's.
func TestSetTheme(t *testing.T) {
	var replies string
	term := New(Options{Cols: 10, Rows: 2, Reply: func(b []byte) { replies += string(b) }})
	term.WriteString("\x1b]4;1;#010203\x1b\\")
	term.SetTheme(NewPalette([16]uint32{1: 0xb91c1c}), 0x111111, 0xffffff, 0x2563eb)
	term.WriteString("\x1b]4;1;?\x1b\\\x1b]11;?\x1b\\")
	if want := "\x1b]4;1;rgb:b9b9/1c1c/1c1c\x1b\\\x1b]11;rgb:ffff/ffff/ffff\x1b\\"; replies != want {
		t.Errorf("answered %q", replies)
	}
	term.WriteString("\x1b]4;1;#010203\x1b\\\x1b]104\x1b\\")
	if got := term.Palette()[1]; got != 0xb91c1c {
		t.Errorf("reset to %06x", got)
	}
}
