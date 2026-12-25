package schema

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

const (
	// MaxValidateBytes bounds the text whose objects Validate looks at, and
	// mostProblems what it finds.
	MaxValidateBytes = 4 << 20
	mostProblems     = 500
)

// Validate has the problems of a text: what is wrong with it, as yamledit.Check
// says, and of its objects what does not go with the schema that pick chooses for
// the apiVersion and kind of each, nil for none. Those are values of the wrong type, values outside an enum, missing required
// fields, but not of an object that is Partial, and fields that the schema does not
// know (as warnings: the API server drops or rejects them, depending on its field
// validation setting).
func Validate(r text.Rope, docs []yamledit.Doc, wrong []yamledit.Error, pick func(apiVersion, kind string) *Schema) []editor.Diagnostic {
	v := &validator{r: r}
	for _, e := range wrong {
		v.out = append(v.out, editor.LineProblem(r, e.Line, e.Text))
	}
	if r.Len() > MaxValidateBytes {
		docs = nil
	}
	for _, doc := range docs {
		if v.sch = pick(field(doc.Node, "apiVersion"), field(doc.Node, "kind")); v.sch != nil {
			v.partial = doc.Partial
			v.walk(doc.Node, doc.Node, v.sch.Root(), "")
		}
	}
	slices.SortStableFunc(v.out, func(a, b editor.Diagnostic) int { return a.From - b.From })
	return v.out
}

func field(m *yaml.Node, key string) string {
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

	partial bool

	// toks are those of the line that was looked at last, which may be all of the text.
	line int
	toks []yamlsyn.Token
}

// span is the byte range of a node: a scalar's token on its line, or the
// rest of the line for a collection.
func (v *validator) span(n *yaml.Node) (int, int) {
	line := max(0, n.Line-1)
	lt := v.r.Line(line)
	start := v.r.LineStart(line) + text.ByteOfRune(lt, max(0, n.Column-1))
	col := start - v.r.LineStart(line)
	if line != v.line || v.toks == nil {
		v.line = line
		v.toks, _ = yamlsyn.Lex(lt, 0, v.toks[:0])
	}
	for _, t := range v.toks {
		if t.Start <= col && col < t.End {
			return v.r.LineStart(line) + t.Start, v.r.LineStart(line) + t.End
		}
	}
	return start, v.r.LineStart(line) + len(lt)
}

func (v *validator) add(n *yaml.Node, sev editor.Severity, msg string) {
	if len(v.out) >= mostProblems {
		return
	}
	a, b := v.span(n)
	v.out = append(v.out, editor.Diagnostic{From: a, To: b, Severity: sev, Message: editor.Brief(msg)})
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
	if n.Kind == yaml.AliasNode {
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
			if !seen[req] && !v.partial {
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
