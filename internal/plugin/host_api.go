package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	Delete(ctx context.Context, contextName, gvr, namespace, name string) error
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
}

// lifecycleEvents are the only events plugins may subscribe to (audit H8:
// subscribing to arbitrary hub topics leaked other resources' objects).
var lifecycleEvents = []string{"cluster:connected", "cluster:disconnected", "cluster:activated", "cluster:deactivated", "namespace:changed"}

const (
	maxHostRequestBytes = 1 << 20
	maxLogMessageBytes  = 4 << 10
	maxWatches          = 16
)

type method func(ctx context.Context, req request) any

type hostAPI struct {
	ctx     context.Context
	rt      *WasmRuntime
	perms   PermissionSet
	storage *PluginStorage
	deps    HostAPIDeps
	methods map[string]method

	// Executor only: the cluster context of the call in progress and the
	// response the guest has not read yet.
	scope string
	// bound limits the writes of the command or watch handler in progress.
	bound       writeBinding
	pendingResp []byte

	mu          sync.Mutex
	watches     map[int64]*pluginWatch
	nextID      int64
	closed      bool
	namesWarned map[string]time.Time
}

func newHostAPI(ctx context.Context, rt *WasmRuntime, perms PermissionSet, storage *PluginStorage, deps HostAPIDeps) *hostAPI {
	h := &hostAPI{ctx: ctx, rt: rt, perms: perms, storage: storage, deps: deps, watches: map[int64]*pluginWatch{}, namesWarned: map[string]time.Time{}}
	h.methods = h.buildMethods()
	return h
}

// setScope sets the context id of the enricher or command call in progress.
func (h *hostAPI) setScope(id string) { h.scope = id }

// setCommand sets the scope of a command, which also bounds its writes to
// that cluster (refuseWrite), or to none; "" ends it.
func (h *hostAPI) setCommand(id string, readOnly bool) {
	h.scope, h.bound = id, writeBinding{command: id, readOnly: readOnly}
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
	msg := string(b)
	switch level {
	case 0:
		slox.Debug(h.ctx, msg, "plugin", h.rt.name)
	case 1:
		slox.Info(h.ctx, msg, "plugin", h.rt.name)
	case 2:
		slox.Warn(h.ctx, msg, "plugin", h.rt.name)
	default:
		slox.Error(h.ctx, msg, "plugin", h.rt.name)
	}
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
}

func (h *hostAPI) dispatch(ctx context.Context, name string, reqBytes []byte) []byte {
	m, ok := h.methods[name]
	if !ok {
		return errorJSON("method not available: " + name)
	}
	var req request
	if len(reqBytes) > 0 {
		if err := json.Unmarshal(reqBytes, &req); err != nil {
			return errorJSON("malformed request: " + err.Error())
		}
	}
	b, err := json.Marshal(m(ctx, req))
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
			if !h.perms.AllowsResource(req.GVR, verb) {
				slox.Warn(h.ctx, "plugin k8s call denied", "plugin", h.rt.name, "method", name, "gvr", req.GVR)
				return errResp(fmt.Errorf("permission denied: %s on %s", verb, req.GVR))
			}
			id, err := h.contextFor(req)
			if err != nil {
				return errResp(err)
			}
			if writeVerbs[verb] {
				if err := h.refuseWrite(name, id); err != nil {
					return errResp(err)
				}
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
			obj, err := h.deps.K8s.Create(ctx, c, req.GVR, req.Namespace, req.Object)
			if err != nil {
				return errResp(err)
			}
			return map[string]any{"object": obj}
		})
		k8s("k8s.update", "update", func(ctx context.Context, c string, req request) any {
			obj, err := h.deps.K8s.Update(ctx, c, req.GVR, req.Namespace, req.Object)
			if err != nil {
				return errResp(err)
			}
			return map[string]any{"object": obj}
		})
		k8s("k8s.delete", "delete", func(ctx context.Context, c string, req request) any {
			if err := h.deps.K8s.Delete(ctx, c, req.GVR, req.Namespace, req.Name); err != nil {
				return errResp(err)
			}
			return map[string]any{"ok": true}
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
		m["register_template"] = func(_ context.Context, req request) any {
			if !h.perms.AllowsResource(req.GVR, "create") {
				return errResp(fmt.Errorf("permission denied: create on %s", req.GVR))
			}
			h.deps.TemplateRegistry.RegisterPlugin(h.rt.name, resource.Template{
				GVR: req.GVR, Name: req.Name, Description: req.Description, Content: req.Content, Source: "plugin:" + h.rt.name,
			})
			return map[string]any{"ok": true}
		}
	}
	if h.perms.AllowsLogs() && h.deps.LogStreamer != nil {
		m["logs.stream"] = func(_ context.Context, req request) any {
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
		m["exec.open"] = func(_ context.Context, req request) any {
			c, err := h.contextFor(req)
			if err != nil {
				return errResp(err)
			}
			// An exec session can change the pod: the UI offers no terminal on
			// a read-only cluster either.
			if err := h.refuseWrite("exec.open", c); err != nil {
				return errResp(err)
			}
			shell := ""
			if len(req.Command) > 0 {
				shell = req.Command[0]
			}
			id, err := h.deps.ExecManager.OpenSession(c, req.Namespace, req.Pod, req.Container, shell)
			if err != nil {
				return errResp(err)
			}
			return map[string]any{"sessionId": id}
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
			st.Set(req.Key, req.Value)
			return map[string]any{"ok": true}
		}
		m["storage.delete"] = func(_ context.Context, req request) any {
			st.Delete(req.Key)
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
			st.Set("settings", req.Value)
			return map[string]any{"ok": true}
		}
	}
	return m
}

// writeVerbs change a cluster; the read-only setting refuses them.
var writeVerbs = map[string]bool{"create": true, "update": true, "delete": true}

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
