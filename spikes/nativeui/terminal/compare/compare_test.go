// Package compare runs the conformance corpus, the recorded sessions and
// throughput and memory benchmarks against three Go terminal emulators:
// this spike's core (terminal), charm.land/cvt (Charm's emulator, the
// successor of charmbracelet/x/vt) and go-term (go-gui's terminal widget;
// its emulator is internal, reached through its exported test helper
// CaptureFixture). It is a separate module so the core does not depend on
// either library.
package compare

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"charm.land/cvt"
	"github.com/go-gui-org/go-term/term"
	"github.com/rivo/uniseg"

	"github.com/Vilsol/klados/spikes/nativeui/terminal"
	"github.com/Vilsol/klados/spikes/nativeui/terminal/internal/corpus"
)

type result struct {
	rows []string
	x, y int
}

type emulator struct {
	name string
	run  func(cols, rows int, input string) result
}

var emulators = []emulator{
	{"klados", runOwn},
	{"cvt", runCVT},
	{"go-term", runGoTerm},
}

func runOwn(cols, rows int, input string) result {
	t := terminal.New(terminal.Options{Cols: cols, Rows: rows})
	t.WriteString(input)
	t.Lock()
	defer t.Unlock()
	var out []string
	var rv terminal.RowView
	for y := 0; y < rows; y++ {
		t.CopyRow(t.ScreenTop()+int64(y), &rv)
		var b strings.Builder
		for x := range rv.Cells {
			if rv.Cells[x].Attr&terminal.AttrWideCont == 0 {
				b.WriteString(rv.Text(x))
			}
		}
		out = append(out, corpus.Normalise(b.String()))
	}
	c := t.Cursor()
	return result{out, c.X, c.Y}
}

func runCVT(cols, rows int, input string) result {
	e := cvt.NewEmulator(cols, rows)
	defer e.Close()
	go io.Copy(io.Discard, e) // replies to queries
	e.WriteString(input)
	var out []string
	for y := 0; y < rows; y++ {
		var b strings.Builder
		for x := 0; x < cols; x++ {
			c := e.CellAt(x, y)
			switch {
			case c == nil || c.Width == 0 && c.Content == "":
				// continuation of a wide cell
				if c == nil {
					b.WriteByte(' ')
				}
			case c.Content == "":
				b.WriteByte(' ')
			default:
				b.WriteString(c.Content)
			}
		}
		out = append(out, corpus.Normalise(b.String()))
	}
	p := e.CursorPosition()
	return result{out, p.X, p.Y}
}

func runGoTerm(cols, rows int, input string) result {
	f := term.CaptureFixture("x", rows, cols, []byte(input))
	var out []string
	for _, l := range f.WantLines {
		// go-term's capture prints one rune per cell; the right half of a
		// wide character is a space.
		var b strings.Builder
		skip := false
		for _, r := range l {
			if skip {
				skip = false
				continue
			}
			b.WriteRune(r)
			if r >= 0x1100 && uniseg.StringWidth(string(r)) == 2 {
				skip = true
			}
		}
		out = append(out, corpus.Normalise(b.String()))
	}
	return result{out, f.WantCol, f.WantRow}
}

func load(t testing.TB) (cases, neutral, sessions []corpus.Case) {
	cases, err := corpus.Load("../testdata/conformance.txt")
	if err != nil {
		t.Fatal(err)
	}
	over, err := corpus.Load("../testdata/conformance.override")
	if err != nil {
		t.Fatal(err)
	}
	overridden := map[string]bool{}
	for _, o := range over {
		overridden[o.Name] = true
		for i := range cases {
			if cases[i].Name == o.Name {
				o.Input = cases[i].Input
				cases[i] = o
			}
		}
	}
	// The cases whose screens are tmux's, untouched: no hand-written
	// expectation that could favour the emulator written next to them.
	for _, c := range cases {
		if !overridden[c.Name] {
			neutral = append(neutral, c)
		}
	}
	sessions, err = corpus.Load("../testdata/sessions.txt")
	if err != nil {
		t.Fatal(err)
	}
	return cases, neutral, sessions
}

func matches(c corpus.Case, r result) (screen, cursor bool) {
	screen = true
	for i, want := range c.Screen {
		if i >= len(r.rows) || !rowMatches(r.rows[i], want) {
			screen = false
		}
	}
	return screen, r.x == c.CursorX && r.y == c.CursorY
}

