package ui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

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
	// source: what the expression reads failed, which is no fault of the template.
	source bool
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
	// secrets are the sensitive ones of input.
	secrets map[string]bool
	items   []binding
	row     any
	total   any
	index   any
	has     uint8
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

// hidden stands for what was typed as sensitive.
const hidden = "•••"

// blind is s with nothing of the sensitive inputs but whether they are empty.
func (s *bind) blind() *bind {
	c := *s
	c.input = maps.Clone(s.input)
	for id := range s.secrets {
		if t, ok := c.input[id].(string); !ok {
			c.input[id] = nil
		} else if t != "" {
			c.input[id] = hidden
		}
	}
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
	case celenv.StringsVariable:
		return s.ev.t.strings.of(s.ev.in.Host.Locale), true
	case celenv.NowVariable:
		return s.ev.in.Host.Now, true
	case nData:
		return s.ev.data, true
	case nSources:
		return s.ev.sources, true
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
	if !ok && (name == "status" || name == "spec") {
		// So that status.?phase.orValue('') of an object without a status is ''.
		return noFields, true
	}
	return v, ok
}

var noFields = map[string]any{}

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
	if e.Secret && e.Blind {
		s = s.blind()
	}
	if segs, ok := ev.p.paths[e]; ok {
		return ev.walk(e, segs, s, raw)
	}
	left := ev.workLeft()
	val, used, err := e.Program.EvalWithin(ev.ctx, s, left)
	ev.spend(used.Total())
	if err == nil {
		if e2, ok := val.(*types.Err); ok {
			err = e2
		}
	}
	if err != nil {
		if celenv.LimitExceeded(err) && used.Cost < e.CostLimit && left < e.Program.Limits().Work {
			// It ran out of what the panel had left, not of its own limit.
			ev.overBudget()
		}
		return ev.failEval(e, err)
	}
	if raw {
		return ev.done(e, res{v: val})
	}
	v, err := celenv.ToNative(val, nativeScalar)
	if err != nil {
		return ev.fail(e, stError, err.Error(), "error")
	}
	return ev.done(e, res{v: ev.read(v)})
}

// read charges a long text for what the evaluator does with it: it is
// looked at more than once before it is cut.
func (ev *ev) read(v any) any {
	if s, ok := v.(string); ok && len(s) > longText {
		ev.spend(uint64(len(s) / celenv.WorkPerCost))
	}
	return v
}

const longText = 4 << 10

// failEval turns the error of an evaluation into the outcome of its
// expression.
func (ev *ev) failEval(e *Expr, err error) res {
	msg := strings.ReplaceAll(err.Error(), LetVariable, nLet)
	switch {
	case celenv.LimitExceeded(err):
		if _, what, ok := strings.Cut(msg, "limit exceeded: "); ok {
			return ev.fail(e, stError, "too expensive: "+what, "cost")
		}
		return ev.fail(e, stError, fmt.Sprintf("too expensive: the expression costs more than %d", e.CostLimit), "cost")
	case celenv.Interrupted(err):
		if ev.stopMsg == "" {
			ev.stopMsg = overTime
		}
		return ev.fail(e, stError, ev.stopMsg, "budget")
	case missing(msg):
		return ev.done(e, res{})
	}
	return ev.fail(e, stError, msg, "error")
}

// The panel's budget (section 5.6) is one number, in cost units: what its
// expressions cost, the work they do, and what the evaluator does with
// their values itself (spendOn).

const overTime = "this view is too expensive to draw: it took longer than its time budget"

func (ev *ev) spend(cost uint64) {
	if ev.cost += cost; ev.cost > celenv.PanelCostBudget {
		ev.overBudget()
	}
}

func (ev *ev) overBudget() {
	if ev.stopMsg == "" {
		ev.stopMsg = fmt.Sprintf("this view is too expensive to draw: its expressions cost more than %d", celenv.PanelCostBudget)
	}
}

func (ev *ev) workLeft() int64 {
	return int64(celenv.PanelCostBudget-min(ev.cost, celenv.PanelCostBudget)) * celenv.WorkPerCost
}

// spendOn charges what walking v costs, factor units for each unit of its
// size, before it is done. false: it is more than one expression may do, or
// than the panel has left.
func (ev *ev) spendOn(v any, factor int64) bool {
	limit := min(celenv.PanelWorkLimit, ev.workLeft()) / factor
	n := celenv.SizeOf(v, limit)
	if n > limit {
		if limit < celenv.PanelWorkLimit/factor {
			ev.overBudget()
		}
		return false
	}
	ev.spend(uint64(n * factor / celenv.WorkPerCost))
	return true
}

