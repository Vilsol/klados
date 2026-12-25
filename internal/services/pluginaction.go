package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/Vilsol/slox"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/validation/path"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// RunAction is the one way in which what a plugin's template offers happens
// (docs/PLUGIN_UI.md, 4.10 and 7.6), for the RPC and for a frontend in the
// same process alike. The request only says which action of which state of a
// panel the user chose; what it does is evaluated here, again, and must be
// what the user was shown.

// ActionPanels is what RunAction needs of the panel manager (T11).
type ActionPanels interface {
	// Shown is the panel state a revision names; false when it is not known,
	// or not any more. A panel must remember the states its windows may still
	// show: the newest, and those of the last 30 seconds.
	Shown(revision uint64) (ShownPanel, bool)
}

// ShownPanel is one state of a panel. RunAction keeps it while the user is
// asked to confirm.
type ShownPanel struct {
	// Request is what the panel was opened with.
	Request realtime.PanelRequest
	// TargetUID is the object that state is about, "" for none.
	TargetUID string
	// Template drew it. A plugin loaded anew has others.
	Template *ui.Template
	// Then are the inputs that state was evaluated with.
	Then *ui.Bindings
	// Texts are the long texts of that state, whole (ui.Result).
	Texts map[string]string
	// Secrets are the values of Secrets that the state offers to reveal.
	Secrets []ui.SecretKey
	Live    LivePanel
}

// LivePanel is the panel as it goes on. Its methods may be called at any
// time, also when the panel is closed. Bindings it gives never change.
type LivePanel interface {
	// Now gives the newest inputs; false once no window has the panel open.
	Now() (*ui.Bindings, bool)
	// Row reads the object, and this plugin's output for it, of a row of the
	// view table with that key, as the view has it now, with the version of its
	// Record; false for an object that is not a row of that table.
	Row(ctx context.Context, table string, row ActionRow) (ui.Row, bool, error)
	// Refresh runs the data sources again, all when none is named.
	Refresh(sources []string)
}

// ActionRow names a row of a view table, and by the version the view's window
// had for it (Row.version), what the user saw of it. A row selected for a bulk
// action may have none. One of a table of rows is named by its Key alone, and only
// for a bulk action.
type ActionRow struct {
	Namespace, Name, UID string
	Version              uint64
	Key                  string
}

// ActionRequest is a click.
type ActionRequest struct {
	// Invocation is the client's id for this click, the same in a retry and
	// in the confirmation: 16 to 64 letters, digits, - and _.
	Invocation string
	// Plugin, Slot, Template and Context say which panel it was, Revision and
	// TargetUID which state of it.
	Plugin, Slot, Template, Context string
	Revision                        uint64
	TargetUID                       string
	// Action is the action's key (k) in the model.
	Action string
	Row    *ActionRow
	// Rows are those that a bulk action is for, at most maxBulkRows.
	Rows []ActionRow
	// After is the invocation of which Success.Next named Action: the user agreed
	// to both at once.
	After string
	// Input is a JSON object with the form's values; nil leaves those the
	// panel has.
	Input []byte
	// Confirms is the ID of the question the user agreed to, "" for a click;
	// Typed is what they typed to do so.
	Confirms, Typed string
	// Undoes is the invocation to revert, when its answer had an Undo. What the
	// request says besides the invocation, the confirmation and the client is
	// not used then.
	Undoes string
	// Client says who asks, for the log.
	Client string
}

// named is the request without what it does not use.
func (r ActionRequest) named() ActionRequest {
	if r.Undoes == "" {
		return r
	}
	return ActionRequest{Invocation: r.Invocation, Undoes: r.Undoes, Confirms: r.Confirms, Typed: r.Typed, Client: r.Client}
}

type ActionStatus string

const (
	ActionDone ActionStatus = "ok"
	// ActionSent: a command was started; how it ends is not known.
	ActionSent ActionStatus = "sent"
	// ActionConfirm: nothing happened yet. Ask the user what Confirmation
	// says, then send the request again with its ID as Confirms.
	ActionConfirm ActionStatus = "confirm"
	// ActionRefused: nothing happened.
	ActionRefused ActionStatus = "refused"
	// ActionFailed: the cluster or the plugin refused it.
	ActionFailed ActionStatus = "error"
	// ActionUncertain: the answer was lost; it may still take effect.
	ActionUncertain ActionStatus = "uncertain"
	// ActionRunning: it goes on as an Operation, which tells how it ends.
	ActionRunning ActionStatus = "running"
)

type RefusalCode string

const (
	RefusedInvalid     RefusalCode = "invalid"
	RefusedPlugin      RefusalCode = "plugin"      // not installed, disabled, not running
	RefusedReloaded    RefusalCode = "reloaded"    // the plugin was loaded anew
	RefusedTemplate    RefusalCode = "template"    // the plugin has no such template
	RefusedRevision    RefusalCode = "revision"    // the state shown is not known any more
	RefusedNoAction    RefusalCode = "gone"        // the action is not offered any more
	RefusedAmbiguous   RefusalCode = "ambiguous"   // two actions of one key
	RefusedContext     RefusalCode = "context"     // no such cluster context
	RefusedUnavailable RefusalCode = "unavailable" // not connected, unreachable
	RefusedReadOnly    RefusalCode = "readOnly"
	RefusedPermission  RefusalCode = "permission" // the plugin did not declare the verb
	RefusedObject      RefusalCode = "object"     // another object, or none, has its name now
	RefusedDisabled    RefusalCode = "disabled"
	RefusedChanged     RefusalCode = "changed" // it would do something else now
	RefusedTyped       RefusalCode = "typed"   // what was typed to confirm does not match
	RefusedUnsupported RefusalCode = "unsupported"
	RefusedBusy        RefusalCode = "busy"
	RefusedEvaluation  RefusalCode = "evaluation" // the template failed, or took too long
	RefusedInput       RefusalCode = "input"      // the form is not in order (FieldErrors)
)

// ActionRefusal is why nothing happened.
type ActionRefusal struct {
	Code    RefusalCode
	Message string
	// Fields: see ActionResult.FieldErrors.
	Fields map[string]string
}

func (e *ActionRefusal) Error() string { return e.Message }

