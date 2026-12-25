package plugin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// K8sAPI is what the host API reads and writes through. None of these
// methods may run plugin enrichers: they are called from inside guest calls
// on the plugin's executor, and an enriching read would call back into a
// guest.
type K8sAPI interface {
	ListRaw(ctx context.Context, contextName, gvr, namespace string) ([]map[string]any, error)
	GetRaw(ctx context.Context, contextName, gvr, namespace, name string) (map[string]any, error)
	Create(ctx context.Context, contextName, gvr, namespace string, obj map[string]any) (map[string]any, error)
	Update(ctx context.Context, contextName, gvr, namespace string, obj map[string]any) (map[string]any, error)
	// Delete and Patch change only the object with the uid, unless that is "".
	// So does Update with the one in the object.
	Delete(ctx context.Context, contextName, gvr, namespace, name, uid string) error
	// Patch answers with the object, or nil when the plugin may not get it.
	Patch(ctx context.Context, contextName string, p PatchRequest) (map[string]any, error)
}

// HostAPIDeps holds the services a plugin's host API may reach.
type HostAPIDeps struct {
	K8s              K8sAPI
	LogStreamer      *logs.Streamer
	ExecManager      *exec.Manager
	TemplateRegistry *resource.TemplateRegistry
	// Stores serve k8s.watch. Nil when the realtime engine is not running;
	// k8s.watch then fails.
	Stores realtime.Stores
	// Contexts resolves context references and holds the read-only setting.
	// Without it references pass as they are and every write is refused.
	Contexts Contexts
	// Invalidate is ui.invalidate: results of the plugin's data functions are out
	// of date, those of fn (all when "") with args (any when nil).
	Invalidate func(fn string, args json.RawMessage) error
	// Warn puts a text on the plugin's page. Nil: nobody reads it.
	Warn func(text string)
	// Mine is asked before each change of the plugin's data directory: whether this
	// klados still has the plugin (Owner). Nil: nobody can tell.
	Mine func() bool
}

// lifecycleEvents are the only events plugins may subscribe to (audit H8:
// subscribing to arbitrary hub topics leaked other resources' objects).
var lifecycleEvents = []string{"cluster:connected", "cluster:disconnected", "cluster:activated", "cluster:deactivated", "namespace:changed"}

const (
	maxHostRequestBytes = 1 << 20
	maxLogMessageBytes  = 4 << 10
	maxWatches          = 16
	// maxNameBytes bounds what a write names, which is kept for the result.
	maxNameBytes = 1 << 10
	// maxTemplates bounds register_template for one load of a plugin.
	maxTemplates = 100
)

type method func(ctx context.Context, req request) any

type hostAPI struct {
	ctx     context.Context
	rt      *WasmRuntime
	perms   PermissionSet
	storage *PluginStorage
	deps    HostAPIDeps
	methods map[string]method
	log     *guestLog

	// Executor only: the cluster context of the call in progress and the
	// response the guest has not read yet.
	scope string
	// bound limits the writes of the command or watch handler in progress.
	bound writeBinding
	// waited is set while somebody waits for what the call in progress answers.
	waited      *waited
	pendingResp []byte
	// warnedBackground: the plugin's page says that it tried.
	warnedBackground bool
	// onCall sees each call as it goes over the wire; for tests.
	onCall func(method string, req, resp []byte)

	mu      sync.Mutex
	watches map[int64]*pluginWatch
	nextID  int64
	closed  bool
	warned  map[string]time.Time
}

func newHostAPI(ctx context.Context, rt *WasmRuntime, perms PermissionSet, storage *PluginStorage, deps HostAPIDeps) *hostAPI {
	h := &hostAPI{ctx: ctx, rt: rt, perms: perms, storage: storage, deps: deps, log: newGuestLog(ctx, rt.name), watches: map[int64]*pluginWatch{}, warned: map[string]time.Time{}}
	h.methods = h.buildMethods()
	return h
}

// enterEnrich sets the scope of an enricher; leaveEvent ends it.
func (h *hostAPI) enterEnrich(id string) {
	h.scope, h.bound = id, writeBinding{command: id, readOnly: enrichReads}
}

