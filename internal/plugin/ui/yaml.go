package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Pass 1: YAML with positions. Every node keeps its line and column, so
// every later message can point at the author's text. Plain scalars are
// read with YAML 1.1 rules (yes, on and N are booleans), as kubectl and
// sigs.k8s.io/yaml read manifests; the schema then catches the surprise
// ("quote it").

// MaxDepth bounds the nesting of a template file. Real templates nest about
// 25 levels (a value's action inside a table inside a section inside tabs).
const MaxDepth = 64

type nodeKind uint8

const (
	scalarNode nodeKind = iota
	mapNode
	seqNode
)

// node is one YAML node: a scalar, a mapping or a sequence.
type node struct {
	kind      nodeKind
	line, col int
	// Scalars.
	value any    // string, bool, json.Number or nil
	raw   string // the scalar as written, without quotes
	style yaml.Style
	// Mappings: keys and values in source order. Keys are scalar nodes.
	keys, vals []*node
	// Sequences.
	items []*node
	// origin is where a node is written that an include put here, cuts what of its
	// value is not written there, and bad what kept it from being filled in.
	origin   *origin
	cuts     []cut
	bad, fix string
	// incs are the includes that this stands in the place of, outermost first.
	incs []*inclusion
}

func (n *node) get(key string) *node {
	if n == nil || n.kind != mapNode {
		return nil
	}
	for i, k := range n.keys {
		if k.raw == key {
			return n.vals[i]
		}
	}
	return nil
}

func (n *node) keyNode(key string) *node {
	if n == nil || n.kind != mapNode {
		return nil
	}
	for _, k := range n.keys {
		if k.raw == key {
			return k
		}
	}
	return nil
}

func (n *node) has(key string) bool { return n.get(key) != nil }

// str is the node's string value, if it is a string scalar.
func (n *node) str() (string, bool) {
	if n == nil || n.kind != scalarNode {
		return "", false
	}
	s, ok := n.value.(string)
	return s, ok
}

func (n *node) boolean() bool {
	if n == nil || n.kind != scalarNode {
		return false
	}
	b, _ := n.value.(bool)
	return b
}

// at follows a JSON pointer's segments from n.
func (n *node) at(segs []string) *node {
	cur := n
	for _, s := range segs {
		switch {
		case cur == nil:
			return nil
		case cur.kind == mapNode:
			cur = cur.get(s)
		case cur.kind == seqNode:
			i, err := strconv.Atoi(s)
			if err != nil || i < 0 || i >= len(cur.items) {
				return nil
			}
			cur = cur.items[i]
		default:
			return nil
		}
	}
	return cur
}

// instance converts the tree into the value the schema validator takes.
func (n *node) instance() any {
	switch n.kind {
	case mapNode:
		m := make(map[string]any, len(n.keys))
		for i, k := range n.keys {
			m[k.raw] = n.vals[i].instance()
		}
		return m
	case seqNode:
		s := make([]any, len(n.items))
		for i, it := range n.items {
			s[i] = it.instance()
		}
		return s
	}
	return n.value
}

// parseError is a pass 1 problem without a file.
type parseError struct {
	line, col int
	msg, fix  string
}

// parseYAML reads one YAML document into a node tree.
func parseYAML(src []byte) (*node, *parseError) {
	if !utf8.Valid(src) {
		line, col := invalidUTF8(src)
		return nil, &parseError{line, col, "the file is not UTF-8 text", "save it as UTF-8"}
	}
	if len(bytes.TrimSpace(src)) == 0 {
		return nil, &parseError{1, 1, "the file is empty", "a template starts with schema: ui/1.0"}
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		perr := yamlError(src, err)
		perr.line = mistakeLine(src, perr.line)
		return nil, perr
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, &parseError{extra.Line, extra.Column, "the file holds more than one YAML document", "put one template in each file"}
	}
	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	c := converter{}
	n := c.convert(root, 0)
	if c.err != nil {
		return nil, c.err
	}
	return n, nil
}

type converter struct{ err *parseError }

func (c *converter) fail(n *yaml.Node, msg, fix string) *node {
	if c.err == nil {
		c.err = &parseError{n.Line, n.Column, msg, fix}
	}
	return &node{kind: scalarNode, line: n.Line, col: n.Column}
}

func (c *converter) convert(n *yaml.Node, depth int) *node {
	if c.err != nil {
		return &node{}
	}
	if depth > MaxDepth {
		return c.fail(n, fmt.Sprintf("the template nests deeper than %d levels", MaxDepth), "split it into fragments")
	}
	switch n.Kind {
	case yaml.AliasNode:
		return c.fail(n, "YAML aliases (*"+n.Value+") are not allowed in templates", "use a fragment and include it to reuse blocks")
	case yaml.MappingNode:
		out := &node{kind: mapNode, line: n.Line, col: n.Column}
		seen := map[string]*node{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode {
				return c.fail(k, "a key must be a plain word", "")
			}
			if k.Value == "<<" && k.Tag == "!!merge" {
				return c.fail(k, "YAML merge keys (<<) are not allowed in templates", "use a fragment and include it to reuse blocks")
			}
			if first, dup := seen[k.Value]; dup {
				return c.fail(k, fmt.Sprintf("duplicate key %s (first at %d:%d)", k.Value, first.line, first.col), "remove one of them")
			}
			kn := &node{kind: scalarNode, line: k.Line, col: k.Column, value: k.Value, raw: k.Value, style: k.Style}
			seen[k.Value] = kn
			out.keys = append(out.keys, kn)
			out.vals = append(out.vals, c.convert(v, depth+1))
		}
		return out
	case yaml.SequenceNode:
		out := &node{kind: seqNode, line: n.Line, col: n.Column}
		for _, it := range n.Content {
			out.items = append(out.items, c.convert(it, depth+1))
		}
		return out
	case yaml.ScalarNode:
		return &node{kind: scalarNode, line: n.Line, col: n.Column, value: resolve11(n), raw: n.Value, style: n.Style}
	}
	return c.fail(n, "unexpected YAML node", "")
}

