package ui

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// PromQL is a query with ${expr} parts (docs/PLUGIN_UI.md 4.7.3). Where a part
// stands decides what its value may be and how it is written there, so that no
// value makes another query of it: at most one that finds nothing.
type PromQL struct {
	Text
	places    []place // of each of Parts that is an expression, in their order
	source    string
	file      string
	line, col int
}

// MaxPromQL bounds a query with its values.
const MaxPromQL = 8 << 10

type place uint8

const (
	labelPlace    place = iota // {pod="${…}"}, != too
	regexPlace                 // {pod=~"${…}-.*"}, !~ too
	durationPlace              // [${…}], [1h:${…}], offset ${…}
	numberPlace                // > ${…}, topk(${…}, …)
)

const (
	inLabels = `write it as {pod="${metadata.name}"}: the host escapes it there`
	inWords  = "write the names, functions and operators of a query out"
)

// promQLPlaces tells where the expressions of a query stand. If one stands where
// no value may, it gives its index, and why with what to write instead.
func promQLPlaces(segs []textSegment) (places []place, bad int, why, fix string) {
	var l promQLLexer
	for i, seg := range segs {
		if !seg.isExpr {
			if !l.read(seg.literal) {
				return nil, i - 1, "${…} can be a number here, not a name or a part of one", inWords
			}
			continue
		}
		p, why, fix := l.hole()
		if why != "" {
			return nil, i, why, fix
		}
		places = append(places, p)
	}
	for _, s := range l.regexes {
		if len(s.holes) > 0 && !s.whole() {
			return nil, s.holes[0], "${…} stands inside a construct of the regular expression", `write it where a word could stand, as in pod=~"${…}-.*", not in […], \Q…\E or behind a \`
		}
	}
	return places, -1, "", ""
}

// promQLLexer reads as much of PromQL as it takes to tell what a value would
// stand in: the literal pieces of a query, with holes between them.
type promQLLexer struct {
	at      int // the segment being read
	quote   byte
	escaped bool
	comment bool
	open    []byte // of { [ (
	op      string // the last thing read, if it is made of = ! ~
	word    string // the last thing read, if it is a word or number; it touches what comes next
	before  string // the word before spaces
	last    byte   // the last byte that was no space
	value   bool   // a value outside quotes was the last thing read, and touches what comes next
	str     *promQLString
	regexes []*promQLString
}

// promQLString is a quoted regular expression, with a named group for each value.
type promQLString struct {
	text  strings.Builder
	holes []int
}

func holeName(i int) string { return "klados" + strconv.Itoa(i) }

// whole tells whether every value of the regular expression is a part of it on
// its own.
func (s *promQLString) whole() bool {
	text, err := strconv.Unquote(`"` + s.text.String() + `"`)
	if err != nil {
		return false
	}
	re, err := syntax.Parse(text, syntax.Perl)
	if err != nil {
		return false
	}
	names := re.CapNames()
	for _, h := range s.holes {
		n := 0
		for _, name := range names {
			if name == holeName(h) {
				n++
			}
		}
		if n != 1 {
			return false
		}
	}
	return true
}

// isWord tells whether c goes on a name or a number.
func (l *promQLLexer) isWord(c byte) bool {
	return c == ':' && l.inside() != '[' || c == '_' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func (l *promQLLexer) inside() byte {
	if len(l.open) == 0 {
		return 0
	}
	return l.open[len(l.open)-1]
}

// read reads a literal piece; false when it goes on a value outside quotes.
func (l *promQLLexer) read(s string) bool {
	l.at++
	for i := range len(s) {
		c := s[i]
		switch {
		case l.quote != 0:
			if l.str != nil && (l.escaped || c != l.quote) {
				l.str.text.WriteByte(c)
			}
			switch {
			case l.escaped:
				l.escaped = false
			case c == '\\' && l.quote != '`':
				l.escaped = true
			case c == l.quote:
				l.quote, l.str = 0, nil
				l.op, l.word, l.before, l.last = "", "", "", c
			}
			continue
		case l.comment:
			l.comment = c != '\n' && c != '\r'
			continue
		case l.value && (l.isWord(c) || c == '{' || c == '(' || c == '[' && l.inside() != '['):
			return false
		}
		l.value = false
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if l.word != "" {
				l.before, l.word = l.word, ""
			}
			continue
		case c == '#':
			l.comment = true
			continue
		case l.isWord(c):
			l.word, l.op, l.last = l.word+string(c), "", c
			continue
		case c == '=' || c == '!' || c == '~':
			if l.last == '=' || l.last == '!' {
				l.op += string(c)
			} else {
				l.op = string(c)
			}
			l.word, l.before, l.last = "", "", c
			continue
		case c == '"' || c == '\'' || c == '`':
			l.quote = c
			if l.inside() == '{' && c == '"' && (l.op == "=~" || l.op == "!~") {
				l.str = &promQLString{}
				l.regexes = append(l.regexes, l.str)
			}
			continue
		case c == '{' || c == '[' || c == '(':
			l.open = append(l.open, c)
		case (c == '}' || c == ']' || c == ')') && len(l.open) > 0:
			l.open = l.open[:len(l.open)-1]
		}
		// offset -5m
		if c != '-' || l.word != "" {
			l.before = ""
		}
		l.word, l.op, l.last = "", "", c
	}
	return true
}

