// Package search is the language of the filter box of a list, the box itself
// without its drawing, and what it offers while the user types. The web app has
// the same in frontend/src/lib/search and components/SmartSearch.svelte; both
// are tested with testdata/search/cases.json, which says where they differ.
//
// A query is words with spaces between them, and a row has to match them all: a
// part of the name, "a part with spaces", name:, namespace:, label: or
// annotation: (n:, ns:, l:, ann:) before a value, and - before what must not
// match. column:status=Running (col:) is about the value of a column: several
// of one column are alternatives, and column:status is any. What a View cannot do (OR, parentheses, lists) is refused with a reason;
// the web app leaves it out without a word.
package search

import (
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
)

// The types of a Term.
const (
	Text       = "text"
	Phrase     = "phrase"
	Name       = "name"
	Namespace  = "namespace"
	Label      = "label"
	Annotation = "annotation"
	ByColumn   = "column"
)

var qualifiers = map[string]string{
	"name": Name, "n": Name, "namespace": Namespace, "ns": Namespace,
	"label": Label, "l": Label, "tag": Label, "annotation": Annotation, "ann": Annotation,
	"column": ByColumn, "col": ByColumn,
}

// Term is one thing that a row must match, or must not.
type Term struct {
	Type, Value string
	Negated     bool

	cell string // of ByColumn
}

// Word is a part of a query.
type Word struct {
	// Text is the part as it was typed.
	Text string
	// Terms are none for a word that cannot be used, or not yet: "label:".
	Terms []Term
	// Refused is why it cannot be used.
	Refused string
	// Done: a space follows. Any other word may still become something else.
	Done bool
}

// Label is the short form of a word.
func (w Word) Label() string {
	if len(w.Terms) != 1 {
		return w.Text
	}
	t, not := w.Terms[0], ""
	if t.Negated {
		not = "-"
	}
	if short, ok := map[string]string{Name: "n:", Namespace: "ns:", Label: "l:", Annotation: "ann:", ByColumn: "col:"}[t.Type]; ok {
		return not + short + t.Value
	}
	return not + t.Value
}

// Filter is what words ask of a View, or why they cannot.
func Filter(words []Word) (f realtime.Filter, refused string) {
	field := map[string]realtime.FilterField{Namespace: realtime.FilterNamespace, Label: realtime.FilterLabel, Annotation: realtime.FilterAnnotation}
	type column struct {
		cell    string
		negated bool
	}
	columns := map[column]int{}
	for _, w := range words {
		if w.Refused != "" {
			return realtime.Filter{}, w.Refused
		}
		for _, t := range w.Terms {
			if t.Type == ByColumn {
				term := t.cellTerm()
				if i, ok := columns[column{term.Key, term.Negated}]; ok {
					f.Terms[i].Values = append(f.Terms[i].Values, term.Values...)
					continue
				}
				columns[column{term.Key, term.Negated}] = len(f.Terms)
				f.Terms = append(f.Terms, term)
				continue
			}
			term := realtime.FilterTerm{Field: realtime.FilterName, Value: t.Value, Negated: t.Negated}
			if to, ok := field[t.Type]; ok {
				term.Field = to
			}
			f.Terms = append(f.Terms, term)
		}
	}
	return f, ""
}

// Read takes a query apart, on a list with these columns.
func Read(s string, columns []Column) []Word {
	tokens := scan(s)
	typing := lastPart(s, tokens)
	out := make([]Word, len(tokens))
	for i, t := range tokens {
		out[i] = t.word(s[t.start:t.end], t.start < typing, columns)
	}
	return out
}

// lastPart is where the words begin that no space follows.
func lastPart(s string, tokens []token) int {
	at := len(s)
	for i := len(tokens) - 1; i >= 0 && tokens[i].end == at; i-- {
		at = tokens[i].start
	}
	return at
}

type tokenKind int

const (
	plain tokenKind = iota
	quoted
	paren
)

type token struct {
	kind       tokenKind
	negated    bool
	value      string
	start, end int
	// open: its last quote is not closed.
	open bool
}

const delimiters = ` "'()`

