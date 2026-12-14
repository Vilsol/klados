// Package jsonpath turns CRD printer-column JSONPaths into CEL. It ports
// frontend/src/lib/registry/jsonpath.ts; testdata/discovery_descriptors.json
// in internal/resource (written from the TypeScript) keeps the two identical,
// so change both together.
//
// The dialect is client-go's util/jsonpath: the API server only checks that a
// printer column's jsonPath starts with "." (apiextensions validation,
// validateSimpleJSONPath), then its table convertor parses "{" + jsonPath +
// "}" with util/jsonpath and prints the first result (tableconvertor.go,
// results[0][0]). Supported here: fields (backslash escapes, any key
// characters but the terminators), 'quoted' bracket keys (reparsed as a dotted
// path, as client-go does), integer indexes (negative from the end), [*] and
// .* wildcards over lists, and filters [?(@.path op literal)] or [?(@.path)]
// with a string, integer, float or boolean literal. Anything else, and any
// path over the limits below, has no translation (""), so its column is left
// out: the input is never passed through as text.
//
// The CEL, evaluated by cel-go in the realtime Projector, is the same text
// frontend/src/lib/registry/jsonpath.ts emits (the shared fixture pins both)
// and keeps to a small subset: has() on identifier selections only, `in` for
// other keys, size(), exists/filter, ternaries and right-nested &&. It is
// total over missing fields, nulls and short lists: the first match, or null.
// A value of the wrong type (a list or scalar where a field is read, a map or
// scalar where an index, wildcard or filter is) makes cel-go fail; the
// Projector shows such a column (resource.Column.FromJSONPath) as empty, as
// kubectl prints nothing, and keeps the error cell for the cost limit only.
//
// Where kubectl prints something else:
//   - After a wildcard or filter, an element of the wrong type for the next
//     field (a list or scalar) empties the cell; kubectl skips the element
//     and prints the next match.
//   - A filter whose operand and literal differ in type compares them as CEL
//     does: == and != hold or fail for that element alone, and an integer
//     orders against a float; kubectl fails the whole path and prints
//     nothing.
//   - .* over a map or a string empties the cell; kubectl iterates the map's
//     values and the string's bytes.
package jsonpath

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxPath    = 512
	maxSteps   = 32
	maxCEL     = 4096
	maxIndex   = 1<<31 - 1
	maxSafeInt = 1<<53 - 1
)

type Kind uint8

const (
	Field Kind = iota
	Index
	Wildcard
	Filter
)

// Step is one step of a parsed path.
type Step struct {
	Kind  Kind
	Key   string
	Index int
	// Filter: the path from @ (fields and indexes), the operator ("" tests
	// that the path has a result) and the literal, as CEL and as a value
	// (string, int64, float64 or bool).
	Operand []Step
	Op      string
	Literal string
	Value   any
}

// Path is a parsed JSONPath; its first step is the field CEL names as a
// variable.
type Path []Step

type unsupported struct{}

func fail() { panic(unsupported{}) }

func recoverUnsupported(err *error) {
	if r := recover(); r != nil {
		if _, ok := r.(unsupported); !ok {
			panic(r)
		}
		*err = ErrUnsupported
	}
}

type unsupportedError struct{}

func (unsupportedError) Error() string { return "JSONPath outside the supported dialect" }

// ErrUnsupported is Parse's error for a path it does not translate.
var ErrUnsupported error = unsupportedError{}

// CEL keywords cannot follow a "."; the reserved words can, but cannot be a
// variable.
var (
	keywords = map[string]bool{"false": true, "in": true, "null": true, "true": true}
	reserved = map[string]bool{
		"as": true, "break": true, "const": true, "continue": true, "else": true, "for": true, "function": true,
		"if": true, "import": true, "let": true, "loop": true, "package": true, "namespace": true, "return": true,
		"var": true, "void": true, "while": true,
	}
	terminators   = map[rune]bool{' ': true, '\t': true, '\r': true, '\n': true, '.': true, ',': true, '[': true, ']': true, '$': true, '@': true, '{': true, '}': true}
	operatorChars = map[rune]bool{'!': true, '<': true, '>': true, '=': true}
	operators     = map[string]bool{"==": true, "!=": true, "<": true, ">": true, "<=": true, ">=": true}
)

