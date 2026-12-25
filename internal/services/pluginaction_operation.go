package services

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// Operation is what a plugin's command goes on with after it was answered
// (docs/PLUGIN_UI.md, 6.3), for every window. Label and Message are the plugin's
// words, and to be drawn as such; the rest is klados'.
type Operation struct {
	ID     string `json:"id"`
	Plugin string `json:"plugin"`
	// Title is the plugin's display name.
	Title   string  `json:"title"`
	Label   string  `json:"label"`
	Context string  `json:"context"`
	Cluster string  `json:"cluster"`
	Target  *ui.Ref `json:"target,omitzero"`
	// Status is ActionRunning until it ended.
	Status  ActionStatus `json:"status"`
	Refusal RefusalCode  `json:"refusal,omitzero"`
	Started time.Time    `json:"started"`
	Ended   time.Time    `json:"ended,omitzero"`
	// Steps were done. Fraction is how much of all, nil when the plugin does not
	// tell.
	Steps    int      `json:"steps"`
	Fraction *float64 `json:"fraction,omitzero"`
	Message  string   `json:"message,omitzero"`
	// Waits is why it does not go on now.
	Waits string `json:"waits,omitzero"`
	// Whole: it cannot be cancelled, as it would leave things half changed.
	Whole bool `json:"whole,omitzero"`
	// Cancelling: it stops when the step in progress is done.
	Cancelling bool `json:"cancelling,omitzero"`
	// Did is what it changed by now.
	Did string `json:"did,omitzero"`
	// Result says how it ended: klados' words, then the plugin's as its own.
	Result string `json:"result,omitzero"`
}

// ActionCancelled is how an operation ends that the user cancelled. What it
// changed until then stays.
const ActionCancelled ActionStatus = "cancelled"

// LeftHalfDone says what klados would leave half done if it ended now, for the question
// before that: the operations that cannot be cancelled. It is "" for nothing.
func LeftHalfDone(ops []Operation) string {
	var labels []string
	for _, op := range ops {
		if op.Whole && op.Status == ActionRunning {
			labels = append(labels, plainLine(op.Label, 100))
		}
	}
	says := "%s is not done. The window closes, and klados gives it %d seconds to finish. Then it is stopped, which can leave it half done."
	switch len(labels) {
	case 0:
		return ""
	case 1:
	default:
		says = "%s are not done. The window closes, and klados gives them %d seconds to finish. Then they are stopped, which can leave them half done."
	}
	return fmt.Sprintf(says, some(labels), helmEnds/time.Second)
}

// maxEndedOperations are kept, until klados ends.
const maxEndedOperations = 20

type operations struct {
	engine *plugin.Operations

	mu   sync.Mutex
	list []*operation // the oldest first
}

type operation struct {
	Operation
	// invocation began it, a click on subject.
	invocation, subject string
	// Of klados' own: cancel has it stop, and ended is for its result.
	cancel func()
	ended  func(ActionResult)
	// log is what it printed.
	log string
}

// Operations are those that run and the last that ended, the newest first. The
// event plugin:operations, without payload, says that they changed.
func (s *PluginService) Operations() []Operation {
	s.operations.mu.Lock()
	defer s.operations.mu.Unlock()
	out := make([]Operation, 0, len(s.operations.list))
	for _, op := range slices.Backward(s.operations.list) {
		out = append(out, op.Operation)
	}
	return out
}

// CancelOperation has an operation stop when the step in progress is done. Its
// plugin is told, and may undo what is half done. An error says that no such
// operation is known; of one that ended it says nothing.
func (s *PluginService) CancelOperation(id string) error {
	known, whole, cancel := false, false, func() { s.operations.engine.Cancel(id) }
	s.changeOperation(id, func(op *operation) {
		if known, whole = true, op.Whole; op.cancel != nil {
			cancel = op.cancel
		}
		op.Cancelling = op.Status == ActionRunning && !whole
	})
	if !known {
		return errors.New("this operation is not known any more")
	}
	if whole {
		return errors.New("this cannot be cancelled: it would leave things half changed")
	}
	cancel()
	return nil
}

func (s *PluginService) changeOperation(id string, change func(op *operation)) {
	s.operations.mu.Lock()
	if i := slices.IndexFunc(s.operations.list, func(op *operation) bool { return op.ID == id }); i >= 0 {
		change(s.operations.list[i])
	}
	s.operations.mu.Unlock()
	s.appService.Emit("plugin:operations", nil)
}

// operates tells whether the action with subject runs as an operation.
func (s *PluginService) operates(subject string) bool {
	s.operations.mu.Lock()
	defer s.operations.mu.Unlock()
	return slices.ContainsFunc(s.operations.list, func(op *operation) bool { return op.subject == subject && op.Status == ActionRunning })
}

// answered is called for the answer to a click: what it has not sent by now it
// never does, unless it goes on as an operation, whose id this returns.
func (s *PluginService) answered(inv *invocation, writes *plugin.Writes) (operation string) {
	s.operations.mu.Lock()
	defer s.operations.mu.Unlock()
	writes.Close()
	for _, op := range s.operations.list {
		if op.invocation == inv.id && op.subject == inv.subject {
			return op.ID
		}
	}
	return ""
}

var (
	errAnsweredAlready = errors.New("the click was answered before the plugin said that it goes on")
	// errWasRefused ends an operation of which a change was refused. The user is told
	// of that, and not of this.
	errWasRefused   = errors.New("a change was refused")
	errDisconnected = errors.New("the cluster was disconnected")
	errUnloaded     = errors.New("its plugin was stopped or loaded anew")
)

