// Package visible writes what strangers chose for places among klados' own words.
package visible

import (
	"fmt"
	"strings"
	"unicode"
)

// Name is a name as a question, a title or a label has it: what a reader cannot
// see, takes for a space, or finds the rest of the sentence turned around or
// broken by, is spelled out (\u202e). A cluster checks most names of objects;
// nobody checks those of contexts, or what an aggregated API server sends.
//
// frontend/src/lib/utils/visible.ts is its twin.
func Name(s string) string {
	if strings.IndexFunc(s, hidden) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if hidden(r) {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Line is a text on one line, without control characters and those that turn
// the direction of what follows.
func Line(s string) string {
	const breaks = "\n\t\u2028\u2029"
	bad := func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || strings.ContainsRune(breaks, r)
	}
	if strings.IndexFunc(s, bad) < 0 {
		return s
	}
	broken := strings.ContainsAny(s, breaks)
	s = strings.Map(func(r rune) rune {
		if bad(r) && !strings.ContainsRune(breaks, r) {
			return -1
		}
		return r
	}, s)
	if broken {
		s = strings.Join(strings.Fields(s), " ")
	}
	return s
}

func hidden(r rune) bool {
	return r != ' ' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Z, unicode.Other_Default_Ignorable_Code_Point)
}

// List has names in a sentence: "a, b and c".
func List(names []string) string {
	last := len(names) - 1
	if last < 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}
