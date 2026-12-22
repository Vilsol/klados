package logview

import (
	"regexp"
	"slices"
	"strings"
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

// scan has the lines of the store in which a query is. A new query is looked
// for on a goroutine while the lines of the one before stay; lines that come
// later are looked at when they come.
type scan struct {
	q     Query
	match matcher // nil for no query
	err   error
	lines []int64
	// known: lines are those of a query, if only of the one before.
	known bool
	busy  bool
	upTo  int64 // the lines before it were looked at
	older int   // Store.older then
	gen   int
}

// ask looks for q in all of the store. post runs a function on the goroutine
// that the store belongs to, and done runs there once the lines are known.
func (sc *scan) ask(s *Store, q Query, post func(func()), done func()) {
	sc.q = q
	sc.match, sc.err = q.matcher()
	sc.gen++
	if sc.busy = sc.match != nil; !sc.busy {
		sc.lines, sc.known = nil, false
		return
	}
	gen, match, snap := sc.gen, sc.match, s.snapshot()
	sc.older = s.older
	go func() {
		var lines []int64
		for i := range snap.lines {
			if len(match(snap.text(i), true)) > 0 {
				lines = append(lines, snap.base+int64(i))
			}
		}
		post(func() {
			if sc.gen == gen {
				sc.lines, sc.upTo, sc.known, sc.busy = lines, snap.base+int64(len(snap.lines)), true, false
				done()
			}
		})
	}()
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
		if l, _ := s.Line(n); len(sc.match(l.Text, true)) > 0 {
			sc.lines = append(sc.lines, n)
		}
	}
	if sc.upTo = end; sc.older != s.older {
		sc.ask(s, sc.q, post, done)
	}
}
