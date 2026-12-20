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
// LetVariable, outside string literals. shifts lists the offsets (in the
// rewritten text) after which positions moved, to map positions back.
func rewriteLet(src string) (string, []int) {
	if !strings.Contains(src, "let") {
		return src, nil
	}
	var b strings.Builder
	var shifts []int
	var quote byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			b.WriteByte(c)
			continue
		}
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
