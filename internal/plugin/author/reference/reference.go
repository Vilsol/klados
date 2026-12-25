// Package reference writes docs/plugin-ui: what a template can hold, from its schema
// (schemas/ui.v1.json), the helper functions, from the table of the specification
// (docs/PLUGIN_UI.md, 5.3), and a gallery of the conformance suite. Every example is
// loaded and evaluated on the way, so one that does not work is not written.
//
// `mise run docs:plugin-ui` writes the pages, and the package's test fails when they
// are not up to date.
package reference

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Pages are the pages by file name, from the files of klados in root.
func Pages(ctx context.Context, root string) (map[string]string, error) {
	g := &generator{ctx: ctx, root: root, pages: map[string]string{}}
	src, err := os.ReadFile(filepath.Join(root, "schemas", "ui.v1.json"))
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, err
	}
	g.schema = schema{doc.Content[0]}
	g.defs = g.schema.get("$defs")
	if g.examples, err = newExamples(ctx, root); err != nil {
		return nil, err
	}
	defer g.examples.close()
	for _, page := range []struct {
		name, title string
		write       func(*strings.Builder) error
	}{
		{"templates.md", "Templates and slots", g.templates},
		{"blocks.md", "Blocks", g.elements("Block", "A block is a part of a panel, one under the other. Its type is the key that it has.")},
		{"values.md", "Values", g.elements("Value", "A value stands in a field, a tile, a cell, a badge. Its type is the key that it has. One that stands in several places is a [fragment](shapes.md#fragment), and goes where a value goes: `value: {include: health, params: {word: status.health.status}}` ([ValueInclude](shapes.md#valueinclude)), since 1.1.")},
		{"inputs.md", "Inputs", g.elements("Input", "An input of a form or a dialog. `type` says which; expressions read it as `input.<id>`.")},
		{"actions.md", "Actions", g.elements("Action", "What a button, a menu entry or a click does. Its type is the key that it has. One that stands in several places is a [fragment](shapes.md#fragment), and goes where an action goes: `rowActions: [{include: sync, params: {app: row}}]` ([ActionInclude](shapes.md#actioninclude)), since 1.1.")},
		{"shapes.md", "Data, views, dialogs and other parts", g.shapes},
		{"functions.md", "Functions", g.functions},
		{"gallery.md", "Gallery", g.gallery},
	} {
		var b strings.Builder
		fmt.Fprintf(&b, "<!-- Written by `mise run docs:plugin-ui`; edit the schema instead. -->\n\n# %s\n\n[Contents](README.md). Sections named here are those of [PLUGIN_UI.md](../PLUGIN_UI.md).\n\n", page.title)
		if err := page.write(&b); err != nil {
			return nil, fmt.Errorf("%s: %w", page.name, err)
		}
		g.pages[page.name] = strings.TrimRight(b.String(), "\n") + "\n"
	}
	return g.pages, nil
}

type generator struct {
	ctx      context.Context
	root     string
	schema   schema
	defs     schema
	examples *examples
	pages    map[string]string
}

// schema is a JSON Schema in the order that it was written.
type schema struct{ n *yaml.Node }

func (s schema) is() bool { return s.n != nil }

func (s schema) get(key string) schema {
	if s.n != nil && s.n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(s.n.Content); i += 2 {
			if s.n.Content[i].Value == key {
				return schema{s.n.Content[i+1]}
			}
		}
	}
	return schema{}
}

func (s schema) str(key string) string {
	if v := s.get(key); v.is() && v.n.Kind == yaml.ScalarNode {
		return v.n.Value
	}
	return ""
}

func (s schema) list() (out []schema) {
	if s.n != nil && s.n.Kind == yaml.SequenceNode {
		for _, n := range s.n.Content {
			out = append(out, schema{n})
		}
	}
	return out
}

func (s schema) words() (out []string) {
	for _, v := range s.list() {
		out = append(out, v.n.Value)
	}
	return out
}

// each calls fn with the keys of a map, in order.
func (s schema) each(fn func(key string, v schema)) {
	if s.n == nil || s.n.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(s.n.Content); i += 2 {
		fn(s.n.Content[i].Value, schema{s.n.Content[i+1]})
	}
}

