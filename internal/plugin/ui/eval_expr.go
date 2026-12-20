package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"

	"github.com/Vilsol/klados/internal/celenv"
)

// status is how an expression or an element resolved, worst last.
type status uint8

const (
	stOK status = iota
	stPending
	stUnavailable
	stError
)

func (s status) state() string {
	switch s {
	case stPending:
		return statePending
	case stUnavailable:
		return stateUnavailable
	case stError:
		return stateError
	}
	return ""
}

const (
	statePending     = "pending"
	stateError       = "error"
	stateUnavailable = "unavailable"
	stateStale       = "stale"
	stateEmpty       = "empty"
)

// res is one expression's outcome. A missing field is v == nil with stOK.
type res struct {
	v     any
	st    status
	msg   string
	stale bool
}

func (r res) ok() bool { return r.st == stOK }

// el gathers the outcomes of one element's expressions: the element takes
// the worst state among them (section 4.2).
type el struct {
	st    status
	msg   string
	stale bool
}

// take merges a required outcome: anything but OK puts the element in that
// state.
func (e *el) take(r res) bool {
	if r.stale {
		e.stale = true
	}
	if r.st > e.st {
		e.st, e.msg = r.st, r.msg
	}
	return r.st == stOK
}

// opt merges an optional outcome (a tooltip, a title): pending leaves the
// attribute out until the next update; errors and unavailability still
// show, so an author's mistake is never silent.
func (e *el) opt(r res) bool {
	if r.st == stPending {
		return false
	}
	return e.take(r)
}

func (e *el) failed() bool { return e.st != stOK }

// bind binds the names an expression reads at one place (section 3.3).
// Scopes are values: a nested scope is a copy with more bound.
type bind struct {
	ev     *ev
	self   map[string]any
	lets   map[string]any
	letSt  map[string]res // let names that did not resolve
	params map[string]any
	input  map[string]any
	items  []binding
	row    any
	total  any
	index  any
	has    uint8
}

const (
	hasRow uint8 = 1 << iota
	hasTotal
	hasIndex
	hasInput
	hasParams
)

type binding struct {
	name string
	v    any
}

func (s *bind) withItem(name string, v any, index int) *bind {
	c := *s
	c.items = append(append([]binding(nil), s.items...), binding{name, v})
	c.index = int64(index)
	c.has |= hasIndex
	return &c
}

func (s *bind) withRow(row any, index int) *bind {
	c := *s
	c.row, c.index = row, int64(index)
	c.has |= hasRow | hasIndex
	return &c
}

func (s *bind) withTotal(n int) *bind {
	c := *s
	c.total = int64(n)
	c.has |= hasTotal
	return &c
}

// ResolveName implements interpreter.Activation.
func (s *bind) ResolveName(name string) (any, bool) {
	for i := len(s.items) - 1; i >= 0; i-- {
		if s.items[i].name == name {
			return s.items[i].v, true
		}
	}
	switch name {
	case nRow:
		return s.row, s.has&hasRow != 0
	case nIndex:
		return s.index, s.has&hasIndex != 0
	case nTotal:
		return s.total, s.has&hasTotal != 0
	case nSelf:
		return s.self, s.self != nil
	case nPlugins:
		return s.ev.plugins, s.ev.plugins != nil
	case LetVariable:
		return s.lets, s.lets != nil
	case nData:
		return s.ev.data, true
	case nViews:
		return s.ev.views, true
	case nHost:
		return s.ev.host, true
	case nInput:
		return s.input, s.has&hasInput != 0
	case nParams:
		return s.params, s.has&hasParams != 0
	}
	if s.self == nil {
		return nil, false
	}
	v, ok := s.self[name]
	return v, ok
}

func (s *bind) Parent() interpreter.Activation { return nil }

// eval runs one expression in scope s.
func (ev *ev) eval(e *Expr, s *bind) res { return ev.evalVal(e, s, false) }

