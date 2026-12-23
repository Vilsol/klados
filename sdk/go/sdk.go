//go:build wasip1

// Package sdk is the Go SDK for klados Wasm plugins (docs/PLUGIN_ARCHITECTURE.md).
//
// Build a plugin as a WASI reactor with standard Go:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o dist/plugin.wasm .
//
// or with TinyGo (-target=wasip1 -buildmode=c-shared). Register handlers in
// init(); main is never called.
//
//	func init() {
//	    sdk.RegisterEnricher("core.v1.pods", func(req sdk.EnrichRequest) (any, error) {
//	        return map[string]any{"restarts": countRestarts(req.Object)}, nil
//	    })
//	}
//
// An enricher returns a small value that the host stores as
// plugins.<pluginKey> next to the object; descriptor and list columns read it
// as plugins.<pluginKey>.<field>. It never modifies the object itself.
package sdk

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/Vilsol/klados-plugin-sdk/internal"
)

// abiVersion is the host ABI this SDK implements; plugin_abi_version reports
// it and the host refuses a module built for another one.
const abiVersion = 2

// EnrichRequest is one object handed to an enricher.
type EnrichRequest struct {
	// Id of the cluster context the object comes from.
	Context string `json:"context"`
	// Dot-separated GVR, e.g. "core.v1.pods".
	GVR    string         `json:"gvr"`
	Object map[string]any `json:"object"`
}

// Enricher computes a plugin's output for one object. A nil result means no
// output; an error is logged by the host and leaves the plugin's cells empty
// for that object. It only reads: the host refuses its writes, and those of the
// watches that it starts.
type Enricher func(req EnrichRequest) (any, error)

var enrichers = map[string]Enricher{}

// RegisterEnricher registers fn for gvr. The host calls it for every object of
// gvr it holds, asynchronously, with a deadline; the plugin needs the get
// permission on gvr to receive any.
func RegisterEnricher(gvr string, fn Enricher) {
	enrichers[gvr] = fn
}

// CommandRequest is one command invocation.
type CommandRequest struct {
	ID string `json:"id"`
	// Id of the cluster context the command acts on; may be empty.
	Context string `json:"context"`
	// Its kubeconfig context name, for display; two contexts may share one.
	ContextName string `json:"contextName"`
}

// Target is the object that an action or a data function is about.
type Target struct {
	GVR             string `json:"gvr"`
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
}

// DataRequest is one call of a data function (the manifest's extensions.data).
type DataRequest struct {
	// Id of the panel's cluster context, and its kubeconfig name for display.
	Context     string `json:"context"`
	ContextName string `json:"contextName"`
	// The panel's object, for a function with "dependsOn": "object"; else nil.
	Target *Target        `json:"target"`
	Args   map[string]any `json:"args"`
	// The plugin's settings.
	Settings json.RawMessage `json:"settings"`
}

var dataFunctions = map[string]func(DataRequest) (any, error){}

// RegisterData registers the data function name. Its result, as JSON at most
// 256 KiB, is what a template reads as data.<source>, and is shared by every
// panel that asks the same. It may read the cluster and must not change it: the
// host refuses its writes. Whatever makes a result out of date besides its
// target and the settings, the plugin tells with UI.Invalidate.
func RegisterData(name string, fn func(DataRequest) (any, error)) {
	dataFunctions[name] = fn
}

// ActionRequest is one run of a command that a template offers.
type ActionRequest struct {
	ID string `json:"id"`
	// InvocationID is the click's. The host runs each once.
	InvocationID string `json:"invocationId"`
	Context      string `json:"context"`
	ContextName  string `json:"contextName"`
	// Target is the object the user saw, nil when the action has none. A write to
	// it that finds another object of its name is refused.
	Target *Target `json:"target"`
	// Args are the action's, Input the values of its form.
	Args     map[string]any  `json:"args"`
	Input    map[string]any  `json:"input"`
	Settings json.RawMessage `json:"settings"`
}

// ActionResult is what a command that worked tells.
type ActionResult struct {
	Message string `json:"message,omitempty"`
	// FieldErrors are by the id of a form's input, together with an error.
	FieldErrors map[string]string `json:"fieldErrors,omitempty"`
	// Data is result in the action's onSuccess, at most 64 KiB as JSON.
	Data map[string]any `json:"data,omitempty"`
	// Refresh names data functions whose results are out of date now.
	Refresh []string `json:"refresh,omitempty"`
}

