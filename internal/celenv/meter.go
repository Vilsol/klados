package celenv

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/interpreter"
)

// Bounds against hostile expressions (docs/PLUGIN_UI.md, sections 5.6 and
// 7.5). An expression has two budgets:
//
//   - its cost, in cel-go's units: how many steps it takes. cel-go counts
//     it after each step, and counts most calls as one step however much
//     data they handle.
//   - its work: how much data its calls handle, in units of about one
//     nanosecond, a byte read or built being at least one. Every call is
//     charged its work before it runs (work.go), so no call runs that the
//     expression cannot pay for, and none is longer than the budget.
//
// A value an expression returns is charged its expanded size too: what a
// caller converts, serialises or compares is bounded by the budget.

// Limits are the budgets of one evaluation.
type Limits struct {
	Cost uint64
	Work int64
	// Interruptible: the evaluation looks at its context between the steps
	// of a loop, not only as its calls are charged. A cell has no deadline;
	// asking costs it a few percent.
	Interruptible bool
}

// CellLimits and PanelLimits are the budgets of an expression of the given
// cost limit: a cell of a list, computed for every object, or an expression
// of a panel.
func CellLimits(cost uint64) Limits { return Limits{Cost: cost, Work: CellWorkLimit} }

func PanelLimits(cost uint64) Limits {
	return Limits{Cost: cost, Work: PanelWorkLimit, Interruptible: true}
}

// Usage is what an evaluation spent.
type Usage struct {
	Cost uint64
	Work int64
}

// Total is the usage in cost units.
func (u Usage) Total() uint64 { return u.Cost + uint64(u.Work/WorkPerCost) }

// Program is a planned expression. Safe for concurrent use.
type Program struct {
	prg cel.Program
	// quick is the program without cost tracking, of an expression that has
	// one (quick.go).
	quick  cel.Program
	limits Limits
}

// Plan plans a checked expression under lim. env is the environment that
// checked it. Every program of this package is planned here: it is what
// meters the calls.
func Plan(env *cel.Env, checked *cel.Ast, lim Limits) (*Program, error) {
	if err := checkSize(checked); err != nil {
		return nil, err
	}
	opts := []cel.ProgramOption{cel.EvalOptions(cel.OptOptimize), cel.CostTracking(costs()), cel.CostLimit(lim.Cost)}
	if lim.Interruptible {
		opts = append(opts, cel.InterruptCheckFrequency(1))
	}
	if dynamicIndex(checked) {
		opts = append(opts, cel.CustomDecorator(meterKeys(env)))
	}
	prg, err := env.Program(checked, opts...)
	if err != nil {
		return nil, err
	}
	quick, err := planQuick(env, checked, lim)
	if err != nil {
		return nil, err
	}
	return &Program{prg: prg, quick: quick, limits: lim}, nil
}

// Limits are the budgets the program was planned with.
func (p *Program) Limits() Limits { return p.limits }

// Eval evaluates the program. An error of one of its budgets or of ctx is
// told by LimitExceeded and Interrupted.
func (p *Program) Eval(ctx context.Context, vars interpreter.Activation) (ref.Val, Usage, error) {
	return p.EvalWithin(ctx, vars, p.limits.Work)
}

// EvalWithin is Eval with at most work units of work.
func (p *Program) EvalWithin(ctx context.Context, vars interpreter.Activation, work int64) (ref.Val, Usage, error) {
	work = max(0, min(work, p.limits.Work))
	m := meters.Get().(*meter)
	*m = meter{vars: vars, left: work, done: ctx.Done()}
	return p.eval(m, work)
}

// EvalFields is Eval, without a deadline, of an expression whose variables
// are the fields of an object.
func (p *Program) EvalFields(obj map[string]any) (ref.Val, Usage, error) {
	m := meters.Get().(*meter)
	*m = meter{vars: interpreter.EmptyActivation(), fields: obj, left: p.limits.Work}
	return p.eval(m, p.limits.Work)
}

