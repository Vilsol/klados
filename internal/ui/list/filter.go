package list

import (
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
)

var qualifiers = map[string]realtime.FilterField{
	"name": realtime.FilterName, "n": realtime.FilterName,
	"namespace": realtime.FilterNamespace, "ns": realtime.FilterNamespace,
	"label": realtime.FilterLabel, "l": realtime.FilterLabel,
	"annotation": realtime.FilterAnnotation, "ann": realtime.FilterAnnotation,
}

// ParseFilter reads what the user typed as the web list does: words that must
// all be in the name, "quoted words" as one, ns:, label:, annotation: and name:
// before a word, and - before one that must not match.
func ParseFilter(s string) realtime.Filter {
	var f realtime.Filter
	for _, word := range words(s) {
		t := realtime.FilterTerm{Field: realtime.FilterName}
		if rest, ok := strings.CutPrefix(word, "-"); ok && rest != "" {
			t.Negated, word = true, rest
		}
		if q, rest, ok := strings.Cut(word, ":"); ok {
			if field, known := qualifiers[strings.ToLower(q)]; known {
				t.Field, word = field, rest
			}
		}
		if t.Value = strings.ReplaceAll(word, `"`, ""); t.Value != "" {
			f.Terms = append(f.Terms, t)
		}
	}
	return f
}

// words splits at the spaces outside of quotes.
func words(s string) []string {
	quoted := false
	return strings.FieldsFunc(s, func(r rune) bool {
		if r == '"' {
			quoted = !quoted
		}
		return r == ' ' && !quoted
	})
}