// evalVal runs an expression; with raw, a CEL result stays a CEL value (a
// let name keeps its value as CEL reads it, unconverted).
func (ev *ev) evalVal(e *Expr, s *bind, raw bool) res {
	if e == nil {
		return res{}
	}
	if r, blocked := ev.inputsOf(e, s); blocked {
		return r
	}
	if ev.stopped() {
		return ev.fail(e, stError, ev.stopMsg, "budget")
	}
	if segs, ok := ev.p.paths[e]; ok {
		return ev.walk(e, segs, s, raw)
	}
	var (
		val ref.Val
		det *cel.EvalDetails
		err error
	)
	if ev.ctx.Done() == nil {
		val, det, err = e.Program.Eval(s)
	} else {
		val, det, err = e.Program.ContextEval(ev.ctx, s)
	}
	if det != nil {
		if c := det.ActualCost(); c != nil {
			ev.cost += *c
			if ev.cost > celenv.PanelCostBudget && ev.stopMsg == "" {
				ev.stopMsg = fmt.Sprintf("this view is too expensive to draw: its expressions cost more than %d", celenv.PanelCostBudget)
			}
		}
	}
	if err == nil {
		if e2, ok := val.(*types.Err); ok {
			err = e2
		}
	}
	if err != nil {
		msg := strings.ReplaceAll(err.Error(), LetVariable, nLet)
		switch {
		case missing(msg):
			return ev.done(e, res{})
		case strings.Contains(msg, "cost limit exceeded"):
			return ev.fail(e, stError, fmt.Sprintf("too expensive: the expression costs more than %d", e.CostLimit), "cost")
		case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(msg, "operation interrupted"):
			if ev.stopMsg == "" {
				ev.stopMsg = "this view is too expensive to draw: it took longer than its time budget"
			}
			return ev.fail(e, stError, ev.stopMsg, "budget")
		}
		return ev.fail(e, stError, msg, "error")
	}
	if raw {
		return ev.done(e, res{v: val})
	}
	v, err := native(val, 0)
	if err != nil {
		return ev.fail(e, stError, err.Error(), "error")
	}
	return ev.done(e, res{v: v})
}

// walk evaluates a plain field path without CEL: a missing name or field
// is null, as in CEL with the missing-field rule; a field of something that
// is not a map is an error, as CEL says it.
func (ev *ev) walk(e *Expr, segs []string, s *bind, raw bool) res {
	ev.cost += uint64(len(segs))
	cur, ok := s.ResolveName(segs[0])
	if !ok {
		return ev.done(e, res{})
	}
	for _, seg := range segs[1:] {
		if v, isVal := cur.(ref.Val); isVal {
			// A let value kept as CEL holds it.
			n, err := native(v, 0)
			if err != nil {
				return ev.fail(e, stError, err.Error(), "error")
			}
			cur = n
		}
		switch m := cur.(type) {
		case map[string]any:
			if cur, ok = m[seg]; !ok {
				return ev.done(e, res{})
			}
		case nil:
			return ev.done(e, res{})
		default:
			return ev.fail(e, stError, fmt.Sprintf("no field %s on %s", seg, describeValue(cur)), "error")
		}
	}
	if v, isVal := cur.(ref.Val); isVal && !raw {
		n, err := native(v, 0)
		if err != nil {
			return ev.fail(e, stError, err.Error(), "error")
		}
		cur = n
	}
	return ev.done(e, res{v: cur})
}

// done marks an outcome stale when the expression read plugin output that
// is older than the stale threshold.
func (ev *ev) done(e *Expr, r res) res {
	if ev.outputStale && reads(e, nPlugins) {
		r.stale = true
	}
	for _, name := range e.Data {
		if ev.dataStale[name] || name == "" && len(ev.dataStale) > 0 {
			r.stale = true
		}
	}
	return r
}

func (ev *ev) stopped() bool {
	if ev.stopMsg != "" {
		return true
	}
	if ev.ctx.Err() != nil {
		ev.stopMsg = "this view is too expensive to draw: it took longer than its time budget"
		return true
	}
	return false
}

func missing(msg string) bool {
	return strings.Contains(msg, "no such key") || strings.Contains(msg, "no such attribute")
}

// fail records a failed expression: its element shows msg, positioned in
// the author's file, and the panel's diagnostics list it once per place
// and kind.
func (ev *ev) fail(e *Expr, st status, msg, kind string) res {
	pos := fmt.Sprintf("%s:%d:%d", ev.t.File, e.Line, e.Col)
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	full := pos + ": " + msg
	if st == stError {
		k := pos + "\x00" + kind
		if !ev.diagSeen[k] {
			if ev.diagSeen == nil {
				ev.diagSeen = map[string]bool{}
			}
			ev.diagSeen[k] = true
			ev.diags = append(ev.diags, Diagnostic{File: ev.t.File, Line: e.Line, Column: e.Col, Expr: e.Source, Kind: kind, Message: msg})
		}
	}
	return res{st: st, msg: full}
}

func reads(e *Expr, name string) bool {
	for _, r := range e.Reads {
		if r == name {
			return true
		}
	}
	return false
}

