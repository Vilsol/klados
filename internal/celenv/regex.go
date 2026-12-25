package celenv

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
)

// Regular expressions. Go matches in time proportional to the text times the
// size of the compiled expression, and that size is not the length of the
// pattern: (.?){1000} compiles to some 4,000 instructions. So a pattern's
// size is known before it is compiled, and matching is charged by it.

const (
	// MaxRegexSize is the largest compiled regular expression, in
	// instructions; MaxRegexLength the longest pattern in bytes.
	MaxRegexSize   = 10_000
	MaxRegexLength = 4_096
	// regexCompileWork is the work of compiling one instruction;
	// regexStepWork that of trying one on one character, and regexCharWork
	// that of a character itself; regexFindWork that of setting up a search.
	regexCompileWork = 200
	regexStepWork    = 5
	regexCharWork    = 40
	regexFindWork    = 400
)

// regex is a compiled pattern. next finds a match that starts after the
// first character of its input (compiled when needed).
type regex struct {
	src  string
	re   *regexp.Regexp
	size int64
	next func() (*regexp.Regexp, error)
}

// regexCache keeps the last pattern one call used: most patterns are
// constants.
type regexCache struct{ last atomic.Pointer[regex] }

func (c *regexCache) get(m *meter, fn, src string) (*regex, error) {
	if r := c.last.Load(); r != nil && r.src == src {
		return r, nil
	}
	m.charge(int64(len(src))*16, fn)
	size, canonical, err := regexSize(src)
	if err != nil {
		return nil, err
	}
	m.charge(size*regexCompileWork, fn)
	re, err := regexp.Compile(src)
	if err != nil {
		return nil, err
	}
	r := &regex{src: src, re: re, size: size}
	r.next = sync.OnceValues(func() (*regexp.Regexp, error) {
		return regexp.Compile(`\A(?s:.)(?s:.*?)(` + canonical + `)`)
	})
	c.last.Store(r)
	return r, nil
}

// regexSize is about the number of instructions src compiles to, and src as
// the parser writes it.
func regexSize(src string) (n int64, canonical string, err error) {
	if len(src) > MaxRegexLength {
		return 0, "", fmt.Errorf("a regular expression of %d bytes is longer than %d", len(src), MaxRegexLength)
	}
	parsed, err := syntax.Parse(src, syntax.Perl)
	if err != nil {
		return 0, "", err
	}
	if n = instructions(parsed); n > MaxRegexSize {
		return 0, "", fmt.Errorf("the regular expression repeats too much: it compiles to more than %d instructions", MaxRegexSize)
	}
	return n, parsed.String(), nil
}

func instructions(re *syntax.Regexp) int64 {
	var n int64
	for _, sub := range re.Sub {
		n = min(n+instructions(sub), MaxRegexSize+1)
	}
	switch re.Op {
	case syntax.OpLiteral:
		n += int64(len(re.Rune))
	case syntax.OpCapture, syntax.OpAlternate:
		n += int64(len(re.Sub)) + 1
	case syntax.OpRepeat:
		n = (n + 1) * int64(max(re.Max, re.Min+1, 1))
	case syntax.OpConcat:
	default:
		n++
	}
	return min(n, MaxRegexSize+1)
}

// scan is the work of matching r once against a text.
func (r *regex) scan(text string) int64 {
	return saturate(int64(len(text)+1), r.size*regexStepWork+regexCharWork)
}

func runMatches(m *meter, c call, cache *regexCache) ref.Val {
	text, ok := c.a.(types.String)
	pattern, ok2 := c.b.(types.String)
	if !ok || !ok2 {
		return nil
	}
	r, err := cache.get(m, "matches", string(pattern))
	if err != nil {
		return types.NewErr("%v", err)
	}
	m.charge(r.scan(string(text)), "matches")
	return types.Bool(r.re.MatchString(string(text)))
}

func runExtract(m *meter, c call, cache *regexCache) ref.Val {
	text := string(c.a.(types.String))
	r, err := cache.get(m, "regex.extract", string(c.b.(types.String)))
	if err != nil {
		return types.WrapErr(err)
	}
	if r.re.NumSubexp() > 1 {
		return types.WrapErr(fmt.Errorf("regular expression has more than one capturing group: %q", r.src))
	}
	m.charge(r.scan(text), "regex.extract")
	match := r.re.FindStringSubmatch(text)
	switch {
	case len(match) == 0:
		return types.OptionalNone
	case len(match) == 1:
		return types.OptionalOf(types.String(match[0]))
	case match[1] == "":
		return types.OptionalNone
	}
	return types.OptionalOf(types.String(match[1]))
}

func runExtractAll(m *meter, c call, cache *regexCache) ref.Val {
	text := string(c.a.(types.String))
	r, err := cache.get(m, "regex.extractAll", string(c.b.(types.String)))
	if err != nil {
		return types.WrapErr(err)
	}
	group := r.re.NumSubexp()
	if group > 1 {
		return types.WrapErr(fmt.Errorf("regular expression has more than one capturing group: %q", r.src))
	}
	out := []string{}
	err = r.each(m, "regex.extractAll", text, func(match []int) error {
		m.charge(nodeWork*2, "regex.extractAll")
		s := ""
		if match[2*group] >= 0 {
			s = text[match[2*group]:match[2*group+1]]
		}
		if group == 0 || s != "" {
			out = append(out, s)
		}
		return nil
	})
	if err != nil {
		return types.WrapErr(err)
	}
	return types.NewStringList(types.DefaultTypeAdapter, out)
}

