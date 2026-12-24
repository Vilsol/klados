package services

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Vilsol/klados/internal/testenv"
)

// goEnv is the go command's cache and module locations, read before testenv
// moves HOME, so guest builds reuse the developer's build cache.
var goEnv []string

func TestMain(m *testing.M) {
	if os.Getenv(secondEnv) != "" {
		os.Exit(secondKlados()) // on the folders of the test that started it
	}
	if os.Getenv(firstEnv) != "" {
		os.Exit(firstKlados())
	}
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

// buildGuest compiles a test guest from internal/plugin/testdata as a WASI
// reactor with the real SDK into target.
func buildGuest(t *testing.T, name, target string) {
	t.Helper()
	abs, err := filepath.Abs(target)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(goBinary(), "build", "-buildmode=c-shared", "-o", abs, ".")
	cmd.Dir = filepath.Join("..", "plugin", "testdata", name)
	cmd.Env = append(os.Environ(), goEnv...)
	cmd.Env = append(cmd.Env, "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(fmt.Errorf("building %s: %v\n%s", name, err, msg))
	}
}