// scan is the tokenizer of @muhgholy/search-query-parser, which the web app has.
func scan(s string) []token {
	var out []token
	pos := 0
	until := func(stop string) string {
		n := strings.IndexAny(s[pos:], stop)
		if n < 0 {
			n = len(s) - pos
		}
		pos += n
		return s[pos-n : pos]
	}
	open := false
	quote := func() string {
		var b strings.Builder
		q := s[pos]
		open = true
		for pos++; pos < len(s); pos++ {
			switch {
			case s[pos] == q:
				open = false
				pos++
				return b.String()
			case s[pos] == '\\' && pos+1 < len(s):
				pos++
			}
			b.WriteByte(s[pos])
		}
		return b.String()
	}
	// list reads a value that is quoted, or several after commas, as typed.
	list := func() string {
		from := pos
		for {
			if pos < len(s) && (s[pos] == '"' || s[pos] == '\'') {
				quote()
			} else {
				until(delimiters + ",")
			}
			if pos >= len(s) || s[pos] != ',' {
				return s[from:pos]
			}
			pos++
		}
	}
	for {
		for pos < len(s) && s[pos] == ' ' {
			pos++
		}
		if pos == len(s) {
			return out
		}
		t := token{start: pos}
		open = false
		if s[pos] == '-' && pos+1 < len(s) && s[pos+1] != ' ' {
			t.negated = true
			pos++
		}
		switch s[pos] {
		case '(', ')':
			t.kind = paren
			pos++
		case '"', '\'':
			t.kind, t.value = quoted, quote()
		default:
			t.value = until(delimiters)
			switch colon := strings.IndexByte(t.value, ':'); {
			case t.negated && strings.HasSuffix(t.value, ":"),
				!t.negated && colon > 0 && (colon == len(t.value)-1 || strings.HasSuffix(t.value, ",")):
				t.value += list()
			}
		}
		t.end, t.open = pos, open
		out = append(out, t)
	}
}

func (t token) word(text string, done bool, columns []Column) Word {
	w := Word{Text: text, Done: done}
	term := func(kind, value string) Word {
		w.Terms = append(w.Terms, Term{Type: kind, Value: value, Negated: t.negated})
		return w
	}
	refuse := func(why string) Word {
		if done || t.kind == paren {
			w.Refused = why
		}
		return w
	}
	key, value, colon := strings.Cut(t.value, ":")
	kind := qualifiers[strings.ToLower(key)]
	switch {
	case t.kind == paren:
		return refuse("Parentheses are not supported: a row has to match every word")
	case !t.negated && t.kind == plain && strings.EqualFold(t.value, "or"):
		return refuse("OR is not supported: a row has to match every word. The word itself goes in quotes: \"" + t.value + "\"")
	case t.kind == quoted && t.value == "" && !done:
		return w
	case t.kind == quoted && !t.negated:
		return term(Phrase, t.value)
	case !colon || kind == "":
		if t.negated && strings.ContainsAny(text, `"'`) {
			return term(Phrase, t.value)
		}
		return term(Text, t.value)
	case value == "":
		return refuse(key + ": needs its value right after it, without a space")
	case !done && (t.open || unquote(value) == ""):
		return w
	}
	values := split(value)
	if len(values) < 2 {
		values = []string{value}
	}
	if len(values) > 1 && !t.negated {
		example := value
		if strings.ContainsAny(value, `"'`) {
			example = "…,…"
		}
		w.Refused = key + ": takes one value. A comma that is part of it goes in quotes: " + key + ":\"" + example + "\""
		return w
	}
	for _, v := range values {
		if kind == ByColumn {
			if w = w.columnTerm(unquote(v), t.negated, columns); w.Refused != "" {
				w.Terms = nil
				return w
			}
		} else {
			w = term(kind, unquote(v))
		}
	}
	return w
}

func unquote(v string) string {
	for _, q := range []string{`"`, `'`} {
		if v == q {
			return ""
		}
		if len(v) > 1 && strings.HasPrefix(v, q) && strings.HasSuffix(v, q) {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// split takes a list apart at the commas outside of quotes.
func split(s string) []string {
	var out []string
	var in byte
	from := 0
	for i := range len(s) {
		switch c := s[i]; {
		case in != 0:
			if c == in {
				in = 0
			}
		case c == '"' || c == '\'':
			in = c
		case c == ',':
			out = append(out, s[from:i])
			from = i + 1
		}
	}
	if from < len(s) {
		out = append(out, s[from:])
	}
	return out
}