func refusal(code RefusalCode, format string, args ...any) error {
	return &ActionRefusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

func refused(code RefusalCode, message string) *ActionResult {
	return &ActionResult{Status: ActionRefused, Refusal: code, Message: message}
}

// ActionResult is what became of a click.
type ActionResult struct {
	Status  ActionStatus
	Refusal RefusalCode
	// Message explains anything but success.
	Message string
	// FieldErrors say what is wrong with the form that was submitted, by the id
	// of the input: klados' checks with RefusedInput, else the plugin's own.
	FieldErrors map[string]string
	// Confirmation is set with ActionConfirm.
	Confirmation *ActionConfirmation
	// Perform is what the frontend must do now.
	Perform *ui.Perform
	// Success says what follows; Toast is always set when there is
	// something to tell.
	Success ui.Success
	// Undo is set while what was done can be reverted.
	Undo *ActionUndo
	// Preview is PreviewAction's answer.
	Preview *ActionPreview
	// Operation is the ID of the Operation it goes on as, or was.
	Operation string
}

// ActionConfirmation is the question the user must agree to. Everything but
// PluginTexts is the host's word, and a renderer must draw it: Effect by its
// Text, TargetUID only where it helps.
type ActionConfirmation struct {
	// ID names this question; the request that confirms it brings it back.
	ID      string  `json:"id"`
	Plugin  string  `json:"plugin"`
	Cluster string  `json:"cluster"`
	Target  *ui.Ref `json:"target,omitzero"`
	// TargetUID is empty for an object that does not exist yet, and for an
	// action that does not change its target.
	TargetUID string        `json:"targetUid,omitzero"`
	Effect    ConfirmEffect `json:"effect"`
	Danger    bool          `json:"danger,omitzero"`
	// Preview: PreviewAction tells what would change. "show" when the template
	// wants the user to see it, else "offer"; "" when there is none.
	Preview string `json:"preview,omitzero"`
	// Then is what follows, in this order, each once the one before was done.
	Then []ConfirmStep `json:"then,omitzero"`
	// Objects are those that a bulk action changes, all of them, when Target is not
	// the only one; LeftOut are the selected rows that it does nothing to.
	Objects []string       `json:"objects,omitzero"`
	LeftOut []ConfirmLeave `json:"leftOut,omitzero"`
	// PluginTexts are the template's: they may say anything, and are to be
	// drawn as the plugin's.
	PluginTexts PluginTexts `json:"pluginTexts"`
}

// ConfirmStep is an action that follows another.
type ConfirmStep struct {
	Target    *ui.Ref       `json:"target,omitzero"`
	TargetUID string        `json:"targetUid,omitzero"`
	Effect    ConfirmEffect `json:"effect"`
}

// ConfirmLeave is a row that a bulk action leaves out. Why may quote the plugin.
type ConfirmLeave struct {
	Row string `json:"row"`
	Why string `json:"why"`
}

// ConfirmEffect is what happens when the user agrees. Text says all of it, for
// a renderer that does not know a field.
type ConfirmEffect struct {
	// Kind is the action's: patch, apply, delete, command, ...
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Count is how many objects it changes, 0 when klados cannot know.
	Count int `json:"count,omitzero"`
	// Creates: an apply whose object does not exist yet.
	Creates bool `json:"creates,omitzero"`
	// Mode is an apply's (create, serverSide), or a patch's type (merge, json).
	Mode        string `json:"mode,omitzero"`
	Subresource string `json:"subresource,omitzero"`
	// Propagation is a delete's: background, foreground, orphan.
	Propagation string `json:"propagation,omitzero"`
	Command     string `json:"command,omitzero"`
}

type PluginTexts struct {
	Label        string `json:"label"`
	Title        string `json:"title"`
	Body         string `json:"body,omitzero"`
	ConfirmLabel string `json:"confirmLabel,omitzero"`
	// TypeToConfirm must be typed, when set.
	TypeToConfirm string `json:"typeToConfirm,omitzero"`
}

// actionOffer is what the user was asked to confirm: an action evaluated at
// a moment, which stays the moment it is evaluated at.
type actionOffer struct {
	id    string
	at    time.Time
	shown ShownPanel
	token string
	typed string
	// undo: the question is about undoing this.
	undo *patchUndo
	// held is what a preview showed, once there was one.
	held      []heldValue
	previewed bool
	// next is the action that follows, which the user agreed to with this one, or
	// would have been asked about with it. did says then what came before, and key
	// which action it is.
	next     *actionOffer
	key, did string
	// unasked: nobody was asked; it says only when and over what to evaluate.
	unasked bool
	// rows are the tokens of a bulk action's rows, "" for one that is left out.
	rows []string
}

// checkedAction is an action that passed the checks.
type checkedAction struct {
	// at is the time it is evaluated at.
	at      time.Time
	act     *ui.ResolvedAction
	effect  actionEffect
	mutates bool
	plugin  string
	shown   ShownPanel
	// runtime is the module of the load the template came with; nil without.
	runtime  *plugin.WasmRuntime
	manifest *types.ManifestV1Json
	// allowed: the plugin's manifest declares the verb on the kind.
	allowed func(gvr, verb string) bool
	// opens: klados' own templates may open that panel of the app.
	opens func(panel string) bool
	// current is the target of an action that changes the cluster, read just
	// now, with targetUID and targetVersion; empty when creates. It holds what
	// a template may not see.
	current                  map[string]any
	targetUID, targetVersion string
	// creates: an apply whose object does not exist.
	creates bool
	// foreign: the target is not what the view, or the row, is about.
	foreign bool
	// exact: a preview showed the object as it is, so the write is held to its
	// version.
	exact bool
	// asked: the model said that it asks first.
	asked bool
	// undoOf: it reverts this.
	undoOf *patchUndo
	// submitted has the strings of the form.
	submitted []string
	// writes are what a command changes while it runs.
	writes *plugin.Writes
	// drain is what one would do.
	drain *DrainPlan
	// helmTests are the hooks of a release that its tests run.
	helmTests []string
	// next follows once this was done.
	next *checkedAction
	// bulk is what a bulk action does, and left what it leaves out.
	bulk []*checkedAction
	left []ConfirmLeave
	// tokens are those of its rows.
	tokens []string
}

const (
	maxActionID    = 1024
	maxActionInput = 8 << 20
	resolveTime    = time.Second
)

// SetActionPanels connects RunAction to the panel manager. Without one every
// action is refused.
func (s *PluginService) SetActionPanels(p ActionPanels) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uiPanels = p
}

func (s *PluginService) actionPanels() ActionPanels {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.uiPanels
}