var (
	yaml11Int   = regexp.MustCompile(`^[-+]?(0b[01_]+|0x[0-9a-fA-F_]+|0[0-7_]+|[0-9][0-9_]*)$`)
	yaml11Float = regexp.MustCompile(`^[-+]?([0-9][0-9_]*)?\.[0-9_]*([eE][-+]?[0-9]+)?$|^[-+]?[0-9][0-9_]*[eE][-+]?[0-9]+$`)
)

// resolve11 reads a scalar as go-yaml v2 (sigs.k8s.io/yaml) does: YAML 1.1
// booleans, nulls, ints and floats for plain scalars; strings otherwise. An
// explicit !!str keeps the text.
func resolve11(n *yaml.Node) any {
	v := n.Value
	if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return v
	}
	if n.Style&yaml.TaggedStyle != 0 && n.ShortTag() == "!!str" {
		return v
	}
	switch v {
	case "", "~", "null", "Null", "NULL":
		return nil
	case "y", "Y", "yes", "Yes", "YES", "on", "On", "ON", "true", "True", "TRUE":
		return true
	case "n", "N", "no", "No", "NO", "off", "Off", "OFF", "false", "False", "FALSE":
		return false
	}
	if yaml11Int.MatchString(v) {
		plain := strings.ReplaceAll(v, "_", "")
		if i, err := strconv.ParseInt(plain, 0, 64); err == nil {
			return json.Number(strconv.FormatInt(i, 10))
		}
	}
	if yaml11Float.MatchString(v) {
		if f, err := strconv.ParseFloat(strings.ReplaceAll(v, "_", ""), 64); err == nil && !math.IsInf(f, 0) {
			return json.Number(strconv.FormatFloat(f, 'g', -1, 64))
		}
	}
	return v
}

// mistakeLine is the line a syntax error is on. The parser names the line
// where the list or map it was reading starts; the mistake is on the first
// line with which the text up to there does not parse.
func mistakeLine(src []byte, from int) int {
	lines := bytes.SplitAfter(src, []byte("\n"))
	parses := func(n int) bool {
		var doc yaml.Node
		return yaml.Unmarshal(bytes.Join(lines[:n], nil), &doc) == nil
	}
	good, bad := from-1, len(lines)
	for good+1 < bad {
		if mid := (good + bad) / 2; parses(mid) {
			good = mid
		} else {
			bad = mid
		}
	}
	return bad
}

// bareOptional is a value with a ? inside { } or [ ] that has no quotes: YAML ends it there.
var bareOptional = regexp.MustCompile(`[{\[].*[:,\[]\s*[^\s"'{\[,][^"',{}]*\?`)

func yamlError(src []byte, err error) *parseError {
	msg := err.Error()
	var te *yaml.TypeError
	if errors.As(err, &te) && len(te.Errors) > 0 {
		msg = te.Errors[0]
	}
	msg = strings.TrimPrefix(msg, "yaml: ")
	line := 0
	if strings.HasPrefix(msg, "line ") {
		rest := msg[len("line "):]
		if i := strings.Index(rest, ": "); i > 0 {
			if l, err := strconv.Atoi(rest[:i]); err == nil {
				line = l
				msg = rest[i+2:]
			}
		}
	}
	// yaml.v3 counts the lines of parser errors from 0 and those of scanner
	// errors from 1.
	if strings.HasPrefix(msg, "did not find expected") {
		line++
	}
	if line == 0 {
		line = 1
	}
	fix := "check the indentation and the brackets around this line"
	if lines := bytes.Split(src, []byte("\n")); line <= len(lines) && bareOptional.Match(lines[line-1]) {
		fix = "inside { } and [ ] an expression with a ? needs quotes: {text: \"status.?phase\"}"
	}
	return &parseError{line, 1, "not valid YAML: " + msg, fix}
}

func invalidUTF8(src []byte) (line, col int) {
	line, col = 1, 1
	for i := 0; i < len(src); {
		r, size := utf8.DecodeRune(src[i:])
		if r == utf8.RuneError && size <= 1 {
			return line, col
		}
		if r == '\n' {
			line, col = line+1, 1
		} else {
			col++
		}
		i += size
	}
	return line, col
}

// Locate is where in a YAML or JSON document the value at a JSON pointer stands;
// zeroes when it is not there.
func Locate(src []byte, pointer string) (line, col int) {
	root, _ := parseYAML(src)
	if root == nil {
		return 0, 0
	}
	n := root
	if pointer = strings.Trim(pointer, "/"); pointer != "" {
		n = root.at(strings.Split(pointer, "/"))
	}
	if n == nil {
		return 0, 0
	}
	return n.line, n.col
}
