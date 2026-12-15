package plugin_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
)

// oneContext is a single loaded context "kind-a" with id kaaaaaaaaaa.
type oneContext struct{}

func (c *oneContext) Resolve(ref string) (string, bool) {
	if ref == "kaaaaaaaaaa" || ref == "kind-a" {
		return "kaaaaaaaaaa", true
	}
	return ref, false
}

func (c *oneContext) Ambiguous(string) bool { return false }

func (c *oneContext) Name(id string) string {
	if id == "kaaaaaaaaaa" {
		return "kind-a"
	}
	return ""
}

type writableK8s struct {
	mu     sync.Mutex
	writes []string
}

func (w *writableK8s) note(verb, c string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.writes = append(w.writes, verb+"@"+c)
}

func (w *writableK8s) ListRaw(context.Context, string, string, string) ([]map[string]any, error) {
	return nil, nil
}

func (w *writableK8s) GetRaw(context.Context, string, string, string, string) (map[string]any, error) {
	return map[string]any{}, nil
}

func (w *writableK8s) Create(_ context.Context, c, _, _ string, obj map[string]any) (map[string]any, error) {
	w.note("create", c)
	return obj, nil
}

func (w *writableK8s) Update(_ context.Context, c, _, _ string, obj map[string]any) (map[string]any, error) {
	w.note("update", c)
	return obj, nil
}

func (w *writableK8s) Delete(_ context.Context, c, _, _, _ string) error {
	w.note("delete", c)
	return nil
}

func runWriteCommand(t *testing.T, rt *plugin.WasmRuntime, st *plugin.PluginStorage, contextRef string) map[string]string {
	t.Helper()
	st.Delete("write")
	testza.AssertNoError(t, rt.Command(contextRef, "write"))
	waitFor(t, 10*time.Second, "the command's report", func() bool { _, ok := st.Get("write"); return ok })
	v, _ := st.Get("write")
	var got map[string]string
	testza.AssertNoError(t, json.Unmarshal([]byte(v), &got))
	return got
}

// Commands get the context id and name, whichever reference the host holds.
func TestCommandsReceiveTheContextIDAndName(t *testing.T) {
	st, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	ps := perms(map[string][]string{"core.v1.configmaps": {"list", "create", "update", "delete"}}, func(p *types.Permissions) { p.Storage = boolPtr(true) })
	k8s := &writableK8s{}
	rt := newGuest(t, "echo", ps, plugin.HostAPIDeps{K8s: k8s, Contexts: &oneContext{}}, plugin.Limits{}, st)
	for _, ref := range []string{"kind-a", "kaaaaaaaaaa"} {
		got := runWriteCommand(t, rt, st, ref)
		testza.AssertEqual(t, "kaaaaaaaaaa", got["context"], ref)
		testza.AssertEqual(t, "kind-a", got["contextName"], ref)
	}
}

// Enrichers get the context id, whichever reference the engine holds.
func TestEnrichersReceiveTheContextID(t *testing.T) {
	rt := newGuest(t, "echo", perms(nil, nil), plugin.HostAPIDeps{Contexts: &oneContext{}}, plugin.Limits{}, nil)
	for _, ref := range []string{"kind-a", "kaaaaaaaaaa"} {
		out, err := rt.Enrich(t.Context(), ref, "core.v1.pods", podJSON("u1", "web-1", 10))
		testza.AssertNoError(t, err)
		var got map[string]string
		testza.AssertNoError(t, json.Unmarshal(out, &got))
		testza.AssertEqual(t, "kaaaaaaaaaa", got["context"], ref)
	}
}