// digest is the request without the confirmation.
func (r *ActionRequest) digest() string {
	c := *r
	c.Confirms, c.Typed, c.Client = "", "", ""
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (r *ActionRequest) subject() string {
	b, _ := json.Marshal([]any{r.Plugin, r.Slot, r.Template, r.Context, r.TargetUID, r.Action, r.Row, r.Rows, r.Undoes})
	return string(b)
}

func (r *ActionRequest) check() error {
	if n := len(r.Invocation); n < 16 || n > 64 || strings.Trim(r.Invocation, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_") != "" {
		return refusal(RefusedInvalid, "the invocation id must be 16 to 64 letters, digits, - and _")
	}
	fields := []string{r.Plugin, r.Slot, r.Template, r.Context, r.TargetUID, r.Action, r.Confirms, r.Typed, r.Undoes, r.After}
	rows := r.Rows
	if r.Row != nil {
		rows = append([]ActionRow{*r.Row}, rows...)
	}
	if len(rows) > maxBulkRows {
		return refusal(RefusedInvalid, "at most %d rows at a time", maxBulkRows)
	}
	seen := map[ActionRow]bool{}
	for _, row := range rows {
		fields = append(fields, row.Namespace, row.Name, row.UID, row.Key)
		if row.Version = 0; seen[row] {
			return refusal(RefusedInvalid, "the request names a row twice")
		}
		seen[row] = true
	}
	for _, f := range fields {
		if len(f) > maxActionID {
			return refusal(RefusedInvalid, "the request names something longer than %d bytes", maxActionID)
		}
	}
	switch {
	case r.Undoes != "":
		return nil
	case r.Plugin == "" || r.Slot == "" || r.Template == "" || r.Context == "" && r.Slot != settingsSlot || r.Revision == 0 || r.Action == "":
		return refusal(RefusedInvalid, "the request must name the plugin, slot, template, context, revision and action")
	case r.Row != nil && (len(r.Rows) > 0 || r.Row.Key != "" || r.Row.Version == 0 || !r.Row.names()):
		return refusal(RefusedInvalid, "the row must have its object's name and uid, and its version")
	case slices.ContainsFunc(r.Rows, func(row ActionRow) bool {
		return row != ActionRow{Key: row.Key} && (row.Key != "" || !row.names()) || row == ActionRow{}
	}):
		return refusal(RefusedInvalid, "each row must have its key, or its object's name and uid")
	case r.After != "" && (len(r.Rows) > 0 || r.Confirms != ""):
		return refusal(RefusedInvalid, "what follows an action is about the same, and was asked for with it")
	case len(r.Input) > maxActionInput:
		return refusal(RefusedInvalid, "the form's values are larger than %d MiB", maxActionInput>>20)
	}
	return nil
}

// names tells whether it names an object that can exist.
func (r *ActionRow) names() bool {
	return r.Name != "" && r.UID != "" && len(path.IsValidPathSegmentName(r.Name)) == 0 && len(path.IsValidPathSegmentName(r.Namespace)) == 0
}

// input is the form's values as an evaluation reads them: numbers that are
// whole are integers, as in objects.
func (r *ActionRequest) input() (map[string]any, error) {
	if len(r.Input) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(r.Input))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil || dec.More() {
		return nil, refusal(RefusedInvalid, "the form's values are not a JSON object")
	}
	return plainNumbers(m).(map[string]any), nil
}

func plainNumbers(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = plainNumbers(x)
		}
	case []any:
		for i, x := range t {
			t[i] = plainNumbers(x)
		}
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	}
	return v
}

// RunAction does what the user chose, or says why not. It never returns an
// error: whatever happened is in the result.
func (s *PluginService) RunAction(ctx context.Context, req ActionRequest) ActionResult {
	began := time.Now()
	req = req.named()
	if err := req.check(); err != nil {
		// What it names is not worth a line of the log.
		slox.Info(ctx, "plugin action refused: malformed request", "client", req.Client)
		return failure(err)
	}
	inv, answer := s.actions.begin(ctx, &req)
	if answer != nil {
		// The answers that began with an action have a line already.
		if answer.Refusal == RefusedBusy || answer.Refusal == RefusedInvalid {
			s.logAction(ctx, false, &req, nil, *answer, began)
		}
		return *answer
	}
	// Whatever stops it from here on, a panic included, the id must not stay
	// claimed, after a start it must not run again, and the log must tell.
	res := ActionResult{Status: ActionUncertain, Message: "the action was interrupted; it may still take effect"}
	var c *checkedAction
	var offer *actionOffer
	defer func() {
		s.actions.end(inv, res, offer)
		s.logAction(ctx, false, &req, c, res, began)
	}()

	before := "" // what was done by the action that this one follows
	if req.After != "" {
		if inv.offer = s.actions.follows(&req); inv.offer == nil {
			res = *refused(RefusedRevision, "klados does not know any more what this was to follow; nothing was done")
			return res
		}
		before = inv.offer.did
	}
	c, err := s.check(ctx, &req, inv.offer)
	if err != nil {
		res = checkFailure(err)
	} else {
		res, offer = s.runAction(ctx, &req, inv, c)
	}
	if before != "" {
		res = afterwards(before, res)
	}
	return res
}

func (s *PluginService) check(ctx context.Context, req *ActionRequest, asked *actionOffer) (*checkedAction, error) {
	switch {
	case req.Undoes != "":
		return s.checkUndo(ctx, req, asked)
	case len(req.Rows) > 0:
		return s.checkBulk(ctx, req, asked)
	}
	c, err := s.checkAction(ctx, req, asked, nil)
	if err == nil {
		err = s.checkNext(ctx, req, c, asked == nil)
	}
	return c, err
}

// checkFailure is the result of a check's error: there were nothing but reads
// so far.
func checkFailure(err error) ActionResult {
	res := failure(err)
	if res.Status != ActionRefused {
		res = *refused(RefusedUnavailable, res.Message)
	}
	return res
}

