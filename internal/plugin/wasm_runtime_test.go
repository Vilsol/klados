package plugin_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

// perms grants verbs on GVRs ("core.v1.pods" → get, list) and wasi.env, so
// the test guest learns its mode from its name.
func perms(grants map[string][]string, extra func(*types.Permissions)) plugin.PermissionSet {
	p := &types.Permissions{BackgroundWrites: boolPtr(true), Wasi: &types.WasiPermissions{Env: boolPtr(true)}}
	for gvr, verbs := range grants {
		parts := strings.Split(gvr, ".")
		group := strings.Join(parts[:len(parts)-2], ".")
		if group == "core" {
			group = ""
		}
		rp := types.ResourcePermission{Group: group, Version: parts[len(parts)-2], Resource: parts[len(parts)-1]}
		for _, v := range verbs {
			rp.Verbs = append(rp.Verbs, types.ResourcePermissionVerbsElem(v))
		}
		p.Resources = append(p.Resources, rp)
	}
	if extra != nil {
		extra(p)
	}
	return plugin.NewPermissionSet(p)
}

// slowMachine is the CallTimeout of tests about something other than the call
// timeout: the default 250 ms of wall time is too little for a guest call on
// a loaded machine under -race, and a timeout is a hard failure of its own.
const slowMachine = time.Minute

// newGuest runs the test guest in mode, with slowMachine for a CallTimeout
// the test does not set.
func newGuest(t testing.TB, mode string, ps plugin.PermissionSet, deps plugin.HostAPIDeps, limits plugin.Limits, storage *plugin.PluginStorage) *plugin.WasmRuntime {
	t.Helper()
	if limits.CallTimeout == 0 {
		limits.CallTimeout = slowMachine
	}
	rt, err := plugin.NewWasmRuntimeWithLimits(t.Context(), guestWasm(t), "guest-"+mode, ps, storage, deps, limits)
	testza.AssertNoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

func podJSON(uid, name string, pad int) []byte {
	obj := map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"uid": uid, "name": name, "namespace": "default", "resourceVersion": "1"},
		"spec":     map[string]any{"pad": strings.Repeat("p", pad)},
	}
	b, _ := json.Marshal(obj)
	return b
}

func waitFor(t testing.TB, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEnrichReturnsGuestOutput(t *testing.T) {
	rt := newGuest(t, "echo", perms(nil, nil), plugin.HostAPIDeps{}, plugin.Limits{}, nil)
	out, err := rt.Enrich(t.Context(), "kind-a", "core.v1.pods", podJSON("u1", "web-1", 10))
	testza.AssertNoError(t, err)
	var got map[string]string
	testza.AssertNoError(t, json.Unmarshal(out, &got))
	testza.AssertEqual(t, map[string]string{"uid": "u1", "name": "web-1", "gvr": "core.v1.pods", "context": "kind-a"}, got)
}

// Audit H4: the SDK's bump allocator never freed and trapped at call 69;
// 2,000 calls move 32 MiB through a 24 MiB guest whose old arena held 2 MiB.
func TestAllocatorSurvivesManyLargeCalls(t *testing.T) {
	rt := newGuest(t, "echo", perms(nil, nil), plugin.HostAPIDeps{}, plugin.Limits{MemoryPages: 384}, nil)
	obj := podJSON("u1", "web-1", 16<<10)
	for i := range 2_000 {
		if _, err := rt.Enrich(t.Context(), "", "core.v1.pods", obj); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	active, _ := rt.State()
	testza.AssertTrue(t, active)
}

func TestHostileGuestsAreStopped(t *testing.T) {
	cases := []struct {
		mode   string
		limits plugin.Limits
		calls  int
		reason string
	}{
		{mode: "loop", limits: plugin.Limits{CallTimeout: 100 * time.Millisecond}, calls: 1, reason: "timed out after 100ms"},
		{mode: "alloc", limits: plugin.Limits{MemoryPages: 1024}, calls: 1, reason: "plugin_enrich"},
		{mode: "trap", calls: 1, reason: "plugin_enrich trapped: wasm error: unreachable"},
		{mode: "oversize", calls: 5, reason: "exceeds the size limit"},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			rt := newGuest(t, tc.mode, perms(nil, nil), plugin.HostAPIDeps{}, tc.limits, nil)
			degraded := make(chan string, 1)
			rt.OnDegrade(func(reason string) { degraded <- reason })

			var err error
			for range tc.calls {
				_, err = rt.Enrich(t.Context(), "", "core.v1.pods", podJSON("u1", "web-1", 10))
				testza.AssertNotNil(t, err)
			}
			testza.AssertTrue(t, errors.Is(err, plugin.ErrDegraded), err)

			var stopped string
			select {
			case reason := <-degraded:
				testza.AssertContains(t, reason, tc.reason)
				stopped = reason
			case <-time.After(30 * time.Second):
				t.Fatal("OnDegrade not called")
			}
			active, reason := rt.State()
			testza.AssertFalse(t, active)
			testza.AssertContains(t, reason, tc.reason)

			// A degraded plugin is never called again: the next call fails for
			// the first reason, not for one of its own.
			_, err = rt.Enrich(t.Context(), "", "core.v1.pods", podJSON("u2", "web-2", 10))
			testza.AssertTrue(t, errors.Is(err, plugin.ErrDegraded), err)
			testza.AssertEqual(t, plugin.ErrDegraded.Error()+": "+stopped, err.Error())
		})
	}
}

