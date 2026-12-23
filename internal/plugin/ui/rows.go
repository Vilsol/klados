package ui

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// Sorting and searching rows (4.6.1), the same on the host and in the native
// client.

// SortKey is something to sort by, mixed kinds by kind.
type SortKey struct {
	kind   int
	number float64
	words  []byte
}

const (
	nothing = iota
	aBool
	aNumber
	aText
)

// maxSortText is how much of a text sorts a row.
const maxSortText = 1000

// Sorter reads texts as words, with the numbers in them as numbers.
type Sorter struct {
	words *collate.Collator
	buf   collate.Buffer
}

func NewSorter() *Sorter {
	return &Sorter{words: collate.New(language.Und, collate.Loose, collate.Numeric)}
}

// Key is that of a cell's sort, a JSON value.
func (s *Sorter) Key(v any) SortKey {
	switch v := v.(type) {
	case bool:
		if v {
			return SortKey{kind: aBool, number: 1}
		}
		return SortKey{kind: aBool}
	case string:
		defer s.buf.Reset()
		return SortKey{kind: aText, words: bytes.Clone(s.words.KeyFromString(&s.buf, cutString(v, maxSortText)))}
	}
	if f, ok := toFloat(v); ok {
		return SortKey{kind: aNumber, number: f}
	}
	return SortKey{}
}

// SortRows sorts rows by their keys. Those with nothing to sort by come last,
// whichever way it goes, and equal ones as they were given.
func SortRows[T int | int32](rows []T, keys []SortKey, desc bool) {
	slices.SortStableFunc(rows, func(i, j T) int {
		a, b := keys[i], keys[j]
		if a.kind == nothing || b.kind == nothing {
			return cmp.Compare(b.kind, a.kind)
		}
		if desc {
			a, b = b, a
		}
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.number, b.number), bytes.Compare(a.words, b.words))
	})
}

// SearchWords are what a row must have in its cells, in lower case. More than
// 16 are not looked for.
func SearchWords(search string) []string {
	words := strings.Fields(strings.ToLower(search))
	return words[:min(len(words), 16)]
}

// HasWords tells whether text, in lower case, has every word.
func HasWords(text string, words []string) bool {
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
}

// cellText is a value in words, as the search of a table reads it
// (panelview.ValueText, valueText in rows.ts).
func cellText(v *Value) string {
	if v == nil || v.State != "" && v.State != stateStale {
		return ""
	}
	d := v.ValueDetail
	if d == nil {
		d = &ValueDetail{}
	}
	switch v.T {
	case "chips", "labels":
		var parts []string
		switch items := d.Items.(type) {
		case []Chip:
			for _, c := range items {
				parts = append(parts, c.Text)
			}
		case []LabelItem:
			for _, l := range items {
				parts = append(parts, l.Key+"="+l.Value)
			}
		}
		return strings.Join(parts, " ")
	case "link":
		return v.Text + " " + d.URL
	case "progress", "meter", "icon":
		return d.Label
	case "time":
		return v.At
	case "image":
		return d.Alt
	case "secret":
		return d.Key
	case "sparkline":
		return ""
	case "ref":
		if v.Text == "" && v.Ref != nil {
			return v.Ref.Name
		}
	}
	return v.Text
}
