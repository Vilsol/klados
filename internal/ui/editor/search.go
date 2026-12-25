package editor

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// Query is a search: plain text or a regular expression (Go's RE2 syntax,
// linear time, so no pattern can hang the editor), optionally case
// sensitive and whole-word.
type Query struct {
	Text          string
	Regexp        bool
	CaseSensitive bool
	WholeWord     bool
}

// Compile turns the query into a regexp.
func (q Query) Compile() (*regexp.Regexp, error) {
	if q.Text == "" {
		return nil, errors.New("empty search")
	}
	pat := q.Text
	if !q.Regexp {
		pat = regexp.QuoteMeta(pat)
	}
	if q.WholeWord {
		pat = `\b(?:` + pat + `)\b`
	}
	if !q.CaseSensitive {
		pat = "(?i)" + pat
	}
	return regexp.Compile("(?m)" + pat)
}

// Match is a found range.
type Match struct{ From, To int }

// MaxMatches caps how many matches a search collects; the count reads
// "10000+" past it.
const MaxMatches = 10000

// flatten caches a rope's flat string (a regexp needs contiguous text);
// one per version, shared by searches of that version.
type flatCache struct {
	mu    sync.Mutex
	r     text.Rope
	s     string
	lower string // ASCII-lowercased s, same offsets, made on demand
	ok    bool
}

func (c *flatCache) get(r text.Rope) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ok || !c.r.Same(r) {
		c.r, c.s, c.lower, c.ok = r, r.String(), "", true
	}
	return c.s
}

func (c *flatCache) getLower(r text.Rope) string {
	s := c.get(r)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lower == "" && s != "" {
		b := []byte(s)
		for i, ch := range b {
			if ch >= 'A' && ch <= 'Z' {
				b[i] = ch + 32
			}
		}
		c.lower = string(b)
	}
	return c.lower
}

// findAll counts matches of q, with a fast path for plain text (a
// substring search, over an ASCII-lowercased copy when case does not
// matter): Go's regexp scans 20 MB case-insensitively at tens of MB/s,
// strings.Index at GB/s.
func findAll(c *flatCache, r text.Rope, q Query, limit int) ([]Match, bool, error) {
	if hay, needle, ok := plain(c, r, q); ok {
		var out []Match
		for off := 0; ; {
			i := strings.Index(hay[off:], needle)
			if i < 0 {
				return out, false, nil
			}
			if len(out) == limit {
				return out, true, nil
			}
			out = append(out, Match{From: off + i, To: off + i + len(needle)})
			off += i + len(needle)
		}
	}
	re, err := q.Compile()
	if err != nil {
		return nil, false, err
	}
	ms, capped := FindAll(c.get(r), re, limit)
	return ms, capped, nil
}

// plain is what to look for and where, if q takes no regular expression.
func plain(c *flatCache, r text.Rope, q Query) (hay, needle string, ok bool) {
	switch {
	case q.Regexp || q.WholeWord || q.Text == "" || (!q.CaseSensitive && !asciiOnly(q.Text)):
		return "", "", false
	case q.CaseSensitive:
		return c.get(r), q.Text, true
	}
	return c.getLower(r), strings.ToLower(q.Text), true
}

func asciiOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// FindAll returns up to limit matches of re in r, and whether there were
// more. Empty matches are skipped.
func FindAll(s string, re *regexp.Regexp, limit int) ([]Match, bool) {
	var out []Match
	for _, m := range re.FindAllStringIndex(s, limit+1) {
		if m[1] > m[0] {
			out = append(out, Match{From: m[0], To: m[1]})
		}
	}
	if len(out) > limit {
		return out[:limit], true
	}
	return out, false
}

// Search is the state of the search bar for one document. Counting matches
// runs on a goroutine over an immutable snapshot, so typing in the search
// field on a 20 MB document never waits for it; results for an older text
// or query are dropped.
type Search struct {
	Query   Query
	Replace string
	Open    bool
	// Matches are for the text version Version; Capped means there were
	// more than MaxMatches. Err is the regexp's error, if any.
	Matches []Match
	Capped  bool
	Version uint64
	Err     error

	found Query // what Matches are of
	gen   atomic.Uint64
	mu    sync.Mutex
	// pending result from the worker, picked up by Poll on the UI thread
	result *searchResult
}

type searchResult struct {
	gen     uint64
	version uint64
	query   Query
	matches []Match
	capped  bool
	err     error
}

