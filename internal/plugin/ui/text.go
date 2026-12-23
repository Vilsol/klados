package ui

import "fmt"

// Text is a prose field with ${expr} parts (section 5.1).
type Text struct {
	Parts []TextPart `json:"parts"`
}

// TextPart is a literal, or an expression whose value is inserted.
type TextPart struct {
	Literal string `json:"literal,omitempty"`
	Expr    *Expr  `json:"expr,omitempty"`
}

// textSegment is one piece of a text field before compiling.
type textSegment struct {
	literal string
	expr    string
	offset  int // byte offset of expr in the text
	isExpr  bool
}

// splitText cuts prose into literals and ${} expressions. $${ writes a
// literal ${. An unterminated ${ is an error at its offset.
func splitText(s string) ([]textSegment, int, error) {
	var out []textSegment
	lit := []byte{}
	for i := 0; i < len(s); {
		if s[i] == '$' && i+2 < len(s) && s[i+1] == '$' && s[i+2] == '{' {
			lit = append(lit, '$', '{')
			i += 3
			continue
		}
		if s[i] == '$' && i+1 < len(s) && s[i+1] == '{' {
			end, err := closing(s[i+2:])
			if err != nil {
				return nil, i, err
			}
			if len(lit) > 0 {
				out = append(out, textSegment{literal: string(lit)})
				lit = []byte{}
			}
			out = append(out, textSegment{expr: s[i+2 : i+2+end], offset: i + 2, isExpr: true})
			i += 2 + end + 1
			continue
		}
		lit = append(lit, s[i])
		i++
	}
	if len(lit) > 0 {
		out = append(out, textSegment{literal: string(lit)})
	}
	return out, -1, nil
}

// closing finds the } that ends an interpolation, skipping the braces of
// map literals and string literals inside it.
func closing(s string) (int, error) {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '{':
			depth++
		case c == '}':
			if depth == 0 {
				return i, nil
			}
			depth--
		}
	}
	return 0, fmt.Errorf("${ is never closed")
}
