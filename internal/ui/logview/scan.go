package logview

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/caught"
)

// Query is what a filter or a search looks for.
type Query struct {
	Text          string
	CaseSensitive bool
	Regexp        bool
}

// matcher finds where a query is in a text: parts of it that are not empty, or
// only the first one.
type matcher func(text string, first bool) [][2]int

func (q Query) matcher() (matcher, error) {
	if q.Text == "" {
		return nil, nil
	}
	if q.Regexp {
		expr := q.Text
		if !q.CaseSensitive {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return nil, err
		}
		return func(s string, first bool) [][2]int {
			n := -1
			if first {
				n = 1
			}
			var out [][2]int
			for _, m := range re.FindAllStringIndex(s, n) {
				if first || m[1] > m[0] {
					out = append(out, [2]int{m[0], m[1]})
				}
			}
			return out
		}, nil
	}
	needle := q.Text
	if !q.CaseSensitive {
		needle = lowerASCII(needle)
	}
	return func(s string, first bool) [][2]int {
		if !q.CaseSensitive {
			s = lowerASCII(s)
		}
		var out [][2]int
		for i := 0; ; {
			j := strings.Index(s[i:], needle)
			if j < 0 {
				return out
			}
			out = append(out, [2]int{i + j, i + j + len(needle)})
			i += j + len(needle)
			if first {
				return out
			}
		}
	}, nil
}

// lowerASCII makes letters small, but only ASCII ones, so that every byte stays
// where it is.
func lowerASCII(s string) string {
	for i := range len(s) {
		if c := s[i]; c >= 'A' && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if c := b[j]; c >= 'A' && c <= 'Z' {
					b[j] = c + 32
				}
			}
			return string(b)
		}
	}
	return s
}

// scan has the lines of the store in which a query is, but for those whose From is
// hidden. A new query is looked
// for on a goroutine while the lines of the one before stay; lines that come
// later are looked at when they come.
type scan struct {
	q      Query
	hidden map[int]bool
	match  matcher // nil for no query
	err    error
	lines  []int64
	// known: lines are those of a query, if only of the one before.
	known bool
	busy  bool
	upTo  int64 // the lines before it were looked at
	older int   // Store.older then
	// moved: the lines from it on got other numbers while they were looked at.
	moved int64
	gen   int
}

// ask looks for q in all of the store. post runs a function on the goroutine
// that the store belongs to, and done runs there once the lines are known.
func (sc *scan) ask(s *Store, q Query, hidden map[int]bool, post func(func()), done func()) {
	sc.q, sc.hidden, sc.moved = q, hidden, math.MaxInt64
	sc.match, sc.err = q.matcher()
	sc.gen++
	if sc.busy = sc.match != nil; !sc.busy {
		sc.lines, sc.known = nil, false
		return
	}
	gen, match, snap := sc.gen, sc.match, s.snapshot()
	sc.older = s.older
	go func() {
		lines, err := caught.Do(context.Background(), "searching in a log", func() (lines []int64, _ error) {
			for i := range snap.lines {
				if !hidden[int(snap.lines[i].from)] && len(match(snap.text(i), true)) > 0 {
					lines = append(lines, snap.base+int64(i))
				}
			}
			return lines, nil
		})
		post(func() {
			if sc.gen == gen {
				sc.err = err
				sc.lines, sc.upTo, sc.known, sc.busy = lines, snap.base+int64(len(snap.lines)), true, false
				sc.move(sc.moved)
				done()
			}
		})
	}()
}

// move has the lines from a number on looked at again.
func (sc *scan) move(at int64) {
	sc.moved = min(sc.moved, at)
	n, _ := slices.BinarySearch(sc.lines, at)
	sc.lines, sc.upTo = sc.lines[:n], min(sc.upTo, at)
}

// catchUp takes in what became of the store since.
func (sc *scan) catchUp(s *Store, post func(func()), done func()) {
	first, end := s.Range()
	gone, _ := slices.BinarySearch(sc.lines, first)
	sc.lines = sc.lines[gone:]
	if sc.match == nil || sc.busy {
		return
	}
	for n := max(sc.upTo, first); n < end; n++ {
		if l, _ := s.Line(n); !sc.hidden[l.From] && len(sc.match(l.Text, true)) > 0 {
			sc.lines = append(sc.lines, n)
		}
	}
	if sc.upTo = end; sc.older != s.older {
		sc.ask(s, sc.q, sc.hidden, post, done)
	}
}

// rest has the lines whose From is not hidden, while one is.
type rest struct {
	hidden map[int]bool
	lines  []int64
	upTo   int64
	older  int
}

func (r *rest) catchUp(s *Store) {
	if len(r.hidden) == 0 {
		return
	}
	if r.older != s.older {
		r.older, r.lines, r.upTo = s.older, nil, math.MinInt64
	}
	first, end := s.Range()
	gone, _ := slices.BinarySearch(r.lines, first)
	r.lines = r.lines[gone:]
	for n := max(r.upTo, first); n < end; n++ {
		if !r.hidden[int(s.lines[n-s.base].from)] {
			r.lines = append(r.lines, n)
		}
	}
	r.upTo = end
}

func (r *rest) move(at int64) {
	n, _ := slices.BinarySearch(r.lines, at)
	r.lines, r.upTo = r.lines[:n], min(r.upTo, at)
}
