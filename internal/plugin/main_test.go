package plugin_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/testenv"
)

// goEnv is the go command's cache and module locations, read before testenv
// moves HOME, so guest builds reuse the developer's build cache instead of
// filling the sandbox.
var goEnv []string

func TestMain(m *testing.M) {
	goEnv = captureGoEnv()
	testenv.Main(m)
}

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

var builds sync.Map

type build struct {
	once sync.Once
	wasm []byte
	err  error
}

// buildWasm compiles the Go module in dir as a WASI reactor with the real
// SDK, once per test binary.
func buildWasm(t testing.TB, dir string) []byte {
	t.Helper()
	useTestCompilationCache()
	v, _ := builds.LoadOrStore(dir, &build{})
	b := v.(*build)
	b.once.Do(func() {
		out, err := os.MkdirTemp("", "klados-guest")
		if err != nil {
			b.err = err
			return
		}
		defer os.RemoveAll(out)
		target := filepath.Join(out, "guest.wasm")
		cmd := exec.Command(goBinary(), "build", "-buildmode=c-shared", "-o", target, ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), goEnv...)
		cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
		if msg, err := cmd.CombinedOutput(); err != nil {
			b.err = fmt.Errorf("building %s: %v\n%s", dir, err, msg)
			return
		}
		b.wasm, b.err = os.ReadFile(target)
	})
	if b.err != nil {
		t.Fatal(b.err)
	}
	return b.wasm
}

var (
	testCacheOnce sync.Once
	testCacheDir  string
)

// useTestCompilationCache keeps the guests compiled once per test binary.
// Runtimes never share a cache, so without a directory every test would
// compile the guest again. It lives in testenv's sandbox, which is resolved
// by now, where klados has it.
func useTestCompilationCache() {
	testCacheOnce.Do(func() {
		testCacheDir = filepath.Join(xdg.CacheHome, "klados", "wasm")
		if err := plugin.SetCompilationCacheDir(testCacheDir); err != nil {
			panic(err)
		}
	})
}

func guestWasm(t testing.TB) []byte {
	return buildWasm(t, filepath.Join("testdata", "guest"))
}