// runAction asks the user, if it must, or does it.
func (s *PluginService) runAction(ctx context.Context, req *ActionRequest, inv *invocation, c *checkedAction) (ActionResult, *actionOffer) {
	// Whoever confirms gets no more than what they were asked: without that
	// question, even what needs none is asked.
	// The plugin's code may change more than its template says. klados' own does not,
	// and its templates ask (package builtin's tests).
	runsCode := c.mutates && c.act.Kind == "command" && c.plugin != ui.App
	needs := runsCode || req.Confirms != ""
	for step := c; step != nil; step = step.next {
		needs = needs || step.act.Confirm != nil || step.asked || step.foreign
	}
	switch {
	case needs && inv.offer == nil:
		conf := s.confirmation(req, c)
		offer := c.offer()
		offer.id, offer.typed = conf.ID, conf.PluginTexts.TypeToConfirm
		return ActionResult{Status: ActionConfirm, Confirmation: conf}, offer
	case inv.offer != nil && !inv.offer.holds(c):
		return *refused(RefusedChanged, "what the action does changed since you were asked; nothing was done"), nil
	case inv.offer != nil && inv.offer.typed != req.Typed:
		// The question stands.
		res := inv.result
		res.Status, res.Refusal, res.Message = ActionRefused, RefusedTyped, "what you typed does not match"
		return res, inv.offer
	case inv.offer != nil:
		for step, was := c, inv.offer; step != nil && was != nil; step, was = step.next, was.next {
			if !stillHolds(was.held, step.current) {
				return *refused(RefusedChanged, called(step.act.Target.Name)+" is not as the preview showed it any more; nothing was done"), nil
			}
		}
	}

	c.exact = inv.offer != nil && inv.offer.previewed
	if c.effect.acts {
		switch subject := req.subject(); {
		case s.operates(subject):
			return *refused(RefusedBusy, "this action still runs"), nil
		case !s.actions.start(inv, subject):
			return *refused(RefusedBusy, "this action was just started"), nil
		}
	}
	c.writes = &plugin.Writes{}
	r := cluster.Request{Context: req.Context}
	if c.mutates {
		r.Write = c.effect.what
	} else {
		r.Local, ctx = true, cluster.ReadsOnly(ctx)
	}
	// Set by the first of the effect's start and the answer: what was answered
	// before it began never begins.
	var begun atomic.Bool
	run := func(ctx context.Context, id string) (ActionOutcome, error) {
		if begun.Swap(true) {
			return ActionOutcome{}, context.Canceled
		}
		return c.effect.run(ctx, s, &actionCall{checkedAction: c, Context: id, Invocation: req.Invocation, request: req, subject: inv.subject})
	}
	var out ActionOutcome
	var err error
	if req.Slot == settingsSlot {
		out, err = run(ctx, "")
	} else {
		out, err = Ask(ctx, s.appService, r, run)
	}
	// The guest may still run.
	if op := s.answered(inv, c.writes); op != "" {
		return ActionResult{Status: ActionRunning, Operation: op}, nil
	}
	switch {
	case err == nil:
		res := s.succeeded(ctx, c, out)
		if inv.undo = c.undo(req, out.Data, s.actions.now()); inv.undo != nil {
			res.Undo = &ActionUndo{Seconds: int(undoTime / time.Second)}
		}
		if c.next != nil && res.Status == ActionDone {
			inv.next = c.goesOn(inv.offer)
			res.Success.Next = inv.next.key
		}
		return res, nil
	case !begun.Swap(true):
		res := failure(err)
		if res.Status != ActionRefused {
			res = *refused(RefusedUnavailable, res.Message)
		}
		return res, nil
	}
	return failure(c.uncertain(err)), nil
}

// uncertain is the error of an effect that began, as an UncertainWriteError if
// it may have happened all the same.
func (c *checkedAction) uncertain(err error) error {
	_, down := cluster.Unavailable(err)
	lost := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || down && !c.effect.oneWrite || c.mutates && lost(err)
	if c.act.Kind == "command" {
		return c.interrupted(err)
	}
	_, known := errors.AsType[*cluster.UncertainWriteError](err)
	_, nothing := errors.AsType[*ActionRefusal](err)
	if !c.effect.acts || !lost || known || nothing {
		return err
	}
	return &cluster.UncertainWriteError{Action: c.effect.what, Err: err}
}

// interrupted is the error of a command: what runCommand made of it, or else, for
// one that was answered before its end, what klados saw of it until then.
func (c *checkedAction) interrupted(err error) error {
	if e, ok := errors.AsType[*commandError](err); ok {
		return e
	}
	if e, ok := errors.AsType[*ActionRefusal](err); ok {
		return e
	}
	if e, ok := errors.AsType[*cluster.UncertainWriteError](err); ok {
		err = e.Err
	}
	_, err = commandOutcome(fatesOf(c.writes.List()), c.mutates, plugin.ActionAnswer{}, err)
	return err
}

// timedOut: the API server, or a proxy before it, gave up waiting.
func timedOut(err error) bool {
	if apierrors.IsTimeout(err) || apierrors.IsServerTimeout(err) {
		return true
	}
	s, ok := errors.AsType[*apierrors.StatusError](err)
	return ok && (s.ErrStatus.Code == http.StatusBadGateway || s.ErrStatus.Code == http.StatusGatewayTimeout)
}

// succeeded says what follows. Of a command that was only started, it claims
// no more than that, whatever the template would have it say.
func (s *PluginService) succeeded(ctx context.Context, c *checkedAction, out ActionOutcome) ActionResult {
	label := strconv.Quote(plainLine(c.act.Label, 100))
	if out.Sent {
		return ActionResult{Status: ActionSent, Success: ui.Success{Toast: orWords(out.Did, label+" was sent") + ". The plugin does not say how it went"}}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), resolveTime)
	defer cancel()
	res := ActionResult{Status: ActionDone, Perform: out.Perform, Success: c.act.Succeeded(ctx, c.result(out.Data))}
	did := out.Did
	if c.effect.verbs != nil {
		did = c.did()
	}
	says := plainLine(orWords(res.Success.Toast, out.Message), 300)
	if len(res.Success.Refresh) > 0 {
		c.shown.Live.Refresh(res.Success.Refresh)
	}
	switch {
	case did != "":
	case c.act.Kind == "copy":
		did = "Copied"
	case c.effect.acts && says == "":
		did = label + " is done"
	}
	if says != "" {
		// It may say anything of what was done.
		says = "The plugin says: " + says
		if did != "" {
			did += ". "
		}
	}
	res.Success.Toast = did + says
	return res
}

// did says what an action changed on the cluster, in the host's words.
func (c *checkedAction) did() string {
	what, back := "Changed", ""
	switch {
	case c.act.Kind == "delete":
		what = "Deleted"
	case c.creates:
		what = "Created"
	case c.undoOf != nil && c.undoOf.restores:
		back = " back"
	}
	return fmt.Sprintf("%s %s (%s)%s", what, called(c.act.Target.Name), c.kind().Resource, back)
}

