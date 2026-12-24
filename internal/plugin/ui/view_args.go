package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/realtime"
)

// The filter of a view may compare values of a row with args (docs/PLUGIN_UI.md,
// 4.6.1). They never become part of an expression: the row's side of each
// comparison is a cell, which every panel shares, and the engine compares it with a
// constant (FilterTerm.FIELD_CELL).

// MaxCompared bounds the texts of a list that a view's filter compares with.
const MaxCompared = 500

// maxComparisons bounds those of one filter: each has the engine compute a cell for
// every object of the kind.
const maxComparisons = 8

// Comparison is one of a view's filter: Row, an expression over the row, is
// args.<Arg>, or with In one of its items.
type Comparison struct {
	Row string `json:"row"`
	Arg string `json:"arg"`
	In  bool   `json:"in,omitempty"`
}

// compared takes the filter of a view with args apart.
func (w *tw) compared(view *node, path []string) {
	n, path := view.get("filter"), append(slices.Clone(path), "filter")
	e := w.tmpl.Exprs[w.ptr(path)]
	if e == nil || !view.has("args") {
		return
	}
	sc := cellScope("a view's filter", w.viewGVR(view))
	var rest []string
	for i, part := range w.conjuncts(e.Source) {
		c := w.p.cache.compile(part, e.CostLimit)
		if c.err == nil && !slices.Contains(c.free, nArgs) {
			rest = append(rest, part)
			continue
		}
		cmp, ok := w.comparison(part, c)
		if !ok {
			w.problem(n, strings.Index(e.Source, part), path, 4, SeverityError, "a view compares args only as `<value of the row> == args.<name>` or `<value of the row> in args.<name>`, joined with &&: the engine compares constants with cells",
				"write it as one of these, or compute the value in args")
			return
		}
		if known := view.get("args").keysOrNil(); !slices.Contains(known, cmp.Arg) {
			w.problem(n, strings.Index(e.Source, part), path, 4, SeverityError, fmt.Sprintf("args.%s is not an argument of this view", cmp.Arg), orHint(didYouMean(cmp.Arg, known), "declare it in the view's args"))
			return
		}
		row := w.compileSite(n, append(slices.Clone(path), strconv.Itoa(i)), cmp.Row, "any", sc, siteOpts{})
		if row == nil {
			return
		}
		e.Compared = append(e.Compared, cmp)
	}
	if len(e.Compared) > maxComparisons {
		w.problem(n, -1, path, 4, SeverityError, fmt.Sprintf("a view compares its rows with args at most %d times", maxComparisons), "compare one value with a list: `… in args.<name>`")
		return
	}
	e.Cell = false
	if e.Rest = strings.Join(rest, " && "); e.Rest != "" {
		w.compileSite(n, append(slices.Clone(path), "rest"), e.Rest, "bool", sc, siteOpts{})
	}
}

// conjuncts are the parts that a top-level && joins; src as a whole when it is
// written otherwise ((a && b) && c).
func (w *tw) conjuncts(src string) []string {
	p, err := templateEnv().Parse(src)
	if err != nil {
		return []string{src}
	}
	var cuts []int
	var walk func(e ast.Expr)
	walk = func(e ast.Expr) {
		if e.Kind() != ast.CallKind || e.AsCall().FunctionName() != operators.LogicalAnd {
			return
		}
		cuts = append(cuts, w.at(p.Ast.NativeRep(), src, e))
		for _, a := range e.AsCall().Args() {
			walk(a)
		}
	}
	walk(p.Ast.NativeRep().Expr())
	slices.Sort(cuts)
	var parts []string
	from := 0
	for _, at := range append(cuts, len(src)) {
		if at < from {
			return []string{src}
		}
		part := strings.TrimSpace(src[from:at])
		if _, err := templateEnv().Parse(part); err != nil {
			return []string{src}
		}
		parts, from = append(parts, part), at+len("&&")
	}
	return parts
}

// at is where the operator of the call e is in src, in bytes.
func (w *tw) at(a *ast.AST, src string, e ast.Expr) int {
	r, _ := a.SourceInfo().GetOffsetRange(e.ID())
	return len(string([]rune(src)[:r.Start]))
}

func (w *tw) comparison(src string, c *compiled) (Comparison, bool) {
	if c.err != nil {
		return Comparison{}, false
	}
	a := c.parsed.Ast.NativeRep()
	e := a.Expr()
	if e.Kind() != ast.CallKind || len(e.AsCall().Args()) != 2 {
		return Comparison{}, false
	}
	at, args := w.at(a, src, e), e.AsCall().Args()
	arg := func(e ast.Expr) string {
		if e.Kind() == ast.SelectKind && !e.AsSelect().IsTestOnly() && e.AsSelect().Operand().Kind() == ast.IdentKind && e.AsSelect().Operand().AsIdent() == nArgs {
			return e.AsSelect().FieldName()
		}
		return ""
	}
	row, name, in := "", arg(args[1]), false
	switch e.AsCall().FunctionName() {
	case operators.Equals:
		if row = src[:at]; name == "" {
			row, name = src[at+len("=="):], arg(args[0])
		}
	case operators.In, operators.OldIn:
		row, in = src[:at], true
	}
	row = strings.TrimSpace(row)
	if r := w.p.cache.compile(row, celenv.CellCostLimit); name == "" || r.err != nil || slices.Contains(r.free, nArgs) {
		return Comparison{}, false
	}
	return Comparison{Row: row, Arg: name, In: in}, true
}

// comparedTerms are the terms of the comparisons of f, a view's filter, with its
// args.
func (ev *ev) comparedTerms(args *pnode, filter *Expr, s *bind, e *el) (terms []any, ok bool) {
	for _, c := range filter.Compared {
		a := args.get(c.Arg)
		r := res{v: nil}
		if a.expr == nil {
			r.v = normalise(a.raw)
		} else if r = ev.eval(a.expr, s); !e.take(r) {
			return nil, false
		}
		items := []any{r.v}
		if list, isList := r.v.([]any); c.In && isList {
			items = list
		} else if c.In && r.v != nil {
			e.take(ev.fail(a.expr, stError, fmt.Sprintf("args.%s is used with in, so it needs a list, not %s", c.Arg, describeValue(r.v)), "type"))
			return nil, false
		} else if c.In {
			items = nil
		}
		if len(items) > MaxCompared {
			ev.notice(fmt.Sprintf("Only for the first %d of %d values of %s.", MaxCompared, len(items), c.Arg))
			items = items[:MaxCompared]
		}
		values := make([]string, 0, len(items))
		for _, item := range items {
			v, ok := facetText(item)
			if !ok {
				e.take(ev.fail(a.expr, stError, fmt.Sprintf("args.%s is compared with values of a row, so it needs a text of at most 256 bytes, a number or a boolean, not %s", c.Arg, describeValue(item)), "type"))
				return nil, false
			}
			values = append(values, ev.ident(v))
		}
		terms = append(terms, map[string]any{"field": "FIELD_CELL", "key": ev.ident(realtime.CELCellID(c.Row)), "values": values})
	}
	return terms, true
}

// facetText is v as the engine compares it with a cell.
func facetText(v any) (string, bool) {
	switch t := v.(type) {
	case nil:
		return "", true
	case string:
		return realtime.StringCell(t).FacetValue()
	case bool:
		return strconv.FormatBool(t), true
	case int64:
		return strconv.FormatInt(t, 10), true
	case float64:
		return realtime.DoubleCell(t).FacetValue()
	}
	return "", false
}
