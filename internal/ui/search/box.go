package search

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
)

// maxOffers is how many values are offered at once, as many as in the web app.
const maxOffers = 50

// Suggestion is something to go on with.
type Suggestion struct {
	Value string
	// About says what a qualifier does, Count how many objects have a value.
	About string
	Count int
	// Note: it says something about the list, and is nothing to choose.
	Note bool

	word string // the whole word that it stands for, if that is not just Value
}

var starts = []struct{ word, short, about string }{
	{"label:", "l:", "Filter by label"},
	{"annotation:", "ann:", "Filter by annotation"},
	{"name:", "n:", "Filter by name"},
	{"namespace:", "ns:", "Filter by namespace"},
	{"column:", "col:", "Filter by a column's value"},
}

// Box is a filter box: the finished words, which are drawn apart, the text
// after them that is being typed, and what could come next. The text may have
// finished words too, until Settle: all that is typed between two frames goes
// into the text of the first.
type Box struct {
	Words []Word
	Text  string
	// Offers are the suggestions, At the one that the keys are at: -1 for none,
	// as long as nothing is typed.
	Offers []Suggestion
	At     int
	// Columns are those that the list can be filtered by.
	Columns []Column

	ask   *realtime.FacetRequest // what Offers answer, or wait for; nil for qualifiers
	waits bool                   // for the answer to ask
}

// Set replaces the query, with nothing offered.
func (b *Box) Set(query string) {
	*b = Box{Text: query, Columns: b.Columns}
	b.Settle()
}

// Query is what the box has in it.
func (b *Box) Query() string {
	var s strings.Builder
	for _, w := range b.Words {
		s.WriteString(w.Text + " ")
	}
	return s.String() + b.Text
}

// Settle takes the finished words out of the text.
func (b *Box) Settle() {
	if !strings.Contains(b.Text, " ") {
		return
	}
	for _, w := range Read(b.Text, b.Columns) {
		if w.Done {
			b.Words = append(b.Words, w)
		}
	}
	_, b.Text = b.typing()
}

// typing cuts the text where the word that is being typed begins.
func (b *Box) typing() (before, word string) {
	at := lastPart(b.Text, scan(b.Text))
	return b.Text[:at], b.Text[at:]
}

// Remove takes a finished word out.
func (b *Box) Remove(i int) {
	b.Words = slices.Delete(slices.Clone(b.Words), i, i+1)
	b.Shut()
}

// Shut takes the suggestions away.
func (b *Box) Shut() { b.Offers, b.ask, b.waits = nil, nil, false }

// Open reports whether there are suggestions, or will be in a moment: there is
// something for Escape to take away before the filter.
func (b *Box) Open() bool { return len(b.Offers) > 0 || b.waits }

// Move goes to another suggestion, round the ends.
func (b *Box) Move(by int) {
	if n := b.choices(); n > 0 {
		if b.At < 0 && by < 0 {
			b.At = 0
		}
		b.At = (b.At + by + n) % n
	}
}

// choices is how many of the Offers are none of the notes, which are last.
func (b *Box) choices() int {
	if i := slices.IndexFunc(b.Offers, func(o Suggestion) bool { return o.Note }); i >= 0 {
		return i
	}
	return len(b.Offers)
}

