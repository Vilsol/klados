package tmpl

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"sigs.k8s.io/yaml"
)

//go:embed schema/ui.v1.json
var SchemaJSON []byte

var schema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(SchemaJSON))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("ui.v1.json", doc); err != nil {
		return nil, err
	}
	return c.Compile("ui.v1.json")
})

// Problem is one thing wrong with a template, at a path in it.
type Problem struct {
	Path string
	Msg  string
}

// LoadError lists every problem of one template file, as the plugin page
// would show them.
type LoadError struct {
	File     string
	Problems []Problem
}

func (e *LoadError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d problem(s)", e.File, len(e.Problems))
	for _, p := range e.Problems {
		fmt.Fprintf(&b, "\n  %s: %s", p.Path, p.Msg)
	}
	return b.String()
}

// Compiled is a validated template with every expression compiled.
type Compiled struct {
	T      *Template
	Plugin string
	File   string
	exprs  map[*string]*prog
	texts  map[*string]*interp
	// Every object-scope expression, for the product's `cel:` cell ids.
	objectExprs []string
}

// ObjectExprs lists the expressions that read the object (deduplicated):
// what the product would require as `cel:` cell ids on the object watch.
func (c *Compiled) ObjectExprs() []string { return c.objectExprs }

// LoadFile reads, validates and compiles one template.
func LoadFile(plugin, path string) (*Compiled, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Load(plugin, filepath.Base(path), data)
}

// Load validates data (YAML) against ui.v1.json, then compiles every
// expression in its scope. All problems are reported, not the first.
func Load(plugin, file string, data []byte) (*Compiled, error) {
	fail := func(ps ...Problem) (*Compiled, error) { return nil, &LoadError{File: file, Problems: ps} }
	js, err := yaml.YAMLToJSON(data)
	if err != nil {
		return fail(Problem{"/", "not YAML: " + err.Error()})
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		return fail(Problem{"/", err.Error()})
	}
	sch, err := schema()
	if err != nil {
		return nil, err
	}
	if err := sch.Validate(inst); err != nil {
		return fail(schemaProblems(err)...)
	}
	var t Template
	dec := json.NewDecoder(bytes.NewReader(js))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return fail(Problem{"/", err.Error()})
	}
	c := &Compiled{T: &t, Plugin: plugin, File: file, exprs: map[*string]*prog{}, texts: map[*string]*interp{}}
	var ps []Problem
	cc := compiler{c: c, problems: &ps, seen: map[string]bool{}}
	cc.template()
	if len(ps) > 0 {
		return fail(ps...)
	}
	return c, nil
}

var printer = message.NewPrinter(language.English)

// schemaProblems flattens a validation error into one problem per failing
// place. A oneOf that no branch matched because each branch misses its key
// becomes "needs exactly one of ...", not one line per branch.
func schemaProblems(err error) []Problem {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return []Problem{{"/", err.Error()}}
	}
	var out []Problem
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		loc := "/" + strings.Join(e.InstanceLocation, "/")
		if o, ok := e.ErrorKind.(*kind.OneOf); ok {
			if o.Subschemas != nil {
				out = append(out, Problem{loc, "has more than one of the keys that exclude each other"})
				return
			}
			var keys []string
			for _, cause := range e.Causes {
				if r, ok := cause.ErrorKind.(*kind.Required); ok && len(cause.Causes) == 0 {
					keys = append(keys, r.Missing...)
				} else {
					keys = nil
					break
				}
			}
			if keys != nil {
				slices.Sort(keys)
				out = append(out, Problem{loc, "needs exactly one of: " + strings.Join(slices.Compact(keys), ", ")})
				return
			}
		}
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				walk(c)
			}
			return
		}
		out = append(out, Problem{loc, e.ErrorKind.LocalizedString(printer)})
	}
	walk(ve)
	return out
}

type compiler struct {
	c        *Compiled
	problems *[]Problem
	seen     map[string]bool
}

func (cc *compiler) bad(path string, err error) {
	*cc.problems = append(*cc.problems, Problem{path, err.Error()})
}

func (cc *compiler) expr(path string, src *string, b binds, limit uint64) {
	if *src == "" {
		return
	}
	p, err := compileExpr(*src, b, limit)
	if err != nil {
		cc.bad(path, err)
		return
	}
	cc.c.exprs[src] = p
	if b.scope == scopeObject && p.readsObject && !b.row && !b.item && !b.total && !cc.seen[*src] {
		cc.seen[*src] = true
		cc.c.objectExprs = append(cc.c.objectExprs, *src)
	}
}