var actionHandlers = map[string]func(ActionRequest) (ActionResult, error){}

// OnAction registers a handler for the command id of a template's action. The
// host notes every write that it makes, and tells the user of one that was
// refused or failed whatever the handler returns. Commands of the command
// palette are OnCommand's.
func OnAction(id string, fn func(ActionRequest) (ActionResult, error)) {
	actionHandlers[id] = fn
}

// Step is one call of an operation.
type Step struct {
	// N counts the calls before this one.
	N int
	// Cancelled: the operation is over, because the user cancelled it, it took too
	// long, or a change was refused. This is the last call: undo or let go of what
	// is half done. The user sees the Message of a Done, and no GoOn is followed.
	Cancelled bool
}

// Progress is how an operation goes, for the user.
type Progress struct {
	Message string
	// Done of Total are done, when Total is known.
	Done, Total int
	// Next is how long the next step can wait, a second at least.
	Next time.Duration
	// Refresh names data functions whose results are out of date now.
	Refresh []string
}

// Outcome is what a step came to: GoOn or Done. The zero value is a Done.
type Outcome struct {
	more   *Progress
	result ActionResult
}

// GoOn has the step function called again.
func GoOn(p Progress) Outcome { return Outcome{more: &p} }

// Done ends the operation.
func Done(r ActionResult) Outcome { return Outcome{result: r} }

// StepFunc does the next part of an operation. It must return within seconds:
// klados stops a plugin whose call takes 10, and shows how the operation goes
// between two calls only. What it needs to know from one call to the next it keeps
// in its closure, which the SDK forgets when the operation is over. An error ends
// the operation.
type StepFunc func(s Step) (Outcome, error)

var (
	operationHandlers = map[string]func(ActionRequest) (StepFunc, error){}
	// operations are those that go on, by the invocation that began them.
	operations = map[string]StepFunc{}
)

// OnOperation registers a handler for a command of a template's action that takes
// longer than one call, a drain say. It returns the function that does the work,
// which is called at once and then until it says that it is done. The user sees
// how it goes and can cancel it. klados ends it after 30 minutes or 1,000 steps;
// an operation does not survive klados or a reload of the plugin, and is never
// begun again by itself. Needs minHostVersion 2.2.0. The steps after the first
// change a cluster only with the permission backgroundWrites.
func OnOperation(id string, begin func(ActionRequest) (StepFunc, error)) {
	operationHandlers[id] = begin
}

// ClusterEvent is the payload of the lifecycle events.
type ClusterEvent struct {
	// Id of the cluster context.
	Context string `json:"context"`
	// Its kubeconfig context name, for display.
	ContextName string `json:"contextName"`
	// The selected namespace; namespace:changed only.
	Namespace string `json:"namespace,omitempty"`
}

var commandHandlers = map[string]func(CommandRequest){}

// OnCommand registers a handler for the command id declared in the manifest.
func OnCommand(id string, fn func(CommandRequest)) {
	commandHandlers[id] = fn
}

var eventHandlers = map[string][]func(payload []byte){}

// OnEvent registers a callback for a lifecycle event (cluster:connected,
// cluster:disconnected, cluster:activated, cluster:deactivated,
// namespace:changed); the payload decodes into ClusterEvent. Requires the
// events permission, and backgroundWrites to change a cluster.
func OnEvent(event string, fn func(payload []byte)) {
	eventHandlers[event] = append(eventHandlers[event], fn)
}

var initHandlers []func() error

// OnInit registers fn to run when the host initialises the plugin, after every
// init() function. A returned error fails the load.
func OnInit(fn func() error) {
	initHandlers = append(initHandlers, fn)
}

// --- K8s client ---

var K8s = &k8sClient{}

type k8sClient struct{}

// Ref selects the cluster context of a K8s call by its id. Empty means the
// context of the enricher or command being handled. A context name is still
// accepted for one release when exactly one loaded context has it (the host
// logs a deprecation warning); an unknown or ambiguous reference is an error.
type Ref struct {
	Context string
}

func (k *k8sClient) List(gvr, ns string) ([]map[string]any, error) {
	return k.ListIn(Ref{}, gvr, ns)
}

