// Package corpus reads and writes the terminal conformance corpus
// (testdata/conformance.txt): escape-sequence cases with the screen and
// cursor a correct terminal shows after them. The expected screens were
// produced by tmux 3.6a (spikes/nativeui/terminal/compare/cmd/golden) and checked by hand against
// xterm's ctlseqs; where xterm and tmux disagree the case says which one it
// follows. Both the core's tests and the library comparison
// (compare/) read it.
package corpus

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Case is one corpus entry.
type Case struct {
	Name       string
	Note       string
	Cols, Rows int
	Input      string
	File       string // input read from this file, relative to the corpus file
	CursorX    int
	CursorY    int
	Screen     []string // one per row, normalised (see Normalise), trailing spaces trimmed
	HasGolden  bool
}

// Load reads a corpus file.
func Load(path string) ([]Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cases, err := Parse(f)
	if err != nil {
		return nil, err
	}
	for i := range cases {
		if cases[i].File != "" {
			b, err := os.ReadFile(filepath.Join(filepath.Dir(path), cases[i].File))
			if err != nil {
				return nil, err
			}
			cases[i].Input = string(b)
		}
	}
	return cases, nil
}

// Parse reads the corpus format:
//
//	=== name
//	note free text (optional)
//	size 10x3
//	input "Go-quoted bytes"   (repeatable, concatenated)
//	file name.bin             (or the input from a file)
//	cursor 5,0
//	screen
//	|row 0|
//	|row 1|
func Parse(r io.Reader) ([]Case, error) {
	var out []Case
	var c *Case
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	ln := 0
	inScreen := false
	for sc.Scan() {
		ln++
		line := sc.Text()
		if inScreen && strings.HasPrefix(line, "|") {
			c.Screen = append(c.Screen, strings.TrimRight(strings.TrimSuffix(line[1:], "|"), " "))
			continue
		}
		inScreen = false
		switch {
		case strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "=== "):
			out = append(out, Case{Name: strings.TrimSpace(line[4:])})
			c = &out[len(out)-1]
		case c == nil:
			return nil, fmt.Errorf("line %d: outside a case", ln)
		case strings.HasPrefix(line, "note "):
			c.Note = strings.TrimSpace(line[5:])
		case strings.HasPrefix(line, "size "):
			if _, err := fmt.Sscanf(line[5:], "%dx%d", &c.Cols, &c.Rows); err != nil {
				return nil, fmt.Errorf("line %d: %w", ln, err)
			}
		case strings.HasPrefix(line, "input "):
			s, err := strconv.Unquote(strings.TrimSpace(line[6:]))
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", ln, err)
			}
			c.Input += s
		case strings.HasPrefix(line, "file "):
			c.File = strings.TrimSpace(line[5:])
		case strings.HasPrefix(line, "cursor "):
			if _, err := fmt.Sscanf(line[7:], "%d,%d", &c.CursorX, &c.CursorY); err != nil {
				return nil, fmt.Errorf("line %d: %w", ln, err)
			}
		case line == "screen":
			inScreen = true
			c.HasGolden = true
		default:
			return nil, fmt.Errorf("line %d: unknown %q", ln, line)
		}
	}
	return out, sc.Err()
}

// Write writes cases in the corpus format.
func Write(w io.Writer, cases []Case) error {
	bw := bufio.NewWriter(w)
	for _, c := range cases {
		fmt.Fprintf(bw, "=== %s\n", c.Name)
		if c.Note != "" {
			fmt.Fprintf(bw, "note %s\n", c.Note)
		}
		fmt.Fprintf(bw, "size %dx%d\n", c.Cols, c.Rows)
		if c.File != "" {
			fmt.Fprintf(bw, "file %s\n", c.File)
		} else {
			fmt.Fprintf(bw, "input %s\n", strconv.QuoteToASCII(c.Input))
		}
		if c.HasGolden {
			fmt.Fprintf(bw, "cursor %d,%d\nscreen\n", c.CursorX, c.CursorY)
			for _, r := range c.Screen {
				fmt.Fprintf(bw, "|%s|\n", r)
			}
		}
		bw.WriteString("\n")
	}
	return bw.Flush()
}

// Normalise reduces a row of text, as a terminal shows it, to the form the
// corpus compares: one rune per cell (the first rune of a grapheme
// cluster), nothing for the right half of a wide character, trailing
// spaces trimmed. Emulators differ in how they keep combining marks, and
// the corpus checks placement, not how marks are stored.
func Normalise(row string) string {
	var b strings.Builder
	for row != "" {
		cl, rest, _, _ := uniseg.FirstGraphemeClusterInString(row, -1)
		r, _ := utf8.DecodeRuneInString(cl)
		b.WriteRune(r)
		row = rest
	}
	return strings.TrimRight(b.String(), " ")
}
