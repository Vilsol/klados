package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"
	k8sfake "k8s.io/client-go/kubernetes/fake"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/exec"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// fakeContexts is two loaded contexts named "prod" (ambiguous) and one named
// "dev", by id.
type fakeContexts struct {
	mu       sync.Mutex
	names    map[string]string
	readOnly map[string]bool
}

func newFakeContexts() *fakeContexts {
	return &fakeContexts{
		names:    map[string]string{"kprod000001": "prod", "kprod000002": "prod", "kdev0000001": "dev"},
		readOnly: map[string]bool{},
	}
}

func (f *fakeContexts) Resolve(ref string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.names[ref]
	return ref, ok
}

func (f *fakeContexts) ByName(name string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for _, id := range []string{"kprod000001", "kprod000002", "kdev0000001"} {
		if f.names[id] == name {
			ids = append(ids, id)
		}
	}
	return ids
}

func (f *fakeContexts) Name(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.names[id]
}

func (f *fakeContexts) ReadOnly(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readOnly[id]
}

func (f *fakeContexts) setReadOnly(id string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readOnly[id] = on
}

// recordingK8s records the context of every call and succeeds.
type recordingK8s struct {
	mu    sync.Mutex
	calls []string
}

func (r *recordingK8s) record(verb, c string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, verb+"@"+c)
}

func (r *recordingK8s) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

func (r *recordingK8s) ListRaw(_ context.Context, c, _, _ string) ([]map[string]any, error) {
	r.record("list", c)
	return nil, nil
}

func (r *recordingK8s) GetRaw(_ context.Context, c, _, _, _ string) (map[string]any, error) {
	r.record("get", c)
	return map[string]any{}, nil
}

func (r *recordingK8s) Create(_ context.Context, c, _, _ string, obj map[string]any) (map[string]any, error) {
	r.record("create", c)
	return obj, nil
}

func (r *recordingK8s) Update(_ context.Context, c, _, _ string, obj map[string]any) (map[string]any, error) {
	r.record("update", c)
	return obj, nil
}

func (r *recordingK8s) Delete(_ context.Context, c, _, _, _, uid string) error {
	r.record(strings.TrimSuffix("delete "+uid, " "), c)
	return nil
}

func (r *recordingK8s) Patch(_ context.Context, c string, p PatchRequest) (map[string]any, error) {
	r.record(strings.TrimSuffix("patch "+p.UID, " "), c)
	return nil, nil
}

// connections serves exec and logs: every context of fakeContexts is
// connected.
type connections struct{ c *fakeContexts }

func (p connections) GetConnection(ref string) (*cluster.Connection, error) {
	if p.c.Name(ref) == "" {
		return nil, fmt.Errorf("not connected to %q", ref)
	}
	return &cluster.Connection{Clientset: k8sfake.NewClientset()}, nil
}

// recordingStores records the key of k8s.watch and refuses it.
type recordingStores struct {
	realtime.Stores
	mu   sync.Mutex
	keys []realtime.SourceKey
}

func (s *recordingStores) Acquire(_ context.Context, key realtime.SourceKey) (realtime.Store, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append(s.keys, key)
	return nil, nil, errors.New("recorded")
}

type hostFixture struct {
	h        *hostAPI
	contexts *fakeContexts
	k8s      *recordingK8s
	stores   *recordingStores
	log      *bytes.Buffer
	logMu    *sync.Mutex
}