func (k *k8sClient) ListIn(ref Ref, gvr, ns string) ([]map[string]any, error) {
	var result struct {
		Items []map[string]any `json:"items"`
	}
	err := call("k8s.list", map[string]any{"context": ref.Context, "gvr": gvr, "namespace": ns}, &result)
	return result.Items, err
}

func (k *k8sClient) Get(gvr, ns, name string) (map[string]any, error) {
	return k.GetIn(Ref{}, gvr, ns, name)
}

func (k *k8sClient) GetIn(ref Ref, gvr, ns, name string) (map[string]any, error) {
	var result struct {
		Object map[string]any `json:"object"`
	}
	err := call("k8s.get", map[string]any{"context": ref.Context, "gvr": gvr, "namespace": ns, "name": name}, &result)
	return result.Object, err
}

// Create sets of metadata name, namespace, labels and annotations only, and no
// status: the host refuses the rest, as it does in a template.
func (k *k8sClient) Create(gvr, ns string, obj map[string]any) (map[string]any, error) {
	var result struct {
		Object map[string]any `json:"object"`
	}
	err := call("k8s.create", map[string]any{"gvr": gvr, "namespace": ns, "object": obj}, &result)
	return result.Object, err
}

// Update replaces an object, usually one that Get returned. The host refuses it
// when it changes more than a Patch may, or lacks the finalizers or owners that the
// object has. It returns the object if the plugin may get it.
func (k *k8sClient) Update(gvr, ns string, obj map[string]any) (map[string]any, error) {
	var result struct {
		Object map[string]any `json:"object"`
	}
	err := call("k8s.update", map[string]any{"gvr": gvr, "namespace": ns, "object": obj}, &result)
	return result.Object, err
}

func (k *k8sClient) Delete(gvr, ns, name string) error {
	return call("k8s.delete", map[string]any{"gvr": gvr, "namespace": ns, "name": name}, nil)
}

// Patch is a change of an object. The host sends no more of it than of a patch
// in a template: of metadata labels and annotations only, and the status only
// through Subresource "status" (docs/PLUGIN_UI.md, 4.10.6).
type Patch struct {
	// Type is "merge" (the default) or "json".
	Type string
	// Subresource is "", "status" or "scale".
	Subresource string
	Body        any
}

// Patch needs the patch permission on gvr, and returns the object if the plugin
// may get it.
func (k *k8sClient) Patch(gvr, ns, name string, p Patch) (map[string]any, error) {
	var result struct {
		Object map[string]any `json:"object"`
	}
	err := call("k8s.patch", map[string]any{"gvr": gvr, "namespace": ns, "name": name, "type": p.Type, "subresource": p.Subresource, "body": p.Body}, &result)
	return result.Object, err
}

// WatchEvent is one delivery of a watch. A watch starts with SNAPSHOT_BEGIN,
// one ADDED per existing object and SNAPSHOT_END, then ADDED, MODIFIED and
// DELETED as objects change. Deliveries are latest-wins per object: an object
// that changes several times while the plugin is busy arrives once, at its
// newest state. After an overflow the host sends a fresh snapshot.
type WatchEvent struct {
	Type      string         `json:"type"`
	UID       string         `json:"uid,omitempty"`
	Namespace string         `json:"namespace,omitempty"`
	Name      string         `json:"name,omitempty"`
	Object    map[string]any `json:"object,omitempty"`
	// Partial is set when Object holds only apiVersion, kind, metadata and
	// the fields its load step's selector fixes; the full object follows as
	// MODIFIED. A plugin that needs whole objects ignores partial events.
	Partial bool `json:"partial,omitempty"`
}

var watchHandlers = map[int64]func(WatchEvent){}

// Watch delivers gvr objects in ns (empty for all) to fn until stop is
// called. Requires the watch permission on gvr, and backgroundWrites for fn to
// change the cluster.
func (k *k8sClient) Watch(gvr, ns string, fn func(WatchEvent)) (stop func(), err error) {
	return k.WatchIn(Ref{}, gvr, ns, fn)
}