// Start (re)computes matches for the current query over d's text,
// calling notify from the worker when done so the UI can Poll. A previous
// run's result is discarded.
func (s *Search) Start(d *Doc, notify func()) {
	gen := s.gen.Add(1)
	q := s.Query
	r, version, flat := d.text, d.textVer, &d.flat
	go func() {
		res := &searchResult{gen: gen, version: version, query: q}
		_, err := caught.Do(context.Background(), "searching in a text", func() (_ struct{}, err error) {
			res.matches, res.capped, err = findAll(flat, r, q, MaxMatches)
			return struct{}{}, err
		})
		res.err = err
		s.mu.Lock()
		if gen == s.gen.Load() {
			s.result = res
		}
		s.mu.Unlock()
		if notify != nil {
			notify()
		}
	}()
}

// Poll takes a finished result, if any; it reports whether the matches
// changed.
func (s *Search) Poll() bool {
	s.mu.Lock()
	res := s.result
	s.result = nil
	s.mu.Unlock()
	if res == nil || res.gen != s.gen.Load() {
		return false
	}
	s.found = res.query
	s.Matches, s.Capped, s.Version, s.Err = res.matches, res.capped, res.version, res.err
	return true
}

// Current reports whether the matches belong to text version v.
func (s *Search) Current(v uint64) bool { return s.Version == v && s.Err == nil }

// Ready reports whether the matches are those of the Query in text version v,
// not of the one typed before it.
func (s *Search) Ready(v uint64) bool { return s.Current(v) && s.found == s.Query }

// Failed reports whether the Query, and not the one typed before it, cannot be
// looked for in text version v.
func (s *Search) Failed(v uint64) bool { return s.Err != nil && s.Version == v && s.found == s.Query }

// CountLabel is what the search bar shows: "3 of 12", "10000+", "no
// matches", or the regexp error.
func (s *Search) CountLabel(sel Selection, v uint64) string {
	switch {
	case s.Query.Text == "":
		return ""
	case s.Failed(v):
		return "invalid: " + s.Err.Error()
	case !s.Current(v):
		return "…"
	case len(s.Matches) == 0:
		return "no matches"
	}
	total := itoa(len(s.Matches))
	if s.Capped {
		total += "+"
	}
	if i := s.indexOf(sel); i >= 0 {
		return itoa(i+1) + " of " + total
	}
	return total + " matches"
}

