package logview

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/internal/sample"
)

func rowText(r Row) string {
	var b strings.Builder
	for x, c := range r.View.Cells {
		if c.Attr&terminal.AttrWideCont != 0 {
			continue
		}
		b.WriteString(r.View.Text(x))
	}
	return strings.TrimRight(b.String(), " ")
}

func TestAppendSplitsLinesStylesAndTimestamps(t *testing.T) {
	s := NewStore(0, true)
	s.Append([]byte("2026-12-15T08:00:00.123456789Z \x1b[31mred\x1b[0m plain\r\n2026-12-15T08:00:01Z a\tb\nno stamp"))
	s.Append([]byte(" continued\n[sidecar] 2026-12-15T08:00:02Z proxied\n"))
	if l, _ := s.Line(3); l.Text != "[sidecar] proxied" || l.TS.Second() != 2 {
		t.Fatalf("container prefix: %+v", l)
	}
	if s.Len() != 4 {
		t.Fatalf("%d lines", s.Len())
	}
	l, _ := s.Line(0)
	if l.Text != "red plain" || l.TS.Nanosecond() != 123456789 || len(l.Runs) != 2 || l.Runs[0].Fg != terminal.Indexed(1) {
		t.Fatalf("line 0 %+v", l)
	}
	l, _ = s.Line(1)
	if l.Text != "a       b" || l.Runs != nil {
		t.Fatalf("tab not expanded or spurious runs: %+v", l)
	}
	l, _ = s.Line(2)
	if l.Text != "no stamp continued" || !l.TS.IsZero() {
		t.Fatalf("line 2 %+v", l)
	}
}

func TestCapDropsOldestKeepsNumbering(t *testing.T) {
	s := NewStore(1000, false)
	for i := range 5000 {
		fmt.Fprintf(writer{s}, "line %d\n", i)
	}
	first, end := s.Range()
	if end != 5000 || end-first > 1000 {
		t.Fatalf("range %d..%d", first, end)
	}
	l, _ := s.Line(first)
	if l.Text != fmt.Sprintf("line %d", first) {
		t.Fatalf("first kept %q", l.Text)
	}
}

type writer struct{ s *Store }

func (w writer) Write(b []byte) (int, error) { w.s.Append(b); return len(b), nil }

func waitDone(t *testing.T, ch chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatal("scan did not finish")
	}
}

