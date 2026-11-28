// Package testenv keeps tests away from the developer's real user directories.
// Every test package calls Main from its TestMain.
package testenv

import (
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
	return m.Run()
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
	}
	for k, v := range env {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	for _, k := range []string{"KUBECONFIG", "DOCKER_CONFIG", "KUBERNETES_SERVICE_HOST"} {
		_ = os.Unsetenv(k)
	}
	xdg.Reload()

	clientcmd.RecommendedConfigDir = filepath.Join(home, clientcmd.RecommendedHomeDir)
	clientcmd.RecommendedHomeFile = filepath.Join(clientcmd.RecommendedConfigDir, clientcmd.RecommendedFileName)
	clientcmd.RecommendedSchemaFile = filepath.Join(clientcmd.RecommendedConfigDir, clientcmd.RecommendedSchemaName)
}