// setCommand sets the scope of a command, which also bounds its writes to
// that cluster (refuseWrite), or to none; "" ends it.
func (h *hostAPI) setCommand(id string, readOnly bool) {
	h.scope, h.bound = id, writeBinding{command: id, asked: id != ""}
	if readOnly {
		h.bound.readOnly = commandReads
	}
}

// enterEvent sets the scope of an event handler: a k8s.watch event's
// watched cluster (ev.Context), which also bounds its writes (review N6),
// else the "context" of the payload when it is the id of a loaded context
// (a page script can emit any payload). leaveEvent ends it.
func (h *hostAPI) enterEvent(ev eventPayload) {
	if ev.Context != "" {
		h.scope, h.bound = ev.Context, writeBinding{command: ev.Command, watch: ev.Context, readOnly: ev.ReadOnly}
		return
	}
	var about struct {
		Context string `json:"context"`
	}
	_ = json.Unmarshal(ev.Data, &about)
	h.scope, h.bound = h.eventScope(about.Context), writeBinding{}
}

func (h *hostAPI) leaveEvent() { h.scope, h.bound = "", writeBinding{} }

// eventScope is the cluster an event payload's "context" names, when it is
// the id of a loaded or connected context; "" for a name or an unknown
// reference, which then acts on no cluster.
func (h *hostAPI) eventScope(ref string) string {
	if ref == "" || h.deps.Contexts == nil {
		return ref
	}
	if id, ok := h.deps.Contexts.Resolve(ref); ok {
		return id
	}
	return ""
}

// Close ends every watch. Idempotent.
func (h *hostAPI) Close() {
	h.mu.Lock()
	h.closed = true
	watches := h.watches
	h.watches = map[int64]*pluginWatch{}
	h.mu.Unlock()
	for _, w := range watches {
		w.close()
	}
}

// Register adds the "klados_host" import module to rt.
func (h *hostAPI) Register(rt wazero.Runtime) error {
	b := rt.NewHostModuleBuilder("klados_host")
	// host_log(level i32, msg_ptr i32, msg_len i32)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(h.hostLog),
			[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32},
			[]api.ValueType{}).
		Export("host_log")
	// host_call(method_ptr i32, method_len i32, req_ptr i32, req_len i32) i32:
	// the response length; the guest reads it with host_read_response.
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(h.hostCall),
			[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32},
			[]api.ValueType{api.ValueTypeI32}).
		Export("host_call")
	// host_read_response(buf_ptr i32, buf_len i32)
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(h.hostReadResponse),
			[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32},
			[]api.ValueType{}).
		Export("host_read_response")
	_, err := b.Instantiate(h.ctx)
	return err
}

func (h *hostAPI) hostLog(_ context.Context, mod api.Module, stack []uint64) {
	level, ptr, length := uint32(stack[0]), uint32(stack[1]), uint32(stack[2])
	b, ok := mod.Memory().Read(ptr, min(length, maxLogMessageBytes))
	if !ok {
		return
	}
	log := slox.Error
	if level < 3 {
		log = []logFunc{slox.Debug, slox.Info, slox.Warn}[level]
	}
	h.log.line(log, string(b))
}

func (h *hostAPI) hostCall(ctx context.Context, mod api.Module, stack []uint64) {
	methodPtr, methodLen := uint32(stack[0]), uint32(stack[1])
	reqPtr, reqLen := uint32(stack[2]), uint32(stack[3])
	h.pendingResp = nil
	var resp []byte
	methodBytes, ok := mod.Memory().Read(methodPtr, min(methodLen, 256))
	switch {
	case !ok:
		resp = errorJSON("method name out of bounds")
	case reqLen > maxHostRequestBytes:
		resp = errorJSON(fmt.Sprintf("request exceeds %d bytes", maxHostRequestBytes))
	default:
		var reqBytes []byte
		if reqLen > 0 {
			if reqBytes, ok = mod.Memory().Read(reqPtr, reqLen); !ok {
				resp = errorJSON("request out of bounds")
				break
			}
		}
		resp = h.dispatch(ctx, string(methodBytes), reqBytes)
		if h.onCall != nil {
			h.onCall(string(methodBytes), reqBytes, resp)
		}
	}
	if len(resp) > h.rt.limits.MaxResponseBytes {
		resp = errorJSON(fmt.Sprintf("response exceeds %d bytes", h.rt.limits.MaxResponseBytes))
	}
	h.pendingResp = resp
	stack[0] = uint64(len(resp))
}

