package plugin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
)

// Calls into a guest that somebody waits for the answer of: an action
// (plugin_action) and a data function (plugin_data, datafn.go). See
// docs/PLUGIN_UI.md, 6.1 and 6.2.

// maxActionData bounds an action's data, as JSON.
const maxActionData = 64 << 10

// Target is the object that an action or a data function is about.
type Target struct {
	GVR             string `json:"gvr"`
	Namespace       string `json:"namespace,omitzero"`
	Name            string `json:"name"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion,omitzero"`
}

// is tells whether a call of the guest names the object, in whatever version of
// its kind.
func (t *Target) is(gvr, namespace, name string) bool {
	if t == nil || t.Name != name || t.Namespace != namespace {
		return false
	}
	a, errA := resource.ParseGVR(t.GVR)
	b, errB := resource.ParseGVR(gvr)
	return errA == nil && errB == nil && a.GroupResource() == b.GroupResource()
}

// ActionCall is one run of a plugin's command by RunAction.
type ActionCall struct {
	ID, Invocation string
	// Context is the id of the cluster. The command changes no other, and none
	// at all unless it Mutates.
	Context string
	Mutates bool
	// Target is the object it was shown for: a write to that object changes only
	// the one with its UID.
	Target      *Target
	Args, Input map[string]any
	// Settings is the plugin's settings, as JSON.
	Settings string
	// Writes notes what the guest changes while it runs.
	Writes *Writes
	// Operation is set for a step after the first.
	Operation *OperationStep
}

// OperationStep is a call that goes on with what a command began.
type OperationStep struct {
	// ID is what the guest calls it.
	ID string `json:"id"`
	// Step counts the calls before this one.
	Step int `json:"step"`
	// Cancel: it is over, and this is the last call.
	Cancel bool `json:"cancel"`
}

// ActionAnswer is what the guest says of it. Writes says what it did.
type ActionAnswer struct {
	// Sent: the command has nothing to tell about how it went.
	Sent bool
	// Failed: the plugin says that it did not work.
	Failed      bool
	Message     string
	FieldErrors map[string]string
	Data        map[string]any
	// Refresh names data functions whose results are out of date.
	Refresh []string
	// Operation is set when the command is to be called again.
	Operation *OperationAnswer
}

// OperationAnswer is how an operation goes. Message has what the plugin says of it.
type OperationAnswer struct {
	ID string
	// Fraction is how much is done, nil when the plugin does not know.
	Fraction *float64
	// Next is how long the next step can wait.
	Next time.Duration
}

// Writes are the calls of a guest that change a cluster, as they come.
type Writes struct {
	mu     sync.Mutex
	list   []HostWrite
	closed bool
}

// maxWrites is how many writes one action may try.
const maxWrites = 1000

var (
	errTooManyWrites = fmt.Errorf("one command makes at most %d changes", maxWrites)
	errAnswered      = errors.New("the command was answered already")
)

// HostWrite is a call of the guest that changes a cluster, or would.
type HostWrite struct {
	// Method is the host API's: k8s.patch.
	Method, Context, GVR, Namespace, Name string
	// Refused by klados: it was not sent. Err says why.
	Refused bool
	// Sent: it was let out to the cluster (LetOut).
	Sent bool
	// Ended: Err says how it went.
	Ended bool
	Err   error
}

// add notes what, and returns its place in the list.
func (w *Writes) add(what HostWrite) (i int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch i = len(w.list); {
	case w.closed:
		return i, errAnswered
	case i > maxWrites:
		return i, errTooManyWrites
	case i == maxWrites:
		what.Refused, what.Ended, what.Err, err = true, true, errTooManyWrites, errTooManyWrites
	}
	w.list = append(w.list, what)
	return i, err
}

func (w *Writes) letOut(i int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errAnswered
	}
	w.list[i].Sent = true
	return nil
}

func (w *Writes) end(i int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.list[i].Ended, w.list[i].Err = true, err
}

// Close is called for the answer to the command, and returns what that is about:
// what was not let out by now never is, however long it waits for its cluster.
func (w *Writes) Close() []HostWrite {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	return slices.Clone(w.list)
}

// Continue ends the command as Close does, and goes on with an operation, whose
// writes have those of the command before them. False when it was closed already.
func (w *Writes) Continue() (*Writes, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, false
	}
	w.closed = true
	return &Writes{list: slices.Clone(w.list)}, true
}

type letOutKey struct{}

// LetOut is asked right before a write of a guest goes out. An error says that
// it must not.
func LetOut(ctx context.Context) error {
	if out, ok := ctx.Value(letOutKey{}).(func() error); ok {
		return out()
	}
	return nil
}

// List is what was noted by now.
func (w *Writes) List() []HostWrite {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.list)
}

// waited is the call in progress when somebody waits for its answer.
type waited struct {
	// ctx is the caller's: its values go to the calls that the guest makes, and
	// its end ends them, though not the guest.
	ctx context.Context
	// margin is what the guest is left with when a call of its gets no answer in
	// time: it can say so, instead of being stopped.
	margin time.Duration
	target *Target
	writes *Writes
	// data: a data function runs.
	data bool
	// clicked: it is what the user clicked on, not a later step of it.
	clicked bool
}

// enterWaited starts a call for w on the cluster contextRef.
func (h *hostAPI) enterWaited(contextRef, readOnly string, w *waited) (leave func()) {
	h.scope, h.bound, h.waited = contextRef, writeBinding{command: contextRef, readOnly: readOnly, asked: w.clicked}, w
	return func() { h.scope, h.bound, h.waited = "", writeBinding{}, nil }
}

