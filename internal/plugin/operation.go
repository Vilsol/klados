package plugin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/caught"
)

const (
	maxOperationTime  = 30 * time.Minute
	maxOperationSteps = 1000
	// maxOperations run at a time, maxPluginOperations of them for one plugin.
	maxOperations       = 16
	maxPluginOperations = 4
	minStepDelay        = time.Second
	maxOperationID      = 256
	// operationPoll is how often a waiting operation asks whether it still may
	// go on, as a drain does.
	operationPoll = 500 * time.Millisecond
)

// Why an operation ended before its plugin said so.
var (
	ErrOperationCancelled = errors.New("it was cancelled")
	errOperationTime      = fmt.Errorf("it took longer than %d minutes", maxOperationTime/time.Minute)
	errOperationSteps     = fmt.Errorf("it took more than %d steps", maxOperationSteps)
	errPluginOperations   = fmt.Errorf("the plugin already runs %d operations", maxPluginOperations)
	errOperations         = fmt.Errorf("plugins already run %d operations", maxOperations)
)

// pluginGone is the end of an operation whose plugin cannot be called any more.
type pluginGone struct{ error }

// ActionRunner is WasmRuntime as Operations uses it.
type ActionRunner interface {
	Action(ctx context.Context, c ActionCall) (ActionAnswer, error)
}

// Operations goes on with commands that said that they are not done
// (docs/PLUGIN_UI.md, 6.3): it calls each again, step by step, until the plugin
// says how it ended or something ends it. A step is a call like any other, so
// the plugin does its other work in between: its operations have one step at a
// time, and rest after each for as long as it took.
type Operations struct {
	mu      sync.Mutex
	closed  bool
	running map[string]*operation
	// ending are over, and whoever began them is being told so.
	ending map[*operation]bool
	turns  map[ActionRunner]chan struct{}
}

func NewOperations() *Operations {
	return &Operations{running: map[string]*operation{}, ending: map[*operation]bool{}, turns: map[ActionRunner]chan struct{}{}}
}

// OperationRun is an operation to run. Its functions are called one at a time.
type OperationRun struct {
	ID     string
	Runner ActionRunner
	// Call is the command's own. Its Writes are the whole operation's.
	Call ActionCall
	// First is what the command answered, with an Operation.
	First ActionAnswer
	// Check is asked before each step, and while it waits: for why it must wait
	// longer, "" when it need not, and for what ends the operation.
	Check func() (waits string, err error)
	// Changed is told how it goes.
	Changed func(OperationProgress)
	// Ended is called once, last, with what the plugin answered at the end. err is
	// why klados ended it; then the answer is that to the call to clean up.
	Ended func(ans ActionAnswer, err error)
}

// OperationProgress is how an operation goes.
type OperationProgress struct {
	// Steps is how many were done.
	Steps    int
	Message  string
	Fraction *float64
	Refresh  []string
	// Waits is why the next step does not begin.
	Waits string
}

type operation struct {
	OperationRun
	ctx       context.Context
	stop      context.CancelCauseFunc
	turn      chan struct{}
	limit     <-chan time.Time
	cancelled chan struct{}
	cancel    func()
	progress  OperationProgress
	// done is closed after Ended.
	done chan struct{}
}

// Start goes on with run until ctx ends, whose cause is then told as the reason.
// It tells of the first call before it returns.
// Too many operations end it at once.
func (o *Operations) Start(ctx context.Context, run OperationRun) {
	op := &operation{OperationRun: run, cancelled: make(chan struct{}), done: make(chan struct{})}
	op.ctx, op.stop = context.WithCancelCause(ctx)
	op.cancel = sync.OnceFunc(func() { close(op.cancelled) })
	if err := o.add(op); err != nil {
		go func() { o.tell(op, op.cleanUp(err), err) }()
		return
	}
	limit := time.NewTimer(maxOperationTime)
	op.limit = limit.C
	op.stepped(op.First)
	go func() {
		defer limit.Stop()
		ans, err := caught.Do(op.ctx, "running an action of a plugin", op.run)
		if err != nil {
			ans = op.cleanUp(err)
		}
		o.remove(op)
		o.tell(op, ans, err)
	}()
}

func (o *Operations) add(op *operation) (err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	defer func() {
		if err != nil {
			o.ending[op] = true
		}
	}()
	of := 0
	for _, x := range o.running {
		if x.Runner == op.Runner {
			of++
		}
	}
	switch {
	case o.closed:
		return pluginGone{errOperationsClosed}
	case of >= maxPluginOperations:
		return errPluginOperations
	case len(o.running) >= maxOperations:
		return errOperations
	case of == 0:
		o.turns[op.Runner] = make(chan struct{}, 1)
	}
	op.turn = o.turns[op.Runner]
	o.running[op.ID] = op
	return nil
}

func (o *Operations) remove(op *operation) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.running, op.ID)
	o.ending[op] = true
	for _, x := range o.running {
		if x.Runner == op.Runner {
			return
		}
	}
	delete(o.turns, op.Runner)
}