// result is what the template sees of the answer: of an object no more than
// where it reads one, and nothing when the plugin may not read its kind. What a
// command answers is bounded by plugin.WasmRuntime.Action.
func (c *checkedAction) result(data map[string]any) map[string]any {
	if c.effect.verbs == nil {
		return ui.StripObject("", data)
	}
	if gvr := c.act.Target.GVR; c.allowed(gvr, "get") {
		out, _ := concealed(ui.StripObject(gvr, data), c.secrets()).(map[string]any)
		return out
	}
	return nil
}

func (s *PluginService) confirmation(req *ActionRequest, c *checkedAction) *ActionConfirmation {
	a := c.act
	out := &ActionConfirmation{
		ID: rand.Text(), Plugin: req.Plugin, Cluster: s.clusterName(req.Context), Target: c.target(), TargetUID: c.targetUID,
		Effect: c.effect.asked(c), Danger: a.Intent == "danger" || a.Kind == "delete",
		Preview: c.previews(),
	}
	if lp := s.registry.GetLoadedPlugin(req.Plugin); lp != nil {
		out.Plugin = pluginLabel(lp.Manifest)
	}
	for step := c.next; step != nil; step = step.next {
		out.Then = append(out.Then, ConfirmStep{Target: step.target(), TargetUID: step.targetUID, Effect: step.effect.asked(step)})
		out.Danger = out.Danger || step.act.Kind == "delete" || step.act.Intent == "danger"
	}
	if c.bulk != nil {
		c.askedOfMany(out)
	}
	label := orWords(plainLine(a.Label, 100), a.ID)
	t := PluginTexts{Label: label, Title: label + "?"}
	if q := a.Confirm; q != nil {
		t.Title = orWords(plainLine(q.Title, 300), t.Title)
		t.Body, t.ConfirmLabel, t.TypeToConfirm = plainText(q.Body, 4000), plainLine(q.ConfirmLabel, 100), plainLine(q.TypeToConfirm, 300)
	}
	out.PluginTexts = t
	return out
}

// target is what it acts on, with the kind that the cluster says it is of.
func (c *checkedAction) target() *ui.Ref {
	t := c.act.Target
	if t == nil || t.Kind != "" {
		return t
	}
	of := *t
	if of.Kind, _ = c.current["kind"].(string); of.Kind == "" && c.shown.Then != nil && c.shown.Then.Kinds != nil {
		of.Kind = c.shown.Then.Kinds.Kind(t.GVR)
	}
	return &of
}

// pluginLabel names a plugin: first the name that no two have, for it may call
// itself like another, or like klados.
func pluginLabel(m *types.ManifestV1Json) string {
	if own := plainLine(m.DisplayName, 100); own != "" && own != m.Name {
		return m.Name + " (" + own + ")"
	}
	return m.Name
}

func plainLine(s string, n int) string { return plainText(strings.ReplaceAll(s, "\n", " "), n) }

// plainText is s without what a user cannot see or what turns the text around
// it, cut after n bytes.
func plainText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r != '\n' && hidden(r) {
			return -1
		}
		return r
	}, s)
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "") + "…"
	}
	return strings.TrimSpace(s)
}

func hidden(r rune) bool { return unicode.In(r, unicode.C, unicode.Zl, unicode.Zp) }

// token stands for all that a confirmation is about.
func (c *checkedAction) token() string {
	version := ""
	// An undo is held to the values it writes over (checkUndo), and to a version
	// only in its call.
	if p := c.act.Effect.Patch; p != nil && p.IfUnchanged && c.undoOf == nil {
		version = c.targetVersion
	}
	var loses []DrainPod
	if c.drain != nil {
		loses = c.drain.EmptyDir
	}
	b, _ := json.Marshal([]any{c.act.Does(), c.act.Confirm, c.targetUID, version, c.creates, loses})
	return string(b)
}

// found notes the target as the cluster has it.
func (c *checkedAction) found(obj map[string]any) {
	c.current, c.targetUID, c.targetVersion = obj, meta(obj, "uid"), meta(obj, "resourceVersion")
}

func (s *PluginService) clusterName(id string) string {
	if mgr := s.appService.ClusterManager(); mgr != nil {
		return mgr.DisplayName(id)
	}
	return id
}