// walk evaluates a plain field path without CEL: a missing name or field
// is null, as in CEL with the missing-field rule; a field of something that
// is not a map is an error, as CEL says it.
func (ev *ev) walk(e *Expr, segs []string, s *bind, raw bool) res {
	ev.spend(uint64(len(segs)))
	cur, ok := s.ResolveName(segs[0])
	if !ok {
		return ev.done(e, res{})
	}
	for _, seg := range segs[1:] {
		if v, isVal := cur.(ref.Val); isVal {
			// A let value kept as CEL holds it.
			cur = valField(v, seg)
			if err, bad := cur.(error); bad {
				return ev.fail(e, stError, err.Error(), "error")
			}
			if cur == nil {
				return ev.done(e, res{})
			}
			continue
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
		n, work, err := celenv.NativeWithin(v, min(ev.workLeft(), celenv.PanelWorkLimit), nativeScalar)
		ev.spend(uint64(work / celenv.WorkPerCost))
		if err != nil {
			return ev.failEval(e, err)
		}
		cur = n
	}
	return ev.done(e, res{v: ev.read(cur)})
}

// valField is one field of a CEL value: nil when it has none, an error when it
// has no fields.
func valField(v ref.Val, name string) any {
	if o, ok := v.(*types.Optional); ok {
		if !o.HasValue() {
			return nil
		}
		v = o.GetValue()
	}
	if v == types.NullValue {
		return nil
	}
	m, ok := v.(traits.Mapper)
	if !ok {
		n, err := celenv.ToNative(v, nativeScalar)
		if _, list := v.(traits.Lister); list {
			n, err = []any{}, nil
		}
		if err != nil {
			return err
		}
		return fmt.Errorf("no field %s on %s", name, describeValue(n))
	}
	x, found := m.Find(types.String(name))
	if !found {
		return nil
	}
	return x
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
		ev.stopMsg = overTime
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
	msg = cutString(msg, maxErrorText)
	if e.Secret {
		// It may quote what the expression read.
		msg = "an expression that reads a sensitive input failed"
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

// maxErrorText bounds an error's text: a message may quote its arguments.
const maxErrorText = 500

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
	for _, name := range e.Failed {
		if ev.dataSt[name].st == stPending {
			return ev.dataSt[name], true
		}
	}
	for _, name := range e.Data {
		if name == "" {
			for _, n := range ev.dataOrder {
				if r, bad := ev.dataBlocked(e, n); bad {
					return r, true
				}
			}
			continue
		}
		if slices.Contains(e.Sources, name) {
			continue // it asks sources.<name> itself whether there is something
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
		if why := viewBlocked(ev.in.Views[name]); why != "" && !strings.Contains(e.Source, "views."+name+".state") {
			return res{st: stUnavailable, msg: why}, true
		}
	}
	for _, t := range e.Tallies {
		if slices.ContainsFunc(ev.pendingTallies, func(p string) bool { return tallyReads(t, p) }) {
			return res{st: stPending}, true
		}
	}
	if ev.outputBlocked.st != stOK && reads(e, nPlugins) {
		return ev.relay(e, ev.outputBlocked), true
	}
	return res{}, false
}

// viewBlocked is why a view without rows says nothing of how many there are, ""
// if it does. An expression that asks for its state decides itself.
func viewBlocked(v ViewSummary) string {
	if v.Count > 0 {
		return ""
	}
	return map[string]string{
		"forbidden": "You are not permitted to list these", "unsupported": "The cluster does not serve this kind",
		"error": "These cannot be read now", "disconnected": "The cluster cannot be reached",
	}[v.State]
}

func (ev *ev) dataBlocked(e *Expr, name string) (res, bool) {
	r, ok := ev.dataSt[name]
	if !ok {
		return res{}, false
	}
	return ev.relay(e, res{st: r.st, msg: r.msg, source: r.source}), true
}

// relay passes an input's state on to an expression that reads it: an
// error is positioned at the reading expression too. That a source failed says
// itself why, and is read by users: its place is for the diagnostics only.
func (ev *ev) relay(e *Expr, r res) res {
	if r.st == stError {
		if r.source {
			ev.fail(e, stError, r.msg, "input")
			return r
		}
		return ev.fail(e, stError, r.msg, "input")
	}
	if r.st == stUnavailable {
		return res{st: stUnavailable, msg: r.msg, source: r.source}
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

// nativeScalar is what a scalar CEL value is in plain Go: string, int64,
// uint64, float64, bool, time.Time, time.Duration, []byte, and the text of
// any other. Every number of a template passes here, so here one that is not
// finite is an error: JSON has no such number, and one would lose the whole
// model.
func nativeScalar(v ref.Val) (any, error) {
	switch t := v.(type) {
	case types.String:
		return string(t), nil
	case types.Int:
		return int64(t), nil
	case types.Uint:
		return uint64(t), nil
	case types.Double:
		if f := float64(t); math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("the number is not finite (%g): a division by zero, or out of range", f)
		}
		return float64(t), nil
	case types.Bool:
		return bool(t), nil
	case types.Timestamp:
		return t.Time, nil
	case types.Duration:
		return t.Duration, nil
	case types.Bytes:
		return []byte(t), nil
	}
	return fmt.Sprint(v.Value()), nil
}