func (h *hostAPI) hostReadResponse(_ context.Context, mod api.Module, stack []uint64) {
	bufPtr, bufLen := uint32(stack[0]), uint32(stack[1])
	if len(h.pendingResp) == 0 || bufLen == 0 {
		return
	}
	n := min(uint32(len(h.pendingResp)), bufLen)
	mod.Memory().Write(bufPtr, h.pendingResp[:n])
	h.pendingResp = nil
}

// request is a decoded host call request.
type request struct {
	Context   string         `json:"context"`
	GVR       string         `json:"gvr"`
	Namespace string         `json:"namespace"`
	Name      string         `json:"name"`
	Object    map[string]any `json:"object"`
	Key       string         `json:"key"`
	Value     string         `json:"value"`
	Event     string         `json:"event"`
	WatchID   int64          `json:"watchId"`
	Pod       string         `json:"pod"`
	Container string         `json:"container"`
	Follow    bool           `json:"follow"`
	Previous  bool           `json:"previous"`
	TailLines *int64         `json:"tailLines"`
	Command   []string       `json:"command"`
	// register_template
	Description string `json:"description"`
	Content     string `json:"content"`
	// k8s.patch
	Type        string          `json:"type"`
	Body        json.RawMessage `json:"body"`
	Subresource string          `json:"subresource"`
	// ui.invalidate
	Fn   string          `json:"fn"`
	Args json.RawMessage `json:"args"`
}

func (h *hostAPI) dispatch(ctx context.Context, name string, reqBytes []byte) []byte {
	var req request
	if len(reqBytes) > 0 {
		if err := json.Unmarshal(reqBytes, &req); err != nil {
			return errorJSON("malformed request: " + err.Error())
		}
	}
	if writeMethods[name] && max(len(req.GVR), len(req.Namespace), len(req.name(name)), len(req.Pod)) > maxNameBytes {
		return marshal(h.refused(name, h.scope, request{}, fmt.Errorf("%s refused: it names something longer than %d bytes", name, maxNameBytes)))
	}
	m, ok := h.methods[name]
	if !ok {
		err := errors.New("method not available: " + name)
		if writeMethods[name] {
			h.refused(name, h.scope, req, err)
		}
		return errorJSON(err.Error())
	}
	ctx, done := h.callContext(ctx)
	defer done()
	return marshal(m(ctx, req))
}

func marshal(resp any) []byte {
	b, err := json.Marshal(resp)
	if err != nil {
		return errorJSON(err.Error())
	}
	return b
}

