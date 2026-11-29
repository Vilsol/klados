//go:build !wasip1

package main_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// buildPlugin compiles the plugin the way `mise run build:go` does.
func buildPlugin(t *testing.T) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "plugin.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", out, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building plugin: %v\n%s", err, msg)
	}
	b, err := os.ReadFile(out)
	testza.AssertNoError(t, err)
	return b
}

// stubHost implements the klados_host imports: every host call answers {}
// (storage.get reports nothing stored), and the guest reads it back with
// host_read_response.
func stubHost(ctx context.Context, t *testing.T, rt wazero.Runtime) {
	var pending []byte
	b := rt.NewHostModuleBuilder("klados_host")
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(_ context.Context, _ api.Module, stack []uint64) {
			pending = []byte(`{}`)
			stack[0] = uint64(len(pending))
		}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}).
		Export("host_call")
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(_ context.Context, mod api.Module, stack []uint64) {
			mod.Memory().Write(uint32(stack[0]), pending)
		}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{}).
		Export("host_read_response")
	b.NewFunctionBuilder().
		WithGoModuleFunction(api.GoModuleFunc(func(context.Context, api.Module, []uint64) {}),
			[]api.ValueType{api.ValueTypeI32, api.ValueTypeI32, api.ValueTypeI32}, []api.ValueType{}).
		Export("host_log")
	_, err := b.Instantiate(ctx)
	testza.AssertNoError(t, err)
	wasi_snapshot_preview1.MustInstantiate(ctx, rt)
}

// enrich runs plugin_enrich through the plugin ABI: the host writes one JSON
// request into a plugin_alloc buffer and frees it afterwards; the result is
// a packed (ptr << 32 | len) buffer the host frees after copying it.
func enrich(ctx context.Context, t *testing.T, mod api.Module, req []byte) []byte {
	t.Helper()
	res, err := mod.ExportedFunction("plugin_alloc").Call(ctx, uint64(len(req)))
	testza.AssertNoError(t, err)
	ptr := uint32(res[0])
	testza.AssertTrue(t, mod.Memory().Write(ptr, req))
	res, err = mod.ExportedFunction("plugin_enrich").Call(ctx, uint64(ptr), uint64(len(req)))
	testza.AssertNoError(t, err)
	_, err = mod.ExportedFunction("plugin_free").Call(ctx, uint64(ptr), uint64(len(req)))
	testza.AssertNoError(t, err)
	outPtr, outLen := uint32(res[0]>>32), uint32(res[0])
	out, ok := mod.Memory().Read(outPtr, outLen)
	testza.AssertTrue(t, ok)
	out = append([]byte(nil), out...)
	_, err = mod.ExportedFunction("plugin_free").Call(ctx, uint64(outPtr), uint64(outLen))
	testza.AssertNoError(t, err)
	return out
}

func TestEnricher(t *testing.T) {
	ctx := t.Context()
	rt := wazero.NewRuntime(ctx)
	defer rt.Close(ctx)
	stubHost(ctx, t, rt)

	compiled, err := rt.CompileModule(ctx, buildPlugin(t))
	testza.AssertNoError(t, err)
	mod, err := rt.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName("node-annotator").WithStartFunctions())
	testza.AssertNoError(t, err)
	_, err = mod.ExportedFunction("_initialize").Call(ctx)
	testza.AssertNoError(t, err)
	res, err := mod.ExportedFunction("plugin_init").Call(ctx)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, uint64(0), res[0])

	node := map[string]any{
		"apiVersion": "v1",
		"kind":       "Node",
		"metadata":   map[string]any{"name": "test-node"},
		"spec": map[string]any{"taints": []any{
			map[string]any{"key": "node-role.kubernetes.io/control-plane", "effect": "NoSchedule"},
			map[string]any{"key": "dedicated", "value": "gpu", "effect": "NoSchedule"},
		}},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
	}
	req, err := json.Marshal(map[string]any{"context": "kind-a", "gvr": "core.v1.nodes", "object": node})
	testza.AssertNoError(t, err)

	for range 500 {
		var got map[string]any
		testza.AssertNoError(t, json.Unmarshal(enrich(ctx, t, mod, req), &got))
		testza.AssertEqual(t, map[string]any{"taintCount": float64(2), "readinessSummary": "Ready", "annotationPrefix": "klados.io"}, got)
	}
}