func rowMatches(got, want string) bool {
	if !strings.Contains(want, "\t") {
		return got == want
	}
	// tmux keeps tabs in its capture: a tab matches a run of spaces.
	parts := strings.Split(want, "\t")
	for i, p := range parts {
		j := strings.Index(got, p)
		if j < 0 || (i == 0 && j != 0) {
			return false
		}
		got = got[j+len(p):]
		if i < len(parts)-1 {
			k := len(got) - len(strings.TrimLeft(got, " "))
			if k == 0 {
				return false
			}
			got = got[k:]
		}
	}
	return got == ""
}

// TestCompare prints, per emulator, how many corpus cases and recorded
// sessions it gets right (screen and cursor), and which it fails. Set
// COMPARE_VERBOSE=1 for the failing rows.
func TestCompare(t *testing.T) {
	cases, neutral, sessions := load(t)
	verbose := os.Getenv("COMPARE_VERBOSE") != ""
	for _, set := range []struct {
		name  string
		cases []corpus.Case
	}{{"corpus", cases}, {"tmux-only", neutral}, {"sessions", sessions}} {
		for _, em := range emulators {
			ok, okCursor := 0, 0
			var failed []string
			for _, c := range set.cases {
				r := safeRun(em, c)
				s, cur := matches(c, r)
				if s {
					ok++
				} else {
					failed = append(failed, c.Name)
					if verbose {
						for i, want := range c.Screen {
							if i < len(r.rows) && !rowMatches(r.rows[i], want) {
								t.Logf("%s %s row %d: %q want %q", em.name, c.Name, i, r.rows[i], want)
							}
						}
					}
				}
				if s && cur {
					okCursor++
				}
			}
			t.Logf("%-8s %-8s screen %d/%d, screen and cursor %d/%d; screen wrong: %s",
				em.name, set.name, ok, len(set.cases), okCursor, len(set.cases), strings.Join(failed, " "))
		}
	}
}

func safeRun(em emulator, c corpus.Case) (r result) {
	defer func() {
		if p := recover(); p != nil {
			r = result{rows: []string{fmt.Sprintf("panic: %v", p)}}
		}
	}()
	return em.run(c.Cols, c.Rows, c.Input)
}

// Streams for the throughput benchmarks.
func asciiStream() string {
	var b strings.Builder
	for i := 0; b.Len() < 8<<20; i++ {
		fmt.Fprintf(&b, "%08d the quick brown fox jumps over the lazy dog; pack my box with five dozen liquor jugs\r\n", i)
	}
	return b.String()
}

func sgrStream() string {
	var b strings.Builder
	lv := []string{"\x1b[32mINFO\x1b[0m", "\x1b[33mWARN\x1b[0m", "\x1b[1;31mERROR\x1b[0m", "\x1b[36mDEBUG\x1b[0m"}
	for i := 0; b.Len() < 8<<20; i++ {
		fmt.Fprintf(&b, "\x1b[2m2026-12-15T10:00:%02d.%03dZ\x1b[0m %s \x1b[38;5;%dmhandler\x1b[0m request \x1b[1mid\x1b[0m=%d path=\x1b[38;2;%d;120;200m/api/v1/items/%d\x1b[0m took=%dms\r\n",
			i%60, i%1000, lv[i%4], 16+i%200, i, i%256, i%97, i%900)
	}
	return b.String()
}

func unicodeStream() string {
	var b strings.Builder
	for i := 0; b.Len() < 8<<20; i++ {
		fmt.Fprintf(&b, "%d 中文字符 日本語 한국어 émoji 👩‍💻 é ünïcödé ┌─┐ │ └─┘ %d\r\n", i, i)
	}
	return b.String()
}

