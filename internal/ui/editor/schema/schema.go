// Package schema drives completion, hover and validation in the editor
// from the JSON Schema klados builds for a kind out of the cluster's
// OpenAPI v3 document (services.SchemaService.GetSchema: the kind's
// schema with every referenced definition bundled under "definitions" and
// $refs rewritten to "#/definitions/..."). It takes that schema as a plain
// map, so it does not depend on klados.
package schema

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
)

// Node is a JSON Schema object.
type Node = map[string]any

// Schema is one kind's schema.
type Schema struct {
	root Node
	defs map[string]any
	// resolved caches each definition with its x-ref name added; the
	// validator's goroutine and the UI share it.
	mu       sync.Mutex
	resolved map[string]Node
}

// New wraps a schema map; nil for an empty one.
func New(m map[string]any) *Schema {
	if len(m) == 0 {
		return nil
	}
	defs, _ := m["definitions"].(map[string]any)
	return &Schema{root: m, defs: defs, resolved: map[string]Node{}}
}

// OfKind is New for what services.SchemaService.GetSchema gives: nil if that is
// the document of the whole group, as it is where the kind was not found in it.
func OfKind(m map[string]any) *Schema {
	if m["openapi"] != nil {
		return nil
	}
	return New(m)
}

// Root is the top-level schema.
func (s *Schema) Root() Node { return s.root }

// resolve follows $ref and folds single-branch wrappers, keeping the
// outer description (Kubernetes puts field descriptions next to the $ref).
func (s *Schema) resolve(n Node) Node {
	for range 32 {
		ref, ok := n["$ref"].(string)
		if !ok {
			break
		}
		name, ok := strings.CutPrefix(ref, "#/definitions/")
		if !ok {
			break
		}
		s.mu.Lock()
		target, ok := s.resolved[name]
		if !ok {
			def, _ := s.defs[name].(map[string]any)
			if def == nil {
				s.mu.Unlock()
				break
			}
			target = Node{"x-ref": name}
			for k, v := range def {
				target[k] = v
			}
			s.resolved[name] = target
		}
		s.mu.Unlock()
		if d, ok := n["description"]; ok && d != target["description"] {
			cp := make(Node, len(target)+1)
			for k, v := range target {
				cp[k] = v
			}
			cp["description"] = d
			target = cp
		}
		n = target
	}
	return n
}

// branches are a node's allOf, anyOf and oneOf alternatives, resolved.
func (s *Schema) branches(n Node) []Node {
	var out []Node
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		if list, ok := n[key].([]any); ok {
			for _, b := range list {
				if bn, ok := b.(map[string]any); ok {
					out = append(out, s.resolve(bn))
				}
			}
		}
	}
	return out
}

// Properties of an object node (its own and its branches'), resolved.
func (s *Schema) Properties(n Node) map[string]Node {
	n = s.resolve(n)
	out := map[string]Node{}
	add := func(m Node) {
		props, _ := m["properties"].(map[string]any)
		for k, v := range props {
			if pn, ok := v.(map[string]any); ok {
				if _, dup := out[k]; !dup {
					out[k] = pn
				}
			}
		}
	}
	add(n)
	for _, b := range s.branches(n) {
		add(b)
	}
	return out
}

// Required lists an object node's required keys.
func (s *Schema) Required(n Node) []string {
	n = s.resolve(n)
	var out []string
	add := func(m Node) {
		if req, ok := m["required"].([]any); ok {
			for _, r := range req {
				if k, ok := r.(string); ok && !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		}
	}
	add(n)
	for _, b := range s.branches(n) {
		add(b)
	}
	return out
}

// Child is the schema of a key (or, with key "", of an item) under n;
// nil when the schema says nothing about it.
func (s *Schema) Child(n Node, e yamlsyn.PathElem) Node {
	n = s.resolve(n)
	if e.Key == "" {
		if items, ok := n["items"].(map[string]any); ok {
			return s.resolve(items)
		}
		for _, b := range s.branches(n) {
			if items, ok := b["items"].(map[string]any); ok {
				return s.resolve(items)
			}
		}
		return nil
	}
	if p, ok := s.Properties(n)[e.Key]; ok {
		return s.resolve(p)
	}
	if ap, ok := n["additionalProperties"].(map[string]any); ok {
		return s.resolve(ap)
	}
	return nil
}

// At walks a path from the root; nil when the path leaves the schema.
func (s *Schema) At(path yamlsyn.Path) Node {
	n := s.resolve(s.root)
	for _, e := range path {
		if n = s.Child(n, e); n == nil {
			return nil
		}
	}
	return n
}

// maxFollowed is how far a schema is followed, which may have itself in it.
const maxFollowed = 16

// Types lists the JSON types a node allows ("integer", "string", ...);
// empty means any. x-kubernetes-int-or-string allows both.
func (s *Schema) Types(n Node) []string {
	var out []string
	add := func(t any) {
		if ts, ok := t.(string); ok && !slices.Contains(out, ts) {
			out = append(out, ts)
		}
	}
	nodes := []Node{s.resolve(n)}
	for i := 0; i < len(nodes) && i < 10*maxFollowed; i++ {
		n = nodes[i]
		if b, _ := n["x-kubernetes-int-or-string"].(bool); b {
			add("integer")
			add("string")
		} else if list, ok := n["type"].([]any); ok {
			for _, t := range list {
				add(t)
			}
		} else {
			add(n["type"])
		}
		nodes = append(nodes, s.branches(n)...)
	}
	return out
}

// TypeName is a short type for the completion popup: "string",
// "[]Container", "map[string]string", "Quantity".
func (s *Schema) TypeName(n Node) string { return s.typeName(n, 0) }

func (s *Schema) typeName(n Node, depth int) string {
	if depth == maxFollowed {
		return "…"
	}
	n = s.resolve(n)
	name := ""
	if ref, ok := n["x-ref"].(string); ok {
		name = ref[strings.LastIndexByte(ref, '.')+1:]
	}
	if b, _ := n["x-kubernetes-int-or-string"].(bool); b {
		return "int-or-string"
	}
	types := s.Types(n)
	switch {
	case len(types) == 1 && types[0] == "array":
		if items, ok := n["items"].(map[string]any); ok {
			return "[]" + s.typeName(items, depth+1)
		}
		return "array"
	case len(types) == 1 && types[0] == "object" && name == "":
		if ap, ok := n["additionalProperties"].(map[string]any); ok {
			return "map[string]" + s.typeName(ap, depth+1)
		}
		return "object"
	case name != "":
		return name
	case len(types) > 0:
		return strings.Join(types, " | ")
	}
	return ""
}

// Description of a node.
func (s *Schema) Description(n Node) string {
	d, _ := n["description"].(string)
	if d == "" {
		d, _ = s.resolve(n)["description"].(string)
	}
	return d
}

// Enum lists a node's allowed values as strings.
func (s *Schema) Enum(n Node) []string {
	n = s.resolve(n)
	list, _ := n["enum"].([]any)
	var out []string
	for _, v := range list {
		switch t := v.(type) {
		case string:
			out = append(out, t)
		case nil:
		default:
			out = append(out, toString(t))
		}
	}
	sort.Strings(out)
	return out
}

// Open reports whether an object node accepts keys it does not list.
func (s *Schema) Open(n Node) bool {
	n = s.resolve(n)
	if b, _ := n["x-kubernetes-preserve-unknown-fields"].(bool); b {
		return true
	}
	switch ap := n["additionalProperties"].(type) {
	case bool:
		return ap
	case map[string]any:
		return true
	}
	return len(s.Properties(n)) == 0
}

func toString(v any) string { return fmt.Sprint(v) }
