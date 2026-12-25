package schema

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/yamlsyn"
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

// schemaAt picks the schema for the object around line, and says where in the object
// path leads, which is that of the document: the objects of a list have their own.
func (c *Completer) schemaAt(s *editor.Session, line int, path yamlsyn.Path) (*Schema, yamlsyn.Path) {
	if c.For == nil {
		return c.Default, path
	}
	kindAt := func(col, first, end int) (apiVersion, kind string) {
		return s.HL.Field("apiVersion", col, first, end), s.HL.Field("kind", col, first, end)
	}
	first, end := s.HL.Document(line)
	apiVersion, kind := kindAt(0, first, end)
	if apiVersion == "" && kind == "" { // it may be in braces
		in := func(path yamlsyn.Path) (apiVersion, kind string) {
			return s.HL.FlowField("apiVersion", path, line), s.HL.FlowField("kind", path, line)
		}
		apiVersion, kind = in(nil)
		// kubectl writes the kind of a list after its items.
		if (kind == "" || strings.HasSuffix(kind, "List")) && len(path) > 1 && path[0].Key == "items" && path[1].Key == "" {
			if a, k := in(path[:2]); a != "" && k != "" {
				apiVersion, kind, path = a, k, path[2:]
			}
		}
	} else if strings.HasSuffix(kind, "List") && len(path) > 1 && path[0].Key == "items" && path[1].Key == "" {
		first, end, col := s.HL.Item("items", path[1].Index, line)
		if a, k := kindAt(col, first, end); a != "" && k != "" {
			apiVersion, kind, path = a, k, path[2:]
		}
	}
	if sch := c.For(apiVersion, kind); sch != nil {
		return sch, path
	}
	return c.Default, path
}

// Complete returns the keys the mapping at the cursor may still have
// (required ones marked), or the values a scalar may take (enums,
// booleans).
func (c *Completer) Complete(s *editor.Session, off int) editor.CompletionList {
	r := s.Doc.Text()
	line := r.LineOf(off)
	s.HL.Ensure(line, 0)
	pos := s.HL.At(off)
	if pos.InScalar {
		return editor.CompletionList{}
	}
	sch, path := c.schemaAt(s, line, pos.Path)
	if sch == nil {
		return editor.CompletionList{}
	}
	n := sch.At(path)
	if n == nil {
		return editor.CompletionList{}
	}
	list := editor.CompletionList{From: pos.PrefixStart, To: off + len(pos.Suffix)}
	quote := ""
	if pos.Quote != 0 {
		quote = string(pos.Quote)
	}
	if pos.Closed {
		list.To++
	}
	props := sch.Properties(n)
	if pos.Value || len(props) == 0 && len(path) > 0 && path[len(path)-1].Key == "" {
		space := ""
		if pos.Value && r.Slice(pos.PrefixStart-1, pos.PrefixStart) == ":" {
			space = " "
		}
		types := sch.Types(n)
		text := len(types) == 0 || slices.Contains(types, "string")
		if quote != "" && !text {
			return list // in quotes it is a text
		}
		for _, v := range sch.Enum(n) {
			insert := v
			if quote != "" {
				insert += quote
			} else if text {
				insert = quoteIfNeeded(v)
			}
			list.Items = append(list.Items, editor.Completion{Label: v, Insert: space + insert, Detail: "enum", Doc: sch.Description(n)})
		}
		if len(list.Items) == 0 && slices.Contains(types, "boolean") {
			for _, v := range []string{"true", "false"} {
				list.Items = append(list.Items, editor.Completion{Label: v, Insert: space + v, Detail: "boolean", Doc: sch.Description(n)})
			}
		}
		return list
	}
	colon := ": "
	if pos.Named {
		colon = ""
	}
	required := sch.Required(n)
	for name, p := range props {
		if slices.Contains(pos.Siblings, name) {
			continue
		}
		list.Items = append(list.Items, editor.Completion{
			Label:    name,
			Insert:   name + quote + colon,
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
	if key == nil {
		return ""
	}
	at := s.HL.At(r.LineStart(line) + key.Start)
	if at.InScalar {
		return ""
	}
	full := append(at.Path, yamlsyn.PathElem{Key: yamlsyn.Unquote(lt[key.Start:key.End])})
	sch, path := c.schemaAt(s, line, full)
	if sch == nil {
		return ""
	}
	n := sch.At(path)
	if n == nil {
		return ""
	}
	out := full.String()
	if t := sch.TypeName(n); t != "" {
		out += " (" + t + ")"
	}
	if d := sch.Description(n); d != "" {
		out += "\n" + d
	}
	return out
}