func (s *Search) indexOf(sel Selection) int {
	i, found := slices.BinarySearchFunc(s.Matches, sel.From(), func(m Match, from int) int { return m.From - from })
	if found && s.Matches[i].To == sel.To() {
		return i
	}
	return -1
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// FindNext selects the next match after the primary selection (or the
// previous one before it), wrapping around the end; false when nothing
// matches. It is quick when s is Ready; before that it searches the text,
// which a regular expression takes a second for in 20 MB.
func (d *Doc) FindNext(s *Search, backward bool) bool {
	p := d.Primary()
	if s.Ready(d.textVer) && !s.Capped {
		if len(s.Matches) == 0 {
			return false
		}
		var i int
		if backward {
			i, _ = slices.BinarySearchFunc(s.Matches, p.From(), func(m Match, at int) int { return m.To - at - 1 })
			i = (i - 1 + len(s.Matches)) % len(s.Matches)
		} else {
			i, _ = slices.BinarySearchFunc(s.Matches, p.To(), func(m Match, at int) int { return m.From - at })
			i %= len(s.Matches)
		}
		d.SelectRange(s.Matches[i].From, s.Matches[i].To)
		return true
	}
	flat := d.flat.get(d.text)
	if backward {
		m, ok := lastMatch(&d.flat, d.text, s.Query, p.From())
		if !ok {
			m, ok = lastMatch(&d.flat, d.text, s.Query, len(flat))
		}
		if ok {
			d.SelectRange(m.From, m.To)
		}
		return ok
	}
	m, ok := firstMatch(&d.flat, d.text, s.Query, p.To())
	if !ok {
		m, ok = firstMatch(&d.flat, d.text, s.Query, 0)
	}
	if ok {
		d.SelectRange(m.From, m.To)
	}
	return ok
}

// firstMatch is the first match from byte from on.
func firstMatch(c *flatCache, r text.Rope, q Query, from int) (Match, bool) {
	if hay, needle, ok := plain(c, r, q); ok {
		i := strings.Index(hay[from:], needle)
		return Match{From: from + i, To: from + i + len(needle)}, i >= 0
	}
	re, err := q.Compile()
	if err != nil {
		return Match{}, false
	}
	flat := c.get(r)
	for from <= len(flat) {
		m := re.FindStringIndex(flat[from:])
		if m == nil {
			break
		}
		if m[1] > m[0] {
			return Match{From: from + m[0], To: from + m[1]}, true
		}
		from += m[1] + 1
	}
	return Match{}, false
}

// lastMatch is the last match that ends at byte to or before. A regular
// expression is searched for in ever longer parts of the text before it.
func lastMatch(c *flatCache, r text.Rope, q Query, to int) (Match, bool) {
	if hay, needle, ok := plain(c, r, q); ok {
		i := strings.LastIndex(hay[:to], needle)
		return Match{From: i, To: i + len(needle)}, i >= 0
	}
	re, err := q.Compile()
	if err != nil {
		return Match{}, false
	}
	flat := c.get(r)
	for size := 1 << 16; ; size *= 4 {
		from := r.LineStart(r.LineOf(max(0, to-size)))
		if ms, _ := FindAll(flat[from:to], re, len(flat)); len(ms) > 0 {
			m := ms[len(ms)-1]
			return Match{From: from + m.From, To: from + m.To}, true
		}
		if from == 0 {
			return Match{}, false
		}
	}
}

// MatchesIn are the matches of s that show between two offsets, which are the
// ends of lines. Where s stopped collecting, these are searched for there.
func (d *Doc) MatchesIn(s *Search, from, to int) []Match {
	if !s.Current(d.textVer) || len(s.Matches) == 0 {
		return nil
	}
	if s.Capped && to > s.Matches[len(s.Matches)-1].From {
		part := text.New(d.text.Slice(from, to))
		ms, _, _ := findAll(&flatCache{}, part, s.found, MaxMatches)
		for i := range ms {
			ms[i].From, ms[i].To = ms[i].From+from, ms[i].To+from
		}
		return ms
	}
	i, _ := slices.BinarySearchFunc(s.Matches, from, func(m Match, off int) int { return m.To - off })
	j := i
	for j < len(s.Matches) && s.Matches[j].From <= to {
		j++
	}
	return s.Matches[i:j]
}

// ReplaceCurrent replaces the primary selection when it is a match (with
// $1-style expansion for a regexp) and moves to the next match.
func (d *Doc) ReplaceCurrent(s *Search) bool {
	re, err := s.Query.Compile()
	if err != nil {
		return false
	}
	p := d.Primary()
	sel := d.text.Slice(p.From(), p.To())
	loc := re.FindStringSubmatchIndex(sel)
	if p.Empty() || loc == nil || loc[0] != 0 || loc[1] != len(sel) {
		return d.FindNext(s, false)
	}
	rep := s.Replace
	if s.Query.Regexp {
		rep = string(re.ExpandString(nil, s.Replace, sel, loc))
	}
	d.Replace(p.From(), p.To(), rep, "replace")
	d.FindNext(s, false)
	return true
}

// ReplaceAll replaces every match as one undoable step and returns how
// many were replaced.
func (d *Doc) ReplaceAll(s *Search) int {
	re, err := s.Query.Compile()
	if err != nil {
		return 0
	}
	flat := d.flat.get(d.text)
	var ranges [][2]int
	var texts []string
	for _, loc := range re.FindAllStringSubmatchIndex(flat, -1) {
		if loc[1] == loc[0] {
			continue
		}
		rep := s.Replace
		if s.Query.Regexp {
			rep = string(re.ExpandString(nil, s.Replace, flat, loc))
		}
		ranges = append(ranges, [2]int{loc[0], loc[1]})
		texts = append(texts, rep)
	}
	if len(ranges) > 0 {
		d.ReplaceMany(ranges, texts, "replace-all")
	}
	return len(ranges)
}

// SelectNextOccurrence (Ctrl+D): with a caret, selects the word under it;
// with a selection, adds the next occurrence of its text as another
// selection (wrapping).
func (d *Doc) SelectNextOccurrence() {
	p := d.Primary()
	if p.Empty() {
		a, b := d.WordRange(p.Head)
		if a < b {
			d.SetSelections(append(cloneSels(d.sels[:d.primary]), append([]Selection{{Anchor: a, Head: b, Goal: -1}}, d.sels[d.primary+1:]...)...), d.primary)
		}
		return
	}
	needle := d.text.Slice(p.From(), p.To())
	last := d.sels[len(d.sels)-1]
	flat := d.flat.get(d.text)
	i := strings.Index(flat[last.To():], needle)
	if i >= 0 {
		i += last.To()
	} else if i = strings.Index(flat, needle); i < 0 {
		return
	}
	for _, s := range d.sels {
		if s.From() == i {
			return // every occurrence is selected
		}
	}
	sels := append(cloneSels(d.sels), Selection{Anchor: i, Head: i + len(needle), Goal: -1})
	d.SetSelections(sels, len(sels)-1)
}

// SelectAllMatches selects every match of s (Ctrl+Shift+L in the bar).
func (d *Doc) SelectAllMatches(s *Search) int {
	ms, _, err := findAll(&d.flat, d.text, s.Query, MaxMatches)
	if err != nil {
		return 0
	}
	if len(ms) == 0 {
		return 0
	}
	sels := make([]Selection, len(ms))
	for i, m := range ms {
		sels[i] = Selection{Anchor: m.From, Head: m.To, Goal: -1}
	}
	d.SetSelections(sels, 0)
	return len(ms)
}
