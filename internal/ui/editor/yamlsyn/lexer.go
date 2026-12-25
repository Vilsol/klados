// Package yamlsyn is the editor's YAML tokeniser and structure analysis:
// a hand-written line lexer whose only state between lines is a small
// integer (inside a block scalar, inside a multi-line flow collection or
// quoted string), an incremental Highlighter that keeps that state per line
// and re-lexes after an edit only until the state converges, and the
// structural queries completion needs (the key path at a position, the
// document a line belongs to).
//
// It is a highlighter's lexer, not a parser: it never fails, it accepts
// what the YAML 1.2 block and flow syntax allows line by line, and the
// validator (package schema) parses the text properly in the background.
package yamlsyn

import "strings"

// Kind classifies a token.
type Kind uint8

// Token kinds. Value kinds (String, Number, Bool, Null, Plain) describe a
// scalar in value position; Key is a mapping key.
const (
	Plain Kind = iota // a plain scalar value
	Key
	String // quoted
	Number
	Bool
	Null
	Comment
	Punct // : - ? , [ ] { } and block scalar headers
	Anchor
	Alias
	Tag
	DocMarker // --- and ...
	Directive // %YAML, %TAG
	BlockText // the content of a | or > block scalar
	numKinds
)

var kindNames = [...]string{"plain", "key", "string", "number", "bool", "null", "comment", "punct", "anchor", "alias", "tag", "doc", "directive", "block"}

func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "?"
}

// Token is a run of one kind within a line, as byte offsets in the line.
type Token struct {
	Start, End int
	Kind       Kind
}

// State is the lexer state at a line boundary.
//
//	bits 0-1  mode: normal, block scalar, quoted string
//	bits 2-3  quote: 1 single, 2 double (mode quoted)
//	bits 4-11 flow depth (brackets open across lines), saturating at 255
//	bits 12+  block scalar: the parent's column (content is indented more)
type State uint32

const (
	modeNormal = 0
	modeBlock  = 1
	modeQuoted = 2
)

func (s State) mode() int        { return int(s & 3) }
func (s State) quote() byte      { return [...]byte{0, '\'', '"', 0}[(s>>2)&3] }
func (s State) depth() int       { return int(s>>4) & 0xff }
func (s State) blockParent() int { return int(s >> 12) }

// Open: a quoted string or a flow collection goes on in the next line. Quoted: it
// is a string. Block: the next line begins a block scalar, or goes on in one.
func (s State) Open() bool   { return s.Quoted() || s.mode() == modeNormal && s.depth() > 0 }
func (s State) Quoted() bool { return s.mode() == modeQuoted }
func (s State) Block() bool  { return s.mode() == modeBlock }

// unquoted is st after a string in braces, if it is in one.
func (s State) unquoted() State {
	if !s.Quoted() || s.depth() == 0 {
		return s
	}
	return mkState(modeNormal, 0, s.depth(), s.blockParent())
}

func mkState(mode int, quote byte, depth, parent int) State {
	q := State(0)
	switch quote {
	case '\'':
		q = 1
	case '"':
		q = 2
	}
	return State(mode) | q<<2 | State(min(depth, 255))<<4 | State(min(parent, 1<<19))<<12
}

// Lex tokenises one line (without its newline) that starts in state st,
// appends the tokens to out, and returns them with the state at the start
// of the next line. Gaps between tokens are whitespace.
func Lex(line string, st State, out []Token) ([]Token, State) {
	if isDocStart(line) {
		st = 0 // whatever was left open before it
	}
	l := lexer{s: line, out: out, depth: st.depth()}
	switch st.mode() {
	case modeBlock:
		ind := indentOf(line)
		if ind == len(line) || ind > st.blockParent() {
			if ind < len(line) {
				l.emit(ind, len(line), BlockText)
			}
			return l.out, st
		}
	case modeQuoted:
		q := st.quote()
		end, closed := scanQuoted(line, 0, q)
		l.emit(0, end, String)
		if !closed {
			return l.out, st
		}
		l.i = end
		l.afterValue = true
	}
	l.run()
	switch {
	case l.openQuote != 0:
		return l.out, mkState(modeQuoted, l.openQuote, l.depth, 0)
	case l.blockParent >= 0:
		return l.out, mkState(modeBlock, 0, 0, l.blockParent)
	}
	return l.out, mkState(modeNormal, 0, l.depth, 0)
}

type lexer struct {
	s     string
	i     int
	out   []Token
	depth int
	// nodeCol is the column of the innermost block node started on this
	// line ("- " or a key), the parent of a block scalar.
	nodeCol     int
	blockParent int
	openQuote   byte
	afterValue  bool // a scalar was just read: a ':' after it makes it a key
}

func (l *lexer) emit(a, b int, k Kind) {
	if b > a {
		l.out = append(l.out, Token{Start: a, End: b, Kind: k})
	}
}

