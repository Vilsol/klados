// Package visible writes the names that strangers chose for sentences of klados.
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

func hidden(r rune) bool {
	return r != ' ' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Z, unicode.Other_Default_Ignorable_Code_Point)
}