func isIdent(s string) bool {
	if s == "" || keywords[s] {
		return false
	}
	for i, r := range s {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func isVariable(s string) bool { return isIdent(s) && !reserved[s] }

func isDigits(rs []rune) bool {
	if len(rs) == 0 {
		return false
	}
	for _, r := range rs {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func bounded(s string) string {
	if len(s) > maxCEL && utf8.RuneCountInString(s) > maxCEL {
		fail()
	}
	return s
}

// Parse parses a printer column's JSONPath, or returns ErrUnsupported.
func Parse(jsonPath string) (p Path, err error) {
	defer recoverUnsupported(&err)
	cs := []rune(jsonPath)
	if len(cs) == 0 || len(cs) > maxPath {
		fail()
	}
	i := 0
	if cs[0] == '$' {
		i++
	}
	if i >= len(cs) || (cs[i] != '.' && (i != 1 || cs[i] != '[')) {
		fail()
	}
	steps := parseSteps(cs, i, len(cs), true)
	if len(steps) == 0 || len(steps) > maxSteps || steps[0].Kind != Field || !isVariable(steps[0].Key) {
		fail()
	}
	return steps, nil
}

func at(cs []rune, i int) rune {
	if i < 0 || i >= len(cs) {
		return -1
	}
	return cs[i]
}

// parseSteps parses cs[i:end]; multi allows wildcards and filters.
func parseSteps(cs []rune, i, end int, multi bool) []Step {
	var steps []Step
	for i < end {
		switch {
		case cs[i] == '.':
			i++
			if at(cs, i) == '.' {
				fail()
			}
			var raw, key strings.Builder
			for i < end && !terminators[cs[i]] {
				if cs[i] == '\\' {
					if i+1 >= end {
						fail()
					}
					raw.WriteRune(cs[i])
					raw.WriteRune(cs[i+1])
					if cs[i+1] != '\\' {
						key.WriteRune(cs[i+1])
					}
					i += 2
					continue
				}
				raw.WriteRune(cs[i])
				key.WriteRune(cs[i])
				i++
			}
			switch {
			case raw.String() == "*":
				if !multi {
					fail()
				}
				steps = append(steps, Step{Kind: Wildcard})
			case key.Len() == 0:
				fail()
			default:
				steps = append(steps, Step{Kind: Field, Key: key.String()})
			}
		case cs[i] == '[' && at(cs, i+1) == '?' && at(cs, i+2) == '(':
			if !multi {
				fail()
			}
			var step Step
			step, i = parseFilter(cs, i, end)
			steps = append(steps, step)
		case cs[i] == '[':
			j := i + 1
			for j < end && cs[j] != ']' && cs[j] != '\n' {
				j++
			}
			if j >= end || cs[j] != ']' {
				fail()
			}
			text := cs[i+1 : j]
			switch {
			case string(text) == "*":
				if !multi {
					fail()
				}
				steps = append(steps, Step{Kind: Wildcard})
			case len(text) >= 2 && text[0] == '\'' && text[len(text)-1] == '\'' && !slices.Contains(text[1:len(text)-1], '\''):
				inner := append([]rune{'.'}, text[1:len(text)-1]...)
				steps = append(steps, parseSteps(inner, 0, len(inner), multi)...)
			case isDigits(text) || (len(text) > 1 && text[0] == '-' && isDigits(text[1:])):
				n, err := strconv.Atoi(string(text))
				if err != nil || n > maxIndex || n < -maxIndex {
					fail()
				}
				steps = append(steps, Step{Kind: Index, Index: n})
			default:
				fail()
			}
			i = j + 1
		default:
			fail()
		}
	}
	return steps
}

// parseFilter parses the filter at cs[i] ("[?(") and returns the index after it.
func parseFilter(cs []rune, i, end int) (Step, int) {
	// client-go's scan for the closing ")": quotes are tracked for one string only.
	j := i + 3
	begin, closed := false, false
	var pair rune
	for {
		if j >= end || cs[j] == '\n' {
			fail()
		}
		r := cs[j]
		j++
		if r == '"' || r == '\'' {
			if !begin {
				begin = true
				pair = r
				continue
			}
			if cs[j-2] != '\\' && r == pair {
				closed = true
			}
		} else if r == ')' && begin == closed {
			break
		}
	}
	if at(cs, j) != ']' || j >= end {
		fail()
	}
	body := cs[i+3 : j-1]
	// client-go splits the body with ^([^!<>=]+)([!<>=]+)(.+?)$.
	k := slices.IndexFunc(body, func(r rune) bool { return operatorChars[r] })
	m := k
	for m >= 0 && m < len(body) && operatorChars[body[m]] {
		m++
	}
	// The regex backtracks to leave the right-hand side one character.
	if m == len(body) && m-k >= 2 {
		m--
	}
	if k > 0 && m < len(body) {
		op := string(body[k:m])
		if !operators[op] {
			fail()
		}
		literal, value := parseLiteral(trimSpaces(body[m:]))
		return Step{Kind: Filter, Operand: parseOperand(body[:k]), Op: op, Literal: literal, Value: value}, j + 1
	}
	return Step{Kind: Filter, Operand: parseOperand(body)}, j + 1
}

func trimSpaces(cs []rune) []rune {
	a, b := 0, len(cs)
	for a < b && cs[a] == ' ' {
		a++
	}
	for b > a && cs[b-1] == ' ' {
		b--
	}
	return cs[a:b]
}

func parseOperand(raw []rune) []Step {
	cs := trimSpaces(raw)
	if at(cs, 0) != '@' {
		fail()
	}
	return parseSteps(cs, 1, len(cs), false)
}

// parseLiteral returns a filter literal as CEL text and as a value.
func parseLiteral(cs []rune) (string, any) {
	s := string(cs)
	if len(cs) >= 2 && (cs[0] == '"' || cs[0] == '\'') && cs[len(cs)-1] == cs[0] {
		inner := cs[1 : len(cs)-1]
		if slices.Contains(inner, cs[0]) {
			fail()
		}
		return lit(string(inner)), string(inner)
	}
	if s == "true" || s == "false" {
		return s, s == "true"
	}
	digits := cs
	sign := ""
	if len(digits) > 0 && (digits[0] == '+' || digits[0] == '-') {
		if digits[0] == '-' {
			sign = "-"
		}
		digits = digits[1:]
	}
	if isDigits(digits) {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n > maxSafeInt || n < -maxSafeInt {
			fail()
		}
		return strconv.FormatInt(n, 10), n
	}
	if dot := slices.Index(digits, '.'); dot > 0 && isDigits(digits[:dot]) && isDigits(digits[dot+1:]) {
		whole := strings.TrimLeft(string(digits[:dot]), "0")
		if whole == "" {
			whole = "0"
		}
		text := sign + whole + "." + string(digits[dot+1:])
		// Out of range is ±Inf with an error; the text is what both generators emit.
		f, _ := strconv.ParseFloat(text, 64)
		return text, f
	}
	fail()
	return "", nil
}

// lit is a CEL string literal of s; a string that would need an escape has
// no translation.
func lit(s string) string {
	for _, r := range s {
		if r == '\\' || r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			fail()
		}
	}
	if !strings.Contains(s, `"`) {
		return `"` + s + `"`
	}
	if !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	parts := strings.Split(s, `"`)
	for i, p := range parts {
		parts[i] = `"` + p + `"`
	}
	return "(" + strings.Join(parts, ` + '"' + `) + ")"
}

func sel(p, key string) string {
	if isIdent(key) {
		return bounded(p + "." + key)
	}
	return bounded(p + "[" + lit(key) + "]")
}

func elem(p string, i int) string {
	if i >= 0 {
		return bounded(p + "[" + strconv.Itoa(i) + "]")
	}
	return bounded(p + "[size(" + p + ") - " + strconv.Itoa(-i) + "]")
}

func conj(terms []string) string {
	switch len(terms) {
	case 0:
		return "true"
	case 1:
		return terms[0]
	case 2:
		return bounded(terms[0] + " && " + terms[1])
	}
	return bounded(terms[0] + " && (" + conj(terms[1:]) + ")")
}

type generator struct{ prefix string }

func (g generator) v(depth int) string { return g.prefix + strconv.Itoa(depth) }

// has returns terms that hold when steps from p (an expression; pure when
// only identifier selections) have a result.
func (g generator) has(p string, pure bool, steps []Step, depth int) []string {
	if len(steps) == 0 {
		return nil
	}
	s, rest := steps[0], steps[1:]
	switch s.Kind {
	case Field:
		var present []string
		if pure && isIdent(s.Key) {
			present = []string{"has(" + p + "." + s.Key + ")"}
		} else {
			present = []string{p + " != null", lit(s.Key) + " in " + p}
		}
		return append(present, g.has(sel(p, s.Key), pure && isIdent(s.Key), rest, depth)...)
	case Index:
		size := "size(" + p + ") > " + strconv.Itoa(s.Index)
		if s.Index < 0 {
			size = "size(" + p + ") >= " + strconv.Itoa(-s.Index)
		}
		return append([]string{p + " != null", size}, g.has(elem(p, s.Index), false, rest, depth)...)
	}
	v := g.v(depth)
	body := append(g.cond(s, v, depth), g.has(v, true, rest, depth+1)...)
	if len(body) == 0 {
		return []string{p + " != null", "size(" + p + ") > 0"}
	}
	return []string{p + " != null", bounded(p + ".exists(" + v + ", " + conj(body) + ")")}
}

// value returns the first result of steps from p, given that has holds.
func (g generator) value(p string, steps []Step, depth int) string {
	if len(steps) == 0 {
		return p
	}
	s, rest := steps[0], steps[1:]
	switch s.Kind {
	case Field:
		return g.value(sel(p, s.Key), rest, depth)
	case Index:
		return g.value(elem(p, s.Index), rest, depth)
	}
	v := g.v(depth)
	body := append(g.cond(s, v, depth), g.has(v, true, rest, depth+1)...)
	first := p + "[0]"
	if len(body) > 0 {
		first = p + ".filter(" + v + ", " + conj(body) + ")[0]"
	}
	return g.value(bounded(first), rest, depth+1)
}

func (g generator) cond(s Step, v string, depth int) []string {
	if s.Kind != Filter {
		return nil
	}
	terms := g.has(v, true, s.Operand, depth)
	if s.Op == "" {
		return terms
	}
	return append(terms, g.value(v, s.Operand, depth)+" "+s.Op+" "+s.Literal)
}

func iterationPrefix(root string) string {
	prefix := "it"
	for strings.HasPrefix(root, prefix) && isDigits([]rune(root[len(prefix):])) {
		prefix = "_" + prefix
	}
	return prefix
}

// CEL is the path as CEL that yields what kubectl get prints: the first
// result, or null for none.
func (p Path) CEL() (expr string, err error) {
	defer recoverUnsupported(&err)
	return p.cel(), nil
}

func (p Path) cel() string {
	root, rest := p[0].Key, p[1:]
	if !slices.ContainsFunc(rest, func(s Step) bool { return s.Kind != Field }) {
		expr := root
		for _, s := range rest {
			expr = sel(expr, s.Key)
		}
		return bounded(expr)
	}
	g := generator{prefix: iterationPrefix(root)}
	return bounded(conj(g.has(root, true, rest, 0)) + " ? " + g.value(root, rest, 0) + " : null")
}

// ToCEL is a printer column's JSONPath as CEL (Path.CEL), or "" when it is
// outside the supported dialect.
func ToCEL(jsonPath string) string {
	p, err := Parse(jsonPath)
	if err != nil {
		return ""
	}
	expr, err := p.CEL()
	if err != nil {
		return ""
	}
	return expr
}

// ScaleReplicasPathToCEL is a scale subresource's specReplicasPath as CEL.
// The API server reads it by splitting at dots (apiextensions-apiserver
// splitReplicasPath), with no escapes or brackets, so neither does this. ""
// when CEL cannot name the root.
func ScaleReplicasPathToCEL(path string) (expr string) {
	keys := strings.Split(strings.TrimPrefix(path, "."), ".")
	if !isVariable(keys[0]) {
		return ""
	}
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(unsupported); !ok {
				panic(r)
			}
			expr = ""
		}
	}()
	expr = keys[0]
	for _, k := range keys[1:] {
		expr = sel(expr, k)
	}
	return expr
}
