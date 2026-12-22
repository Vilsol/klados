package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The templates of the examples load, and without a warning.
func TestExampleTemplates(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "examples", "plugin-node-annotator")
	m, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	testza.AssertNoError(t, err)
	set := loadPlugin(t, dir, manifest(t, string(m)))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	slots := map[string]bool{}
	for _, s := range set.Slots {
		slots[s.Slot] = true
	}
	for _, slot := range []string{"command", "statusBar", "headerWidget", "sidebarEntry", "page", "overviewCard", "listBanner"} {
		testza.AssertTrue(t, slots[slot], slot)
	}
}
