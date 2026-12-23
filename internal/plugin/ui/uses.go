package ui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
)

// Use is what a template does with a permission of its plugin.
type Use struct {
	// GVR and Verb, or Permission: logs, exec or metrics.
	GVR        string `json:"gvr,omitempty"`
	Verb       string `json:"verb,omitempty"`
	Permission string `json:"permission,omitempty"`
	// What is klados' word for it: "a patch action".
	What string `json:"what"`
	// Fields are what a patch changes, as spec.suspend; AnyField that klados
	// cannot tell.
	Fields   []string `json:"fields,omitempty"`
	AnyField bool     `json:"anyField,omitempty"`
}

func (t *Template) use(u Use) {
	same := func(o Use) bool {
		return o.GVR == u.GVR && o.Verb == u.Verb && o.Permission == u.Permission && o.What == u.What && o.AnyField == u.AnyField && slices.Equal(o.Fields, u.Fields)
	}
	if !slices.ContainsFunc(t.Uses, same) {
		t.Uses = append(t.Uses, u)
	}
}

// useVerbs notes what the verbs are for. A patch action says itself what it
// changes (patches).
func (w *tw) useVerbs(gvr, what string, verbs []string) {
	for _, v := range verbs {
		if what != patchAction {
			w.tmpl.use(Use{GVR: gvr, Verb: v, What: what, AnyField: v == "patch" || v == "update"})
		}
	}
}

const patchAction = "a patch action"

// maxPatchFields is how many fields of one patch are told; one of more changes
// any field.
const maxPatchFields = 20

// patches notes what the patch action n changes on objects of gvr.
func (w *tw) patches(n *node, gvr string) {
	patch := n.get("patch")
	typ, _ := patch.get("type").str()
	u := Use{GVR: gvr, Verb: "patch", What: patchAction}
	bodies := []*node{patch.get("body")}
	if undo := patch.get("undo"); undo != nil {
		bodies = append(bodies, undo.get("body"))
	}
	ok := true
	for _, body := range bodies {
		src, _ := body.str()
		fields, known := patchFields(src, typ == "json")
		u.Fields, ok = append(u.Fields, fields...), ok && known
	}
	slices.Sort(u.Fields)
	if u.Fields = slices.Compact(u.Fields); !ok || len(u.Fields) > maxPatchFields {
		u.Fields, u.AnyField = nil, true
	}
	if sub, _ := patch.get("subresource").str(); sub != "" && u.AnyField {
		u.Fields, u.AnyField = []string{sub}, false
	}
	w.tmpl.use(u)
}

// patchFields reads which fields a patch changes from the constant part of its
// body. False: they depend on something.
func patchFields(src string, jsonPatch bool) ([]string, bool) {
	p, err := templateEnv().Parse(src)
	if err != nil {
		return nil, false
	}
	var fields []string
	add := func(path []string) {
		if f := fieldPath(path); !slices.Contains(fields, f) {
			fields = append(fields, f)
		}
	}
	e := p.Ast.NativeRep().Expr()
	ok := false
	if jsonPatch {
		ok = jsonPatchFields(e, add)
	} else {
		ok = mergeFields(e, nil, add)
	}
	if !ok {
		return nil, false
	}
	slices.Sort(fields)
	return fields, true
}

// mergeFields walks a merge patch: what is no map literal is a value, whole.
func mergeFields(e ast.Expr, at []string, add func([]string)) bool {
	if e.Kind() == ast.CallKind && e.AsCall().FunctionName() == operators.Conditional {
		args := e.AsCall().Args()
		return mergeFields(args[1], at, add) && mergeFields(args[2], at, add)
	}
	if e.Kind() != ast.MapKind {
		if len(at) == 0 {
			return false
		}
		add(at)
		return true
	}
	entries := e.AsMap().Entries()
	if len(entries) == 0 && len(at) > 0 {
		add(at)
	}
	for _, ent := range entries {
		me := ent.AsMapEntry()
		key, ok := literalString(me.Key())
		switch {
		case !ok && len(at) == 0:
			return false
		case !ok:
			add(append(slices.Clone(at), "*"))
		case !mergeFields(me.Value(), append(slices.Clone(at), key), add):
			return false
		}
	}
	return true
}

func jsonPatchFields(e ast.Expr, add func([]string)) bool {
	if e.Kind() == ast.CallKind && e.AsCall().FunctionName() == operators.Conditional {
		args := e.AsCall().Args()
		return jsonPatchFields(args[1], add) && jsonPatchFields(args[2], add)
	}
	if e.Kind() != ast.ListKind {
		return false
	}
	for _, op := range e.AsList().Elements() {
		if op.Kind() != ast.MapKind {
			return false
		}
		fields, ok := constantFields(op)
		if !ok || fields["path"] == nil || fields["op"] == nil {
			return false
		}
		kind, ok := literalString(fields["op"])
		if !ok {
			return false
		}
		if kind == "test" {
			continue
		}
		places := []string{"path"}
		if kind == "move" {
			places = append(places, "from")
		}
		for _, key := range places {
			if fields[key] == nil {
				return false
			}
			ptr, ok := literalString(fields[key])
			if !ok || !strings.HasPrefix(ptr, "/") {
				return false
			}
			parts := strings.Split(ptr[1:], "/")
			for i, p := range parts {
				parts[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(p)
			}
			add(parts)
		}
	}
	return true
}

// fieldPath writes a path as metadata.annotations["example.com/at"].
func fieldPath(path []string) string {
	var b strings.Builder
	for i, p := range path {
		switch {
		case !plainField(p):
			b.WriteString("[" + strconv.QuoteToASCII(p) + "]")
		case i > 0:
			b.WriteString("." + p)
		default:
			b.WriteString(p)
		}
	}
	return b.String()
}

func plainField(s string) bool {
	if s == "" {
		return false
	}
	return s == "*" || !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_'
	})
}
