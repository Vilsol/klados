package schema

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/yamlsyn"
)

// Completer offers keys and values from a schema at the cursor, and the
// field's description on hover. It implements editor.Completer.
//
// Which schema applies: For, when set, is asked with the document's
// apiVersion and kind (multi-document files mix kinds); otherwise
// Default.
type Completer struct {
	Default *Schema
	For     func(apiVersion, kind string) *Schema
}

// schemaAt picks the schema for the document around line.
func (c *Completer) schemaAt(s *editor.Session, line int) *Schema {
	if c.For == nil {
		return c.Default
	}
	api, kind := DocumentKind(s, line)
	if sch := c.For(api, kind); sch != nil {
		return sch
	}
	return c.Default
}

// DocumentKind reads apiVersion and kind from the top level of the
// document containing line.
func DocumentKind(s *editor.Session, line int) (apiVersion, kind string) {
	r := s.Doc.Text()
	a, b := s.HL.Document(line)
	for l := a; l < b && l < r.Lines(); l++ {
		t := r.Line(l)
		if v, ok := strings.CutPrefix(t, "apiVersion:"); ok {
			apiVersion = strings.Trim(strings.TrimSpace(v), `"'`)
		}
		if v, ok := strings.CutPrefix(t, "kind:"); ok {
			kind = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return apiVersion, kind
}

// Complete returns the keys the mapping at the cursor may still have
// (required ones marked), or the values a scalar may take (enums,
// booleans).
func (c *Completer) Complete(s *editor.Session, off int) editor.CompletionList {
	r := s.Doc.Text()
	line := r.LineOf(off)
	s.HL.Ensure(line, 0)
	pos := s.HL.At(off)
	sch := c.schemaAt(s, line)
	if pos.InScalar || sch == nil {
		return editor.CompletionList{}
	}
	n := sch.At(pos.Path)
	if n == nil {
		return editor.CompletionList{}
	}
	list := editor.CompletionList{From: pos.PrefixStart, To: off}
	if pos.Value {
		for _, v := range sch.Enum(n) {
			list.Items = append(list.Items, editor.Completion{Label: v, Insert: quoteIfNeeded(v), Detail: "enum", Doc: sch.Description(n)})
		}
		if len(list.Items) == 0 && slices.Contains(sch.Types(n), "boolean") {
			for _, v := range []string{"true", "false"} {
				list.Items = append(list.Items, editor.Completion{Label: v, Insert: v, Detail: "boolean", Doc: sch.Description(n)})
			}
		}
		return list
	}
	props := sch.Properties(n)
	required := sch.Required(n)
	for name, p := range props {
		if slices.Contains(pos.Siblings, name) {
			continue
		}
		list.Items = append(list.Items, editor.Completion{
			Label:    name,
			Insert:   name + ": ",
			Detail:   sch.TypeName(p),
			Doc:      sch.Description(p),
			Required: slices.Contains(required, name),
		})
	}
	slices.SortFunc(list.Items, func(a, b editor.Completion) int { return strings.Compare(a.Label, b.Label) })
	return list
}

// quoteIfNeeded quotes enum values YAML would read as another type.
func quoteIfNeeded(v string) string {
	toks, _ := yamlsyn.Lex("k: "+v, 0, nil)
	if len(toks) == 3 && toks[2].Kind == yamlsyn.Plain && toks[2].End-toks[2].Start == len(v) {
		return v
	}
	return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
}

// Hover describes the key under off: its path, type and description.
func (c *Completer) Hover(s *editor.Session, off int) string {
	r := s.Doc.Text()
	line := r.LineOf(off)
	s.HL.Ensure(line, 0)
	lt := r.Line(line)
	col := off - r.LineStart(line)
	var key *yamlsyn.Token
	for _, t := range s.HL.TokensOf(line, lt, nil) {
		if t.Kind == yamlsyn.Key && t.Start <= col && col <= t.End {
			key = &t
			break
		}
	}
	sch := c.schemaAt(s, line)
	if key == nil || sch == nil {
		return ""
	}
	path := s.HL.KeyPath(r.LineStart(line) + key.Start)
	n := sch.At(path)
	if n == nil {
		return ""
	}
	out := path.String()
	if t := sch.TypeName(n); t != "" {
		out += " (" + t + ")"
	}
	if d := sch.Description(n); d != "" {
		out += "\n" + d
	}
	return out
}