// Suggest brings the suggestions up to date with the text. If they are values,
// it returns what to ask the View for Answer; until that has come there are
// those of the ones before that still fit.
func (b *Box) Suggest() *realtime.FacetRequest {
	_, word := b.typing()
	typed, before, had := word, b.ask, b.Offers
	b.Shut()
	b.At = 0
	if word == "" {
		b.At = -1
	}
	word = strings.TrimPrefix(word, "-")
	name, rest, colon := strings.Cut(word, ":")
	if !colon {
		word = strings.ToLower(word)
		for _, q := range starts {
			if q.word == "column:" && len(b.Columns) == 0 {
				continue
			}
			if strings.HasPrefix(q.word, word) || strings.HasPrefix(q.short, word) {
				b.Offers = append(b.Offers, Suggestion{Value: q.word, About: q.about})
			}
		}
		return nil
	}
	key, value, valued := strings.Cut(rest, "=")
	ask := &realtime.FacetRequest{Prefix: rest, Limit: maxOffers}
	if valued {
		ask.Key, ask.Prefix = key, value
	}
	switch name {
	case "label", "l":
		if ask.Kind = realtime.FacetLabelKey; valued {
			ask.Kind = realtime.FacetLabelValue
		}
	case "annotation", "ann":
		if ask.Kind = realtime.FacetAnnotationKey; valued {
			ask.Kind = realtime.FacetAnnotationValue
		}
	case "namespace", "ns":
		ask.Kind, ask.Key, ask.Prefix = realtime.FacetNamespace, "", rest
	case "column", "col":
		key = strings.TrimLeft(key, `"'`)
		if !valued {
			b.suggestColumns(strings.TrimSuffix(typed, word)+"column:", key)
			return nil
		}
		c, ok := columnOf(key, b.Columns)
		if !ok {
			b.Offers, b.At = []Suggestion{{Value: noColumn(key), Note: true}}, -1
			return nil
		}
		ask.Kind, ask.Key = realtime.FacetCell, c.Cell
		b.ask, b.waits = ask, true
		return ask
	default:
		return nil
	}
	if strings.ContainsAny(ask.Key, special) {
		return nil
	}
	b.ask, b.waits = ask, true
	if before != nil && before.Kind == ask.Kind && before.Key == ask.Key {
		prefix := strings.ToLower(ask.Prefix)
		b.Offers = slices.DeleteFunc(had, func(o Suggestion) bool { return !strings.HasPrefix(strings.ToLower(o.Value), prefix) })
	}
	return ask
}

// Again is what to ask once more, as the rows have changed: the counts of a
// column's values are of those that the other words leave. Nil for nothing.
func (b *Box) Again() *realtime.FacetRequest {
	if b.waits || b.ask == nil || b.ask.Kind != realtime.FacetCell {
		return nil
	}
	return b.ask
}

// Answer has the values for what Suggest or Again returned. It does nothing if
// the user has gone on since.
func (b *Box) Answer(ask *realtime.FacetRequest, got realtime.FacetResult) {
	if ask != b.ask {
		return
	}
	var at string
	if !b.waits && b.At >= 0 && b.At < len(b.Offers) {
		at = b.Offers[b.At].Value
	}
	b.Offers, b.At, b.waits = nil, min(b.At, 0), false
	if ask.Kind == realtime.FacetCell {
		_, word := b.typing()
		b.Offers = cellOffers(word, got)
	} else {
		for _, v := range got.Values {
			if _, ok := b.written(v.Value); ok {
				b.Offers = append(b.Offers, Suggestion{Value: v.Value, Count: v.Count})
			}
		}
	}
	if b.choices() == 0 {
		b.At = -1
	} else if at != "" {
		b.At = max(slices.IndexFunc(b.Offers, func(o Suggestion) bool { return o.Value == at }), 0)
	}
}

// Choose takes a suggestion in place of the word that is being typed. A value
// finishes the word; after a qualifier or a key there is more to come.
func (b *Box) Choose(i int) {
	if b.Offers[i].Note {
		return
	}
	before, word := b.typing()
	if whole := b.Offers[i].word; whole != "" {
		b.Text = before + whole
		b.Settle()
		b.Shut()
		return
	}
	start, value := "", b.Offers[i].Value
	if strings.HasPrefix(word, "-") {
		start = "-"
	}
	if b.ask != nil {
		start = word[:strings.Index(word, ":")+1]
		value, _ = b.written(value)
	}
	b.Text = before + start + value
	b.Settle()
	b.Shut()
}

// special is what ends a word or a value, unless it is in quotes.
const special = ` "'(),`

// written is how a value goes after its qualifier. It reports whether there is
// a way: a value with both kinds of quotes in it has none.
func (b *Box) written(v string) (string, bool) {
	switch b.ask.Kind {
	case realtime.FacetLabelKey, realtime.FacetAnnotationKey:
		return v + "=", !strings.ContainsAny(v, special+"=")
	case realtime.FacetLabelValue, realtime.FacetAnnotationValue:
		v = b.ask.Key + "=" + v
	}
	v, ok := inQuotes(v)
	return v + " ", ok
}

// inQuotes is a value as Read has it again, if there is a way.
func inQuotes(v string) (string, bool) {
	if !strings.ContainsAny(v, special) {
		return v, v != ""
	}
	for _, q := range []string{`"`, `'`} {
		if !strings.Contains(v, q) && !strings.HasSuffix(v, `\`) {
			return q + v + q, true
		}
	}
	return "", false
}
