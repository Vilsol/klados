package ui

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The tree of an OpenAPI schema (tree.source, 4.6.3).
const (
	// MaxSchemaFields are looked at in one evaluation: a large
	// CustomResourceDefinition has some 10,000.
	MaxSchemaFields = 20_000
	maxSchemaDepth  = 32
	// maxFieldText is as much as a tree has room for of a field's description.
	maxFieldText = 600
	maxEnum      = 20
	// OpenNode under a node's key in Bindings.Tabs asks for what is below it.
	OpenNode = "open"
	// maxNodeKey: what a window asks for by a longer key is refused.
	maxNodeKey = 480
)

type schemaTree struct {
	ev     *ev
	k      string
	search string
	expand int
	// budget are the nodes that may still be drawn, left the fields that may
	// still be looked at.
	budget, left int
	cut          bool
}

func (ev *ev) schemaTree(b *Block, src *pnode, s *bind, budget int) *Block {
	var e el
	r := ev.eval(src.get("schema").expr, s)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	t := &schemaTree{ev: ev, k: b.K, expand: *b.ExpandDepth, budget: budget, left: MaxSchemaFields}
	if f := src.get("search"); f != nil {
		q := ev.eval(f.expr, s)
		if !e.take(q) {
			return ev.failed(b, &e)
		}
		t.search = strings.ToLower(strings.TrimSpace(ev.textOf(q.v)))
	}
	schema, _ := r.v.(map[string]any)
	b.Nodes = t.fields(schema, "", 0, t.search != "")
	b.Truncated = t.cut
	if looked := MaxSchemaFields - t.left; looked > 0 {
		ev.spend(uint64(looked))
	}
	if t.search != "" {
		expand := maxSchemaDepth
		b.ExpandDepth = &expand
	}
	return b
}

// fields are the nodes of what is in schema; with search only of what is found,
// and of what it is in. A level has its nodes before what is below them does.
func (t *schemaTree) fields(schema map[string]any, path string, depth int, search bool) []*TreeNode {
	out, prefix := []*TreeNode{}, path
	if path != "" {
		prefix += "."
	}
	inner := unwrapped(schema)
	props, _ := inner["properties"].(map[string]any)
	required, _ := inner["required"].([]any)
	for _, name := range slices.Sorted(maps.Keys(props)) {
		if t.left <= 0 || t.budget <= 0 || t.ev.cut {
			t.cut = true
			break
		}
		t.left--
		field, _ := props[name].(map[string]any)
		n := &TreeNode{K: prefix + name, More: len(below(field))}
		if n.More > 0 && (depth+1 >= maxSchemaDepth || len(t.k)+len(n.K) > maxNodeKey) {
			n.More, t.cut = 0, true
		}
		if search {
			if n.More > 0 {
				n.Children = t.fields(field, n.K, depth+1, true)
			}
			if len(n.Children) == 0 && !found(n.K, name, t.search) {
				continue
			}
		}
		if t.budget--; !t.ev.node() {
			t.cut = true
			break
		}
		kind := fieldType(field, 0)
		if slices.Contains(required, any(name)) {
			kind += ", required"
		}
		n.Label, n.Detail, n.Value = t.ev.out(name), t.ev.out(aboutField(field)), &Value{T: "text"}
		t.ev.ident(n.K)
		n.Value.Text = t.ev.out(kind)
		out = append(out, n)
	}
	for _, n := range out {
		if n.More > 0 && len(n.Children) == 0 && (!search && depth < t.expand || t.open(n.K)) {
			field, _ := props[strings.TrimPrefix(n.K, prefix)].(map[string]any)
			n.Children = t.fields(field, n.K, depth+1, false)
		}
		if len(n.Children) > 0 {
			n.More = 0
		}
	}
	return out
}

func below(schema map[string]any) map[string]any {
	props, _ := unwrapped(schema)["properties"].(map[string]any)
	return props
}

func (t *schemaTree) open(path string) bool {
	if t.ev.in.Tabs[t.k+"["+path+"]"] != OpenNode {
		return false
	}
	t.ev.asked = true
	return !t.ev.noMore
}

// found: search, in lower case, is in the path and ends in the name of the field
// itself, so "spec.replicas" finds it and not all that is below "spec".
func found(path, name, search string) bool {
	i := strings.LastIndex(strings.ToLower(path), search)
	return i >= 0 && i+len(search) > len(path)-len(name)
}

// unwrapped is the schema of what a list or a map holds, at any depth.
func unwrapped(schema map[string]any) map[string]any {
	for range maxSchemaDepth {
		inner, ok := schema["items"].(map[string]any)
		if !ok {
			inner, ok = schema["additionalProperties"].(map[string]any)
		}
		if !ok || schema["properties"] != nil {
			return schema
		}
		schema = inner
	}
	return nil
}

// fieldType is the type of a field in one line. A reference is named and not
// followed, so a schema that has itself in it has an end.
func fieldType(schema map[string]any, depth int) string {
	kind, _ := schema["type"].(string)
	if ref, ok := schema["$ref"].(string); ok {
		return ref[strings.LastIndexByte(ref, '/')+1:]
	}
	items, isList := schema["items"].(map[string]any)
	values, isMap := schema["additionalProperties"].(map[string]any)
	free, _ := schema["x-kubernetes-preserve-unknown-fields"].(bool)
	switch {
	case depth >= maxSchemaDepth:
		return "…"
	case schema["x-kubernetes-int-or-string"] == true:
		kind = "integer or string"
	case isList:
		kind = "[]" + fieldType(items, depth+1)
	case isMap && schema["properties"] == nil:
		kind = "map[string]" + fieldType(values, depth+1)
	case free || kind == "":
		kind = orText(kind, "any type")
		if kind == "object" {
			kind = "object with any fields"
		}
	}
	if f, _ := schema["format"].(string); f != "" && !isList && !isMap {
		kind += " (" + f + ")"
	}
	if schema["nullable"] == true {
		kind += " or null"
	}
	return kind
}

// aboutField is what else there is to know of it: its default, what it may be, and
// its description.
func aboutField(schema map[string]any) string {
	var facts []string
	if v, ok := schema["default"]; ok {
		facts = append(facts, "Default: "+cutString(jsonText(v), 200))
	}
	enum, ok := schema["enum"].([]any)
	if !ok {
		enum, _ = unwrapped(schema)["enum"].([]any)
	}
	if len(enum) > 0 {
		var one []string
		for _, v := range enum[:min(len(enum), maxEnum)] {
			one = append(one, cutString(jsonText(v), 100))
		}
		if n := len(enum) - len(one); n > 0 {
			one = append(one, fmt.Sprintf("%d more", n))
		}
		facts = append(facts, "One of: "+strings.Join(one, ", "))
	}
	text := strings.Join(facts, "\n")
	if d, _ := schema["description"].(string); d != "" {
		if text != "" {
			text += "\n"
		}
		text += cutString(strings.Join(strings.Fields(d), " "), maxFieldText)
	}
	return text
}

func jsonText(v any) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "?"
	}
	return string(b)
}