// checkAction runs every check, in this order. For the answer to a question
// the action is evaluated at the time it was asked. What it returns with a
// refusal is for the log.
//
//  1. the plugin is installed, enabled and running
//  2. it has the slot and template
//  3. the revision is known, and of this panel, plugin load and object
//  4. the action exists, once, in what was shown and in what is current
//  5. the context is loaded and connected
//  6. the cluster is writable, if the action's effect changes something
//  7. the plugin declared the verb on the kind of the resolved target
//  8. the object is still the one shown, the form that the action submits is in
//     order, and the action is still offered and the same
//
// Confirmation comes after them (runAction).
//
// With shared it is one row of a bulk action, all of which are evaluated together.
func (s *PluginService) checkAction(ctx context.Context, req *ActionRequest, asked *actionOffer, shared *sharedChecks) (*checkedAction, error) {
	// Before the template: a reload replaces both, so a template that is still
	// current then has this module, or a closed one.
	rt, _ := s.runtime(req.Plugin)
	at := s.actions.now()
	if asked != nil {
		at = asked.at
	}
	lp, tmpl, shown, err := s.panelShown(req, asked)
	if err != nil {
		return nil, err
	}
	_, dialog, _ := strings.Cut(req.Template, "#")

	input, err := req.input()
	if err != nil {
		return nil, err
	}
	key := ""
	if req.Row != nil {
		key = req.Row.Key
	}
	ofView := req.Row != nil && key == ""
	resolve := func(which string, b *ui.Bindings, row *ui.Row) (*ui.ResolvedAction, error) {
		ctx, cancel := context.WithTimeout(ctx, resolveTime)
		defer cancel()
		var a *ui.ResolvedAction
		var err error
		if shared != nil {
			own := *b // this row's go on changing while the others read it
			a, err = shared.resolve(ctx, which, key, row, func() (*ui.FoundAction, error) { return ui.FindAction(ctx, tmpl, dialog, &own, req.Action) })
		} else {
			a, err = ui.ResolveAction(ctx, tmpl, dialog, b, req.Action, row)
		}
		if err != nil {
			return nil, resolveRefusal(err)
		}
		if t := a.Target; t != nil {
			if t.GVR == "" && a.OwnTarget() && shown.Request.Target != nil {
				// A template for every kind.
				t.GVR = shown.Request.Target.GVR
			}
			if len(path.IsValidPathSegmentName(t.Name)) > 0 || len(path.IsValidPathSegmentName(t.Namespace)) > 0 || strings.ContainsFunc(t.Name+t.Namespace, hidden) {
				return nil, refusal(RefusedInvalid, "the action names an object that cannot exist")
			}
		}
		return a, nil
	}
	// Both evaluations read the values the user submits: they are the user's.
	bindings := func(b *ui.Bindings, at time.Time) *ui.Bindings {
		c := *b
		if !at.IsZero() {
			c.Host.Now = at
		}
		if input != nil {
			c.Input = input
		}
		return &c
	}
	drawn, err := resolve("drawn", bindings(shown.Then, time.Time{}), nil)
	if err != nil {
		return nil, err
	}
	newest, ok := shown.Live.Now()
	if !ok {
		return nil, refusal(RefusedRevision, "the view was closed")
	}
	cur := bindings(newest, at)
	submitted := submittedText(cur.Input)
	act, err := resolve("newest", cur, nil)
	if err != nil {
		return nil, err
	}
	if act.ForRow != ofView {
		return nil, refusal(RefusedInvalid, "the action and the request do not agree on whether it is for a row")
	}
	if act.Step && asked == nil {
		return nil, refusal(RefusedInvalid, "the action runs after another one, and not by itself")
	}

	// again resolves it once more, for inputs that changed. Its key may stand
	// for another action of the template by now, whose effect is not c's.
	again := func(which string, c *checkedAction, row *ui.Row) error {
		a, err := resolve(which, cur, row)
		if err != nil {
			return err
		}
		if a.Kind != c.act.Kind || a.Mutates != c.act.Mutates {
			return refusal(RefusedChanged, "the action would do something else than when you saw it")
		}
		c.act = a
		return c.checkVerbs()
	}

	c := &checkedAction{act: act, at: at, plugin: req.Plugin, shown: shown, runtime: rt, manifest: lp.Manifest, allowed: s.allowed(lp), opens: s.app.opens, asked: drawn.Confirm != nil, submitted: submitted}
	c.effect, ok = actionEffects[act.Kind]
	if req.Plugin == ui.App && act.Kind == "command" {
		c.effect, ok = appEffects[act.Effect.Command]
	}
	if !ok {
		return c, refusal(RefusedUnsupported, "%s actions are not supported", act.Kind)
	}
	if why := c.effect.check(); why != "" {
		return c, refusal(RefusedUnsupported, "%s actions are not supported: %s", act.Kind, why)
	}
	c.mutates = c.effect.changes(act)

	if req.Slot == settingsSlot {
		return c, settingsAction(c)
	}
	if err := s.connected(req.Context); err != nil {
		return c, err
	}
	// A read as far as the cluster is concerned; what changes something waits
	// for a cluster that answers. No check may change anything.
	return Ask(cluster.ReadsOnly(ctx), s.appService, cluster.Request{Context: req.Context, Local: !c.mutates}, func(ctx context.Context, cid string) (*checkedAction, error) {
		// Serve may answer before this ends: it changes only its own copy.
		c := *c
		if c.mutates {
			if err := s.appService.CheckWritable(cid, c.effect.what); err != nil {
				return &c, err
			}
		}
		cur.Host.ReadOnly = s.appService.ReadOnly(cid)

		// seen is the row as the view has it, row as the cluster does.
		var seen, row *ui.Row
		if ofView {
			r, ok, err := shown.Live.Row(ctx, c.act.Table, *req.Row)
			if err != nil {
				return &c, objectError(err, req.Row.Name)
			}
			if !ok {
				return &c, refusal(RefusedObject, "%s is not in the table any more", called(req.Row.Name))
			}
			seen, row = &r, &r
		}
		if row != nil || cur.Host.ReadOnly != newest.Host.ReadOnly {
			if err := again("current", &c, row); err != nil {
				return &c, err
			}
		}
		// What the window showed is not known any more, only that it was
		// something else. A question that was asked says what it is about.
		if seen != nil && (asked == nil || asked.unasked) && req.Row.Version != 0 && c.effect.acts && seen.Version != req.Row.Version && c.act.ReadsRow() {
			return &c, refusal(RefusedChanged, "%s changed just before you clicked; nothing was done", called(req.Row.Name))
		}

		subject := subjectOf(&shown, req, c.act.RowGVR)
		if err := c.checkVerbs(); err != nil {
			return &c, err
		}

		// What it changes is computed from the object as it is on the cluster.
		switch {
		case subject == nil:
		case c.mutates:
			read := func() (map[string]any, error) {
				return s.resourceSvc.engine.GetRaw(ctx, cid, subject.GVR, subject.Namespace, subject.Name)
			}
			if shared != nil && row == nil {
				read = shared.once(read)
			}
			obj, err := read()
			if err != nil {
				return &c, objectError(err, subject.Name)
			}
			if row != nil {
				row = &ui.Row{Object: ui.StripObject(subject.GVR, obj), Output: row.Output}
			} else {
				cur.Object = ui.StripObject(subject.GVR, obj)
			}
			c.found(obj)
			if c.targetUID != subject.uid {
				return &c, sameNameRefusal(subject.Name)
			}
			if err := again("read", &c, row); err != nil {
				return &c, err
			}
		default:
			obj := cur.Object
			if row != nil {
				obj = row.Object
			}
			if meta(obj, "uid") != subject.uid {
				return &c, sameNameRefusal(subject.Name)
			}
			if c.act.Kind == "command" {
				c.targetUID, c.targetVersion = subject.uid, meta(obj, "resourceVersion")
			}
		}

		for _, a := range []*ui.ResolvedAction{drawn, c.act} {
			switch {
			case a.State == "error":
				return &c, refusal(RefusedEvaluation, "%s", orWords(a.Error, "the action could not be evaluated"))
			case a.State != "" || a.Disabled:
				return &c, refusal(RefusedDisabled, "%s", orWords(a.DisabledReason, "the action is not ready yet"))
			}
		}
		if !c.act.Form.OK() {
			return &c, formRefusal(c.act.Form)
		}
		then, err := resolve("then", bindings(shown.Then, at), seen)
		if err != nil {
			return &c, err
		}
		if then.Drawn() != c.act.Drawn() || drawn.Drawn() != c.act.Drawn() || then.Does() != c.act.Does() {
			return &c, refusal(RefusedChanged, "the action would do something else than when you saw it")
		}

		// The object it acts on, when that is not the one the view is about.
		if t := c.act.Target; (c.mutates || c.act.Kind == "command") && t != nil && !subject.is(t) {
			if c.act.Kind == "command" && !c.allowed(t.GVR, "get") {
				// The command is told that it exists, and which one it is.
				return &c, refusal(RefusedPermission, "plugin %q did not declare get on %s", c.plugin, t.GVR)
			}
			c.foreign = c.mutates
			c.found(nil)
			obj, err := s.resourceSvc.engine.GetRaw(ctx, cid, t.GVR, t.Namespace, t.Name)
			c.creates = c.act.Effect.Apply != nil && apierrors.IsNotFound(err)
			if err != nil && !c.creates {
				return &c, objectError(err, t.Name)
			}
			c.found(obj)
		}
		if a := c.act.Effect.Apply; a != nil && a.Mode == "create" && !c.creates {
			return &c, refusal(RefusedObject, "%s exists already", called(c.act.Target.Name))
		}
		if c.effect.verbs != nil && c.targetUID == "" && !c.creates {
			return &c, refusal(RefusedUnsupported, "klados cannot tell %s from another object of its name", called(c.act.Target.Name))
		}
		if p := c.act.Effect.Patch; p != nil && p.IfUnchanged && !c.foreign {
			was := meta(shown.Then.Object, "resourceVersion")
			if seen != nil {
				was = meta(seen.Object, "resourceVersion")
			}
			if was != c.targetVersion || seen != nil && req.Row.Version != 0 && seen.Version != req.Row.Version {
				return &c, refusal(RefusedChanged, "%s changed since you saw it; nothing was done", called(c.act.Target.Name))
			}
		}

		if c.effect.run == nil {
			return &c, refusal(RefusedUnsupported, "%s from a plugin's view is not supported yet", c.effect.what)
		}
		if c.effect.cannot != nil {
			if err := c.effect.cannot(&c); err != nil {
				return &c, err
			}
		}
		if c.effect.look != nil {
			if err := c.effect.look(ctx, s, &c); err != nil {
				return &c, err
			}
		}
		return &c, nil
	})
}