// buildMethods registers only the methods the manifest's permissions grant,
// so an undeclared capability does not exist for the guest at all.
func (h *hostAPI) buildMethods() map[string]method {
	m := map[string]method{}
	verbs := map[string]bool{}
	if h.perms.p != nil {
		for _, rp := range h.perms.p.Resources {
			for _, v := range rp.Verbs {
				verbs[string(v)] = true
			}
		}
	}
	k8s := func(name, verb string, fn func(ctx context.Context, id string, req request) any) {
		if !verbs[verb] {
			return
		}
		m[name] = func(ctx context.Context, req request) any {
			var err error
			if !h.perms.AllowsResource(req.GVR, verb) {
				slox.Warn(h.ctx, "plugin k8s call denied", "plugin", h.rt.name, "method", name, "gvr", req.GVR)
				err = fmt.Errorf("permission denied: %s on %s", verb, req.GVR)
			}
			id := h.scope
			if err == nil {
				id, err = h.contextFor(req)
			}
			switch {
			case err != nil && writeMethods[name]:
				return h.refused(name, id, req, err)
			case err != nil:
				return errResp(err)
			}
			return fn(ctx, id, req)
		}
	}
	if h.deps.K8s != nil {
		k8s("k8s.list", "list", func(ctx context.Context, c string, req request) any {
			items, err := h.deps.K8s.ListRaw(ctx, c, req.GVR, req.Namespace)
			if err != nil {
				return errResp(err)
			}
			return map[string]any{"items": items}
		})
		k8s("k8s.get", "get", func(ctx context.Context, c string, req request) any {
			obj, err := h.deps.K8s.GetRaw(ctx, c, req.GVR, req.Namespace, req.Name)
			if err != nil {
				return errResp(err)
			}
			return map[string]any{"object": obj}
		})
		k8s("k8s.create", "create", func(ctx context.Context, c string, req request) any {
			return h.write(ctx, "k8s.create", c, req, func(ctx context.Context) (map[string]any, error) {
				return h.deps.K8s.Create(ctx, c, req.GVR, req.Namespace, req.Object)
			})
		})
		k8s("k8s.update", "update", func(ctx context.Context, c string, req request) any {
			var err error
			if req.Object, err = heldObject(req.Object, h.held(c, req.GVR, req.Namespace, req.name("k8s.update"))); err != nil {
				return h.refused("k8s.update", c, req, err)
			}
			return h.write(ctx, "k8s.update", c, req, func(ctx context.Context) (map[string]any, error) {
				obj, err := h.deps.K8s.Update(ctx, c, req.GVR, req.Namespace, req.Object)
				if !h.perms.AllowsResource(req.GVR, "get") {
					obj = nil
				}
				return obj, err
			})
		})
		k8s("k8s.delete", "delete", func(ctx context.Context, c string, req request) any {
			return h.write(ctx, "k8s.delete", c, req, func(ctx context.Context) (map[string]any, error) {
				return nil, h.deps.K8s.Delete(ctx, c, req.GVR, req.Namespace, req.Name, h.held(c, req.GVR, req.Namespace, req.Name))
			})
		})
		k8s("k8s.patch", "patch", func(ctx context.Context, c string, req request) any {
			body, err := decodeOutput(req.Body)
			if err != nil {
				return errResp(fmt.Errorf("k8s.patch: the body is no JSON: %w", err))
			}
			p := PatchRequest{
				GVR: req.GVR, Namespace: req.Namespace, Name: req.Name, UID: h.held(c, req.GVR, req.Namespace, req.Name),
				Type: cmp.Or(req.Type, "merge"), Subresource: req.Subresource, Body: body, Allows: h.perms.AllowsResource,
			}
			return h.write(ctx, "k8s.patch", c, req, func(ctx context.Context) (map[string]any, error) { return h.deps.K8s.Patch(ctx, c, p) })
		})
	}
	k8s("k8s.watch", "watch", func(ctx context.Context, c string, req request) any {
		id, err := h.watch(c, req.GVR, req.Namespace)
		if err != nil {
			return errResp(err)
		}
		return map[string]any{"watchId": id}
	})
	if verbs["watch"] {
		m["k8s.unwatch"] = func(_ context.Context, req request) any {
			h.unwatch(req.WatchID)
			return map[string]any{"ok": true}
		}
	}
	if verbs["create"] && h.deps.TemplateRegistry != nil {
		registered := 0
		m["register_template"] = func(_ context.Context, req request) any {
			if !h.perms.AllowsResource(req.GVR, "create") {
				return errResp(fmt.Errorf("permission denied: create on %s", req.GVR))
			}
			if registered++; registered > maxTemplates {
				return errResp(fmt.Errorf("at most %d templates per plugin", maxTemplates))
			}
			h.deps.TemplateRegistry.RegisterPlugin(h.rt.name, resource.Template{
				GVR: req.GVR, Name: req.Name, Description: req.Description, Content: req.Content, Source: "plugin:" + h.rt.name,
			})
			return map[string]any{"ok": true}
		}
	}
	if h.perms.AllowsLogs() && h.deps.LogStreamer != nil {
		// Each has a connection and a buffer until somebody comes for it, or nobody does.
		streams := quota{n: 16, per: 10 * time.Second}
		m["logs.stream"] = func(_ context.Context, req request) any {
			if ok, _ := streams.take(); !ok {
				return errResp(fmt.Errorf("at most %d log streams in %s", streams.n, streams.per))
			}
			c, err := h.contextFor(req)
			if err != nil {
				return errResp(err)
			}
			id, err := h.deps.LogStreamer.StartStream(c, req.Namespace, req.Pod, logs.LogOptions{
				Container: req.Container, Follow: req.Follow, Previous: req.Previous, TailLines: req.TailLines,
			})
			if err != nil {
				return errResp(err)
			}
			return map[string]any{"streamId": id}
		}
	}
	if h.perms.AllowsExec() && h.deps.ExecManager != nil {
		m["exec.open"] = func(ctx context.Context, req request) any {
			req.GVR, req.Name = "core.v1.pods", req.Pod
			c, err := h.contextFor(req)
			if err != nil {
				return h.refused("exec.open", h.scope, req, err)
			}
			if err := h.samePod(ctx, c, req); err != nil {
				return h.refused("exec.open", c, req, err)
			}
			shell := ""
			if len(req.Command) > 0 {
				shell = req.Command[0]
			}
			// An exec session can change the pod: the UI offers no terminal on
			// a read-only cluster either.
			id := ""
			out := h.write(ctx, "exec.open", c, req, func(ctx context.Context) (_ map[string]any, err error) {
				// It passes no gate.
				if err := LetOut(ctx); err != nil {
					return nil, err
				}
				id, err = h.deps.ExecManager.OpenSession(c, req.Namespace, req.Pod, req.Container, shell)
				return nil, err
			})
			if id == "" {
				return out
			}
			return map[string]any{"sessionId": id}
		}
	}
	if h.deps.Invalidate != nil {
		m["ui.invalidate"] = func(_ context.Context, req request) any {
			if h.waited != nil && h.waited.data {
				// It would have itself run again, for good.
				return errResp(errors.New("ui.invalidate refused: " + dataReads))
			}
			if err := h.deps.Invalidate(req.Fn, req.Args); err != nil {
				return errResp(err)
			}
			return map[string]any{"ok": true}
		}
	}
	if h.perms.AllowsEvents() {
		m["event.subscribe"] = func(_ context.Context, req request) any {
			if !slices.Contains(lifecycleEvents, req.Event) {
				return errResp(fmt.Errorf("event %q is not available to plugins", req.Event))
			}
			return map[string]any{"ok": true}
		}
	}
	if h.perms.AllowsStorage() && h.storage != nil {
		st := h.storage
		m["storage.get"] = func(_ context.Context, req request) any {
			val, ok := st.Get(req.Key)
			if !ok {
				return map[string]any{"value": nil, "found": false}
			}
			return map[string]any{"value": val, "found": true}
		}
		m["storage.set"] = func(_ context.Context, req request) any {
			if err := h.keepsSettings("storage.set", req.Key); err != nil {
				return errResp(err)
			}
			if err := st.Set(req.Key, req.Value); err != nil {
				return errResp(err)
			}
			return map[string]any{"ok": true}
		}
		m["storage.delete"] = func(_ context.Context, req request) any {
			if err := h.keepsSettings("storage.delete", req.Key); err != nil {
				return errResp(err)
			}
			if err := st.Delete(req.Key); err != nil {
				return errResp(err)
			}
			return map[string]any{"ok": true}
		}
		m["storage.list"] = func(context.Context, request) any {
			return map[string]any{"keys": st.List()}
		}
		m["settings.get"] = func(context.Context, request) any {
			val, found := st.Get("settings")
			if !found {
				return map[string]any{"value": "{}", "found": false}
			}
			return map[string]any{"value": val, "found": true}
		}
		m["settings.set"] = func(_ context.Context, req request) any {
			if req.Value == "" {
				return errResp(fmt.Errorf("missing 'value'"))
			}
			if err := h.keepsSettings("settings.set", "settings"); err != nil {
				return errResp(err)
			}
			if err := st.Set("settings", req.Value); err != nil {
				return errResp(err)
			}
			return map[string]any{"ok": true}
		}
	}
	return m
}