func (k *k8sClient) WatchIn(ref Ref, gvr, ns string, fn func(WatchEvent)) (stop func(), err error) {
	var result struct {
		WatchID int64 `json:"watchId"`
	}
	if err := call("k8s.watch", map[string]any{"context": ref.Context, "gvr": gvr, "namespace": ns}, &result); err != nil {
		return nil, err
	}
	id := result.WatchID
	watchHandlers[id] = fn
	return func() {
		delete(watchHandlers, id)
		_ = call("k8s.unwatch", map[string]any{"watchId": id}, nil)
	}, nil
}

// --- Storage client ---

var Storage = &storageClient{}

type storageClient struct{}

func (s *storageClient) Get(key string) (string, bool, error) {
	var result struct {
		Value *string `json:"value"`
		Found bool    `json:"found"`
	}
	if err := call("storage.get", map[string]any{"key": key}, &result); err != nil {
		return "", false, err
	}
	if result.Value == nil {
		return "", result.Found, nil
	}
	return *result.Value, result.Found, nil
}

func (s *storageClient) Set(key, value string) error {
	return call("storage.set", map[string]any{"key": key, "value": value}, nil)
}

func (s *storageClient) Delete(key string) error {
	return call("storage.delete", map[string]any{"key": key}, nil)
}

func (s *storageClient) List() ([]string, error) {
	var result struct {
		Keys []string `json:"keys"`
	}
	err := call("storage.list", nil, &result)
	return result.Keys, err
}

// --- UI ---

var UI = &uiClient{}

type uiClient struct{}

// Invalidate says that the results of the data function fn are out of date, of
// all functions when it is "". Panels that show them have it called again within
// a moment; more calls of Invalidate until then cost nothing.
func (u *uiClient) Invalidate(fn string) error {
	return call("ui.invalidate", map[string]any{"fn": fn}, nil)
}

// InvalidateArgs is Invalidate for the results with exactly these arguments.
func (u *uiClient) InvalidateArgs(fn string, args map[string]any) error {
	return call("ui.invalidate", map[string]any{"fn": fn, "args": args}, nil)
}

// --- Logging ---

var Log = &logger{}

type logger struct{}

func (l *logger) Debug(msg string) { internal.Log(0, msg) }
func (l *logger) Info(msg string)  { internal.Log(1, msg) }
func (l *logger) Warn(msg string)  { internal.Log(2, msg) }
func (l *logger) Error(msg string) { internal.Log(3, msg) }

// --- Host calls ---

// HostError is an error the host returned for a call, such as a missing
// permission ("method not available: logs.stream") or an API error.
type HostError struct{ Msg string }

func (e *HostError) Error() string { return e.Msg }