func (p *Program) eval(m *meter, work int64) (ref.Val, Usage, error) {
	val, det, err := p.prg.Eval(m)
	if err == nil {
		err = m.chargeResult(val)
	}
	u := Usage{Work: work - m.left}
	m.release()
	if c := det.ActualCost(); c != nil {
		u.Cost = min(*c, p.limits.Cost)
	}
	return val, u, err
}

// LimitExceeded reports whether an evaluation stopped at one of its budgets.
func LimitExceeded(err error) bool { return cancelled(err, interpreter.CostLimitExceeded) }

// Interrupted reports whether an evaluation stopped because its context
// ended.
func Interrupted(err error) bool { return cancelled(err, interpreter.ContextCancelled) }

func cancelled(err error, cause interpreter.CancellationCause) bool {
	var c interpreter.EvalCancelledError
	return errors.As(err, &c) && c.Cause == cause
}

// meter is the innermost activation of an evaluation: the variables, and
// what is left of the budget. Metered calls find it by walking the
// activations around it (comprehension scopes, cel-go's cost tracker).
type meter struct {
	vars interpreter.Activation
	// fields are the variables of EvalFields.
	fields map[string]any
	left   int64
	done   <-chan struct{}
	// unchecked is the work since the context was last looked at, and steps
	// the comprehension iterations.
	unchecked int64
	steps     uint
	// quick: this is a quick program; a call that is not for one clears it.
	quick bool
}

// release gives the meter back when its evaluation is over.
func (m *meter) release() {
	m.vars, m.fields, m.done = nil, nil, nil
	meters.Put(m)
}

var meters = sync.Pool{New: func() any { return new(meter) }}

// interruptWork and interruptSteps are how often an evaluation looks at its
// context: about every 60 µs of work and every few iterations.
const (
	interruptWork  = 1 << 16
	interruptSteps = 8
)

// ResolveName implements interpreter.Activation. cel-go asks for
// #interrupted after every iteration of a comprehension.
func (m *meter) ResolveName(name string) (any, bool) {
	if m.fields != nil {
		v, ok := m.fields[name]
		return v, ok
	}
	if name == "#interrupted" {
		if m.done != nil {
			if m.steps++; m.steps%interruptSteps == 0 {
				m.interrupt()
			}
		}
		return nil, false
	}
	return m.vars.ResolveName(name)
}

func (m *meter) Parent() interpreter.Activation { return m.vars.Parent() }

func (m *meter) interrupt() {
	select {
	case <-m.done:
		panic(interpreter.EvalCancelledError{Message: "operation interrupted", Cause: interpreter.ContextCancelled})
	default:
	}
}

// charge takes n units for what is about to run, or ends the evaluation.
func (m *meter) charge(n int64, what string) {
	if n > m.left {
		panic(tooMuchWork(what))
	}
	m.left -= n
	if m.done != nil {
		if m.unchecked += n; m.unchecked >= interruptWork {
			m.unchecked = 0
			m.interrupt()
		}
	}
}

func tooMuchWork(what string) error {
	return interpreter.EvalCancelledError{Message: fmt.Sprintf("operation cancelled: actual cost limit exceeded: %s handles too much data", what), Cause: interpreter.CostLimitExceeded}
}

// chargeResult charges the expanded size of the value an evaluation
// returns. A list or map straight from an input is as large as it is there,
// and free.
func (m *meter) chargeResult(v ref.Val) error {
	if isScalar(v) || fromInput(v) {
		return nil
	}
	n, err := measureResult(v, m.left/convertFactor)
	if err != nil {
		return err
	}
	if n *= convertFactor; n > m.left {
		m.left = 0
		return tooMuchWork("the result")
	}
	m.left -= n
	return nil
}

// meterOf finds the meter of an evaluation. Without one (cel-go folds
// constant conversions while it plans) a call gets a meter of its own.
func meterOf(a interpreter.Activation) *meter {
	for a != nil {
		if m, ok := a.(*meter); ok {
			return m
		}
		a = a.Parent()
	}
	return &meter{left: CellWorkLimit}
}
