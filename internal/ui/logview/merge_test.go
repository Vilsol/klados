package logview

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

func at(ms int, from int, text string) Line {
	return Line{From: from, Time: noon.Add(time.Duration(ms) * time.Millisecond), Text: []byte(text)}
}

func (r *rig) all() []string {
	out := []string{}
	first, end := r.S.Range()
	for n := first; n < end; n++ {
		l, _ := r.S.Line(n)
		out = append(out, l.Text)
	}
	return out
}

func TestMergeByTime(t *testing.T) {
	r := newRig(t, DefaultLimits, 40, 3)
	r.Merge([]Line{at(10, 1, "a10"), at(30, 1, "a30")})
	r.S.Append(Line{Text: []byte("a note"), Note: true})
	testza.AssertEqual(t, 4, r.Merge([]Line{at(5, 2, "b5"), at(10, 2, "b10"), {From: 2, Text: []byte("b, no time")}, at(40, 2, "b40")}))
	testza.AssertEqual(t, []string{"b5", "a10", "b10", "b, no time", "a30", "a note", "b40"}, r.all())
	r.Merge([]Line{at(30, 2, "b30")})
	testza.AssertEqual(t, []string{"b5", "a10", "b10", "b, no time", "a30", "a note", "b30", "b40"}, r.all())
}

// TestMergeStays: what the user looks at, looks for, has selected and opened is
// where it was, whatever comes before it.
func TestMergeStays(t *testing.T) {
	r := newRig(t, DefaultLimits, 40, 3)
	for i := range 20 {
		r.S.Append(at(10*i, 1, fmt.Sprintf(`{"a":%d}`, i)))
	}
	r.Sync()
	first, _ := r.S.Range()
	r.Search(Query{Text: `:1`})
	r.settle()
	r.Step(false) // to 1
	r.Step(false) // to 10
	r.Select(Pos{Line: first + 11}, Pos{Line: first + 11}, WholeLines)
	r.Open(first+11, true)
	r.ScrollTo(10)
	before := r.shown()
	testza.AssertEqual(t, []string{`{"a":10}`, `{"a":11}`, "  a: 11"}, before)

	r.Search(Query{Text: `:1`}) // the merge comes while it looks
	r.Merge([]Line{at(-5, 2, `{"b":1}`), at(5, 2, `{"b":1}`), at(101, 2, "between"), at(500, 2, "last")})
	r.settle()
	r.settle() // the lines before the first one have it look again
	r.ScrollRows(-1)
	r.ScrollRows(1)
	testza.AssertEqual(t, []string{`{"a":10}`, "between", `{"a":11}`}, r.shown())
	testza.AssertEqual(t, `{"a":11}`, r.SelectedText())
	_, found, _ := r.Found()
	testza.AssertEqual(t, 13, found)
	r.SetOnly(true)
	r.ToStart()
	testza.AssertEqual(t, []string{`{"b":1}`, `{"b":1}`, `{"a":1}`}, r.shown())
}

func TestMergeKeepsToTheLimits(t *testing.T) {
	r := newRig(t, Limits{Lines: 100, Bytes: 1 << 30}, 40, 3)
	for i := range 150 {
		r.Merge([]Line{at(i, 1, fmt.Sprint(i))})
	}
	first := r.all()[0]
	r.Merge([]Line{at(-1, 2, "long before"), at(140, 2, "now")})
	testza.AssertEqual(t, first, r.all()[0], "a line from before those that were dropped")
	testza.AssertTrue(t, slices.Contains(r.all(), "now"))
	testza.AssertTrue(t, r.S.Len() <= 100)
}

func TestHiddenLines(t *testing.T) {
	r := newRig(t, DefaultLimits, 40, 3)
	for i := range 10 {
		r.S.Append(at(i, 1+i%2, fmt.Sprint("line ", i)))
	}
	r.Sync()
	r.Hide(map[int]bool{2: true})
	testza.AssertEqual(t, []string{"line 4", "line 6", "line 8"}, r.shown())
	r.S.Append(at(11, 2, "line 11"))
	r.S.Append(at(12, 1, "line 12"))
	r.Sync()
	testza.AssertEqual(t, []string{"line 6", "line 8", "line 12"}, r.shown())
	r.Search(Query{Text: "line"})
	r.settle()
	_, found, _ := r.Found()
	testza.AssertEqual(t, 6, found, "what is hidden is not found")
	r.Merge([]Line{at(7, 1, "line 7b"), at(9, 2, "line 9b")})
	testza.AssertEqual(t, []string{"line 7b", "line 8", "line 12"}, r.shown())
	_, found, _ = r.Found()
	testza.AssertEqual(t, 7, found)
	r.SelectAll()
	testza.AssertFalse(t, strings.Contains(r.SelectedText(), "line 9"))
	r.Hide(nil)
	testza.AssertEqual(t, []string{"line 9b", "line 11", "line 12"}, r.shown())
}

// TestMergeLikeASort merges at random and compares with a stable sort.
func TestMergeLikeASort(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		r := newRig(t, DefaultLimits, 40, 5)
		type entry struct {
			at   int
			text string
		}
		var want []entry
		clock := [3]int{100, 100, 100}
		for step := range 30 {
			from := rnd.IntN(3)
			var lines []Line
			for i := range 1 + rnd.IntN(5) {
				clock[from] += rnd.IntN(20)
				text := fmt.Sprint(from, " ", step, " ", i)
				lines = append(lines, at(clock[from], from, text))
				want = append(want, entry{clock[from], text})
			}
			r.Merge(lines)
			if rnd.IntN(4) == 0 {
				r.Hide(map[int]bool{rnd.IntN(4): true})
			}
			if rnd.IntN(4) == 0 {
				r.Search(Query{Text: fmt.Sprint(" ", rnd.IntN(5))})
			}
		}
		slices.SortStableFunc(want, func(a, b entry) int { return a.at - b.at })
		var texts []string
		for _, e := range want {
			texts = append(texts, e.text)
		}
		testza.AssertEqual(t, texts, r.all())
		r.settle()
		first, _ := r.S.Range()
		var found []int64
		for i, e := range want {
			if from := int(e.text[0] - '0'); !r.View.shown.hidden[from] && strings.Contains(e.text, r.Query().Text) && r.Query().Text != "" {
				found = append(found, first+int64(i))
			}
		}
		testza.AssertEqual(t, len(found), len(r.search.lines))
		for i := range found {
			testza.AssertEqual(t, found[i], r.search.lines[i])
		}
	}
}

func BenchmarkMerge(b *testing.B) {
	r := newRig(b, DefaultLimits, 200, 100)
	text := strings.Repeat("a line of a log ", 8)
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		from := n % 20
		lines := make([]Line, 40)
		for i := range lines {
			lines[i] = at(n/20*16+i*16/40, from, text)
		}
		r.Merge(lines)
		n++
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(n*40), "ns/line")
}