func (cc *compiler) text(path string, src *string, b binds) {
	if !strings.Contains(*src, "${") {
		return
	}
	in, err := compileInterp(*src, b)
	if err != nil {
		cc.bad(path, err)
		return
	}
	cc.c.texts[src] = in
	for _, p := range in.progs {
		if b.scope == scopeObject && p.readsObject && !b.row && !b.item && !b.total && !cc.seen[p.src] {
			cc.seen[p.src] = true
			cc.c.objectExprs = append(cc.c.objectExprs, p.src)
		}
	}
}

func (cc *compiler) template() {
	t := cc.c.T
	b := binds{scope: scopeGlobal, result: t.Data != nil}
	if t.Slot.PerObject() {
		b.scope = scopeObject
	}
	cc.text("/label", &t.Label, b)
	cc.blocks("/blocks", t.Blocks, b)
	if t.Value != nil {
		cc.value("/value", t.Value, b)
	}
	cc.expr("/sort", &t.Sort, b, CostLimit)
	if t.Action != nil {
		cc.action("/action", t.Action, b)
	}
}

func (cc *compiler) blocks(path string, bs []Block, b binds) {
	for i := range bs {
		bl := &bs[i]
		p := fmt.Sprintf("%s/%d", path, i)
		cc.expr(p+"/when", &bl.When, b, CostLimit)
		switch {
		case bl.Section != nil:
			cc.text(p+"/section/title", &bl.Section.Title, b)
			cc.blocks(p+"/section/blocks", bl.Section.Blocks, b)
		case bl.Fields != nil:
			for j := range bl.Fields.Items {
				f := &bl.Fields.Items[j]
				fp := fmt.Sprintf("%s/fields/items/%d", p, j)
				cc.text(fp+"/label", &f.Label, b)
				cc.expr(fp+"/when", &f.When, b, CostLimit)
				cc.value(fp+"/value", &f.Value, b)
			}
		case bl.Table != nil:
			cc.table(p+"/table", bl.Table, b)
		case bl.Text != nil:
			cc.text(p+"/text", bl.Text, b)
			cc.expr(p+"/tone", &bl.Tone, b, CostLimit)
		case bl.Actions != nil:
			for j, a := range bl.Actions {
				cc.action(fmt.Sprintf("%s/actions/%d", p, j), a, b)
			}
		}
	}
}

func (cc *compiler) table(path string, t *Table, b binds) {
	rb := b
	if t.View != nil {
		cc.expr(path+"/view/namespaces", &t.View.Namespaces, b, CostLimit)
		rb = binds{scope: scopeViewRow}
		cc.expr(path+"/view/filter", &t.View.Filter, rb, CostLimit)
		cc.expr(path+"/view/sort", &t.View.Sort, rb, CostLimit)
	} else {
		cc.expr(path+"/rows", &t.Rows, b, RowsCostLimit)
		rb.row = true
	}
	for i := range t.Columns {
		cc.value(fmt.Sprintf("%s/columns/%d/value", path, i), &t.Columns[i].Value, rb)
	}
	cc.text(path+"/empty", &t.Empty, b)
	fb := b
	fb.total = true
	cc.text(path+"/footer", &t.Footer, fb)
	cc.text(path+"/title", &t.Title, fb)
}

func (cc *compiler) value(path string, v *Value, b binds) {
	k, _ := v.kindExpr()
	limit := uint64(CostLimit)
	if k == KindChips {
		limit = RowsCostLimit
	}
	for _, f := range []struct {
		name string
		s    *string
	}{{"text", &v.Text}, {"badge", &v.Badge}, {"age", &v.Age}, {"progress", &v.Progress}, {"ref", &v.Ref}, {"chips", &v.Chips}, {"tone", &v.Tone}, {"tooltip", &v.Tooltip}} {
		cc.expr(path+"/"+f.name, f.s, b, limit)
	}
	cc.text(path+"/label", &v.Label, b)
	if v.Item != nil {
		ib := b
		ib.item = true
		cc.expr(path+"/item/text", &v.Item.Text, ib, CostLimit)
		cc.expr(path+"/item/tone", &v.Item.Tone, ib, CostLimit)
		cc.expr(path+"/item/tooltip", &v.Item.Tooltip, ib, CostLimit)
	}
}

func (cc *compiler) action(path string, a *Action, b binds) {
	cc.text(path+"/label", &a.Label, b)
	cc.expr(path+"/open", &a.Open, b, CostLimit)
	cc.expr(path+"/copy", &a.Copy, b, CostLimit)
	cc.text(path+"/confirm", &a.Confirm, b)
	cc.expr(path+"/when", &a.When, b, CostLimit)
	cc.expr(path+"/disabledWhen", &a.DisabledWhen, b, CostLimit)
	cc.text(path+"/disabledReason", &a.DisabledReason, b)
}
