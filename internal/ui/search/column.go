package search

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// Column can be filtered by its values: column:<Key>=<value>.
type Column struct {
	Key, Name string
	// Cell of a Record that has the value.
	Cell string
}

// nameColumn has a word of its own.
const nameColumn = "Name"

// Columns are those of a kind whose cells are short values, shown or hidden,
// under names without spaces.
func Columns(columns []resource.Column) []Column {
	var out []Column
	for _, c := range columns {
		id := c.ColumnID()
		switch c.RenderType {
		case resource.RenderAge, resource.RenderContainers, resource.RenderControlledBy, resource.RenderUsage:
			continue
		}
		if id != nameColumn {
			out = append(out, Column{Key: strings.Join(strings.Fields(strings.ToLower(id)), "-"), Name: c.Name, Cell: id})
		}
	}
	return out
}

func columnOf(key string, columns []Column) (Column, bool) {
	i := slices.IndexFunc(columns, func(c Column) bool { return c.Key == strings.ToLower(key) })
	if i < 0 {
		return Column{}, false
	}
	return columns[i], true
}

func noColumn(key string) string { return "This list has no column " + key }

// columnTerm makes w what "column:<value>" says. Without a column that is
// there, or without the value after a =, it says nothing yet, or why not.
func (w Word) columnTerm(value string, negated bool, columns []Column) Word {
	key, is, valued := strings.Cut(value, "=")
	c, ok := columnOf(key, columns)
	switch {
	case !ok && (valued || w.Done):
		w.Refused = noColumn(key)
	case ok && valued && is == "" && w.Done:
		w.Refused = "column:" + key + "= needs a value right after it. What has any is column:" + key + ", what has none -column:" + key
	case ok && (!valued || is != ""):
		w.Terms = append(w.Terms, Term{Type: ByColumn, Value: value, Negated: negated, cell: c.Cell})
	}
	return w
}

// cellTerm is the filter that a word about a column asks for: its value, or,
// without one, any.
func (t Term) cellTerm() realtime.FilterTerm {
	_, value, valued := strings.Cut(t.Value, "=")
	return realtime.FilterTerm{Field: realtime.FilterCell, Key: t.cell, Values: []string{value}, Negated: t.Negated == valued}
}

// suggestColumns offers the columns whose names have what was typed.
func (b *Box) suggestColumns(stem, typed string) {
	typed = strings.ToLower(typed)
	for _, c := range b.Columns {
		if !strings.Contains(c.Key, typed) && !strings.Contains(strings.ToLower(c.Name), typed) {
			continue
		}
		s := Suggestion{Value: c.Key, word: stem + c.Key + "="}
		if strings.ToLower(c.Name) != c.Key {
			s.About = c.Name
		}
		b.Offers = append(b.Offers, s)
	}
}

// cellOffers are the values of a column with their counts, and what is in none.
func cellOffers(word string, got realtime.FacetResult) []Suggestion {
	word, not := strings.CutPrefix(word, "-")
	_, rest, _ := strings.Cut(word, ":")
	key, _, _ := strings.Cut(strings.TrimLeft(rest, `"'`), "=")
	// Having no value is what "has a value" is not.
	is, none := "", "-"
	if not {
		is, none = "-", ""
	}
	var out []Suggestion
	for _, v := range got.Values {
		if v.Value == "" {
			out = append(out, Suggestion{Value: "(no value)", Count: v.Count, word: none + "column:" + key + " "})
		} else if written, ok := inQuotes(key + "=" + v.Value); ok {
			out = append(out, Suggestion{Value: v.Value, Count: v.Count, word: is + "column:" + written + " "})
		}
	}
	note := func(text string) { out = append(out, Suggestion{Value: text, Note: true}) }
	rows := func(n int, what string) {
		switch {
		case n == 1:
			note("1 row " + what)
		case n > 1:
			note(strconv.Itoa(n) + " rows " + what)
		}
	}
	switch {
	case got.Truncated && len(got.Values) > 0:
		note("More values: type the start of one")
	case got.Truncated:
		note("Too many different values to list")
	}
	rows(got.Rest.Pending, "not loaded yet")
	rows(got.Rest.Unavailable+got.Rest.Error, "without a known value")
	return out
}