// runRegexReplace is regex.replace(text, pattern, replacement, count = -1).
func runRegexReplace(m *meter, c call, cache *regexCache) ref.Val {
	text, repl := string(c.a.(types.String)), string(c.c.(types.String))
	count := int64(-1)
	if c.n > 3 {
		count = int64(c.d.(types.Int))
	}
	if count == 0 {
		return types.String(text)
	}
	r, err := cache.get(m, "regex.replace", string(c.b.(types.String)))
	if err != nil {
		return types.WrapErr(err)
	}
	var b strings.Builder
	last := 0
	done := errorString("done")
	err = r.each(m, "regex.replace", text, func(match []int) error {
		if count == 0 {
			return done
		}
		count--
		m.charge(int64(len(repl))+nodeWork, "regex.replace")
		b.WriteString(text[last:match[0]])
		last = match[1]
		if err := expand(m, &b, r.re, text, repl, match); err != nil {
			return err
		}
		if b.Len() > MaxStringBytes {
			return tooLong("regex.replace", int64(b.Len()))
		}
		return nil
	})
	if err != nil && !errors.Is(err, done) {
		return types.WrapErr(err)
	}
	if n := b.Len() + len(text) - last; n > MaxStringBytes {
		return types.WrapErr(tooLong("regex.replace", int64(n)))
	}
	b.WriteString(text[last:])
	return types.String(b.String())
}

type errorString string

func (e errorString) Error() string { return string(e) }

// expand writes one replacement: \1 to \9 are groups, \0 the match, \\ a
// backslash.
func expand(m *meter, b *strings.Builder, re *regexp.Regexp, text, repl string, match []int) error {
	for i := 0; i < len(repl); i++ {
		if repl[i] != '\\' {
			b.WriteByte(repl[i])
			continue
		}
		if i++; i >= len(repl) {
			return fmt.Errorf("invalid replacement string: '%s' \\ not allowed at end", repl)
		}
		if repl[i] == '\\' {
			b.WriteByte('\\')
			continue
		}
		g, err := strconv.Atoi(repl[i : i+1])
		if err != nil {
			return fmt.Errorf("invalid replacement string: '%s' \\ must be followed by a digit or \\", repl)
		}
		if g > re.NumSubexp() {
			return fmt.Errorf("replacement string references group %d but regex has only %d group(s)", g, re.NumSubexp())
		}
		if from, to := match[2*g], match[2*g+1]; from >= 0 {
			if b.Len()+to-from > MaxStringBytes {
				return tooLong("regex.replace", int64(b.Len()+to-from))
			}
			m.charge(int64(to-from), "regex.replace")
			b.WriteString(text[from:to])
		}
	}
	return nil
}

// each calls f with every match of r in text, as FindAllStringSubmatchIndex
// gives them. That one call can be quadratic (every match may look at the
// text to its end), so each match is searched on its own, and charged for
// every character as it is read.
func (r *regex) each(m *meter, fn, text string, f func(match []int) error) error {
	for pos, last := 0, -1; pos <= len(text); {
		match, err := r.find(m, fn, text, pos)
		if err != nil {
			return err
		}
		if match == nil {
			return nil
		}
		empty := match[1] == pos
		accept := !empty || match[0] != last
		last = match[1]
		if empty {
			_, w := utf8.DecodeRuneInString(text[pos:])
			pos += max(w, 1)
		} else {
			pos = match[1]
		}
		if accept {
			if err := f(match); err != nil {
				return err
			}
		}
	}
	return nil
}

// find is the first match in text that starts at pos or later. After the
// start, the character before pos is given to the expression too, so that
// \b, ^ and (?m)^ see it, and next skips it.
func (r *regex) find(m *meter, fn, text string, pos int) ([]int, error) {
	m.charge(regexFindWork, fn)
	in := &meteredText{m: m, fn: fn, step: r.size*regexStepWork + regexCharWork}
	if pos == 0 {
		in.text = text
		return r.re.FindReaderSubmatchIndex(in), nil
	}
	next, err := r.next()
	if err != nil {
		return nil, err
	}
	_, w := utf8.DecodeLastRuneInString(text[:pos])
	in.text, in.step = text[pos-w:], in.step+8*regexStepWork
	match := next.FindReaderSubmatchIndex(in)
	if match == nil {
		return nil, nil
	}
	match = match[2:]
	for i := range match {
		if match[i] >= 0 {
			match[i] += pos - w
		}
	}
	return match, nil
}

// meteredText charges the meter for every character an expression reads.
type meteredText struct {
	m    *meter
	fn   string
	text string
	step int64
}

func (t *meteredText) ReadRune() (rune, int, error) {
	t.m.charge(t.step, t.fn)
	if t.text == "" {
		return 0, 0, io.EOF
	}
	c, w := utf8.DecodeRuneInString(t.text)
	t.text = t.text[w:]
	return c, w, nil
}