// keepsSettings refuses a data function to change the plugin's settings: it is
// called again when they are others, for good.
func (h *hostAPI) keepsSettings(method, key string) error {
	if key == "settings" && h.waited != nil && h.waited.data {
		return fmt.Errorf("%s refused: a data function does not change the plugin's settings", method)
	}
	return nil
}

// writeMethods change a cluster; the read-only setting refuses them.
var writeMethods = map[string]bool{"k8s.create": true, "k8s.update": true, "k8s.delete": true, "k8s.patch": true, "exec.open": true}

// write makes a call of the guest that changes the cluster id, unless something
// forbids it, and notes what became of it.
func (h *hostAPI) write(ctx context.Context, method, id string, req request, fn func(context.Context) (map[string]any, error)) any {
	if err := h.refuseWrite(method, id); err != nil {
		return h.refused(method, id, req, err)
	}
	what := req.write(method, id)
	writes := h.writes()
	i, err := writes.add(what)
	if err != nil {
		return errResp(fmt.Errorf("%s refused: %w", method, err))
	}
	if err := ctx.Err(); err != nil {
		// Its caller left, or it has no time left.
		writes.end(i, err)
		return errResp(fmt.Errorf("%s was not sent: %w", method, err))
	}
	obj, err := fn(context.WithValue(ctx, letOutKey{}, func() error { return writes.letOut(i) }))
	writes.end(i, err)
	result := "ok"
	if err != nil {
		result = "error"
	}
	// Not the error: it may quote what was sent.
	slox.Info(h.ctx, "plugin write", "plugin", h.rt.name, "method", method, "context", id, "gvr", what.GVR, "namespace", what.Namespace, "name", what.Name, "result", result)
	switch {
	case err != nil:
		return errResp(err)
	case obj == nil:
		return map[string]any{"ok": true}
	}
	return map[string]any{"object": obj}
}