// deref is the definition that s refers to, and its name.
func (g *generator) deref(s schema) (def schema, name string) {
	ref := s.str("$ref")
	if ref == "" {
		return s, ""
	}
	name = path.Base(ref)
	return g.defs.get(name), name
}

// linked are the definitions with a place of their own; every other object is
// described where it is used.
var linked = map[string]string{
	"Value": "[value](values.md)", "Blocks": "[blocks](blocks.md)", "Block": "[block](blocks.md)",
	"Action": "[action](actions.md)", "Actions": "list of [actions](actions.md)", "Input": "[input](inputs.md)",
	"DataSource": "[data source](shapes.md#data-sources)", "View": "[view](shapes.md#view)", "Dialog": "[dialog](shapes.md#dialog)",
	"DialogForm": "[form](shapes.md#dialogform)", "DialogStep": "[step](shapes.md#dialogstep)", "Confirm": "[confirmation](shapes.md#confirm)",
	"OnSuccess": "[on success](shapes.md#onsuccess)", "SidebarEntry": "[entry](shapes.md#sidebarentry)", "Options": "[options](shapes.md#options)",
	"Empty": "text or an [emptyState](blocks.md#emptystate)", "Let": "map of name → CEL", "CelArgs": "map of name → CEL",
	"NavigateSpec": "[place](shapes.md#navigatespec)", "ValidateRule": "[rule](shapes.md#validaterule)", "Column": "[column](shapes.md#column)",
	"Icon": "icon name", "RefreshTargets": "`true` or names of data sources",
}

// kind is what a place takes, in words.
func (g *generator) kind(s schema) string {
	def, name := g.deref(s)
	if words, ok := linked[name]; ok {
		return words
	}
	words := func(list []string) string { return "`" + strings.Join(list, "` \\| `") + "`" }
	switch {
	case def.get("x-cel").is():
		cel := "CEL"
		if t := def.str("x-cel"); t != "any" {
			cel += " → " + t
		}
		if w := def.get("x-words").words(); len(w) > 0 {
			return words(w) + " or " + cel
		}
		return cel
	case def.get("x-text").is():
		return "text"
	case def.get("enum").is():
		return words(def.get("enum").words())
	case def.get("const").is():
		return "`" + def.str("const") + "`"
	case def.str("type") == "array":
		return "list of " + g.kind(def.get("items"))
	case def.get("oneOf").is() || def.get("anyOf").is():
		var parts []string
		for _, o := range append(def.get("oneOf").list(), def.get("anyOf").list()...) {
			if k := g.kind(o); !slices.Contains(parts, k) {
				parts = append(parts, k)
			}
		}
		return strings.Join(parts, " or ")
	case name != "" && def.str("type") == "string":
		return "[" + name + "](shapes.md#" + strings.ToLower(name) + ")"
	case def.str("type") == "object" && def.get("goJSONSchema").is():
		inner := "any"
		def.get("patternProperties").each(func(key string, v schema) {
			if key != "^x-" {
				inner = g.kind(v)
			}
		})
		return "map of name → " + inner
	case def.str("type") != "":
		return def.str("type")
	}
	return "any"
}

// inner is the object whose fields are described where s stands, if there is one.
func (g *generator) inner(s schema) (schema, string) {
	def, name := g.deref(s)
	if linked[name] != "" {
		return schema{}, ""
	}
	if def.str("type") == "array" {
		in, _ := g.inner(def.get("items"))
		return in, "[]"
	}
	if def.get("properties").is() {
		return def, ""
	}
	for _, o := range append(def.get("oneOf").list(), def.get("anyOf").list()...) {
		if in, of := g.inner(o); in.is() {
			return in, of
		}
	}
	return schema{}, ""
}

type field struct{ name, kind, def, says string }

const maxDepth = 4