// callContext is the context of a call that the guest makes. guest ends when the
// guest is stopped. The cluster's gate refuses the writes of one that only reads
// too.
func (h *hostAPI) callContext(guest context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := h.waitedContext(guest)
	if h.bound.readOnly != "" {
		ctx = cluster.ReadsOnly(ctx)
	}
	return ctx, cancel
}

func (h *hostAPI) waitedContext(guest context.Context) (context.Context, context.CancelFunc) {
	w := h.waited
	if w == nil {
		return guest, func() {}
	}
	ctx, cancel := context.WithCancel(w.ctx)
	if at, ok := guest.Deadline(); ok {
		cancel()
		ctx, cancel = context.WithDeadline(w.ctx, at.Add(-w.margin))
	}
	stop := context.AfterFunc(guest, cancel)
	return ctx, func() { stop(); cancel() }
}

// HasAction tells whether the guest exports plugin_action.
func (r *WasmRuntime) HasAction() bool { return r.action != nil }

// Action runs a command and returns what the guest answered. NotRun(err) says
// that it did not begin, and will not. Any other error that it began and gave no
// answer. When ctx ends while it runs, so do the calls that the guest makes, and
// the guest is waited for.
func (r *WasmRuntime) Action(ctx context.Context, c ActionCall) (ActionAnswer, error) {
	if r.action == nil {
		return ActionAnswer{}, notRun{fmt.Errorf("plugin %s does not export plugin_action", r.name)}
	}
	req := map[string]any{
		"id": c.ID, "invocationId": c.Invocation, "context": c.Context, "contextName": r.hapi.contextName(c.Context),
		"target": c.Target, "args": orEmpty(c.Args), "input": orEmpty(c.Input), "settings": settingsJSON(c.Settings),
	}
	if c.Operation != nil {
		req["operation"] = c.Operation
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return ActionAnswer{}, notRun{err}
	}
	readOnly := commandReads
	if c.Mutates {
		readOnly = ""
	}
	waiting, cancel := context.WithTimeout(ctx, r.limits.CommandTimeout)
	defer cancel()
	var answer ActionAnswer
	err = r.await(waiting, func() error {
		defer r.hapi.enterWaited(c.Context, readOnly, &waited{ctx: ctx, margin: r.limits.CommandTimeout / 4, target: c.Target, writes: c.Writes, clicked: c.Operation == nil})()
		out, err := r.invoke(r.limits.CommandTimeout, "plugin_action", r.action, payload, true)
		if err != nil {
			return err
		}
		if answer, err = parseAnswer(out); err != nil {
			return r.soft(err)
		}
		return nil
	}, true)
	return answer, err
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func settingsJSON(s string) json.RawMessage {
	if !json.Valid([]byte(s)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(s)
}

func parseAnswer(out []byte) (ActionAnswer, error) {
	var a struct {
		Status      string            `json:"status"`
		Message     string            `json:"message"`
		FieldErrors map[string]string `json:"fieldErrors"`
		Data        json.RawMessage   `json:"data"`
		Refresh     []string          `json:"refresh"`
		Operation   struct {
			ID       string   `json:"id"`
			Message  string   `json:"message"`
			Fraction *float64 `json:"fraction"`
			Next     string   `json:"next"`
		} `json:"operation"`
	}
	if err := json.Unmarshal(out, &a); err != nil {
		return ActionAnswer{}, errors.New("plugin_action answered with no valid JSON")
	}
	ans := ActionAnswer{Message: a.Message, FieldErrors: a.FieldErrors, Refresh: a.Refresh}
	switch a.Status {
	case "ok":
	case "sent":
		ans.Sent = true
	case "error":
		ans.Failed = true
	case "running":
		op := &OperationAnswer{ID: a.Operation.ID, Fraction: a.Operation.Fraction}
		if op.Fraction != nil {
			*op.Fraction = min(max(*op.Fraction, 0), 1)
		}
		if a.Operation.Next != "" {
			var err error
			if op.Next, err = time.ParseDuration(a.Operation.Next); err != nil {
				return ans, fmt.Errorf("plugin_action answered with the next step in %.40q", a.Operation.Next)
			}
		}
		if len(op.ID) > maxOperationID {
			return ans, fmt.Errorf("plugin_action answered with an operation id of more than %d bytes", maxOperationID)
		}
		return ActionAnswer{Message: cmp.Or(a.Operation.Message, a.Message), Refresh: a.Refresh, Operation: op}, nil
	default:
		return ans, fmt.Errorf("plugin_action answered with the status %.40q", a.Status)
	}
	switch {
	case len(a.Data) == 0 || bytes.Equal(a.Data, []byte("null")):
	case len(a.Data) > maxActionData:
		return ans, fmt.Errorf("the data of plugin_action: %w (%d > %d bytes)", ErrTooLarge, len(a.Data), maxActionData)
	default:
		v, err := decodeOutput(a.Data)
		m, ok := v.(map[string]any)
		if err != nil || !ok {
			return ans, errors.New("the data of plugin_action is not an object")
		}
		ans.Data = m
	}
	return ans, nil
}

// PatchRequest is a k8s.patch. It is sent only as far as a template's patch
// would be (docs/PLUGIN_UI.md, 4.10.6).
type PatchRequest struct {
	GVR, Namespace, Name string
	// UID is that of the object to change, "" for the one that has the name.
	UID string
	// Type is merge or json, Subresource "", status or scale.
	Type, Subresource string
	Body              any
	// Allows is what the plugin declared.
	Allows func(gvr, verb string) bool
}

// held is the UID that a write to the object must find, "" for any.
func (h *hostAPI) held(context, gvr, namespace, name string) string {
	if w := h.waited; w != nil && context == h.scope && w.target.is(gvr, namespace, name) {
		return w.target.UID
	}
	return ""
}
