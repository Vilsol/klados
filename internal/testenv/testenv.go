// Package testenv keeps tests away from the developer's real user directories.
// Every test package calls Main from its TestMain.
package testenv

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/adrg/xdg"
	"k8s.io/client-go/tools/clientcmd"
)

func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	home, err := os.MkdirTemp("", "klados-test-home")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(home)
	Isolate(home)
	if err := sharePlugins(os.Getenv("KLADOS_TEST_WASM")); err != nil {
		panic(err)
	}
	return m.Run()
}

// sharePlugins keeps the compiled plugins in dir for every test binary that is
// told of it: with the race detector each takes half a minute to compile.
func sharePlugins(dir string) error {
	if dir == "" {
		return nil
	}
	cache := filepath.Join(xdg.CacheHome, "klados")
	return errors.Join(os.MkdirAll(dir, 0o700), os.MkdirAll(cache, 0o700), os.Symlink(dir, filepath.Join(cache, "wasm")))
}

// Isolate points HOME, the XDG base directories and the kubeconfig defaults at
// home. xdg and clientcmd resolve their paths at package init, before TestMain,
// so both are refreshed here.
func Isolate(home string) {
	env := map[string]string{
		"HOME":            home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
		"XDG_DATA_HOME":   filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(home, ".cache"),
		// Keeps tests off the user's session bus (a portal call there opens a
		// dialog on their screen) and out of XDG_RUNTIME_DIR/bus, which D-Bus
		// clients fall back to when the address is unset.
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(home, "no-session-bus"),
		"XDG_RUNTIME_DIR":          filepath.Join(home, "runtime"),
	}
	for k, v := range env {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	for _, k := range []string{"KUBECONFIG", "DOCKER_CONFIG", "KUBERNETES_SERVICE_HOST", "DISPLAY", "WAYLAND_DISPLAY", "XDG_SESSION_TYPE"} {
		_ = os.Unsetenv(k)
	}
	xdg.Reload()

	clientcmd.RecommendedConfigDir = filepath.Join(home, clientcmd.RecommendedHomeDir)
	clientcmd.RecommendedHomeFile = filepath.Join(clientcmd.RecommendedConfigDir, clientcmd.RecommendedFileName)
	clientcmd.RecommendedSchemaFile = filepath.Join(clientcmd.RecommendedConfigDir, clientcmd.RecommendedSchemaName)
}