// fields lists the fields of an object and of those in it, as callout.title.
func (g *generator) fields(s schema, prefix string, since string, depth int) (out []field) {
	required := s.get("required").words()
	s.get("properties").each(func(name string, p schema) {
		def, _ := g.deref(p)
		if !p.is() || p.n.Kind != yaml.MappingNode {
			return
		}
		says := p.str("description")
		if says == "" {
			says = def.str("description")
		}
		if slices.Contains(required, name) && prefix != "" || slices.Contains(required, name) && depth > 0 {
			says = "Required. " + says
		}
		if v := p.str("x-since"); v != "" && v != since {
			says += " Since " + v + "."
		}
		value := ""
		for _, from := range []schema{p, def} {
			if d := from.get("default"); d.is() && value == "" {
				value = "`" + strings.TrimSpace(flow(d.n)) + "`"
			}
		}
		out = append(out, field{prefix + name, g.kind(p), value, says})
		if in, of := g.inner(p); in.is() && depth < maxDepth {
			out = append(out, g.fields(in, prefix+name+of+".", since, depth+1)...)
		}
	})
	return out
}

func table(b *strings.Builder, fields []field) {
	if len(fields) == 0 {
		return
	}
	b.WriteString("| Field | Type | Default | |\n|---|---|---|---|\n")
	for _, f := range fields {
		fmt.Fprintf(b, "| `%s` | %s | %s | %s |\n", f.name, f.kind, f.def, strings.ReplaceAll(f.says, "|", "\\|"))
	}
	b.WriteString("\n")
}

// flow is a value of the schema on one line, block one as YAML.
func flow(n *yaml.Node) string {
	c := *n
	setStyle(&c, yaml.FlowStyle)
	out, _ := yaml.Marshal(&c)
	return string(out)
}

func block(n *yaml.Node) string {
	c := *n
	setStyle(&c, 0)
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	_ = enc.Encode(&c)
	return b.String()
}

// quoted needs quotes and has single ones in it, as most of CEL that does.
var quoted = regexp.MustCompile(`^[\[{!*&'].*'|: .*'|'.*: | #.*'`)

// setStyle has every map and list written in style, and strings as YAML needs them.
func setStyle(n *yaml.Node, style yaml.Style) {
	if n.Kind != yaml.ScalarNode {
		n.Style = style
	} else if n.Style = 0; n.Tag == "!!str" && quoted.MatchString(n.Value) {
		n.Style = yaml.DoubleQuotedStyle
	}
	content := make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		copied := *c
		setStyle(&copied, style)
		content[i] = &copied
	}
	n.Content = content
}

// elements writes a page of the elements of a kind: the definitions that begin with
// prefix and are one (x-element).
func (g *generator) elements(prefix, says string) func(*strings.Builder) error {
	return func(b *strings.Builder) error {
		fmt.Fprintf(b, "%s\n\n", says)
		var names []string
		g.defs.each(func(name string, def schema) {
			if strings.HasPrefix(name, prefix) && def.get("x-element").is() {
				names = append(names, name)
			}
		})
		for i, name := range names {
			if i > 0 {
				b.WriteString(" · ")
			}
			word := g.defs.get(name).str("x-element")
			fmt.Fprintf(b, "[%s](#%s)", word, strings.ToLower(word))
		}
		fmt.Fprintf(b, "\n\n## Fields of all\n\n%s\n\n", g.defs.get(prefix+"Shared").str("description"))
		table(b, g.fields(g.defs.get(prefix+"Shared"), "", "1.0", 0))
		for _, name := range names {
			if err := g.element(b, prefix, name); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		return nil
	}
}

func (g *generator) element(b *strings.Builder, prefix, name string) error {
	def := g.defs.get(name)
	word, since := def.str("x-element"), def.str("x-since")
	fmt.Fprintf(b, "## %s\n\n%s Since ui/%s.\n\n", word, def.str("description"), since)
	table(b, g.fields(def, "", since, 0))
	for _, e := range def.get("examples").list() {
		if err := g.example(b, prefix, word, e); err != nil {
			return err
		}
	}
	return nil
}

func (g *generator) example(b *strings.Builder, prefix, word string, e schema) error {
	src := block(e.n)
	fmt.Fprintf(b, "```yaml\n%s```\n\n", src)
	shown, does, err := g.examples.show(prefix, word, src)
	if err != nil {
		return fmt.Errorf("its example does not work: %w\n%s", err, src)
	}
	if shown != "" {
		fmt.Fprintf(b, "```text\n%s```\n\n", shown)
	}
	if does != "" {
		fmt.Fprintf(b, "It does this:\n\n```yaml\n%s```\n\n", does)
	}
	return nil
}
