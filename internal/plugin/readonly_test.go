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
type oneContext struct {
	mu       sync.Mutex
	readOnly bool
}

func (c *oneContext) Resolve(ref string) (string, bool) {
	return ref, ref == "kaaaaaaaaaa"
}

func (c *oneContext) ByName(name string) []string {
	if name == "kind-a" {
		return []string{"kaaaaaaaaaa"}
	}
	return nil
}

func (c *oneContext) Name(id string) string {
	if id == "kaaaaaaaaaa" {
		return "kind-a"
	}
	return ""
}

func (c *oneContext) ReadOnly(string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readOnly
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

func (w *writableK8s) Delete(_ context.Context, c, _, _, _, _ string) error {
	w.note("delete", c)
	return nil
}

func (w *writableK8s) Patch(_ context.Context, c string, _ plugin.PatchRequest) (map[string]any, error) {
	w.note("patch", c)
	return nil, nil
}

func runWriteCommand(t *testing.T, rt *plugin.WasmRuntime, st *plugin.PluginStorage, contextRef string) map[string]string {
	t.Helper()
	st.Delete("write")
	testza.AssertNoError(t, rt.Command(contextRef, "write"))
	waitFor(t, 30*time.Second, "the command's report", func() bool { _, ok := st.Get("write"); return ok })
	v, _ := st.Get("write")
	var got map[string]string
	testza.AssertNoError(t, json.Unmarshal([]byte(v), &got))
	return got
}

// A command runs on a read-only cluster; its writes are refused one by one,
// with an error the plugin sees, and its reads work.
func TestACommandRunsOnAReadOnlyClusterButCannotWrite(t *testing.T) {
	st, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	ps := perms(map[string][]string{"core.v1.configmaps": {"list", "create", "update", "delete"}}, func(p *types.Permissions) { p.Storage = boolPtr(true) })
	contexts := &oneContext{readOnly: true}
	k8s := &writableK8s{}
	rt := newGuest(t, "echo", ps, plugin.HostAPIDeps{K8s: k8s, Contexts: contexts}, plugin.Limits{}, st)

	// The active cluster comes in by id: the command sees the id and the
	// name.
	got := runWriteCommand(t, rt, st, "kaaaaaaaaaa")
	testza.AssertEqual(t, map[string]string{
		"context":     "kaaaaaaaaaa",
		"contextName": "kind-a",
		"list":        "",
		"create":      `k8s.create refused: cluster "kind-a" (kaaaaaaaaaa) is read-only`,
		"update":      `k8s.update refused: cluster "kind-a" (kaaaaaaaaaa) is read-only`,
		"delete":      `k8s.delete refused: cluster "kind-a" (kaaaaaaaaaa) is read-only`,
	}, got)
	testza.AssertEqual(t, 0, len(k8s.writes))

	contexts.mu.Lock()
	contexts.readOnly = false
	contexts.mu.Unlock()
	got = runWriteCommand(t, rt, st, "kaaaaaaaaaa")
	testza.AssertEqual(t, "", got["create"]+got["update"]+got["delete"])
	testza.AssertEqual(t, []string{"create@kaaaaaaaaaa", "update@kaaaaaaaaaa", "delete@kaaaaaaaaaa"}, k8s.writes)
}

// Enrichers get the context id the engine holds.
func TestEnrichersReceiveTheContextID(t *testing.T) {
	rt := newGuest(t, "echo", perms(nil, nil), plugin.HostAPIDeps{Contexts: &oneContext{}}, plugin.Limits{}, nil)
	out, err := rt.Enrich(t.Context(), "kaaaaaaaaaa", "core.v1.pods", podJSON("u1", "web-1", 10))
	testza.AssertNoError(t, err)
	var got map[string]string
	testza.AssertNoError(t, json.Unmarshal(out, &got))
	testza.AssertEqual(t, "kaaaaaaaaaa", got["context"])
}