func TestFilterSearchFollowWrap(t *testing.T) {
	s := NewStore(0, true)
	s.Append(sample.Lines(10_000, true))
	v := NewView(s)
	v.Cols, v.Wrap = 80, true
	v.SetPage(20)
	v.Sync()
	rows := v.Rows(nil, 20)
	last, _ := s.Line(9999)
	if rows[19].Line != 9999 || !strings.HasSuffix(rowText(rows[19]), last.Text[max(0, len(last.Text)-20):]) {
		t.Fatalf("follow shows the end: last row line %d %q", rows[19].Line, rowText(rows[19]))
	}
	if !strings.HasPrefix(rowText(rows[19]), "2026-12-15 08:06:09.963") && rows[19].Sub == 0 {
		t.Fatalf("timestamp prefix: %q", rowText(rows[19]))
	}
	done := make(chan struct{}, 1)
	if err := v.SetFilter(Query{Text: "ERROR"}, func() { done <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	waitDone(t, done)
	n := 0
	for i := range 10_000 {
		l, _ := s.Line(int64(i))
		if strings.Contains(strings.ToLower(l.Text), "error") {
			n++
		}
	}
	if v.VisibleLen() != n || n == 0 {
		t.Fatalf("filter shows %d, want %d", v.VisibleLen(), n)
	}
	// New lines are filtered as they arrive.
	s.Append([]byte("2026-12-15T09:00:00Z ERROR late\n2026-12-15T09:00:00Z fine\n"))
	v.Sync()
	if v.VisibleLen() != n+1 {
		t.Fatalf("after append %d", v.VisibleLen())
	}
	if err := v.SetSearch(Query{Text: `took=\d{3}ms`, Regex: true}, func() { done <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	waitDone(t, done)
	ms, _, _, _, _ := v.SearchState()
	for _, m := range ms {
		if !v.inFilter(m.Line) {
			t.Fatal("a search match outside the filter")
		}
	}
	m, ok := v.SearchStep(1)
	if !ok || v.Follow {
		t.Fatal("search step leaves follow mode")
	}
	rows = v.Rows(rows, 20)
	found := false
	for _, r := range rows {
		if r.Line == m.Line && len(v.MatchCells(r)) > 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("current match not on screen or not highlighted")
	}
	if err := v.SetFilter(Query{Text: "(", Regex: true}, nil); err == nil {
		t.Fatal("bad regexp accepted")
	}
}

func TestWrapOffScrollsSideways(t *testing.T) {
	s := NewStore(0, false)
	s.Append([]byte(strings.Repeat("0123456789", 30) + "\n"))
	v := NewView(s)
	v.Cols, v.Wrap = 50, false
	v.SetPage(5)
	v.Sync()
	rows := v.Rows(nil, 1)
	if rowText(rows[0]) != strings.Repeat("0123456789", 5) {
		t.Fatalf("%q", rowText(rows[0]))
	}
	v.ScrollX = 5
	rows = v.Rows(rows, 1)
	if !strings.HasPrefix(rowText(rows[0]), "56789") {
		t.Fatalf("scrolled %q", rowText(rows[0]))
	}
	v.Wrap = true
	v.ScrollX = 0
	rows = v.Rows(rows, 7)
	if rows[5].Line != 0 || rows[6].Line != -1 {
		t.Fatalf("300 cells at 50 wrap into 6 rows: %+v", rows[5].Line)
	}
}

func TestSelectionCopy(t *testing.T) {
	s := NewStore(0, true)
	s.Append([]byte("2026-12-15T08:00:00Z first line\n2026-12-15T08:00:01Z second line\n2026-12-15T08:00:02Z third\n"))
	v := NewView(s)
	v.Cols, v.Wrap, v.Timestamps = 80, true, false
	v.SetPage(10)
	v.Sync()
	v.StartSelection(Pos{0, 6}, false)
	v.ExtendSelection(Pos{1, 5})
	if got := v.SelectedText(); got != "line\nsecond" {
		t.Fatalf("%q", got)
	}
	v.StartSelection(Pos{2, 0}, true)
	if got := v.SelectedText(); got != "third" {
		t.Fatalf("%q", got)
	}
	v.Timestamps = true
	v.SelectAll()
	if got := v.SelectedText(); !strings.HasPrefix(got, "2026-12-15 08:00:00.000 first line\n") || strings.Count(got, "\n") != 2 {
		t.Fatalf("%q", got)
	}
}

// TestMillionLines is the log view's scale target: a million lines (about
// 140 MB) appended, filtered, searched and scrolled, with the times it
// takes.
func TestMillionLines(t *testing.T) {
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	data := sample.Lines(1_000_000, true)
	s := NewStore(0, true)
	start := time.Now()
	for len(data) > 0 {
		n := min(len(data), 32<<10)
		s.Append(data[:n])
		data = data[n:]
	}
	ingest := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&m1)
	if s.Len() != 1_000_000 {
		t.Fatalf("%d lines", s.Len())
	}
	v := NewView(s)
	v.Cols, v.Wrap = 200, true
	v.SetPage(60)
	start = time.Now()
	v.Sync()
	rows := v.Rows(nil, 60)
	frame := time.Since(start)
	done := make(chan struct{}, 1)
	start = time.Now()
	_ = v.SetFilter(Query{Text: "error"}, func() { done <- struct{}{} })
	waitDone(t, done)
	filter := time.Since(start)
	filtered := v.VisibleLen()
	start = time.Now()
	_ = v.SetSearch(Query{Text: `items/9\d\d`, Regex: true}, func() { done <- struct{}{} })
	waitDone(t, done)
	search := time.Since(start)
	ms, _, _, _, _ := v.SearchState()
	_ = v.SetFilter(Query{}, nil)
	start = time.Now()
	for range 100 {
		v.ScrollRows(-500, 60)
		rows = v.Rows(rows, 60)
	}
	scroll := time.Since(start) / 100
	t.Logf("1,000,000 lines: ingest %v (%.0f MB/s), %.0f MB heap; last page %v; filter %v (%d of 1,000,000 lines); regexp search %v (%d matches); 500-row scroll + page %v",
		ingest, float64(s.Bytes())/(1<<20)/ingest.Seconds(), float64(m1.HeapInuse-m0.HeapInuse)/(1<<20), frame, filter, filtered, search, len(ms), scroll)
}

func TestConcurrentAppendAndRead(t *testing.T) {
	s := NewStore(5000, true)
	v := NewView(s)
	v.Cols, v.Wrap = 60, true
	v.SetPage(20)
	done := make(chan struct{}, 4)
	_ = v.SetFilter(Query{Text: "info"}, func() { done <- struct{}{} })
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 20_000 {
			s.Append(sample.Line(nil, i, true))
		}
	}()
	for range 200 {
		v.Sync()
		v.Rows(nil, 20)
		_ = v.SetSearch(Query{Text: "request"}, nil)
	}
	wg.Wait()
	v.Sync()
}

func TestLevelColours(t *testing.T) {
	for _, c := range []struct {
		text string
		from int
		col  terminal.Color
	}{
		{"level=error msg=x", 6, terminal.Indexed(9)},
		{`{"level":"warn","msg":"terror"}`, 10, terminal.Indexed(11)},
		{"2026 INFO started", 5, terminal.Indexed(10)},
		{"interrupted errors", -1, 0},
	} {
		runs := levelRuns(c.text)
		if c.from < 0 {
			if runs != nil {
				t.Fatalf("%q coloured: %+v", c.text, runs)
			}
			continue
		}
		found := false
		for _, r := range runs {
			if int(r.Off) == c.from && r.Fg == c.col {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q: %+v", c.text, runs)
		}
	}
}
