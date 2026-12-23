package editor

import (
	"slices"
	"strings"
)

// Completion is one entry of the completion popup.
type Completion struct {
	Label  string // shown, and matched against the typed prefix
	Detail string // short type info shown beside the label ("string", "[]Container")
	Doc    string // the description shown in the side panel
	Insert string // text that replaces [From, To)
	// Required marks a required field the mapping does not have yet.
	Required bool
	// CaretBack moves the caret this many bytes back from the end of
	// Insert (inside a pair of quotes, say).
	CaretBack int
}

// CompletionList is what a Completer offers at a position: the range the
// typed prefix covers and the entries.
type CompletionList struct {
	From, To int
	Items    []Completion
}

// Completer offers completions and hover text. The schema package
// implements it from a Kubernetes OpenAPI schema; a widget calls it on
// Ctrl+Space and while typing keys.
type Completer interface {
	Complete(s *Session, off int) CompletionList
	// Hover describes the field at off (its schema description), or "".
	Hover(s *Session, off int) string
}

// Popup is the completion popup's state: the list filtered by what has
// been typed since it opened, and the selected entry.
type Popup struct {
	List     CompletionList
	Filtered []Completion
	Selected int
	// Scroll is the first visible entry.
	Scroll int
}

// NewPopup opens a popup for list, filtered by the prefix already typed;
// nil when nothing matches.
func NewPopup(s *Session, list CompletionList) *Popup {
	p := &Popup{List: list}
	if !p.Refilter(s) {
		return nil
	}
	return p
}

// Refilter applies the current prefix (the text from List.From to the
// caret); false when the caret left the range or nothing matches.
func (p *Popup) Refilter(s *Session) bool {
	h := s.Doc.Primary().Head
	if h < p.List.From || len(s.Doc.Selections()) != 1 {
		return false
	}
	prefix := s.Doc.Text().Slice(p.List.From, h)
	if strings.ContainsAny(prefix, "\n:") {
		return false
	}
	low := strings.ToLower(strings.Trim(prefix, `"'`))
	var starts, contains, subseq []Completion
	for _, c := range p.List.Items {
		l := strings.ToLower(c.Label)
		switch {
		case strings.HasPrefix(l, low):
			starts = append(starts, c)
		case low != "" && strings.Contains(l, low):
			contains = append(contains, c)
		case low != "" && subsequence(l, low):
			subseq = append(subseq, c)
		}
	}
	// Required fields first, then alphabetical, prefix matches before
	// substring matches.
	order := func(a, b Completion) int {
		if a.Required != b.Required {
			if a.Required {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Label, b.Label)
	}
	slices.SortStableFunc(starts, order)
	slices.SortStableFunc(contains, order)
	slices.SortStableFunc(subseq, order)
	p.Filtered = append(append(starts, contains...), subseq...)
	if len(p.Filtered) == 0 {
		return false
	}
	if len(p.Filtered) == 1 && strings.EqualFold(p.Filtered[0].Insert, prefix) {
		return false // already typed in full
	}
	p.Selected = min(p.Selected, len(p.Filtered)-1)
	return true
}

// subsequence reports whether the letters of sub appear in s in order
// ("rpol" in "restartpolicy"), the fuzzy match the current editor's
// completion has.
func subsequence(s, sub string) bool {
	i := 0
	for j := 0; j < len(s) && i < len(sub); j++ {
		if s[j] == sub[i] {
			i++
		}
	}
	return i == len(sub)
}

// Move changes the selection by delta (arrows, page keys), clamped, and
// keeps it within visible rows.
func (p *Popup) Move(delta, visible int) {
	p.Selected = max(0, min(len(p.Filtered)-1, p.Selected+delta))
	if p.Selected < p.Scroll {
		p.Scroll = p.Selected
	}
	if p.Selected >= p.Scroll+visible {
		p.Scroll = p.Selected - visible + 1
	}
}

// Accept inserts the selected entry, replacing the typed prefix, as one
// undo step.
func (p *Popup) Accept(s *Session) {
	c := p.Filtered[p.Selected]
	h := s.Doc.Primary().Head
	end := max(h, p.List.To)
	// Keep text after the caret that the entry would duplicate (a value
	// completion inside existing quotes).
	s.Doc.Replace(p.List.From, end, c.Insert, "complete")
	if c.CaretBack > 0 {
		at := s.Doc.Primary().Head - c.CaretBack
		s.Doc.SetCursor(at, false)
	}
}
