package celenv

import "strings"

// LetVariable is the CEL variable that holds a template's let names. CEL
// reserves the word let, so Parse (under Options.Let) reads the let that
// starts a chain (let.p, let['p']) as this variable; the evaluator binds it.
const LetVariable = "__let__"

// SyntaxError is a syntax error of an expression Parse rewrote. Err is the
// parser's error, positioned in Text; Error speaks of let as written.
type SyntaxError struct {
	Err    error
	Text   string
	shifts []int
}

func (e *SyntaxError) Error() string { return strings.ReplaceAll(e.Err.Error(), LetVariable, "let") }

func (e *SyntaxError) Unwrap() error { return e.Err }

// SourceOffset maps a byte offset in Text to the expression as written.
func (e *SyntaxError) SourceOffset(off int) int { return unshiftLet(off, e.shifts) }

// rewriteLet replaces every identifier let that is not a field name with
// LetVariable, outside string literals and comments. shifts lists the offsets (in the
// rewritten text) after which positions moved, to map positions back.
func rewriteLet(src string) (string, []int) {
	if !strings.Contains(src, "let") {
		return src, nil
	}
	var b strings.Builder
	var shifts []int
	for i := 0; i < len(src); i++ {
		if end := SkipText(src, i); end > i {
			b.WriteString(src[i:end])
			i = end - 1
			continue
		}
		c := src[i]
		if c == 'l' && strings.HasPrefix(src[i:], "let") && (i == 0 || !isIdentByte(src[i-1])) && (i+3 == len(src) || !isIdentByte(src[i+3])) && !afterDot(src, i) {
			b.WriteString(LetVariable)
			shifts = append(shifts, b.Len())
			i += 2
			continue
		}
		b.WriteByte(c)
	}
	return b.String(), shifts
}

// SkipText is the end of the string literal or comment that starts at
// src[i], or i when none does. A literal is in single or double quotes,
// three of which take quotes and newlines inside; after r a backslash is a
// character like any other.
func SkipText(src string, i int) int {
	if strings.HasPrefix(src[i:], "//") {
		if end := strings.IndexByte(src[i:], '\n'); end >= 0 {
			return i + end
		}
		return len(src)
	}
	q := src[i]
	if q != '\'' && q != '"' {
		return i
	}
	raw := false
	if i > 0 && (src[i-1] == 'r' || src[i-1] == 'R') {
		before := i - 1
		if before > 0 && (src[before-1] == 'b' || src[before-1] == 'B') {
			before--
		}
		raw = before == 0 || !isIdentByte(src[before-1])
	}
	quote := src[i : i+1]
	if triple := strings.Repeat(quote, 3); strings.HasPrefix(src[i:], triple) {
		quote = triple
	}
	for j := i + len(quote); j < len(src); j++ {
		if src[j] == '\\' && !raw {
			j++
		} else if strings.HasPrefix(src[j:], quote) {
			return j + len(quote)
		}
	}
	return len(src)
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func afterDot(src string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch src[j] {
		case ' ', '\t', '\n', '\r':
			continue
		case '.':
			return true
		}
		return false
	}
	return false
}

// unshiftLet maps an offset in the rewritten text back to the source.
func unshiftLet(off int, shifts []int) int {
	if off < 0 {
		return off
	}
	d := len(LetVariable) - len("let")
	orig := off
	for _, s := range shifts {
		if off >= s {
			orig -= d
		} else if off > s-len(LetVariable) {
			// Inside the rewritten name: its start.
			orig -= off - (s - len(LetVariable))
		}
	}
	return orig
}
