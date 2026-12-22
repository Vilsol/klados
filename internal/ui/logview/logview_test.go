package logview

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/logview/internal/sample"
	"github.com/Vilsol/klados/internal/ui/term"
)

// rig is a view on the goroutine of the test: what scans post runs in settle.
type rig struct {
	testing.TB
	*View
	posted chan func()
	news   int
}

func newRig(t testing.TB, limits Limits, cols, rows int) *rig {
	r := &rig{TB: t, posted: make(chan func(), 64)}
	r.View = NewView(NewStore(limits), func(fn func()) { r.posted <- fn }, func() { r.news++ })
	r.SetSize(cols, rows)
	return r
}

func (r *rig) settle() {
	r.Helper()
	for _, _, busy := r.Found(); busy; _, _, busy = r.Found() {
		select {
		case fn := <-r.posted:
			fn()
		case <-time.After(30 * time.Second):
			r.Fatal("the search does not end")
		}
	}
	r.Sync()
}

func (r *rig) add(texts ...string) {
	for _, text := range texts {
		r.S.Append(Line{Text: []byte(text)})
	}
	r.Sync()
}

func numbered(from, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("line %d", from+i)
	}
	return out
}

func textOfRow(r *Row) string {
	var b strings.Builder
	for x, c := range r.Cells {
		if c.Attr&term.AttrWideCont == 0 {
			b.WriteString(r.Text(x))
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func (r *rig) shown() []string {
	var out []string
	rows := r.Rows()
	for i := range rows {
		if rows[i].Line != nil {
			out = append(out, textOfRow(&rows[i]))
		}
	}
	return out
}

var noon = time.Date(2026, 12, 15, 12, 0, 0, 123456789, time.UTC)

func TestStoreReadsLines(t *testing.T) {
	s := NewStore(DefaultLimits)
	s.Append(Line{Prefix: "[app] ", Time: noon, Text: []byte("\x1b[31mred\x1b[0m plain\r")})
	s.Append(Line{Text: []byte("a\tb \x1b[2J\x07Größe 文")})
	s.Append(Line{Text: []byte("restarted"), Note: true})

	l, ok := s.Line(0)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "[app] red plain", l.Text)
	testza.AssertTrue(t, noon.Equal(l.Time) && l.ASCII && !l.Note)
	testza.AssertEqual(t, []term.Run{{}, {Off: 6, Fg: term.Indexed(1)}, {Off: 9}}, l.Runs)
	l, _ = s.Line(1)
	testza.AssertEqual(t, "a       b Größe 文", l.Text)
	testza.AssertTrue(t, l.Time.IsZero() && !l.ASCII && l.Runs == nil)
	l, _ = s.Line(2)
	testza.AssertTrue(t, l.Note)
	_, ok = s.Line(3)
	testza.AssertFalse(t, ok)
	_, ok = s.Line(-1)
	testza.AssertFalse(t, ok)
}

// However much is written, of coloured or of huge lines, no more is kept than
// the limits say, and the lines keep their numbers.
func TestStoreIsBounded(t *testing.T) {
	const mb = 1 << 20
	for name, line := range map[string]string{
		"short": "x", "coloured": strings.Repeat("\x1b[31mred\x1b[32mgreen", 40), "huge": strings.Repeat("x", mb+17),
	} {
		t.Run(name, func(t *testing.T) {
			s := NewStore(Limits{Lines: 20_000, Bytes: 8 * mb})
			lines := min(40*mb/len(line), 40_000)
			for i := range lines {
				s.Append(Line{Text: fmt.Appendf(nil, "%s %d", line, i)})
				if s.Bytes() > 10*mb || s.Len() > 20_000 {
					t.Fatalf("%d bytes in %d lines", s.Bytes(), s.Len())
				}
			}
			first, end := s.Range()
			testza.AssertEqual(t, int64(lines), end)
			testza.AssertEqual(t, int(first), s.Dropped())
			testza.AssertTrue(t, s.Len() > 1 && s.Full())
			for _, n := range []int64{first, end - 1} {
				l, _ := s.Line(n)
				testza.AssertTrue(t, strings.HasSuffix(l.Text, fmt.Sprintf(" %d", n)))
			}
			real := 0
			for _, c := range s.chunks {
				if c != nil {
					real += cap(c.text) + c.size
				}
			}
			testza.AssertTrue(t, real <= s.Bytes(), "what is kept is counted")
		})
	}
}

// Older lines go before the first one: no line gets another number, and what is
// on screen stays there.
func TestPrepend(t *testing.T) {
	r := newRig(t, Limits{Lines: 1000, Bytes: 64 << 20}, 40, 5)
	r.add(numbered(500, 100)...)
	r.ToStart()
	r.ScrollRows(3)
	before := r.shown()
	older := func(from, n int) (lines []Line) {
		for _, text := range numbered(from, n) {
			lines = append(lines, Line{Text: []byte(text)})
		}
		return lines
	}
	testza.AssertEqual(t, 300, r.S.Prepend(older(200, 300)))
	r.Sync()
	testza.AssertEqual(t, before, r.shown())
	testza.AssertFalse(t, r.Follow())
	first, _ := r.S.Range()
	testza.AssertEqual(t, int64(-300), first)
	r.ToStart()
	testza.AssertEqual(t, "line 200", r.shown()[0])

	// There is room for the newest 600 of these, and then for none.
	testza.AssertEqual(t, 600, r.S.Prepend(older(-1000, 1200)))
	r.ToStart()
	testza.AssertEqual(t, "line -400", r.shown()[0])
	testza.AssertTrue(t, r.S.Full())
	testza.AssertEqual(t, 0, r.S.Prepend(older(0, 10)))

	// New ones push them out again, with their memory.
	r.add(numbered(600, 5000)...)
	first, end := r.S.Range()
	testza.AssertEqual(t, int64(5100), end)
	l, _ := r.S.Line(first)
	testza.AssertEqual(t, fmt.Sprintf("line %d", 500+first), l.Text)
}

func TestFollow(t *testing.T) {
	r := newRig(t, Limits{Lines: 100, Bytes: 1 << 30}, 40, 5)
	r.add(numbered(0, 3)...)
	r.ScrollRows(-1)
	testza.AssertTrue(t, r.Follow(), "there is nothing to scroll to")
	r.add(numbered(3, 17)...)
	testza.AssertEqual(t, numbered(15, 5), r.shown())

	r.ScrollRows(-4)
	testza.AssertFalse(t, r.Follow())
	was := r.Drawn()
	r.add(numbered(20, 7)...)
	testza.AssertEqual(t, numbered(11, 5), r.shown(), "new lines do not move what the user reads")
	testza.AssertEqual(t, was, r.Drawn(), "and nothing is drawn again")
	testza.AssertEqual(t, 7, r.New())
	r.ScrollRows(6)
	testza.AssertEqual(t, 5, r.New(), "two of them are in view now")
	r.ScrollRows(-6)
	testza.AssertEqual(t, 5, r.New())

	r.ScrollRows(1000)
	testza.AssertTrue(t, r.Follow())
	testza.AssertEqual(t, 0, r.New())
	r.add("last")
	testza.AssertEqual(t, "last", r.shown()[4])

	// What the user reads goes at last, and they get the oldest line there is.
	r.ScrollRows(-20)
	r.add(numbered(28, 200)...)
	first, _ := r.S.Range()
	testza.AssertEqual(t, numbered(int(first), 5), r.shown())
	testza.AssertTrue(t, r.AtStart() && !r.Follow())
	r.ToEnd()
	testza.AssertEqual(t, "line 227", r.shown()[4])
}

func TestWrap(t *testing.T) {
	r := newRig(t, DefaultLimits, 30, 6)
	r.SetWrap(true)
	r.SetLevels(false)
	r.add("0123456789012345678901234567890123456789", "short", "", "文文文文文文文文文文文文文文文文", "end")
	testza.AssertEqual(t, []string{"0123456789", "short", "", strings.Repeat("文", 15), "文", "end"}, r.shown())
	r.ScrollRows(-1)
	testza.AssertEqual(t, "012345678901234567890123456789", r.shown()[0])
	testza.AssertFalse(t, r.Follow())
	r.ScrollRows(1)
	testza.AssertTrue(t, r.Follow())

	// The further rows of a line with a time begin below its text.
	r = newRig(t, DefaultLimits, 50, 4)
	r.SetWrap(true)
	r.SetTimestamps(true)
	r.S.Append(Line{Time: noon, Text: []byte(strings.Repeat("abcdefghij", 5))})
	r.Sync()
	testza.AssertEqual(t, []string{
		"2026-12-15 12:00:00.123 abcdefghijabcdefghijabcdef", strings.Repeat(" ", 24) + "ghijabcdefghijabcdefghij",
	}, r.shown())

	// Another width, or a time before them: the top row begins with what it
	// began with, or has it.
	r = newRig(t, DefaultLimits, 10, 2)
	r.SetWrap(true)
	r.S.Append(Line{Time: noon, Text: []byte(strings.Repeat("0123456789", 8))})
	r.add("end")
	r.ToStart()
	r.ScrollRows(5)
	r.SetSize(20, 2)
	testza.AssertEqual(t, int64(0), r.top)
	testza.AssertEqual(t, 2, r.sub)
	r.SetTimestamps(true)
	testza.AssertEqual(t, 3, r.sub)

	// Not wrapped, the view moves sideways, up to the end of what is in view.
	r = newRig(t, DefaultLimits, 50, 4)
	r.SetTimestamps(true)
	r.S.Append(Line{Time: noon, Text: []byte(strings.Repeat("abcdefghij", 5))})
	r.Sync()
	r.ScrollLeft(10)
	testza.AssertEqual(t, "12:00:00.123 abcdefghijabcdefghijabcdefghijabcdef", r.shown()[0][1:])
	r.ScrollLeft(1000)
	testza.AssertEqual(t, 24, r.Left())
}

func TestSearch(t *testing.T) {
	r := newRig(t, DefaultLimits, 60, 5)
	for i := range 100 {
		level := "info"
		if i%10 == 3 {
			level = "ERROR"
		}
		r.add(fmt.Sprintf("%s Größe %d", level, i))
	}
	r.Search(Query{Text: "error"})
	_, _, busy := r.Found()
	testza.AssertTrue(t, busy)
	r.settle()
	at, lines, _ := r.Found()
	testza.AssertEqual(t, [2]int{0, 10}, [2]int{at, lines})
	testza.AssertEqual(t, 1, r.news)

	// From where the user is, and round.
	r.ScrollTo(50)
	r.Step(false)
	at, _, _ = r.Found()
	testza.AssertEqual(t, 6, at)
	r.Step(true)
	r.Step(true)
	at, _, _ = r.Found()
	testza.AssertEqual(t, 4, at)
	testza.AssertEqual(t, "ERROR Größe 33", r.shown()[1])
	row := r.Rows()[1]
	marks, now := r.Marks(&row)
	testza.AssertEqual(t, [][2]int{{0, 5}}, marks)
	testza.AssertTrue(t, now)
	for range 7 {
		r.Step(false)
	}
	at, _, _ = r.Found()
	testza.AssertEqual(t, 1, at)

	// Only what was found, also of what comes later, new or older.
	r.SetOnly(true)
	r.ToEnd()
	testza.AssertEqual(t, "ERROR Größe 93", r.shown()[4])
	testza.AssertEqual(t, 10, r.Lines())
	r.add("nothing", "an error at last")
	testza.AssertEqual(t, "an error at last", r.shown()[4])
	r.S.Prepend([]Line{{Text: []byte("the first error")}, {Text: []byte("fine")}})
	r.settle()
	r.settle()
	r.ToStart()
	testza.AssertEqual(t, "the first error", r.shown()[0])
	testza.AssertEqual(t, 12, r.Lines())

	// Enter right after the last letter: it goes there once it is known where.
	r.ToEnd()
	r.Search(Query{Text: "error"})
	r.Step(true)
	r.Step(true)
	at, _, _ = r.Found()
	testza.AssertEqual(t, 0, at)
	r.settle()
	at, _, _ = r.Found()
	testza.AssertEqual(t, 11, at)

	// Another query: the lines of the one before stay until it is known.
	r.Search(Query{Text: "größe [0-9]$", Regexp: true})
	testza.AssertEqual(t, 12, r.Lines())
	r.settle()
	testza.AssertEqual(t, 10, r.Lines())
	row = r.Rows()[4]
	marks, _ = r.Marks(&row)
	testza.AssertEqual(t, [][2]int{{5, 12}}, marks, "in cells, not bytes")

	r.Search(Query{Text: "(", Regexp: true})
	testza.AssertNotNil(t, r.Err())
	testza.AssertEqual(t, 104, r.Lines())
	r.Search(Query{Text: "ERROR", CaseSensitive: true})
	r.Search(Query{})
	testza.AssertEqual(t, 104, r.Lines())
	_, lines, busy = r.Found()
	testza.AssertTrue(t, lines == 0 && !busy)
}

func TestSelect(t *testing.T) {
	r := newRig(t, DefaultLimits, 40, 5)
	r.SetLevels(false)
	r.S.Append(Line{Time: noon, Text: []byte("GET /api/v1 took 12ms")})
	r.add("文字 und 👩‍💻 mehr", "", "last")
	at := func(row, col int) Pos { return r.PosAt(&r.Rows()[row], col) }

	r.Select(at(0, 14), at(1, 1), Cells)
	testza.AssertEqual(t, "ok 12ms\n文", strings.Replace(r.SelectedText(), "ook", "ok", 1))
	r.Select(at(1, 1), at(0, 14), Cells)
	testza.AssertEqual(t, "ok 12ms\n文", strings.Replace(r.SelectedText(), "ook", "ok", 1), "in either order")
	r.Select(at(0, 6), at(0, 6), Words)
	testza.AssertEqual(t, "api", r.SelectedText())
	r.Select(at(0, 6), at(0, 0), Words)
	testza.AssertEqual(t, "GET /api", r.SelectedText())
	r.Select(at(1, 9), at(1, 9), Cells)
	testza.AssertEqual(t, "👩‍💻", r.SelectedText())
	r.Select(at(3, 0), at(1, 3), WholeLines)
	testza.AssertEqual(t, "文字 und 👩‍💻 mehr\n\nlast", r.SelectedText())
	row := r.Rows()[2]
	from, to, ok := r.SelectedCols(&row)
	testza.AssertTrue(t, ok && from == 0 && to == 1, "an empty line shows that it is selected")

	// With its time, the same text is selected.
	r.Select(at(0, 4), at(0, 10), Cells)
	r.SetTimestamps(true)
	testza.AssertEqual(t, "/api/v1", r.SelectedText())
	r.SelectAll()
	testza.AssertEqual(t, "2026-12-15 12:00:00.123 GET /api/v1 took 12ms\n文字 und 👩‍💻 mehr\n\nlast", r.SelectedText())
	r.Unselect()
	testza.AssertEqual(t, "", r.SelectedText())

	// By the keyboard, from the last line in view up.
	r.SelectLines(-1)
	r.SelectLines(-1)
	r.SelectLines(-1)
	r.SelectLines(1)
	testza.AssertEqual(t, "\nlast", r.SelectedText())
}

func TestLevels(t *testing.T) {
	for text, want := range map[string]string{
		"level=error msg=x": "error", `{"level":"warn"}`: "warn", "INFO start error": "INFO", "terror informed": "",
		"E1203 err=nil": "err", "x debugging": "",
	} {
		got := ""
		if runs := levelRuns(text); runs != nil {
			got = text[runs[len(runs)-2].Off:runs[len(runs)-1].Off]
		}
		testza.AssertEqual(t, want, got, text)
	}
}

// TestLikeOneLongPage does things at random and compares the rows with those
// cut from a list of all rows of all lines.
func TestLikeOneLongPage(t *testing.T) {
	for seed := range uint64(12) {
		rnd := rand.New(rand.NewPCG(seed, 1))
		r := newRig(t, Limits{Lines: 300, Bytes: 1 << 30}, 20, 7)
		n := 0
		for step := range 300 {
			switch rnd.IntN(12) {
			case 0, 1, 2:
				for range rnd.IntN(60) {
					r.S.Append(Line{Text: fmt.Appendf(nil, "%d %s", n, strings.Repeat("ab 文", rnd.IntN(12)))})
					n++
				}
				r.Sync()
			case 3:
				r.S.Prepend([]Line{{Text: []byte("older")}, {Text: []byte("older, and longer than a row is")}})
				r.Sync()
			case 4, 5:
				r.ScrollRows(rnd.IntN(40) - 20)
			case 6:
				r.ScrollTo(rnd.IntN(320) - 10)
			case 7:
				r.SetWrap(!r.Wrap())
			case 8:
				r.SetSize(5+rnd.IntN(40), 1+rnd.IntN(12))
			case 9:
				r.Search(Query{Text: fmt.Sprint(rnd.IntN(10))})
				r.settle()
			case 10:
				r.SetOnly(!r.Only())
			case 11:
				r.Step(rnd.IntN(2) == 0)
			}
			r.settle()

			var all []string
			top := -1
			for i := range r.Lines() {
				d := r.decode(r.line(i))
				for sub := range d.starts {
					if d.num == r.top && sub == r.sub {
						top = len(all)
					}
					all = append(all, fmt.Sprint(d.num, "/", sub))
				}
			}
			var got []string
			rows := r.Rows()
			for i := range rows {
				if rows[i].Line != nil {
					got = append(got, fmt.Sprint(rows[i].Number(), "/", rows[i].Sub))
				}
			}
			if len(all) == 0 {
				testza.AssertLen(t, got, 0)
				continue
			}
			if top < 0 {
				t.Fatalf("seed %d, step %d: the first row is %d/%d, which is not there", seed, step, r.top, r.sub)
			}
			if want := all[top:min(top+r.page, len(all))]; fmt.Sprint(want) != fmt.Sprint(got) {
				t.Fatalf("seed %d, step %d: shows %v, not %v", seed, step, got, want)
			}
			if r.Follow() && top != max(len(all)-r.page, 0) {
				t.Fatalf("seed %d, step %d: follows from row %d of %d", seed, step, top, len(all))
			}
		}
	}
}

func BenchmarkMillionLines(b *testing.B) {
	var lines []Line
	for i := range 1_000_000 {
		text := sample.Line(nil, i, false)
		lines = append(lines, Line{Time: noon.Add(time.Duration(i) * time.Millisecond), Text: text[:len(text)-1]})
	}
	limits := Limits{Lines: 2_000_000, Bytes: 1 << 30}
	var s *Store
	b.Run("append", func(b *testing.B) {
		for b.Loop() {
			s = NewStore(limits)
			for _, l := range lines {
				s.Append(l)
			}
		}
		runtime.GC()
		b.ReportMetric(float64(s.Bytes())/1e6, "MB")
	})
	r := newRig(b, limits, 480, 120)
	r.View.S = s
	b.Run("search", func(b *testing.B) {
		for b.Loop() {
			r.Search(Query{Text: `items/9\d\d`, Regexp: true})
			r.settle()
		}
	})
	b.Run("page, wrapped", func(b *testing.B) {
		b.ReportAllocs()
		r.SetWrap(true)
		r.ToStart()
		for b.Loop() {
			r.ScrollRows(120)
			r.Rows()
		}
	})
	b.Run("follow", func(b *testing.B) {
		b.ReportAllocs()
		r.ToEnd()
		for i := 0; b.Loop(); i++ {
			for j := range 170 { // 10,000 lines a second
				s.Append(lines[(i*170+j)%len(lines)])
			}
			r.Sync()
			r.Rows()
		}
	})
}