func indentOf(s string) int {
	i := 0
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' }

// spaceOrEnd reports whether position i is the end or a blank.
func (l *lexer) spaceOrEnd(i int) bool { return i >= len(l.s) || isSpace(l.s[i]) }

func (l *lexer) run() {
	s := l.s
	l.blockParent = -1
	ind := indentOf(s)
	l.nodeCol = ind
	if l.i == 0 && l.depth == 0 {
		switch {
		case strings.HasPrefix(s, "%"):
			l.emit(0, len(s), Directive)
			return
		case (strings.HasPrefix(s, "---") || strings.HasPrefix(s, "...")) && l.spaceOrEnd(3):
			l.emit(0, 3, DocMarker)
			l.i = 3
			l.nodeCol = -1
		}
	}
	for l.i < len(s) {
		c := s[l.i]
		switch {
		case isSpace(c):
			l.i++
		case c == '#' && (l.i == 0 || isSpace(s[l.i-1])):
			l.emit(l.i, len(s), Comment)
			return
		case (c == '-' || c == '?') && l.depth == 0 && l.spaceOrEnd(l.i+1) && !l.afterValue:
			l.emit(l.i, l.i+1, Punct)
			l.nodeCol = l.i
			l.i++
		case c == ':' && l.spaceOrEnd(l.i+1) || c == ':' && l.depth > 0 && l.i+1 < len(s) && strings.IndexByte(",]}", s[l.i+1]) >= 0:
			l.emit(l.i, l.i+1, Punct)
			l.i++
			l.afterValue = false
		case c == '[' || c == '{':
			l.emit(l.i, l.i+1, Punct)
			l.depth++
			l.i++
			l.afterValue = false
		case c == ']' || c == '}':
			l.emit(l.i, l.i+1, Punct)
			l.depth = max(0, l.depth-1)
			l.i++
			l.afterValue = true
		case c == ',' && l.depth > 0:
			l.emit(l.i, l.i+1, Punct)
			l.i++
			l.afterValue = false
		case c == '"' || c == '\'':
			start := l.i
			end, closed := scanQuoted(s, l.i+1, c)
			l.i = end
			if !closed {
				l.emit(start, end, String)
				l.openQuote = c
				return
			}
			l.scalar(start, end, String)
		case (c == '|' || c == '>') && l.depth == 0 && l.blockHeader():
			return
		case c == '&' || c == '*' || c == '!':
			start := l.i
			for l.i < len(s) && !isSpace(s[l.i]) && (l.depth == 0 || strings.IndexByte(",[]{}", s[l.i]) < 0) {
				l.i++
			}
			k := Tag
			switch c {
			case '&':
				k = Anchor
			case '*':
				k = Alias
			}
			l.emit(start, l.i, k)
		default:
			l.plain()
		}
	}
}

// blockHeader lexes "|", ">", with chomping and indentation indicators and
// an optional comment; the following lines are the block's content.
func (l *lexer) blockHeader() bool {
	s := l.s
	j := l.i + 1
	for j < len(s) && strings.IndexByte("+-0123456789", s[j]) >= 0 {
		j++
	}
	k := j
	for k < len(s) && isSpace(s[k]) {
		k++
	}
	if k < len(s) && !(s[k] == '#' && k > j) {
		return false
	}
	l.emit(l.i, j, Punct)
	if k < len(s) {
		l.emit(k, len(s), Comment)
	}
	// After "--- |" there is no parent node: indented lines are content.
	l.blockParent = max(l.nodeCol, 0)
	l.i = len(s)
	return true
}

// scanQuoted returns the end of a quoted scalar whose body starts at i
// (after the opening quote), and whether it closed on this line.
func scanQuoted(s string, i int, q byte) (int, bool) {
	for i < len(s) {
		switch c := s[i]; {
		case q == '"' && c == '\\':
			i += 2
		case c == q:
			if q == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1, true
		default:
			i++
		}
	}
	return len(s), false
}

// plain reads a plain scalar: up to ": ", " #", or a flow indicator inside
// a flow collection.
func (l *lexer) plain() {
	s := l.s
	start := l.i
	end := start
	for l.i < len(s) {
		c := s[l.i]
		if c == ':' && (l.spaceOrEnd(l.i+1) || (l.depth > 0 && strings.IndexByte(",]}", s[l.i+1]) >= 0)) {
			break
		}
		if c == '#' && l.i > start && isSpace(s[l.i-1]) {
			break
		}
		if l.depth > 0 && strings.IndexByte(",[]{}", c) >= 0 {
			break
		}
		l.i++
		if !isSpace(c) {
			end = l.i
		}
	}
	l.i = end
	l.scalar(start, end, classify(s[start:end]))
}

// scalar emits a scalar, as a Key when a ':' indicator follows it.
func (l *lexer) scalar(start, end int, k Kind) {
	j := end
	for j < len(l.s) && isSpace(l.s[j]) {
		j++
	}
	if j < len(l.s) && l.s[j] == ':' && (l.spaceOrEnd(j+1) || l.depth > 0) {
		k = Key
		if l.depth == 0 {
			l.nodeCol = start
		}
	}
	l.emit(start, end, k)
	l.afterValue = k != Key
}

// classify types a plain scalar as YAML 1.1 does (what Kubernetes'
// sigs.k8s.io/yaml reads): booleans include yes/no/on/off.
func classify(v string) Kind {
	if len(v) <= 5 {
		for _, b := range [...]string{"true", "false", "yes", "no", "on", "off", "y", "n"} {
			if strings.EqualFold(v, b) {
				return Bool
			}
		}
		if v == "" || v == "~" || strings.EqualFold(v, "null") {
			return Null
		}
	}
	if isNumber(v) {
		return Number
	}
	return Plain
}

func isNumber(v string) bool {
	s := strings.TrimLeft(v, "+-")
	if s == "" {
		return false
	}
	if strings.EqualFold(s, ".inf") || strings.EqualFold(s, ".nan") {
		return true
	}
	if len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'o' || s[1] == 'X') {
		for _, c := range s[2:] {
			if !strings.ContainsRune("0123456789abcdefABCDEF_", c) {
				return false
			}
		}
		return true
	}
	digits, dot, exp := 0, false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9' || c == '_':
			digits++
		case c == '.' && !dot && !exp:
			dot = true
		case (c == 'e' || c == 'E') && digits > 0 && !exp:
			exp = true
			if i+1 < len(s) && (s[i+1] == '+' || s[i+1] == '-') {
				i++
			}
		default:
			return false
		}
	}
	return digits > 0
}