func TestOversizedResultIsASoftFailure(t *testing.T) {
	rt := newGuest(t, "oversize", perms(nil, nil), plugin.HostAPIDeps{}, plugin.Limits{}, nil)
	_, err := rt.Enrich(t.Context(), "", "core.v1.pods", podJSON("u1", "web-1", 10))
	testza.AssertNotNil(t, err)
	testza.AssertFalse(t, errors.Is(err, plugin.ErrDegraded))
	active, _ := rt.State()
	testza.AssertTrue(t, active)
}

func TestLoopingCommandIsStopped(t *testing.T) {
	rt := newGuest(t, "echo", perms(nil, nil), plugin.HostAPIDeps{}, plugin.Limits{CommandTimeout: 100 * time.Millisecond}, nil)
	testza.AssertNoError(t, rt.Command("", "loop"))
	waitFor(t, 30*time.Second, "degraded", func() bool { active, _ := rt.State(); return !active })
	_, reason := rt.State()
	// Which of the command's guest calls the deadline hits is up to the
	// machine.
	testza.AssertContains(t, reason, "timed out after 100ms")
}

func TestInitDeadline(t *testing.T) {
	// A guest whose init never returns fails the load instead of hanging it.
	_, err := plugin.NewWasmRuntimeWithLimits(t.Context(), loopInitWasm(t), "guest-init", perms(nil, nil), nil, plugin.HostAPIDeps{}, plugin.Limits{InitTimeout: 100 * time.Millisecond})
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "timed out")
}

// Audit H5: plugin_on_event took four parameters in the SDK and two in the
// host, so no event was ever delivered.
func TestEventsReachTheGuest(t *testing.T) {
	st, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	ps := perms(nil, func(p *types.Permissions) { p.Events, p.Storage = boolPtr(true), boolPtr(true) })
	rt := newGuest(t, "echo", ps, plugin.HostAPIDeps{}, plugin.Limits{}, st)
	testza.AssertNoError(t, rt.CallOnEvent("cluster:connected", []byte(`{"context":"kind-a"}`)))
	waitFor(t, 30*time.Second, "event stored", func() bool { _, ok := st.Get("event"); return ok })
	v, _ := st.Get("event")
	testza.AssertEqual(t, `{"context":"kind-a"}`, v)
}