func (h *hostAPI) refused(method, id string, req request, err error) any {
	what := req.write(method, id)
	what.Refused, what.Ended, what.Err = true, true, err
	_, _ = h.writes().add(what)
	if h.bound.readOnly == enrichReads {
		// Nobody else hears of it, and it was allowed once.
		h.warnRarely("enricher\x00"+method, "plugin enricher tried to change a cluster", "method", method, "context", id, "error", plainMessage(err.Error()))
	}
	return errResp(err)
}

func (h *hostAPI) writes() *Writes {
	if h.waited == nil || h.waited.writes == nil {
		return &Writes{}
	}
	return h.waited.writes
}

func (r request) write(method, id string) HostWrite {
	return HostWrite{Method: method, Context: id, GVR: r.GVR, Namespace: r.Namespace, Name: r.name(method)}
}

// name is that of the object that the method changes: the one in the object only
// where the object is what is sent.
func (r request) name(method string) string {
	if method != "k8s.create" && method != "k8s.update" {
		return r.Name
	}
	m, _ := r.Object["metadata"].(map[string]any)
	name, _ := m["name"].(string)
	return name
}

var errOtherObject = errors.New("it is not the object that the command was run for: another one may have its name by now")

// heldObject is obj, to update only the object with uid.
func heldObject(obj map[string]any, uid string) (map[string]any, error) {
	if uid == "" {
		return obj, nil
	}
	m, _ := obj["metadata"].(map[string]any)
	if has, ok := m["uid"]; ok && has != uid {
		return obj, fmt.Errorf("k8s.update refused: %w", errOtherObject)
	}
	obj, m = maps.Clone(obj), maps.Clone(m)
	m["uid"], obj["metadata"] = uid, m
	return obj, nil
}

// samePod: a shell cannot be held to a UID, so the pod is looked at just before.
func (h *hostAPI) samePod(ctx context.Context, id string, req request) error {
	uid := h.held(id, req.GVR, req.Namespace, req.Pod)
	if uid == "" || h.deps.K8s == nil {
		return nil
	}
	pod, err := h.deps.K8s.GetRaw(ctx, id, req.GVR, req.Namespace, req.Pod)
	if err != nil {
		return fmt.Errorf("exec.open refused: %w", err)
	}
	if m, _ := pod["metadata"].(map[string]any); m["uid"] != uid {
		return fmt.Errorf("exec.open refused: %w", errOtherObject)
	}
	return nil
}

// contextFor is the id of the cluster a call acts on: the one it names, else
// the one of the enricher, command, event or watch callback in progress.
// Outside those (plugin_init) there is none to guess.
func (h *hostAPI) contextFor(req request) (string, error) {
	if req.Context != "" {
		return h.pluginContext(req.Context)
	}
	if h.scope != "" {
		return h.scope, nil
	}
	return "", errors.New(`no cluster context: pass "context"`)
}

func errResp(err error) map[string]string {
	return map[string]string{"error": err.Error()}
}

func errorJSON(msg string) []byte {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return b
}