// panelShown makes the first three checks: the plugin, its template, and the
// state of the panel that req names, or that asked was about.
func (s *PluginService) panelShown(req *ActionRequest, asked *actionOffer) (*plugin.LoadedPlugin, *ui.Template, ShownPanel, error) {
	fail := func(err error) (*plugin.LoadedPlugin, *ui.Template, ShownPanel, error) {
		return nil, nil, ShownPanel{}, err
	}
	lp, err := s.runningPlugin(req.Plugin)
	if err != nil {
		return fail(err)
	}
	id, _, _ := strings.Cut(req.Template, "#")
	tmpl := lp.UI.Template(req.Slot, id)
	if tmpl == nil {
		return fail(refusal(RefusedTemplate, "plugin %q has no %s template %q any more", req.Plugin, req.Slot, req.Template))
	}
	var shown ShownPanel
	if asked != nil {
		shown = asked.shown
	} else {
		panels := s.actionPanels()
		if panels == nil {
			return fail(refusal(RefusedUnsupported, "plugin panels are not served here"))
		}
		var ok bool
		if shown, ok = panels.Shown(req.Revision); !ok {
			return fail(refusal(RefusedRevision, "what you clicked is out of date"))
		}
	}
	if p := shown.Request; p.Plugin != req.Plugin || p.Slot != req.Slot || p.TemplateID != req.Template || p.Context != req.Context {
		return fail(refusal(RefusedInvalid, "the revision is of another panel"))
	}
	if tmpl = lp.UI.TemplateFor(req.Slot, id, shown.Request.Kind()); shown.Template != tmpl {
		return fail(refusal(RefusedReloaded, "plugin %q was loaded anew", req.Plugin))
	}
	if shown.TargetUID != req.TargetUID || shown.Then.Object != nil && meta(shown.Then.Object, "uid") != shown.TargetUID {
		return fail(refusal(RefusedObject, "the view was about another object"))
	}
	return lp, tmpl, shown, nil
}

// connected: the id is that of a loaded context, which has a connection.
func (s *PluginService) connected(id string) error {
	if cid, ok := s.appService.ContextID(id); !ok || cid != id {
		return &UnknownContextError{Ref: id}
	}
	if mgr := s.appService.ClusterManager(); mgr != nil {
		if _, err := mgr.GetConnection(id); err != nil {
			return refusal(RefusedUnavailable, "%s", err)
		}
	}
	return nil
}

// appTemplates are klados' own templates (package builtin), and what they may
// do. Tests have others.
type appTemplates struct {
	ui     *ui.Set
	allows ui.Permissions
	opens  func(panel string) bool
}

func (s *PluginService) allowed(lp *plugin.LoadedPlugin) ui.Permissions {
	if lp.Manifest.Name == ui.App {
		return s.app.allows
	}
	return ui.ManifestPermissions(lp.Manifest)
}

// runningPlugin is the load of a plugin that is installed, enabled and
// running. That of klados itself comes from nowhere else than the binary: no
// plugin on disk is asked for under its name.
func (s *PluginService) runningPlugin(name string) (*plugin.LoadedPlugin, error) {
	if name == ui.App {
		return &plugin.LoadedPlugin{Manifest: &types.ManifestV1Json{Name: ui.App}, UI: s.app.ui, Status: plugin.StatusActive}, nil
	}
	if s.registry == nil {
		return nil, refusal(RefusedPlugin, "plugins are not loaded")
	}
	lp := s.registry.GetLoadedPlugin(name)
	for _, p := range s.registry.GetPlugins() {
		if p.Name != name || lp == nil {
			continue
		}
		switch plugin.PluginStatus(p.Status) {
		case plugin.StatusActive:
			if lp.UI == nil {
				return nil, refusal(RefusedTemplate, "plugin %q has no templates", name)
			}
			return lp, nil
		case plugin.StatusDisabled:
			return nil, refusal(RefusedPlugin, "plugin %q is disabled", name)
		}
		return nil, refusal(RefusedPlugin, "plugin %q is not running", name)
	}
	return nil, refusal(RefusedPlugin, "plugin %q is not installed", name)
}