// A host call made while handling a lifecycle event, naming no cluster,
// acts on the event's cluster; outside an enricher, command or event there
// is no cluster to guess, and such a call fails.
func TestEventHandlersActOnTheEventsCluster(t *testing.T) {
	st, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	ps := perms(map[string][]string{"core.v1.configmaps": {"list"}}, func(p *types.Permissions) { p.Events, p.Storage = boolPtr(true), boolPtr(true) })
	rt := newGuest(t, "echo", ps, plugin.HostAPIDeps{K8s: &writableK8s{}, Contexts: &oneContext{}}, plugin.Limits{}, st)
	list := func(payload string) string {
		st.Delete("event-list")
		testza.AssertNoError(t, rt.CallOnEvent("cluster:connected", []byte(payload)))
		waitFor(t, 30*time.Second, "the event's list", func() bool { _, ok := st.Get("event-list"); return ok })
		v, _ := st.Get("event-list")
		return v
	}
	testza.AssertEqual(t, "ok", list(`{"context":"kaaaaaaaaaa","contextName":"kind-a"}`))
	testza.AssertContains(t, list(`{"namespace":"a"}`), "no cluster context")
	testza.AssertContains(t, list(`{"context":"kind-a"}`), "no cluster context", "a name in a payload is no scope")
}

// Permissions are structural: without them the methods do not exist.
func TestUndeclaredMethodsDoNotExist(t *testing.T) {
	rt := newGuest(t, "probe", perms(nil, nil), plugin.HostAPIDeps{K8s: &fakeK8s{}}, plugin.Limits{}, nil)
	out, err := rt.Enrich(t.Context(), "", "core.v1.pods", podJSON("u1", "web-1", 10))
	testza.AssertNoError(t, err)
	var got map[string]string
	testza.AssertNoError(t, json.Unmarshal(out, &got))
	testza.AssertEqual(t, "method not available: storage.get", got["storage"])
	testza.AssertEqual(t, "method not available: k8s.list", got["list"])

	rt = newGuest(t, "probe", perms(map[string][]string{"core.v1.pods": {"list"}}, nil), plugin.HostAPIDeps{K8s: &fakeK8s{}}, plugin.Limits{}, nil)
	out, err = rt.Enrich(t.Context(), "", "core.v1.pods", podJSON("u1", "web-1", 10))
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, json.Unmarshal(out, &got))
	testza.AssertEqual(t, "permission denied: list on core.v1.secrets", got["list"])
}

// loopingCommand starts a command that loops and returns once the guest is in
// it, or once it was stopped before it got there.
func loopingCommand(t *testing.T, limits plugin.Limits) *plugin.WasmRuntime {
	t.Helper()
	st, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	st.Delete("loop") // kept on disk from an earlier test
	rt := newGuest(t, "echo", perms(nil, func(p *types.Permissions) { p.Storage = boolPtr(true) }), plugin.HostAPIDeps{}, limits, st)
	testza.AssertNoError(t, rt.Command("", "loop"))
	waitFor(t, 30*time.Second, "the loop", func() bool {
		_, looping := st.Get("loop")
		active, _ := rt.State()
		return looping || !active
	})
	return rt
}

// returns fails the test if fn does not return.
func returns(t *testing.T, what string, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		testza.AssertNoError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatalf("%s waited for a looping guest", what)
	}
}

func TestCloseStopsALoopingCall(t *testing.T) {
	rt := loopingCommand(t, plugin.Limits{CommandTimeout: 200 * time.Millisecond})
	returns(t, "Close", rt.Close)
	_, err := rt.Enrich(t.Context(), "", "core.v1.pods", podJSON("u1", "web-1", 10))
	testza.AssertNotNil(t, err)
}

// Quitting does not wait for a command in progress (allowed an hour here):
// Abort stops it.
func TestAbortStopsACommandInProgress(t *testing.T) {
	rt := loopingCommand(t, plugin.Limits{CommandTimeout: time.Hour})
	returns(t, "Abort", func() error { return rt.Abort(t.Context()) })
}

func loopInitWasm(t testing.TB) []byte {
	return buildWasm(t, "testdata/loopinit")
}

func TestPluginKey(t *testing.T) {
	for in, want := range map[string]string{"cert-manager": "certManager", "flux": "flux", "a-b-c": "aBC", "node-2": "node2"} {
		testza.AssertEqual(t, want, plugin.PluginKey(in), fmt.Sprint(in))
	}
}