func call(method string, req any, out any) error {
	var body []byte
	if req != nil {
		var err error
		if body, err = json.Marshal(req); err != nil {
			return err
		}
	}
	resp := internal.Call(method, body)
	if len(resp) == 0 {
		return nil
	}
	var envelope struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(resp, &envelope); err != nil {
		return err
	}
	if envelope.Error != "" {
		return &HostError{Msg: envelope.Error}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(resp, out)
}

// --- Export implementations, shared by the Go and TinyGo export files ---

func dispatchInit() int32 {
	for _, fn := range initHandlers {
		if err := fn(); err != nil {
			internal.Log(3, "plugin init: "+err.Error())
			return 1
		}
	}
	return 0
}

func dispatchEnrich(ptr, length uint32) uint64 {
	var req EnrichRequest
	if err := json.Unmarshal(internal.Take(ptr, length), &req); err != nil {
		internal.Log(3, "enrich: decoding request: "+err.Error())
		return 0
	}
	fn, ok := enrichers[req.GVR]
	if !ok {
		return 0
	}
	out, err := fn(req)
	if err != nil {
		internal.Log(2, "enrich "+req.GVR+": "+err.Error())
		return 0
	}
	if out == nil {
		return 0
	}
	raw, err := json.Marshal(out)
	if err != nil {
		internal.Log(3, "enrich: encoding output: "+err.Error())
		return 0
	}
	return internal.Return(raw)
}

func dispatchEvent(ptr, length uint32) {
	var ev struct {
		Event   string          `json:"event"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(internal.Take(ptr, length), &ev); err != nil {
		internal.Log(3, "event: decoding: "+err.Error())
		return
	}
	if ev.Event == "k8s.watch" {
		var w struct {
			WatchID int64 `json:"watchId"`
			WatchEvent
		}
		if err := json.Unmarshal(ev.Payload, &w); err != nil {
			internal.Log(3, "watch: decoding: "+err.Error())
			return
		}
		if fn, ok := watchHandlers[w.WatchID]; ok {
			fn(w.WatchEvent)
		}
		return
	}
	for _, fn := range eventHandlers[ev.Event] {
		fn(ev.Payload)
	}
}

func dispatchData(ptr, length uint32) uint64 {
	var req struct {
		Fn string `json:"fn"`
		DataRequest
	}
	if err := json.Unmarshal(internal.Take(ptr, length), &req); err != nil {
		return answer(map[string]any{"error": "decoding the request: " + err.Error()})
	}
	fn, ok := dataFunctions[req.Fn]
	if !ok {
		return answer(map[string]any{"error": "the plugin's module has no data function " + strconv.Quote(req.Fn)})
	}
	data, err := fn(req.DataRequest)
	if err != nil {
		return answer(map[string]any{"error": err.Error()})
	}
	return answer(map[string]any{"data": data})
}

func dispatchAction(ptr, length uint32) uint64 {
	type result struct {
		Status string `json:"status"`
		ActionResult
	}
	failed := func(msg string) uint64 {
		return answer(result{Status: "error", ActionResult: ActionResult{Message: msg}})
	}
	ended := func(res ActionResult, err error) uint64 {
		if err != nil {
			res.Message = err.Error()
			return answer(result{"error", res})
		}
		return answer(result{"ok", res})
	}
	var call struct {
		ActionRequest
		Operation *struct {
			Step   int  `json:"step"`
			Cancel bool `json:"cancel"`
		} `json:"operation"`
	}
	if err := json.Unmarshal(internal.Take(ptr, length), &call); err != nil {
		return failed("decoding the request: " + err.Error())
	}
	req := call.ActionRequest
	if begin, ok := operationHandlers[req.ID]; ok {
		step, s := operations[req.InvocationID], Step{}
		delete(operations, req.InvocationID)
		if call.Operation != nil {
			s.N, s.Cancelled = call.Operation.Step, call.Operation.Cancel
		} else {
			var err error
			if step, err = begin(req); err != nil {
				return failed(err.Error())
			}
		}
		if step == nil {
			return failed("the operation " + strconv.Quote(req.ID) + " has nothing to do")
		}
		out, err := step(s)
		if err != nil || out.more == nil || s.Cancelled {
			return ended(out.result, err)
		}
		operations[req.InvocationID] = step
		return answer(running(*out.more))
	}
	if fn, ok := actionHandlers[req.ID]; ok {
		return ended(fn(req))
	}
	fn, ok := commandHandlers[req.ID]
	switch {
	case !ok:
		return failed("the plugin's module has no command " + strconv.Quote(req.ID))
	case req.Target != nil || len(req.Args) > 0 || len(req.Input) > 0:
		return failed("the command " + strconv.Quote(req.ID) + " takes no object, arguments or form values: it is registered with OnCommand, not OnAction")
	}
	fn(CommandRequest{ID: req.ID, Context: req.Context, ContextName: req.ContextName})
	return answer(result{Status: "sent"})
}

func running(p Progress) map[string]any {
	op := map[string]any{"message": p.Message, "next": p.Next.String()}
	if p.Total > 0 {
		op["fraction"] = float64(p.Done) / float64(p.Total)
	}
	return map[string]any{"status": "running", "operation": op, "refresh": p.Refresh}
}

func answer(v any) uint64 {
	raw, err := json.Marshal(v)
	if err != nil {
		raw, _ = json.Marshal(map[string]any{"status": "error", "message": "encoding the answer: " + err.Error(), "error": "encoding the answer: " + err.Error()})
	}
	return internal.Return(raw)
}

func dispatchCommand(ptr, length uint32) {
	var req CommandRequest
	if err := json.Unmarshal(internal.Take(ptr, length), &req); err != nil {
		internal.Log(3, "command: decoding: "+err.Error())
		return
	}
	fn, ok := commandHandlers[req.ID]
	if !ok {
		internal.Log(2, "command "+strconv.Quote(req.ID)+" has no handler")
		return
	}
	fn(req)
}