// checkVerbs: the plugin's manifest must allow what the action does to the
// kind of the target it resolved to, whatever the loader concluded.
func (c *checkedAction) checkVerbs() error {
	t := c.act.Target
	if c.effect.verbs == nil || t == nil && (c.act.Disabled || !c.act.Form.OK()) {
		return nil
	}
	if t == nil {
		return refusal(RefusedPermission, "the action has no object to act on")
	}
	if _, err := resource.ParseGVR(t.GVR); err != nil && t.GVR != "" {
		return refusal(RefusedPermission, "plugin %q names an object of %q, which is no kind", c.plugin, plainLine(t.GVR, 100))
	}
	for _, v := range c.effect.verbs(c.act) {
		if t.GVR == "" || !c.allowed(t.GVR, v) {
			return refusal(RefusedPermission, "plugin %q did not declare %s on %s", c.plugin, v, orWords(t.GVR, "this kind"))
		}
	}
	return nil
}

// actionSubject is the object a panel or row is about, as the user saw it.
type actionSubject struct {
	realtime.PanelTarget
	uid string
}

func subjectOf(shown *ShownPanel, req *ActionRequest, rowGVR string) *actionSubject {
	if r := req.Row; r != nil && r.Key == "" {
		return &actionSubject{PanelTarget: realtime.PanelTarget{GVR: rowGVR, Namespace: r.Namespace, Name: r.Name}, uid: r.UID}
	}
	if t := shown.Request.Target; t != nil && t.Name != "" {
		return &actionSubject{PanelTarget: *t, uid: shown.TargetUID}
	}
	return nil
}

func (s *actionSubject) is(t *ui.Ref) bool {
	return s != nil && t.GVR == s.GVR && t.Namespace == s.Namespace && t.Name == s.Name
}

func meta(obj map[string]any, key string) string {
	m, _ := obj["metadata"].(map[string]any)
	v, _ := m[key].(string)
	return v
}

func orWords(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func sameNameRefusal(name string) error {
	return refusal(RefusedObject, "%s is not the object you saw: it was deleted, and another may have its name", called(name))
}

func objectError(err error, name string) error {
	name = called(name)
	switch {
	case apierrors.IsNotFound(err):
		return refusal(RefusedObject, "%s does not exist any more", name)
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return refusal(RefusedPermission, "the cluster does not let you read %s", name)
	}
	if _, ok := cluster.Unavailable(err); ok {
		return err
	}
	return refusal(RefusedUnavailable, "%s could not be checked: %s", name, err)
}

// formRefusal says what is wrong with a form, in the template's words.
func formRefusal(f *ui.FormCheck) error {
	e := &ActionRefusal{Code: RefusedInput, Message: "Some fields are not in order. Nothing was done.", Fields: map[string]string{}}
	if len(f.Errors) > 0 {
		e.Message = plainText(strings.Join(f.Errors, "\n"), 2000)
	}
	for id, why := range f.Fields {
		e.Fields[id] = plainText(why, 500)
	}
	return e
}

func resolveRefusal(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ui.ErrNoAction):
		return refusal(RefusedNoAction, "the action is not offered any more")
	case errors.Is(err, ui.ErrAmbiguousAction):
		return refusal(RefusedAmbiguous, "%s", err)
	case errors.Is(err, ui.ErrRowGone):
		return refusal(RefusedObject, "%s", err)
	case errors.Is(err, ui.ErrTakesNoRow), errors.Is(err, ui.ErrNeedsRow), errors.Is(err, ui.ErrBulkAction):
		return refusal(RefusedInvalid, "%s", err)
	}
	if errors.Is(err, ui.ErrLoading) {
		return refusal(RefusedDisabled, "%s", err)
	}
	return refusal(RefusedEvaluation, "%s", err)
}

// failure is the result an error stands for. Only an *ActionRefusal and what
// AppService.Serve refuses mean that nothing happened.
func failure(err error) ActionResult {
	if e, ok := errors.AsType[*cluster.UncertainWriteError](err); ok {
		return ActionResult{Status: ActionUncertain, Message: e.Error()}
	}
	if e, ok := errors.AsType[*ActionRefusal](err); ok {
		res := refused(e.Code, e.Message)
		res.FieldErrors = e.Fields
		return *res
	}
	if e, ok := errors.AsType[*UnknownContextError](err); ok {
		return *refused(RefusedContext, e.Error())
	}
	if e, ok := errors.AsType[*ReadOnlyError](err); ok {
		return *refused(RefusedReadOnly, e.Error())
	}
	if e, ok := cluster.Unavailable(err); ok {
		return *refused(RefusedUnavailable, e.Error())
	}
	res := ActionResult{Status: ActionFailed, Message: err.Error()}
	if e, ok := errors.AsType[*commandError](err); ok {
		res.FieldErrors = e.fields
		if e.uncertain {
			res.Status = ActionUncertain
		}
	}
	return res
}

// logAction writes who did what, to what, and how it ended. It names no
// value of the template, the form or an object: a label, a reason or an error
// may quote any of them. So may the name of a target that was not read from
// the cluster; it is left out unless it was sent there.
func (s *PluginService) logAction(ctx context.Context, preview bool, req *ActionRequest, c *checkedAction, res ActionResult, began time.Time) {
	args := []any{
		"client", req.Client, "invocation", req.Invocation, "plugin", req.Plugin, "slot", req.Slot, "template", req.Template,
		"context", req.Context, "cluster", s.clusterName(req.Context), "result", string(res.Status), "took", time.Since(began),
	}
	if res.Refusal != "" {
		args = append(args, "refusal", string(res.Refusal))
	}
	if res.Preview != nil {
		args = append(args, "outcome", string(res.Preview.Outcome))
	}
	line, log := "plugin action", slox.Info
	if preview {
		line = "plugin action preview"
	}
	if res.Operation != "" {
		args = append(args, "operation", res.Operation)
		if res.Status != ActionRunning {
			line = "plugin operation"
		}
	}
	if c != nil {
		args = append(args, "action", c.act.ID, "kind", c.act.Kind, "mutates", c.mutates)
		if !preview {
			args = append(args, "confirmed", req.Confirms != "")
		}
		if t := c.act.Target; t != nil {
			args = append(args, "gvr", t.GVR)
			sent := !preview && c.mutates && res.Status != ActionRefused && res.Status != ActionConfirm
			if c.targetUID != "" || c.act.OwnTarget() || sent {
				args = append(args, "namespace", t.Namespace, "name", t.Name, "uid", c.targetUID)
			}
		}
		if changes := c.changes(); len(changes) > 0 {
			args = append(args, "changes", changes)
		}
		if c.undoOf != nil {
			args = append(args, "undoes", req.Undoes)
		}
		if !c.effect.acts {
			log = slox.Debug
		}
	}
	log(ctx, line, args...)
}
