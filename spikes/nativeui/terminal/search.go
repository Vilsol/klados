package terminal

import (
	"regexp"
	"strings"
)

// SearchOptions select how Search matches.
type SearchOptions struct {
	CaseSensitive bool
	Regex         bool
}

// Match is a search hit from Start to End, both cells included.
type Match struct {
	Start, End Pos
}

// MaxMatches bounds one search's results.
const MaxMatches = 100_000

type searchState struct {
	query   string
	opt     SearchOptions
	matches []Match
	cur     int
	valid   bool
}

func (s *searchState) invalidate() { s.valid, s.matches, s.cur = false, nil, -1 }

// Search finds query in the scrollback and on the screen, each logical
// line searched whole (a match may cross a soft wrap), and keeps the
// results for highlighting and SearchStep. It holds the lock while it
// runs: a plain search of 100,000 lines takes milliseconds (measured in
// search_test.go).
func (t *Terminal) Search(query string, opt SearchOptions) ([]Match, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.search = searchState{query: query, opt: opt, cur: -1}
	if query == "" {
		return nil, nil
	}
	var re *regexp.Regexp
	if opt.Regex {
		expr := query
		if !opt.CaseSensitive {
			expr = "(?i)" + expr
		}
		var err error
		if re, err = regexp.Compile(expr); err != nil {
			return nil, err
		}
	}
	q := query
	if !opt.CaseSensitive {
		q = strings.ToLower(q)
	}
	var out []Match
	find := func(text string, place func(a, b int) (Match, bool)) {
		if len(out) >= MaxMatches {
			return
		}
		if re != nil {
			for _, loc := range re.FindAllStringIndex(text, -1) {
				if loc[1] == loc[0] {
					continue
				}
				if m, ok := place(loc[0], loc[1]); ok {
					out = append(out, m)
				}
			}
			return
		}
		hay := text
		if !opt.CaseSensitive {
			hay = lowerSameLen(text)
		}
		for i := 0; ; {
			j := strings.Index(hay[i:], q)
			if j < 0 {
				return
			}
			if m, ok := place(i+j, i+j+len(q)); ok {
				out = append(out, m)
			}
			i += j + len(q)
		}
	}
	// Scrollback lines.
	for k := 0; k < t.sb.Len() && len(out) < MaxMatches; k++ {
		l := t.sb.at(k)
		if !mightMatch(l.Text, q, opt, re) {
			continue
		}
		start := l.start
		text := l.Text
		var d *decoded
		find(text, func(a, b int) (Match, bool) {
			if d == nil {
				d = t.decode(k)
			}
			return placeMatch(text, d.starts, start, a, b), true
		})
	}
	// Screen logical lines.
	top := t.sb.end()
	for y := 0; y < t.rows && len(out) < MaxMatches; {
		first := y
		var b lineBuilder
		for {
			l := t.scr.lines[y]
			b.addCells(l, len(l.Cells))
			y++
			if !l.Wrapped || y >= t.rows {
				break
			}
		}
		text := string(b.text)
		starts := make([]int, 0, y-first)
		for r := first; r < y; r++ {
			starts = append(starts, (r-first)*t.cols)
		}
		find(text, func(a, b int) (Match, bool) {
			return placeMatch(text, starts, top+int64(first), a, b), true
		})
	}
	t.search.matches = out
	t.search.valid = true
	t.allDirty = true
	return out, nil
}

func mightMatch(text, q string, opt SearchOptions, re *regexp.Regexp) bool {
	if re != nil || !opt.CaseSensitive {
		return true
	}
	return strings.Contains(text, q)
}

// lowerSameLen lowercases ASCII only, so byte offsets stay valid.
func lowerSameLen(s string) string {
	for i := 0; i < len(s); i++ {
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

// placeMatch turns byte offsets [a, b) of a logical line's text into cells:
// the text has one grapheme cluster per cell (wide ones span two), and the
// rows start at the given cell indexes.
func placeMatch(text string, starts []int, firstRow int64, a, b int) Match {
	cellA, cellB := -1, 0
	ci := 0
	for i := 0; i < len(text); {
		_, w, next := nextCell(text, i)
		if i >= a && cellA < 0 {
			cellA = ci
		}
		if i < b {
			cellB = ci + w - 1
		}
		ci += w
		i = next
		if i >= b && cellA >= 0 {
			break
		}
	}
	if cellA < 0 {
		cellA = cellB
	}
	at := func(c int) Pos {
		r := 0
		for r+1 < len(starts) && starts[r+1] <= c {
			r++
		}
		return Pos{Row: firstRow + int64(r), Col: c - starts[r]}
	}
	return Match{Start: at(cellA), End: at(cellB)}
}

// SearchMatches returns the last search's matches (caller holds the lock).
func (t *Terminal) SearchMatches() []Match { return t.search.matches }

// SearchCurrent is the index of the current match, -1 for none (caller
// holds the lock).
func (t *Terminal) SearchCurrent() int { return t.search.cur }

// SearchStep moves to the next (dir > 0) or previous match after or before
// row from (used when no match is current yet), wrapping around.
func (t *Terminal) SearchStep(dir int, from int64) (Match, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := &t.search
	n := len(s.matches)
	if n == 0 {
		return Match{}, false
	}
	switch {
	case s.cur >= 0 && s.cur < n:
		s.cur = (s.cur + dir + n) % n
	case dir > 0:
		s.cur = 0
		for i, m := range s.matches {
			if m.Start.Row >= from {
				s.cur = i
				break
			}
		}
	default:
		s.cur = n - 1
		for i := n - 1; i >= 0; i-- {
			if s.matches[i].Start.Row <= from {
				s.cur = i
				break
			}
		}
	}
	t.allDirty = true
	return s.matches[s.cur], true
}