// Cancel has the operation stop once the step in progress is done. False when it
// does not run.
func (o *Operations) Cancel(id string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	op := o.running[id]
	if op == nil {
		return false
	}
	op.cancel()
	return true
}

// RemovePlugin ends the operations of a runner that is about to be closed. The
// calls that they make of the cluster end at once. wait returns when they ended,
// for which the runner must be closed.
func (o *Operations) RemovePlugin(r ActionRunner, reason error) (wait func()) {
	return o.end(reason, func(op *operation) bool { return op.Runner == r })
}

var errOperationsClosed = errors.New("klados is closing")

// Close is RemovePlugin for all plugins. No operation starts any more.
func (o *Operations) Close() (wait func()) {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()
	return o.end(errOperationsClosed, func(*operation) bool { return true })
}

func (o *Operations) end(reason error, of func(*operation) bool) (wait func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var ending []*operation
	for _, op := range o.running {
		if of(op) {
			op.stop(pluginGone{reason})
			ending = append(ending, op)
		}
	}
	for op := range o.ending {
		if of(op) {
			ending = append(ending, op)
		}
	}
	return func() {
		for _, op := range ending {
			<-op.done
		}
	}
}

func (o *Operations) tell(op *operation, ans ActionAnswer, err error) {
	op.stop(nil)
	op.Ended(ans, err)
	close(op.done)
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.ending, op)
}

// run calls the plugin until it says how the operation ended.
func (op *operation) run() (ActionAnswer, error) {
	delay := op.First.Operation.Next
	for {
		if op.progress.Steps >= maxOperationSteps {
			return ActionAnswer{}, errOperationSteps
		}
		if err := op.wait(max(delay, minStepDelay)); err != nil {
			return ActionAnswer{}, err
		}
		began := time.Now()
		next, err := op.step(op.ctx, op.progress.Steps, false)
		time.AfterFunc(time.Since(began), func() { <-op.turn })
		switch {
		case op.ctx.Err() != nil:
			return ActionAnswer{}, context.Cause(op.ctx)
		case NotRun(err) && errors.Is(err, context.DeadlineExceeded):
			// The plugin was busy, and did not run it.
			delay = 0
			continue
		case err != nil || next.Operation == nil:
			return next, err
		}
		delay = next.Operation.Next
		op.stepped(next)
	}
}

func (op *operation) stepped(ans ActionAnswer) {
	op.progress = OperationProgress{Steps: op.progress.Steps + 1, Message: ans.Message, Fraction: ans.Operation.Fraction, Refresh: ans.Refresh}
	op.Changed(op.progress)
}

// wait returns when the next step may begin, and has the plugin's turn then.
func (op *operation) wait(delay time.Duration) error {
	next, poll := time.NewTimer(delay), time.NewTicker(operationPoll)
	defer next.Stop()
	defer poll.Stop()
	for due := false; ; {
		waits, err := op.Check()
		if err != nil {
			return err
		}
		var turn chan struct{}
		if due && waits != op.progress.Waits {
			op.progress.Waits, op.progress.Refresh = waits, nil
			op.Changed(op.progress)
		}
		if due && waits == "" {
			turn = op.turn
		}
		select {
		case <-next.C:
			due = true
		case <-poll.C:
		case <-op.limit:
			return errOperationTime
		case <-op.cancelled:
		case <-op.ctx.Done():
		case turn <- struct{}{}:
			if op.over() == nil {
				return nil
			}
			<-op.turn
		}
		if err := op.over(); err != nil {
			return err
		}
	}
}

// over says why no step begins any more.
func (op *operation) over() error {
	select {
	case <-op.ctx.Done():
		return context.Cause(op.ctx)
	case <-op.cancelled:
		return ErrOperationCancelled
	default:
		return nil
	}
}

func (r OperationRun) step(ctx context.Context, steps int, cancel bool) (ActionAnswer, error) {
	c := r.Call
	c.Operation = &OperationStep{ID: r.First.Operation.ID, Step: max(steps, 1), Cancel: cancel}
	return r.Runner.Action(ctx, c)
}

// cleanUp tells the plugin that the operation is over, unless that cannot be
// called any more.
func (op *operation) cleanUp(reason error) ActionAnswer {
	if _, gone := errors.AsType[pluginGone](reason); gone {
		return ActionAnswer{}
	}
	return op.last(op.ctx, op.progress.Steps)
}

// CleanUp is for an operation that cannot begin.
func CleanUp(ctx context.Context, run OperationRun) { run.last(ctx, 0) }

// last is the last call. It may still write, unless ctx ended: then its cluster is
// gone, or nobody would hear of it.
func (r OperationRun) last(ctx context.Context, steps int) ActionAnswer {
	if ctx.Err() != nil {
		r.Call.Writes.Close()
		ctx = context.WithoutCancel(ctx)
	}
	ans, _ := r.step(ctx, steps, true)
	return ans
}
