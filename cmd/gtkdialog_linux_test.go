//go:build linux && !headless

package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// GIO caches its schema sources on first use, so each environment is probed
// in a fresh copy of the test binary.
func TestSchemaProbeHelper(t *testing.T) {
	if os.Getenv("KLADOS_SCHEMA_PROBE") != "1" {
		t.Skip("helper process")
	}
	fmt.Printf("schema=%v\n", hasGSettingsSchema(fileChooserSchema))
}

func probeSchema(t *testing.T, env ...string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSchemaProbeHelper$", "-test.v")
	cmd.Env = append([]string{"KLADOS_SCHEMA_PROBE=1", "HOME=" + t.TempDir(), "XDG_DATA_HOME=" + t.TempDir()}, env...)
	out, err := cmd.CombinedOutput()
	testza.AssertNoError(t, err, string(out))
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(line, "schema="); ok {
			return v
		}
	}
	t.Fatalf("no probe result in %q", out)
	return ""
}

func TestHasGSettingsSchema_ReportsMissingSchemaWithoutAborting(t *testing.T) {
	dir := gtkSchemaDataDir()
	if !strings.HasPrefix(dir, "/nix/store/") {
		t.Skip("GTK's schemas are in a system directory GIO always reads")
	}
	testza.AssertEqual(t, "false", probeSchema(t, "XDG_DATA_DIRS=/nonexistent"))
}

func TestHasGSettingsSchema_FindsSchemaThroughXDGDataDirs(t *testing.T) {
	dir := gtkSchemaDataDir()
	if dir == "" {
		t.Skip("GTK's schema directory not found next to the GTK library")
	}
	testza.AssertEqual(t, "true", probeSchema(t, "XDG_DATA_DIRS="+dir))
}