type lockedBuffer struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (b lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func newHostFixture(t *testing.T) *hostFixture {
	t.Helper()
	f := &hostFixture{contexts: newFakeContexts(), k8s: &recordingK8s{}, stores: &recordingStores{}, log: &bytes.Buffer{}, logMu: &sync.Mutex{}}
	ctx := slox.Into(t.Context(), slog.New(slog.NewJSONHandler(lockedBuffer{f.logMu, f.log}, nil)))
	gvr := types.ResourcePermission{Group: "", Version: "v1", Resource: "configmaps", Verbs: []types.ResourcePermissionVerbsElem{"get", "list", "create", "update", "delete", "watch"}}
	yes := true
	perms := NewPermissionSet(&types.Permissions{Resources: []types.ResourcePermission{gvr}, Exec: &yes, Logs: &yes, BackgroundWrites: &yes})
	conns := connections{f.contexts}
	f.h = newHostAPI(ctx, &WasmRuntime{name: "test-plugin"}, perms, nil, HostAPIDeps{
		K8s:         f.k8s,
		ExecManager: exec.NewManager(conns, ctx),
		LogStreamer: logs.NewStreamer(conns, ctx),
		Stores:      f.stores,
		Contexts:    f.contexts,
	})
	return f
}

func (f *hostFixture) call(t *testing.T, method string, req map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(req)
	testza.AssertNoError(t, err)
	var out map[string]any
	testza.AssertNoError(t, json.Unmarshal(f.h.dispatch(t.Context(), method, b), &out))
	return out
}

func (f *hostFixture) deprecationWarnings() int {
	f.logMu.Lock()
	defer f.logMu.Unlock()
	return strings.Count(f.log.String(), `"msg":"plugin passed a cluster context name`)
}

func k8sReq(c string) map[string]any {
	return map[string]any{"context": c, "gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "object": map[string]any{"metadata": map[string]any{"name": "cm"}}}
}

var k8sMethods = []string{"k8s.list", "k8s.get", "k8s.create", "k8s.update", "k8s.delete"}

func TestHostCallsActOnTheContextID(t *testing.T) {
	f := newHostFixture(t)
	for _, m := range k8sMethods {
		out := f.call(t, m, k8sReq("kprod000002"))
		testza.AssertNil(t, out["error"], m)
	}
	testza.AssertEqual(t, []string{"list@kprod000002", "get@kprod000002", "create@kprod000002", "update@kprod000002", "delete@kprod000002"}, f.k8s.take())
	testza.AssertEqual(t, 0, f.deprecationWarnings())

	f.call(t, "k8s.watch", map[string]any{"context": "kprod000002", "gvr": "core.v1.configmaps"})
	testza.AssertEqual(t, "kprod000002", f.stores.keys[0].Context)
}

func TestAUniqueNameIsAcceptedWithARateLimitedWarning(t *testing.T) {
	f := newHostFixture(t)
	for range 20 {
		out := f.call(t, "k8s.get", k8sReq("dev"))
		testza.AssertNil(t, out["error"])
	}
	calls := f.k8s.take()
	testza.AssertEqual(t, 20, len(calls))
	testza.AssertEqual(t, "get@kdev0000001", calls[0])
	testza.AssertEqual(t, 1, f.deprecationWarnings())
	f.logMu.Lock()
	logged := f.log.String()
	f.logMu.Unlock()
	testza.AssertContains(t, logged, `"plugin":"test-plugin"`)
	testza.AssertContains(t, logged, `"contextName":"dev"`)

	out := f.call(t, "logs.stream", map[string]any{"context": "dev", "pod": "p", "namespace": "default"})
	testza.AssertNil(t, out["error"])
	f.call(t, "k8s.watch", map[string]any{"context": "dev", "gvr": "core.v1.configmaps"})
	testza.AssertEqual(t, "kdev0000001", f.stores.keys[0].Context)
	testza.AssertEqual(t, 1, f.deprecationWarnings())
}

func TestAnAmbiguousOrUnknownReferenceIsAnError(t *testing.T) {
	f := newHostFixture(t)
	for _, m := range k8sMethods {
		out := f.call(t, m, k8sReq("prod"))
		testza.AssertEqual(t, `cluster context name "prod" is ambiguous: several kubeconfig files define it; pass the context id`, out["error"], m)
		out = f.call(t, m, k8sReq("nope"))
		testza.AssertEqual(t, `unknown cluster context "nope"`, out["error"], m)
	}
	for _, m := range []string{"logs.stream", "exec.open", "k8s.watch"} {
		out := f.call(t, m, map[string]any{"context": "nope", "gvr": "core.v1.configmaps", "pod": "p", "namespace": "default"})
		testza.AssertEqual(t, `unknown cluster context "nope"`, out["error"], m)
	}
	testza.AssertEqual(t, 0, len(f.k8s.take()))
	testza.AssertEqual(t, 0, len(f.stores.keys))
}

// The scope (enricher, command or event) is the host's own reference, an id:
// used without a warning. Without one, a call that names no cluster fails:
// there is no cluster to guess.
func TestHostReferencesResolveSilently(t *testing.T) {
	f := newHostFixture(t)
	f.h.scope = "kdev0000001"
	f.call(t, "k8s.get", k8sReq(""))
	testza.AssertEqual(t, []string{"get@kdev0000001"}, f.k8s.take())
	testza.AssertEqual(t, 0, f.deprecationWarnings())
	f.h.scope = ""
	for _, m := range k8sMethods {
		testza.AssertEqual(t, `no cluster context: pass "context"`, f.call(t, m, k8sReq(""))["error"], m)
	}
	testza.AssertEqual(t, 0, len(f.k8s.take()))
}

func TestWritesToAReadOnlyClusterAreRefused(t *testing.T) {
	f := newHostFixture(t)
	f.contexts.setReadOnly("kprod000002", true)
	for _, ref := range []string{"kprod000002", ""} {
		if ref == "" {
			f.h.scope = "kprod000002"
		}
		for _, m := range []string{"k8s.create", "k8s.update", "k8s.delete", "exec.open"} {
			out := f.call(t, m, map[string]any{"context": ref, "gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "pod": "p", "object": map[string]any{}})
			testza.AssertEqual(t, fmt.Sprintf(`%s refused: cluster "prod" (kprod000002) is read-only`, m), out["error"], m, ref)
		}
		for _, m := range []string{"k8s.list", "k8s.get"} {
			testza.AssertNil(t, f.call(t, m, k8sReq(ref))["error"], m)
		}
		testza.AssertNil(t, f.call(t, "logs.stream", map[string]any{"context": ref, "pod": "p", "namespace": "default"})["error"])
	}
	testza.AssertEqual(t, []string{"list@kprod000002", "get@kprod000002", "list@kprod000002", "get@kprod000002"}, f.k8s.take())

	// The other cluster, and the same one once read-only is off.
	f.h.scope = ""
	for _, m := range []string{"k8s.create", "k8s.update", "k8s.delete", "exec.open"} {
		testza.AssertNil(t, f.call(t, m, map[string]any{"context": "kprod000001", "gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "pod": "p", "object": map[string]any{}})["error"], m)
	}
	f.contexts.setReadOnly("kprod000002", false)
	for _, m := range []string{"k8s.create", "k8s.update", "k8s.delete", "exec.open"} {
		testza.AssertNil(t, f.call(t, m, map[string]any{"context": "kprod000002", "gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "pod": "p", "object": map[string]any{}})["error"], m)
	}
	testza.AssertEqual(t, []string{"create@kprod000001", "update@kprod000001", "delete@kprod000001", "create@kprod000002", "update@kprod000002", "delete@kprod000002"}, f.k8s.take())
}

// Without a context directory nothing can say a cluster is writable.
func TestWritesWithoutAContextDirectoryAreRefused(t *testing.T) {
	f := newHostFixture(t)
	f.h.deps.Contexts = nil
	f.h.methods = f.h.buildMethods()
	out := f.call(t, "k8s.delete", k8sReq("kdev0000001"))
	testza.AssertEqual(t, `k8s.delete refused: cannot check whether cluster "kdev0000001" is read-only`, out["error"])
	testza.AssertEqual(t, 0, len(f.k8s.take()))
}

func TestEventPayloadsCarryIDAndName(t *testing.T) {
	c := newFakeContexts()
	cases := map[string]string{
		`{"context":"kdev0000001","namespace":"kube-system"}`: `{"context":"kdev0000001","contextName":"dev","namespace":"kube-system"}`,
		// The id and the name.
		`{"context":"kprod000002","contextName":"prod"}`: `{"context":"kprod000002","contextName":"prod"}`,
		// The id alone.
		`{"context":"kprod000002"}`: `{"context":"kprod000002","contextName":"prod"}`,
		// Gone from the kubeconfig (a removed file): kept as sent. A name
		// is no id: nothing resolves it.
		`{"context":"gone"}`:                          `{"context":"gone","contextName":"gone"}`,
		`{"context":"dev"}`:                           `{"context":"dev","contextName":"dev"}`,
		`{"context":"kgone000001","contextName":"x"}`: `{"context":"kgone000001","contextName":"x"}`,
		// No context: unchanged.
		`{"namespace":"a"}`: `{"namespace":"a"}`,
		`not json`:          `not json`,
	}
	for in, want := range cases {
		testza.AssertEqual(t, want, string(NormalizeEventPayload(c, []byte(in))), in)
	}
}

// An event's payload sets the scope of the handler's calls only with the id
// of a loaded context: a page script can emit any payload, and a name or an
// unknown reference acts on no cluster (review R4).
func TestEventScopeIsAContextIDOrNone(t *testing.T) {
	f := newHostFixture(t)
	testza.AssertEqual(t, "kprod000002", f.h.eventScope("kprod000002"))
	for _, ref := range []string{"prod", "dev", "gone", ""} {
		testza.AssertEqual(t, "", f.h.eventScope(ref), ref)
	}
}

// A k8s.watch event names the watched cluster, which its callback's calls
// act on (review R3).
func TestWatchPayloadNamesItsCluster(t *testing.T) {
	var got map[string]any
	testza.AssertNoError(t, json.Unmarshal(watchPayload(7, "kdev0000001", "SNAPSHOT_BEGIN", nil, ""), &got))
	testza.AssertEqual(t, "kdev0000001", got["context"])
}

// A command writes only to the cluster it was run on: a host call that names
// another cluster is refused while the command runs, reads are not, and the
// same call outside a command is allowed (review R6).
func TestACommandWritesOnlyToItsCluster(t *testing.T) {
	f := newHostFixture(t)
	f.h.setCommand("kprod000001", false)
	for _, m := range []string{"k8s.create", "k8s.update", "k8s.delete", "exec.open"} {
		out := f.call(t, m, map[string]any{"context": "kprod000002", "gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "pod": "p", "object": map[string]any{}})
		testza.AssertEqual(t, fmt.Sprintf(`%s refused: a command run on cluster "prod" (kprod000001) changes only that cluster, not "prod" (kprod000002)`, m), out["error"], m)
	}
	testza.AssertNil(t, f.call(t, "k8s.list", k8sReq("kprod000002"))["error"])
	testza.AssertNil(t, f.call(t, "k8s.create", k8sReq("kprod000001"))["error"])
	testza.AssertNil(t, f.call(t, "k8s.create", k8sReq(""))["error"], "the command's own cluster by its scope")
	f.h.setCommand("", false)
	testza.AssertNil(t, f.call(t, "k8s.create", k8sReq("kprod000002"))["error"])
	testza.AssertEqual(t, []string{"list@kprod000002", "create@kprod000001", "create@kprod000001", "create@kprod000002"}, f.k8s.take())
}

type emptyStore struct{ realtime.Store }

func (emptyStore) Subscribe(realtime.StoreListener) ([]*realtime.Record, func()) {
	return nil, func() {}
}

type emptyStores struct{ realtime.Stores }

func (emptyStores) Acquire(context.Context, realtime.SourceKey) (realtime.Store, func(), error) {
	return emptyStore{}, func() {}, nil
}

// The handler of a k8s.watch event writes only to the watched cluster, and a
// watch a command started on another cluster than its own writes nowhere: a
// command the user ran on one cluster never changes another, through its
// watches either (review N6). Reads stay free.
func TestWatchHandlersWriteOnlyToTheWatchedCluster(t *testing.T) {
	f := newHostFixture(t)
	f.h.deps.Stores = emptyStores{}
	watch := func(c string) *pluginWatch {
		out := f.call(t, "k8s.watch", map[string]any{"context": c, "gvr": "core.v1.configmaps"})
		testza.AssertNil(t, out["error"])
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		return f.h.watches[int64(out["watchId"].(float64))]
	}
	free := watch("kprod000002")
	f.h.setCommand("kprod000001", false)
	own, other := watch("kprod000001"), watch("kprod000002")
	f.h.setCommand("", false)

	in := func(w *pluginWatch, method, c string) any {
		f.h.enterEvent(eventPayload{Name: "k8s.watch", Context: w.context, Command: w.command, ReadOnly: w.readOnly})
		defer f.h.leaveEvent()
		return f.call(t, method, k8sReq(c))["error"]
	}
	testza.AssertNil(t, in(free, "k8s.create", ""), "its own cluster, by the event's scope")
	testza.AssertEqual(t, `k8s.create refused: a handler of a watch on cluster "prod" (kprod000002) changes only that cluster, not "prod" (kprod000001)`, in(free, "k8s.create", "kprod000001"))
	testza.AssertNil(t, in(own, "k8s.delete", "kprod000001"), "a command's watch on its own cluster writes there")
	testza.AssertEqual(t, `k8s.update refused: a handler of a watch on cluster "prod" (kprod000002) that a command run on cluster "prod" (kprod000001) started changes no cluster`, in(other, "k8s.update", ""))
	testza.AssertEqual(t, `k8s.update refused: a handler of a watch on cluster "prod" (kprod000002) that a command run on cluster "prod" (kprod000001) started changes no cluster`, in(other, "k8s.update", "kprod000001"))
	testza.AssertNil(t, in(other, "k8s.list", "kprod000002"), "reads are not bound")
	f.h.setCommand("kprod000001", true)
	const nothing = " refused: the command was declared to change nothing (mutates: false)"
	testza.AssertEqual(t, "k8s.create"+nothing, f.call(t, "k8s.create", k8sReq(""))["error"])
	testza.AssertNil(t, f.call(t, "k8s.list", k8sReq(""))["error"])
	quiet := watch("kprod000001")
	f.h.setCommand("", false)
	testza.AssertEqual(t, "k8s.delete"+nothing, in(quiet, "k8s.delete", "kprod000001"), "nor do the watches it started")
	testza.AssertNil(t, f.call(t, "k8s.create", k8sReq("kprod000001"))["error"], "after the event, nothing is bound")
}

// A plugin that may read Secrets asks for them by their one name: another
// spelling is another kind, or none, and gets to no cluster.
func TestHostAPI_AKindHasOneSpelling(t *testing.T) {
	f := newHostFixture(t)
	secrets := types.ResourcePermission{Version: "v1", Resource: "secrets", Verbs: []types.ResourcePermissionVerbsElem{"get", "list", "create", "update", "delete", "watch"}}
	registry := resource.NewTemplateRegistry()
	deps := f.h.deps
	deps.TemplateRegistry = registry
	h := newHostAPI(f.h.ctx, &WasmRuntime{name: "test-plugin"}, NewPermissionSet(&types.Permissions{Resources: []types.ResourcePermission{secrets}, BackgroundWrites: new(true)}), nil, deps)
	for _, gvr := range append(realtimetest.SecretSpellings, "core.v1.namespaces/default/secrets", "x/../../api.v1.secrets") {
		for _, method := range []string{"k8s.list", "k8s.get", "k8s.create", "k8s.update", "k8s.delete", "k8s.watch", "register_template"} {
			b, _ := json.Marshal(map[string]any{"context": "kdev0000001", "gvr": gvr, "namespace": "default", "name": "db", "object": map[string]any{}})
			got := string(h.dispatch(t.Context(), method, b))
			testza.AssertEqual(t, gvr != "core.v1.secrets", strings.Contains(got, "permission denied"), method+" "+gvr+": "+got)
		}
		reached := len(f.k8s.take()) + len(f.stores.keys)
		f.stores.keys = nil
		testza.AssertEqual(t, gvr == "core.v1.secrets", reached == 6, gvr)
		testza.AssertEqual(t, gvr != "core.v1.secrets", reached == 0, gvr)
	}
}

// A shell of a command opens in the pod that the user saw, not in another one
// that has its name by now.
func TestActionOpensNoShellInAnotherPodOfTheName(t *testing.T) {
	f := newHostFixture(t)
	writes := &Writes{}
	defer f.h.enterWaited("kdev0000001", "", &waited{ctx: t.Context(), target: &Target{GVR: "core.v1.pods", Namespace: "default", Name: "p", UID: "u1"}, writes: writes})()
	out := f.call(t, "exec.open", map[string]any{"namespace": "default", "pod": "p"})
	testza.AssertEqual(t, "exec.open refused: "+errOtherObject.Error(), out["error"])
	testza.AssertTrue(t, writes.List()[0].Refused)
	testza.AssertNil(t, f.call(t, "exec.open", map[string]any{"namespace": "default", "pod": "other"})["error"])
}

// An enricher that writes, as it could once, is told so, and so is the log: which
// plugin it is, and what it tried, once in a while.
func TestEnricherThatWritesIsNamedInTheLog(t *testing.T) {
	f := newHostFixture(t)
	f.h.enterEnrich("kdev0000001")
	for range 3 {
		for _, m := range []string{"k8s.create", "k8s.update", "k8s.delete", "exec.open"} {
			out := f.call(t, m, map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "pod": "p", "object": map[string]any{}})
			testza.AssertEqual(t, m+" refused: an enricher only reads", out["error"])
		}
	}
	f.logMu.Lock()
	defer f.logMu.Unlock()
	testza.AssertEqual(t, 4, strings.Count(f.log.String(), `"msg":"plugin enricher tried to change a cluster"`))
	testza.AssertContains(t, f.log.String(), `"plugin":"test-plugin","method":"k8s.delete","context":"kdev0000001"`)
}