// inputsOf checks the inputs an expression reads before it runs: a data
// source, a let name or plugin output that is pending, failed or
// unavailable gives the expression that state without running it.
func (ev *ev) inputsOf(e *Expr, s *bind) (res, bool) {
	for _, name := range e.Data {
		if name == "" {
			for _, n := range ev.dataOrder {
				if r, bad := ev.dataBlocked(e, n); bad {
					return r, true
				}
			}
			continue
		}
		if r, bad := ev.dataBlocked(e, name); bad {
			return r, true
		}
	}
	for _, name := range e.Lets {
		if name == "" {
			if len(s.letSt) > 0 {
				names := make([]string, 0, len(s.letSt))
				for n := range s.letSt {
					names = append(names, n)
				}
				sortStrings(names)
				return ev.relay(e, s.letSt[names[0]]), true
			}
			continue
		}
		if r, bad := s.letSt[name]; bad {
			return ev.relay(e, r), true
		}
	}
	for _, name := range e.Views {
		if name == "" {
			continue
		}
		if _, ok := ev.views[name]; !ok {
			return res{st: stPending}, true
		}
	}
	if ev.outputBlocked.st != stOK && reads(e, nPlugins) {
		return ev.relay(e, ev.outputBlocked), true
	}
	return res{}, false
}

func (ev *ev) dataBlocked(e *Expr, name string) (res, bool) {
	r, ok := ev.dataSt[name]
	if !ok {
		return res{}, false
	}
	return ev.relay(e, res{st: r.st, msg: r.msg}), true
}

// relay passes an input's state on to an expression that reads it: an
// error is positioned at the reading expression too.
func (ev *ev) relay(e *Expr, r res) res {
	if r.st == stError {
		return ev.fail(e, stError, r.msg, "input")
	}
	if r.st == stUnavailable {
		return res{st: stUnavailable, msg: r.msg}
	}
	return res{st: r.st}
}

// text resolves a prose field: literal parts as written, ${} parts as their
// values formatted (5.1); null is "".
func (ev *ev) text(f *field, s *bind) res {
	if f == nil {
		return res{}
	}
	if f.text == nil {
		if str, ok := f.lit.(string); ok {
			return res{v: str}
		}
		if f.word != "" {
			return res{v: f.word}
		}
		if f.expr != nil {
			r := ev.eval(f.expr, s)
			if r.ok() {
				r.v = ev.textOf(r.v)
			}
			return r
		}
		if f.lit != nil {
			return res{v: scalarText(f.lit)}
		}
		return res{}
	}
	var b strings.Builder
	out := res{}
	for _, p := range f.text.Parts {
		if p.Expr == nil {
			b.WriteString(p.Literal)
			continue
		}
		r := ev.eval(p.Expr, s)
		if r.stale {
			out.stale = true
		}
		if !r.ok() {
			return r
		}
		b.WriteString(ev.textOf(r.v))
	}
	out.v = b.String()
	return out
}

// str is a text outcome as a string.
func (r res) str() string {
	s, _ := r.v.(string)
	return s
}

// native turns a CEL value into plain Go: nil, string, int64, uint64,
// float64, bool, time.Time, time.Duration, []byte, []any, map[string]any.
// Maps and lists that came from the input are returned as they are.
func native(v ref.Val, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("the value nests too deeply")
	}
	switch t := v.(type) {
	case types.Null:
		return nil, nil
	case types.String:
		return string(t), nil
	case types.Int:
		return int64(t), nil
	case types.Uint:
		return uint64(t), nil
	case types.Double:
		return float64(t), nil
	case types.Bool:
		return bool(t), nil
	case types.Timestamp:
		return t.Time, nil
	case types.Duration:
		return t.Duration, nil
	case types.Bytes:
		return []byte(t), nil
	case *types.Optional:
		if !t.HasValue() {
			return nil, nil
		}
		return native(t.GetValue(), depth+1)
	case *types.Err:
		return nil, t
	}
	switch n := v.Value().(type) {
	case map[string]any, []any, string, int64, float64, bool, nil:
		return n, nil
	}
	switch t := v.(type) {
	case traits.Mapper:
		out := map[string]any{}
		for it := t.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			item, err := native(t.Get(k), depth+1)
			if err != nil {
				return nil, err
			}
			ks, err := native(k, depth+1)
			if err != nil {
				return nil, err
			}
			out[fmt.Sprint(ks)] = item
		}
		return out, nil
	case traits.Lister:
		n, _ := t.Size().(types.Int)
		out := make([]any, 0, int(n))
		for it := t.Iterator(); it.HasNext() == types.True; {
			item, err := native(it.Next(), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, nil
	}
	switch n := v.Value().(type) {
	case time.Time, time.Duration, []byte, uint64, int, int32, float32:
		return n, nil
	}
	return fmt.Sprint(v.Value()), nil
}
