package testenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"k8s.io/client-go/tools/clientcmd"
)

func TestMain(m *testing.M) {
	Main(m)
}

func TestIsolateRedirectsUserDirectories(t *testing.T) {
	home := os.Getenv("HOME")
	testza.AssertTrue(t, strings.Contains(filepath.Base(home), "klados-test-home"), home)

	userHome, err := os.UserHomeDir()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, home, userHome)

	for _, dir := range []string{xdg.ConfigHome, xdg.StateHome, xdg.DataHome, xdg.CacheHome} {
		testza.AssertTrue(t, strings.HasPrefix(dir, home+string(filepath.Separator)), dir)
	}

	cfg, err := xdg.ConfigFile(filepath.Join("klados", "config.json"))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.HasPrefix(cfg, home), cfg)

	testza.AssertEqual(t, "", os.Getenv("KUBECONFIG"))
	for _, p := range clientcmd.NewDefaultClientConfigLoadingRules().Precedence {
		testza.AssertTrue(t, strings.HasPrefix(p, home), p)
	}
}
