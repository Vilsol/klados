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
}

var starts = []struct{ word, short, about string }{
	{"label:", "l:", "Filter by label"},
	{"annotation:", "ann:", "Filter by annotation"},
	{"name:", "n:", "Filter by name"},
	{"namespace:", "ns:", "Filter by namespace"},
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

	ask   *realtime.FacetRequest // what Offers answer, or wait for; nil for qualifiers
	waits bool                   // for the answer to ask
}

// Set replaces the query, with nothing offered.
func (b *Box) Set(query string) {
	*b = Box{Text: query}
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
	for _, w := range Read(b.Text) {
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
	if n := len(b.Offers); n > 0 {
		if b.At < 0 && by < 0 {
			b.At = 0
		}
		b.At = (b.At + by + n) % n
	}
}

// Suggest brings the suggestions up to date with the text. If they are values,
// it returns what to ask the View for Answer; until that has come there are
// those of the ones before that still fit.
func (b *Box) Suggest() *realtime.FacetRequest {
	_, word := b.typing()
	before, had := b.ask, b.Offers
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

// Answer has the values for what Suggest returned. It does nothing if the user
// has gone on since.
func (b *Box) Answer(ask *realtime.FacetRequest, values []realtime.FacetValue) {
	if ask != b.ask {
		return
	}
	b.Offers, b.At, b.waits = nil, min(b.At, 0), false
	for _, v := range values {
		if _, ok := b.written(v.Value); ok {
			b.Offers = append(b.Offers, Suggestion{Value: v.Value, Count: v.Count})
		}
	}
}

// Choose takes a suggestion in place of the word that is being typed. A value
// finishes the word; after a qualifier or a key there is more to come.
func (b *Box) Choose(i int) {
	before, word := b.typing()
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
	if !strings.ContainsAny(v, special) {
		return v + " ", v != ""
	}
	for _, q := range []string{`"`, `'`} {
		if !strings.Contains(v, q) && !strings.HasSuffix(v, `\`) {
			return q + v + q + " ", true
		}
	}
	return "", false
}
