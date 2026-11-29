package loadtest

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

const pluginName = "guest-echo"

// goEnv is the go command's cache locations, read before testenv moves
// HOME, so the guest build reuses the developer's build cache.
var goEnv []string

func goBinary() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}

func captureGoEnv() []string {
	out, err := exec.Command(goBinary(), "env", "-json", "GOCACHE", "GOMODCACHE", "GOPATH").Output()
	if err != nil {
		return nil
	}
	var vals map[string]string
	if json.Unmarshal(out, &vals) != nil {
		return nil
	}
	var env []string
	for k, v := range vals {
		env = append(env, k+"="+v)
	}
	return env
}

// enrichingPlugin builds internal/plugin's test guest, whose default mode
// returns a small map per object (about 1.1 ms per pod), and enriches pods
// with it through the plugin Enrichment, as the app does.
func enrichingPlugin(t *testing.T, e *plugin.Enrichment) *plugin.WasmRuntime {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "plugin", "testdata", "guest"))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "guest.wasm")
	cmd := exec.Command(goBinary(), "build", "-buildmode=c-shared", "-o", target, ".")
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), goEnv...), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the guest: %v\n%s", err, out)
	}
	wasm, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	env := true
	perms := plugin.NewPermissionSet(&types.Permissions{
		Wasi:      &types.WasiPermissions{Env: &env},
		Resources: []types.ResourcePermission{{Version: "v1", Resource: "pods", Verbs: []types.ResourcePermissionVerbsElem{"get"}}},
	})
	rt, err := plugin.NewWasmRuntimeWithLimits(context.Background(), wasm, pluginName, perms, nil, plugin.HostAPIDeps{}, plugin.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	if refused := e.SetPlugin(pluginName, rt, []string{synthetic.GVRPods}, perms); len(refused) > 0 {
		t.Fatalf("refused %v", refused)
	}
	return rt
}
