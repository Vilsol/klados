package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// goIn runs the go command in dir, without a network.
func goIn(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local"), env...)
	out, err := cmd.CombinedOutput()
	testza.AssertNoError(t, err, "go "+strings.Join(args, " "), string(out))
	return string(out)
}

func TestPluginInit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pod-health")
	out, status := run(t, newPluginInitCmd(), dir, "--ui")
	testza.AssertEqual(t, 0, status, out)
	out, status = run(t, newPluginCheckCmd(), dir, "--strict")
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, "pod-health 0.1.0: 0 problems, 0 warnings\n2 of 2 templates would load")
	testza.AssertContains(t, out, "It asks for no permissions.")
	out, status = run(t, newPluginTestCmd(), dir)
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, "3 cases passed")

	out, status = run(t, newPluginInitCmd(), dir)
	testza.AssertEqual(t, 1, status)
	testza.AssertContains(t, out, "is not empty")
	for _, args := range [][]string{{"--wasm"}, {"--ui=false"}, {"--wasm", "--sdk", t.TempDir()}, {"--name", "No Name"}} {
		other := filepath.Join(t.TempDir(), "other")
		_, status = run(t, newPluginInitCmd(), append(args, other)...)
		testza.AssertNotEqual(t, 0, status, args)
		_, err := os.Stat(other)
		testza.AssertTrue(t, os.IsNotExist(err))
	}
}

// The plugin with a module builds, and its Go tests run klados over its cases.
func TestPluginInit_Wasm(t *testing.T) {
	sdk, err := filepath.Abs("../sdk/go")
	testza.AssertNoError(t, err)
	dir := filepath.Join(t.TempDir(), "pod-health")
	out, status := run(t, newPluginInitCmd(), dir, "--wasm", "--sdk", sdk)
	testza.AssertEqual(t, 0, status, out)
	goIn(t, dir, nil, "mod", "tidy")
	out = goIn(t, dir, []string{"KLADOS=" + filepath.Join(kladosIn(t), "klados")}, "test", "-v", "./...")
	testza.AssertContains(t, out, "--- PASS: TestPlugin/data/explain/out-of-memory")
	testza.AssertContains(t, out, "--- PASS: TestHealth_Crashing")

	// The Go tests built it.
	out, status = run(t, newPluginCheckCmd(), dir, "--strict")
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, "It asks for no permissions.")
	out, status = run(t, newPluginPreviewCmd(), dir, "--template", "detailTab/health", "--for", "case crashing")
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, "Raise resources.limits.memory")

	// A case that is not what is expected fails the Go test, with what differs.
	write(t, filepath.Join(dir, "testdata/data/explain/unknown/result.yaml"), "[]\n")
	cmd := exec.CommandContext(t.Context(), "go", "test", "-run", "TestPlugin", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "KLADOS="+filepath.Join(kladosIn(t), "klados"))
	failed, err := cmd.CombinedOutput()
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, string(failed), "result.yaml differs (- expected, + got)")
}