// fullScreenStream redraws a whole screen with colour per frame, as a
// full-screen program (htop, a dashboard) does.
func fullScreenStream(cols, rows int) string {
	var b strings.Builder
	for f := 0; b.Len() < 8<<20; f++ {
		b.WriteString("\x1b[H")
		for y := 0; y < rows; y++ {
			fmt.Fprintf(&b, "\x1b[%d;1H\x1b[48;5;%dm\x1b[38;5;%dm", y+1, (f+y)%256, (f*3+y)%256)
			for x := 0; x < cols; x++ {
				b.WriteByte(byte('a' + (x+y+f)%26))
			}
		}
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

type feeder interface {
	feed(s string)
}

type ownFeeder struct{ t *terminal.Terminal }

func (o ownFeeder) feed(s string) { o.t.WriteString(s) }

type cvtFeeder struct{ e *cvt.Emulator }

func (c cvtFeeder) feed(s string) { c.e.WriteString(s) }

// BenchmarkThroughput: MB/s of program output parsed into the screen and
// scrollback, per emulator, stream and size (200x50, and 480x135, about a
// 4K screen at 8x16 px cells). go-term is fed through CaptureFixture,
// which also builds its grid (negligible next to 8 MB).
func BenchmarkThroughput(b *testing.B) {
	streams := map[string]func(int, int) string{
		"ascii":      func(int, int) string { return asciiStream() },
		"sgr":        func(int, int) string { return sgrStream() },
		"unicode":    func(int, int) string { return unicodeStream() },
		"fullscreen": fullScreenStream,
	}
	for _, size := range [][2]int{{200, 50}, {480, 135}} {
		cols, rows := size[0], size[1]
		for _, sname := range []string{"ascii", "sgr", "unicode", "fullscreen"} {
			data := streams[sname](cols, rows)
			chunks := chunk(data, 32<<10)
			name := fmt.Sprintf("%s/%dx%d", sname, cols, rows)
			b.Run("klados/"+name, func(b *testing.B) {
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					f := ownFeeder{terminal.New(terminal.Options{Cols: cols, Rows: rows, ScrollbackLines: 10000})}
					for _, c := range chunks {
						f.feed(c)
					}
				}
			})
			b.Run("cvt/"+name, func(b *testing.B) {
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					e := cvt.NewEmulator(cols, rows)
					go io.Copy(io.Discard, e)
					f := cvtFeeder{e}
					for _, c := range chunks {
						f.feed(c)
					}
					e.Close()
				}
			})
			b.Run("go-term/"+name, func(b *testing.B) {
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					term.CaptureFixture("x", rows, cols, []byte(data))
				}
			})
		}
	}
}

func chunk(s string, n int) []string {
	var out []string
	for len(s) > n {
		cut := n
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		out = append(out, s[:cut])
		s = s[cut:]
	}
	return append(out, s)
}

func heapInUse() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapInuse
}

// TestScrollbackMemory measures the heap a 100,000-line scrollback of
// coloured 120-column log lines takes (go-term's scrollback cannot be
// sized from outside its widget, so it is not measured).
func TestScrollbackMemory(t *testing.T) {
	var b strings.Builder
	lv := []string{"\x1b[32mINFO\x1b[0m", "\x1b[33mWARN\x1b[0m", "\x1b[1;31mERROR\x1b[0m"}
	for i := range 100_000 {
		fmt.Fprintf(&b, "2026-12-15T10:00:00Z %s request id=%06d path=/api/v1/namespaces/default/pods/web-%d took=%dms user-agent=kubectl/v1.35\r\n", lv[i%3], i, i%999, i%900)
	}
	data := b.String()
	before := heapInUse()
	own := terminal.New(terminal.Options{Cols: 200, Rows: 50, ScrollbackLines: 100_000, ScrollbackBytes: 1 << 30})
	own.WriteString(data)
	ownMB := float64(heapInUse()-before) / (1 << 20)
	runtime.KeepAlive(own)
	t.Logf("klados: %d lines kept, %.1f MB heap (%.0f bytes per line)", own.ScrollbackLines(), ownMB, ownMB*(1<<20)/float64(own.ScrollbackLines()))

	before = heapInUse()
	e := cvt.NewEmulator(200, 50)
	go io.Copy(io.Discard, e)
	e.SetScrollbackSize(100_000)
	e.WriteString(data)
	cvtMB := float64(heapInUse()-before) / (1 << 20)
	t.Logf("cvt: %d lines kept, %.1f MB heap (%.0f bytes per line)", e.ScrollbackLen(), cvtMB, cvtMB*(1<<20)/float64(max(1, e.ScrollbackLen())))
	runtime.KeepAlive(e)
}