// hole reads a value.
func (l *promQLLexer) hole() (p place, why, fix string) {
	at := l.at
	l.at++
	switch {
	case l.comment:
		return 0, "${…} stands in a comment", "remove it"
	case l.quote != 0:
		switch {
		case l.quote != '"':
			return 0, "${…} stands in a quoted text that is not in double quotes", inLabels
		case l.inside() != '{' || l.op == "":
			return 0, "${…} in a quoted text may stand only in a label's value", inLabels
		case l.escaped:
			return 0, `${…} stands behind a \`, "remove the \\, the host escapes the value"
		}
		switch l.op {
		case "=", "!=":
			return labelPlace, "", ""
		case "=~", "!~":
			if l.str != nil {
				l.str.holes = append(l.str.holes, at)
				l.str.text.WriteString("(?P<" + holeName(at) + ">x)")
				return regexPlace, "", ""
			}
		}
		return 0, "${…} in a quoted text may stand only in a label's value", inLabels
	case l.inside() == '{':
		return 0, "${…} between { and } may stand only in a label's value, in double quotes", inLabels
	case l.word != "" || l.value:
		return 0, "${…} goes on a word or a number of the query", inWords
	}
	if l.last == '"' || l.last == '\'' || l.last == '`' || l.last == ')' || l.last == ']' || l.last == '}' {
		return 0, "${…} stands where an operator is expected", inWords
	}
	p = numberPlace
	switch {
	case l.inside() == '[':
		if l.last != '[' && l.last != ':' {
			return 0, "${…} in […] must be a whole duration", "write [${…}], or [1h:${…}]"
		}
		p = durationPlace
	case strings.EqualFold(l.before, "offset"):
		p = durationPlace
	}
	l.value, l.word, l.before, l.op, l.last = true, "", "", "", '0'
	return p, "", ""
}

var (
	labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	promDuration = regexp.MustCompile(`^([0-9]+y)?([0-9]+w)?([0-9]+d)?([0-9]+h)?([0-9]+m)?([0-9]+s)?([0-9]+ms)?$`)
)

// noText is a regular expression that matches nothing.
const noText = `[^\x00-\x{10FFFF}]`

// write is v as it stands in place p.
func (p place) write(v any) (string, error) {
	switch p {
	case regexPlace:
		texts, isList := v.([]any)
		if !isList {
			texts = []any{v}
		}
		if len(texts) > MaxCompared {
			return "", fmt.Errorf("a query takes at most %d texts of a list, not %d", MaxCompared, len(texts))
		}
		quoted := make([]string, len(texts))
		for i, t := range texts {
			s, err := matchedText(t)
			if err != nil {
				return "", err
			}
			quoted[i] = regexp.QuoteMeta(s)
		}
		if len(quoted) == 0 {
			// None of no texts: an empty group would match what lacks the label.
			quoted = []string{noText}
		}
		return labelEscaper.Replace("(?:" + strings.Join(quoted, "|") + ")"), nil
	case labelPlace:
		s, err := matchedText(v)
		return labelEscaper.Replace(s), err
	case durationPlace:
		return durationValue(v)
	}
	return numberValue(v)
}

func matchedText(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return strings.ToValidUTF8(x, string(unicode.ReplacementChar)), nil
	case bool:
		return strconv.FormatBool(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case uint64:
		return strconv.FormatUint(x, 10), nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	}
	return "", fmt.Errorf("a label's value is a text, not %s", describeValue(v))
}

func durationValue(v any) (string, error) {
	var d time.Duration
	switch x := v.(type) {
	case string:
		if x != "" && len(x) < 64 && promDuration.MatchString(x) && strings.Trim(x, "0ywdhms") != "" {
			return x, nil
		}
		var err error
		if d, err = time.ParseDuration(x); err != nil {
			return "", fmt.Errorf("a duration is written as 5m or 1h30m, not as %s", describeValue(v))
		}
	case time.Duration:
		d = x
	default:
		return "", fmt.Errorf("this is a duration, as 5m or 1h30m, not %s", describeValue(v))
	}
	if d < time.Millisecond {
		return "", errors.New("the duration is shorter than 1ms")
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + "ms", nil
}

func numberValue(v any) (string, error) {
	var s string
	switch x := v.(type) {
	case int64:
		s = strconv.FormatInt(x, 10)
	case uint64:
		s = strconv.FormatUint(x, 10)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "", errors.New("the number is not finite")
		}
		s = strconv.FormatFloat(x, 'g', -1, 64)
	default:
		return "", fmt.Errorf("this is a number, not %s", describeValue(v))
	}
	if s[0] == '-' {
		s = "(" + s + ")" // a -5 is a - 5
	}
	return s, nil
}

// promQL is the query of f with its values.
func (ev *ev) promQL(f *field, s *bind) res {
	if f == nil || f.query == nil {
		return res{st: stError, msg: "no query"}
	}
	var b strings.Builder
	out, i := res{}, 0
	for _, p := range f.query.Parts {
		if p.Expr == nil {
			b.WriteString(p.Literal)
			continue
		}
		r := ev.eval(p.Expr, s)
		if !r.ok() {
			return r
		}
		out.stale = out.stale || r.stale
		text, err := f.query.places[i].write(r.v)
		if err != nil {
			return ev.fail(p.Expr, stError, err.Error(), "type")
		}
		if b.WriteString(text); b.Len() > MaxPromQL {
			return ev.fail(p.Expr, stError, fmt.Sprintf("the query is longer than %d KiB with its values", MaxPromQL>>10), "size")
		}
		i++
	}
	out.v = b.String()
	return out
}
