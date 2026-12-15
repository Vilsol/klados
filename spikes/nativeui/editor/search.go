package editor

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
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
	mu sync.Mutex
	r  text.Rope
	s  string
	ok bool
}

func (c *flatCache) get(r text.Rope) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ok || !c.r.Same(r) {
		c.r, c.s, c.ok = r, r.String(), true
	}
	return c.s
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

	gen atomic.Uint64
	mu  sync.Mutex
	// pending result from the worker, picked up by Poll on the UI thread
	result *searchResult
}

type searchResult struct {
	gen     uint64
	version uint64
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
		res := &searchResult{gen: gen, version: version}
		re, err := q.Compile()
		if err != nil {
			res.err = err
		} else {
			res.matches, res.capped = FindAll(flat.get(r), re, MaxMatches)
		}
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
	s.Matches, s.Capped, s.Version, s.Err = res.matches, res.capped, res.version, res.err
	return true
}

// Current reports whether the matches belong to text version v.
func (s *Search) Current(v uint64) bool { return s.Version == v && s.Err == nil }

// CountLabel is what the search bar shows: "3 of 12", "10000+", "no
// matches", or the regexp error.
func (s *Search) CountLabel(sel Selection, v uint64) string {
	switch {
	case s.Query.Text == "":
		return ""
	case s.Err != nil:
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
// matches. It searches the text directly, so it works before the
// background count has finished.
func (d *Doc) FindNext(s *Search, backward bool) bool {
	re, err := s.Query.Compile()
	if err != nil {
		return false
	}
	flat := d.flat.get(d.text)
	p := d.Primary()
	var m []int
	if !backward {
		if m = re.FindStringIndex(flat[p.To():]); m != nil && m[1] == m[0] && p.To()+m[0] == p.To() {
			m = nil
		}
		if m != nil {
			m[0], m[1] = m[0]+p.To(), m[1]+p.To()
		} else if m = re.FindStringIndex(flat); m == nil {
			return false
		}
	} else {
		all := re.FindAllStringIndex(flat, -1)
		if len(all) == 0 {
			return false
		}
		m = all[len(all)-1]
		for i := len(all) - 1; i >= 0; i-- {
			if all[i][1] <= p.From() && all[i][1] > all[i][0] {
				m = all[i]
				break
			}
		}
	}
	d.SelectRange(m[0], m[1])
	return true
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
	re, err := s.Query.Compile()
	if err != nil {
		return 0
	}
	ms, _ := FindAll(d.flat.get(d.text), re, MaxMatches)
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