// goOn runs a command that answered that it is not done as an operation.
func (s *PluginService) goOn(c *actionCall, call plugin.ActionCall, first plugin.ActionAnswer) error {
	ctx, stop := context.WithCancelCause(s.ctx)
	if !c.mutates {
		ctx = cluster.ReadsOnly(ctx)
	}
	usable, release := func() error { return nil }, func() bool { return true }
	if conn, err := s.appService.ClusterManager().GetConnection(c.Context); err != nil {
		stop(errDisconnected)
	} else {
		usable, release = conn.Usable, context.AfterFunc(conn.Context(), func() { stop(errDisconnected) })
	}
	op := &operation{
		Operation: Operation{
			ID: rand.Text(), Plugin: c.plugin, Title: pluginLabel(c.manifest), Label: orWords(plainLine(c.act.Label, 100), c.act.ID),
			Context: c.Context, Cluster: s.clusterName(c.Context), Target: c.act.Target, Status: ActionRunning, Started: time.Now(),
		},
		invocation: c.Invocation, subject: c.subject,
	}
	began := *c.checkedAction
	run := plugin.OperationRun{
		ID: op.ID, Runner: c.runtime, Call: call, First: first,
		Check: func() (string, error) {
			if ok, reason := c.runtime.State(); !ok {
				if reason == "" {
					return "", errUnloaded
				}
				return "", errors.New("its plugin was stopped: " + plainLine(reason, 200))
			}
			if began.mutates {
				if err := s.appService.CheckWritable(c.Context, began.effect.what); err != nil {
					return "", err
				}
				if len(fatesOf(began.writes.List()).refused) > 0 {
					return "", errWasRefused
				}
			}
			if err := usable(); err != nil {
				return plainLine(err.Error(), 300), nil
			}
			return "", nil
		},
		Changed: func(p plugin.OperationProgress) {
			s.invalidateFunctions(c.plugin, p.Refresh)
			did := sentenceOf(summary(fatesOf(began.writes.List()).done, didWords))
			s.changeOperation(op.ID, func(op *operation) {
				op.Steps, op.Fraction, op.Message, op.Waits, op.Did = p.Steps, p.Fraction, plainLine(p.Message, 300), p.Waits, did
			})
		},
		Ended: func(ans plugin.ActionAnswer, err error) {
			release()
			stop(nil)
			s.invalidateFunctions(c.plugin, ans.Refresh)
			s.operationEnded(op.ID, c.request, &began, ans, err)
		},
	}

	s.operations.mu.Lock()
	writes, ok := call.Writes.Continue()
	if ok {
		run.Call.Writes, began.writes = writes, writes
		s.operations.list = append(s.operations.list, op)
	}
	s.operations.mu.Unlock()
	if !ok {
		release()
		stop(errAnsweredAlready)
		plugin.CleanUp(ctx, run)
		return errAnsweredAlready
	}
	s.operations.engine.Start(ctx, run)
	return nil
}

func (s *PluginService) invalidateFunctions(name string, functions []string) {
	for _, fn := range functions {
		_ = s.functions.Invalidate(name, fn, nil)
	}
}

// operationEnded tells what an operation came to, by what klados saw of it.
func (s *PluginService) operationEnded(id string, req *ActionRequest, c *checkedAction, ans plugin.ActionAnswer, ended error) {
	s.endOperation(id, req, c, s.operationResult(c, ans, ended))
}

func (s *PluginService) forgetOperation(id string) {
	s.operations.mu.Lock()
	defer s.operations.mu.Unlock()
	s.operations.list = slices.DeleteFunc(s.operations.list, func(op *operation) bool { return op.ID == id })
}

func (s *PluginService) endOperation(id string, req *ActionRequest, c *checkedAction, res ActionResult) {
	var op Operation
	s.changeOperation(id, func(o *operation) {
		if o.Status != ActionRunning {
			return
		}
		o.Status, o.Refusal, o.Result, o.Ended = res.Status, res.Refusal, sentenceOf(orWords(res.Message, res.Success.Toast)), time.Now()
		o.Waits, o.Cancelling = "", false
		op = o.Operation
		over := -maxEndedOperations
		for _, x := range s.operations.list {
			if x.Status != ActionRunning {
				over++
			}
		}
		s.operations.list = slices.DeleteFunc(s.operations.list, func(x *operation) bool {
			if x.Status == ActionRunning || over <= 0 {
				return false
			}
			over--
			return true
		})
	})
	if op.ID == "" {
		return // it had ended
	}
	res.Operation = id
	s.logAction(s.ctx, false, req, c, res, op.Started)
}

func (s *PluginService) operationResult(c *checkedAction, ans plugin.ActionAnswer, ended error) ActionResult {
	fates := fatesOf(c.writes.Close())
	if errors.Is(ended, errWasRefused) {
		ended = nil
	}
	if ro, ok := errors.AsType[*ReadOnlyError](ended); ok {
		if len(fates.done)+len(fates.lost) == 0 {
			return failure(ro)
		}
		ended = fmt.Errorf("cluster %q is read-only now", ro.Cluster)
	}
	out, err := commandOutcome(fates, c.mutates, ans, ended)
	if err == nil {
		return s.succeeded(s.ctx, c, out)
	}
	res := failure(err)
	if ended == nil {
		return res
	}
	if errors.Is(ended, plugin.ErrOperationCancelled) && res.Status != ActionUncertain {
		res.Status = ActionCancelled
	}
	if len(fates.refused) > 0 {
		res.Message += ". This was refused: " + some(fates.refused)
	}
	if says := plainLine(ans.Message, 300); says != "" {
		res.Message += ". The plugin says: " + says
	}
	return res
}

// sentenceOf is s with a capital letter.
func sentenceOf(s string) string {
	if s == "" {
		return s
	}
	first, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[n:]
}
