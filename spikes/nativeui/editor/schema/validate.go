package schema

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
	"github.com/Vilsol/klados/spikes/nativeui/editor/yamlsyn"
)

// MaxValidateBytes bounds what Validate parses: a full YAML parse of tens
// of megabytes takes seconds and hundreds of megabytes of nodes, which a
// background check on every edit cannot afford. Larger documents are
// highlighted but not validated (ErrTooLarge).
const MaxValidateBytes = 4 << 20

// ErrTooLarge is returned for documents over MaxValidateBytes.
var ErrTooLarge = errors.New("too large to validate")

var lineRe = regexp.MustCompile(`line (\d+)`)

// Validate parses every document of text and checks each against the
// schema pick chooses for its apiVersion and kind (nil: syntax only). It
// reports YAML syntax errors, values of the wrong type, values outside an
// enum, missing required fields, duplicate keys, and fields the schema
// does not know (as warnings: the API server drops or rejects them,
// depending on its field validation setting).
func Validate(src string, pick func(apiVersion, kind string) *Schema) ([]editor.Diagnostic, error) {
	if len(src) > MaxValidateBytes {
		return nil, ErrTooLarge
	}
	v := &validator{r: text.New(src)}
	dec := yaml.NewDecoder(strings.NewReader(src))
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			v.syntax(err)
			break
		}
		if len(doc.Content) == 0 {
			continue
		}
		root := doc.Content[0]
		if pick == nil {
			continue
		}
		api, kind := field(root, "apiVersion"), field(root, "kind")
		if sch := pick(api, kind); sch != nil {
			v.sch = sch
			v.walk(root, root, sch.Root(), "")
		}
	}
	slices.SortStableFunc(v.out, func(a, b editor.Diagnostic) int { return a.From - b.From })
	return v.out, nil
}

func field(m *yaml.Node, key string) string {
	if m.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1].Value
		}
	}
	return ""
}

type validator struct {
	r   text.Rope
	sch *Schema
	out []editor.Diagnostic
}

// span is the byte range of a node: a scalar's token on its line, or the
// rest of the line for a collection.
func (v *validator) span(n *yaml.Node) (int, int) {
	line := max(0, n.Line-1)
	lt := v.r.Line(line)
	start := v.r.LineStart(line) + text.ByteOfRune(lt, max(0, n.Column-1))
	col := start - v.r.LineStart(line)
	toks, _ := yamlsyn.Lex(lt, 0, nil)
	for _, t := range toks {
		if t.Start <= col && col < t.End {
			return v.r.LineStart(line) + t.Start, v.r.LineStart(line) + t.End
		}
	}
	return start, v.r.LineStart(line) + len(lt)
}

func (v *validator) add(n *yaml.Node, sev editor.Severity, msg string) {
	a, b := v.span(n)
	v.out = append(v.out, editor.Diagnostic{From: a, To: b, Severity: sev, Message: msg})
}

func (v *validator) syntax(err error) {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	line := v.r.Lines() - 1
	if m := lineRe.FindStringSubmatch(msg); m != nil {
		if l, e := strconv.Atoi(m[1]); e == nil {
			line = max(0, min(l-1, v.r.Lines()-1))
		}
		msg = strings.TrimSpace(strings.TrimPrefix(strings.Replace(msg, m[0], "", 1), ":"))
	}
	a := v.r.LineStart(line)
	v.out = append(v.out, editor.Diagnostic{From: a + text.Indent(v.r.Line(line)), To: v.r.LineEnd(line), Severity: editor.SevError, Message: "YAML: " + msg})
}

// kindOf is a node's JSON type.
func kindOf(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "object"
	case yaml.SequenceNode:
		return "array"
	}
	switch n.ShortTag() {
	case "!!int":
		return "integer"
	case "!!float":
		return "number"
	case "!!bool":
		return "boolean"
	case "!!null":
		return "null"
	}
	return "string"
}

func accepts(types []string, got string) bool {
	if len(types) == 0 || got == "null" {
		return true // nulls clear optional fields; the server accepts them
	}
	for _, t := range types {
		if t == got || (t == "number" && got == "integer") {
			return true
		}
	}
	return false
}

// walk checks n against schema node s; at is where to report problems
// about n as a whole (its key, or n itself).
func (v *validator) walk(n, at *yaml.Node, s Node, path string) {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	sch := v.sch
	got := kindOf(n)
	if types := sch.Types(s); !accepts(types, got) {
		v.add(n, editor.SevError, fmt.Sprintf("%s: expected %s, got %s", orRoot(path), strings.Join(types, " or "), got))
		return
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if enum := sch.Enum(s); len(enum) > 0 && got != "null" && !slices.Contains(enum, n.Value) {
			v.add(n, editor.SevError, fmt.Sprintf("%s: %q is not one of %s", orRoot(path), n.Value, strings.Join(enum, ", ")))
		}
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, val := n.Content[i], n.Content[i+1]
			if seen[k.Value] {
				v.add(k, editor.SevError, fmt.Sprintf("duplicate key %q", k.Value))
				continue
			}
			seen[k.Value] = true
			child := sch.Child(s, yamlsyn.PathElem{Key: k.Value})
			p := join(path, k.Value)
			if child == nil {
				if !sch.Open(s) {
					v.add(k, editor.SevWarning, fmt.Sprintf("unknown field %q in %s", k.Value, orRoot(path)))
				}
				continue
			}
			v.walk(val, k, child, p)
		}
		for _, req := range sch.Required(s) {
			if !seen[req] {
				v.add(at, editor.SevError, fmt.Sprintf("%s: missing required field %q", orRoot(path), req))
			}
		}
	case yaml.SequenceNode:
		items := sch.Child(s, yamlsyn.PathElem{})
		if items == nil {
			return
		}
		for i, it := range n.Content {
			v.walk(it, it, items, path+"["+strconv.Itoa(i)+"]")
		}
	}
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func orRoot(p string) string {
	if p == "" {
		return "document"
	}
	return p
}
