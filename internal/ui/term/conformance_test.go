package term

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/Vilsol/klados/internal/ui/term/internal/corpus"
)

// screenRows renders the screen as the corpus compares it.
func screenRows(t *Terminal) []string {
	t.Lock()
	defer t.Unlock()
	var out []string
	var rv RowView
	for y := 0; y < t.rows; y++ {
		t.CopyRow(t.ScreenTop()+int64(y), &rv)
		var b strings.Builder
		for x := range rv.Cells {
			if rv.Cells[x].Attr&AttrWideCont != 0 {
				continue
			}
			b.WriteString(rv.Text(x))
		}
		out = append(out, corpus.Normalise(b.String()))
	}
	return out
}

// loadCorpus reads the tmux goldens and applies the hand overrides (cases
// where this emulator follows xterm and tmux differs).
func loadCorpus(tb testing.TB) []corpus.Case {
	tb.Helper()
	cases, err := corpus.Load("testdata/conformance.txt")
	if err != nil {
		tb.Fatal(err)
	}
	over, err := corpus.Load("testdata/conformance.override")
	if err != nil {
		tb.Fatal(err)
	}
	byName := map[string]corpus.Case{}
	for _, c := range over {
		byName[c.Name] = c
	}
	for i, c := range cases {
		if o, ok := byName[c.Name]; ok {
			o.Input = c.Input
			cases[i] = o
		}
	}
	return cases
}

func runCase(c corpus.Case) (rows []string, x, y int) {
	t := New(Options{Cols: c.Cols, Rows: c.Rows})
	t.WriteString(c.Input)
	cur := t.Cursor()
	return screenRows(t), cur.X, cur.Y
}

// rowMatches compares a row with the expected one. tmux's capture keeps a
// tab it was given as a tab character over the blank cells it skipped, so
// an expected tab matches a run of spaces.
func rowMatches(got, want string) bool {
	if !strings.Contains(want, "\t") {
		return got == want
	}
	parts := strings.Split(want, "\t")
	for i := range parts {
		parts[i] = regexp.QuoteMeta(parts[i])
	}
	return regexp.MustCompile("^" + strings.Join(parts, " +") + "$").MatchString(got)
}

func diffCase(c corpus.Case, rows []string, x, y int) string {
	var b strings.Builder
	if x != c.CursorX || y != c.CursorY {
		fmt.Fprintf(&b, "cursor %d,%d want %d,%d\n", x, y, c.CursorX, c.CursorY)
	}
	for i := range c.Screen {
		if i >= len(rows) || !rowMatches(rows[i], c.Screen[i]) {
			got := ""
			if i < len(rows) {
				got = rows[i]
			}
			fmt.Fprintf(&b, "row %d: %q want %q\n", i, got, c.Screen[i])
		}
	}
	return b.String()
}

func TestConformanceCorpus(t *testing.T) {
	cases := loadCorpus(t)
	if len(cases) < 70 {
		t.Fatalf("corpus has %d cases", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			rows, x, y := runCase(c)
			if d := diffCase(c, rows, x, y); d != "" {
				t.Errorf("%s\ninput %q\n%s", c.Name, c.Input, d)
			}
		})
	}
}

// TestRecordedSessions replays real programs (vim, less, htop, vttest,
// nested tmux, a shell; recorded by spikes/nativeui/terminal/compare/cmd/record) and compares the
// final screen with tmux's (spikes/nativeui/terminal/compare/cmd/golden).
func TestRecordedSessions(t *testing.T) {
	cases, err := corpus.Load("testdata/sessions.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) < 10 {
		t.Fatalf("%d sessions", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			rows, x, y := runCase(c)
			d := diffCase(c, rows, x, y)
			reason, known := knownSessionDiffs[c.Name]
			switch {
			case d != "" && !known:
				t.Errorf("%s\n%s", c.Name, d)
			case d != "" && known:
				t.Logf("known difference (%s):\n%s", reason, d)
			case known:
				t.Errorf("%s now matches tmux: remove it from knownSessionDiffs", c.Name)
			}
		})
	}
}

// knownSessionDiffs are recordings whose final screen differs from tmux's
// for a reason that is not a bug here.
var knownSessionDiffs = map[string]string{
	"vttest-1-cursor-2": "vttest's autowrap screen asks for the letters in order on both margins, one pair per row; this emulator shows that, tmux splits pairs where a tab or BS meets the right margin",
	"vim-wide":          "a flag emoji (two regional indicators): vim, tmux and uniseg disagree on its width, so vim's cursor arithmetic and both terminals' cells differ; contested in every terminal",
}
