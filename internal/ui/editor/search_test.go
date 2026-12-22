package editor

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/ui/editor/internal/sample"
)

func waitSearch(t *testing.T, s *Search, d *Doc) {
	t.Helper()
	done := make(chan struct{}, 1)
	s.Start(d, func() { done <- struct{}{} })
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("search did not finish")
	}
	if !s.Poll() {
		t.Fatal("no result")
	}
}

func TestSearchFindReplace(t *testing.T) {
	d, _ := newTestDoc("name: Web\nimage: web:1\n# web\nweb2: x\n")
	s := &Search{Query: Query{Text: "web"}}
	waitSearch(t, s, d)
	if len(s.Matches) != 4 || s.CountLabel(d.Primary(), d.TextVersion()) != "4 matches" {
		t.Fatalf("case-insensitive plain: %d %q", len(s.Matches), s.CountLabel(d.Primary(), d.TextVersion()))
	}
	s.Query.CaseSensitive, s.Query.WholeWord = true, true
	waitSearch(t, s, d)
	if len(s.Matches) != 2 {
		t.Fatalf("case and whole word: %d", len(s.Matches))
	}
	d.SetCursor(0, false)
	d.FindNext(s, false)
	if d.SelectedText() != "web" || s.CountLabel(d.Primary(), d.TextVersion()) != "1 of 2" {
		t.Fatalf("find next: %q %q", d.SelectedText(), s.CountLabel(d.Primary(), d.TextVersion()))
	}
	d.FindNext(s, false)
	d.FindNext(s, false) // wraps
	if d.Primary().From() != strings.Index(d.Text().String(), "web:") {
		t.Fatal("wrap around")
	}
	d.FindNext(s, true) // backward wraps to the last
	if d.Primary().From() != strings.Index(d.Text().String(), "# web")+2 {
		t.Fatalf("backward: %d", d.Primary().From())
	}
	s.Query = Query{Text: `(\w+): x`, Regexp: true}
	s.Replace = "$1: y"
	if n := d.ReplaceAll(s); n != 1 || !strings.Contains(d.Text().String(), "web2: y") {
		t.Fatalf("regexp replace all: %d %q", n, d.Text().String())
	}
	d.Undo()
	if !strings.Contains(d.Text().String(), "web2: x") {
		t.Fatal("replace all is one undo step")
	}
	s.Query = Query{Text: "("}
	if _, err := s.Query.Compile(); err != nil {
		t.Fatal("plain text is quoted")
	}
	s.Query.Regexp = true
	waitSearch(t, s, d)
	if !strings.HasPrefix(s.CountLabel(d.Primary(), d.TextVersion()), "invalid") {
		t.Fatal("bad regexp reported")
	}
	s.Query = Query{Text: "x"}
	d.SetCursor(0, false)
	if !d.ReplaceCurrent(s) || d.SelectedText() != "x" {
		t.Fatal("replace current first finds")
	}
	s.Replace = "z"
	d.ReplaceCurrent(s)
	if !strings.Contains(d.Text().String(), "web2: z") {
		t.Fatalf("replace current: %q", d.Text().String())
	}
}

func TestSelectOccurrences(t *testing.T) {
	d := parse(t, "a: x|y\nb: xy\nc: xy")
	d.SelectNextOccurrence()
	if d.SelectedText() != "xy" {
		t.Fatalf("word: %q", d.SelectedText())
	}
	d.SelectNextOccurrence()
	d.SelectNextOccurrence()
	d.SelectNextOccurrence() // all selected: no more
	if len(d.Selections()) != 3 {
		t.Fatalf("occurrences: %d", len(d.Selections()))
	}
	d.Type("q")
	if d.Text().String() != "a: q\nb: q\nc: q" {
		t.Fatalf("multi-cursor edit: %q", d.Text().String())
	}
	s := &Search{Query: Query{Text: "q"}}
	if d.SelectAllMatches(s) != 3 || len(d.Selections()) != 3 {
		t.Fatal("select all matches")
	}
}

func TestSearchCapped(t *testing.T) {
	d, _ := newTestDoc(strings.Repeat("a ", MaxMatches+10))
	s := &Search{Query: Query{Text: "a"}}
	waitSearch(t, s, d)
	if !s.Capped || s.CountLabel(Caret(0), d.TextVersion()) != "10000+ matches" {
		t.Fatalf("capped: %v %q", s.Capped, s.CountLabel(Caret(0), d.TextVersion()))
	}
	d.Type("b")
	if s.Current(d.TextVersion()) {
		t.Fatal("matches are stale after an edit")
	}
}

func BenchmarkSearchCount20MB(b *testing.B) {
	d := NewDoc(sample.Pods(20 << 20))
	for _, q := range []Query{{Text: "readinessProbe"}, {Text: `image: \S+:1\.4\d\.0`, Regexp: true}, {Text: "web"}} {
		b.Run(q.Text, func(b *testing.B) {
			d.flat.getLower(d.Text()) // the cached copies are made once per version
			for b.Loop() {
				_, _, _ = findAll(&d.flat, d.Text(), q, MaxMatches)
			}
		})
	}
}

// Next and previous go the same way whether the matches are counted, were too
// many to collect, or are still being looked for.
func TestFindNext_WithAndWithoutTheCount(t *testing.T) {
	src := sample.Pods(400_000)
	for _, q := range []Query{
		{Text: "WEB-1"}, {Text: "name", CaseSensitive: true}, {Text: "name", WholeWord: true}, {Text: `team-\d+`, Regexp: true},
	} {
		ready, cold := NewDoc(src), NewDoc(src)
		s := &Search{Query: q}
		waitSearch(t, s, ready)
		if !s.Ready(ready.TextVersion()) || s.Capped {
			t.Fatalf("%+v: ready %v, capped %v", q, s.Ready(ready.TextVersion()), s.Capped)
		}
		for i := range 30 {
			for _, d := range []*Doc{ready, cold} {
				search := s
				if d == cold {
					search = &Search{Query: q}
				}
				if i == 15 {
					d.SetCursor(d.Text().Len()/2, false)
				}
				if !d.FindNext(search, i < 5 || i > 20) {
					t.Fatalf("%+v: nothing found", q)
				}
			}
			if ready.Primary() != cold.Primary() {
				t.Fatalf("%+v, step %d: %+v with the count, %+v without", q, i, ready.Primary(), cold.Primary())
			}
		}
	}
}

func TestMatchesIn_PastTheCap(t *testing.T) {
	d := NewDoc(strings.Repeat("ab ab\n", MaxMatches))
	s := &Search{Query: Query{Text: "AB"}}
	waitSearch(t, s, d)
	if !s.Capped {
		t.Fatal("the cap is not reached")
	}
	for _, line := range []int{0, 10, MaxMatches/2 - 1, MaxMatches / 2, MaxMatches - 2} {
		from, to := d.Text().LineStart(line), d.Text().LineEnd(line+1)
		got := d.MatchesIn(s, from, to)
		want := []Match{{from, from + 2}, {from + 3, from + 5}, {from + 6, from + 8}, {from + 9, from + 11}}
		if !slices.Equal(got, want) {
			t.Fatalf("line %d: %v, want %v", line, got, want)
		}
	}
	// Another query: the matches on screen are those of the old one until it
	// has its own, but nothing is found by them.
	s.Query.Text = "b"
	if s.Ready(d.TextVersion()) {
		t.Fatal("ready for a query that was not searched for")
	}
}
