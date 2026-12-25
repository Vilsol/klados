package author

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const conformance = "../../../testdata/ui-conformance"

// The outline of every model of the conformance suite has what both renderers
// must tell the user (a11y.json).
func TestOutline_SaysWhatRenderersSay(t *testing.T) {
	var models []string
	for _, pattern := range []string{"models/*/*/*/model.json", "render/*/model.json"} {
		files, err := filepath.Glob(filepath.Join(conformance, pattern))
		testza.AssertNoError(t, err)
		models = append(models, files...)
	}
	testza.AssertGreater(t, len(models), 190)
	// What only a drawing has: klados' own words for a control. What is in a host
	// block is klados' own, too.
	own := []string{"Copy", "Reveal", "Hide", "Show", "More", "Remove", "Add", "First rows", "Previous", "Next", "Last rows", "Back", "Cancel", "Close", "Retry", "Search", "Type", "Status", "Reason", "Message", "Last transition", "Last update", "Generation", "Clear", "Key ", "Value ", "Columns", "Details of", "As a list", "Labels", "Annotations"}
	for _, file := range models {
		dir := filepath.Dir(file)
		if strings.HasPrefix(filepath.Base(dir), "host-") {
			continue
		}
		src, err := os.ReadFile(file)
		testza.AssertNoError(t, err)
		out, err := Outline(src)
		testza.AssertNoError(t, err)
		said, err := os.ReadFile(filepath.Join(dir, "a11y.json"))
		if err != nil {
			continue
		}
		var a11y []any
		testza.AssertNoError(t, json.Unmarshal(said, &a11y))
		var walk func(any)
		walk = func(v any) {
			n, ok := v.(node)
			if !ok {
				return
			}
			name := str(n, "name")
			if role := str(n, "role"); slices.Contains([]string{"heading", "button", "link", "tab", "columnheader", "field", "textbox"}, role) &&
				!slices.ContainsFunc(own, func(w string) bool { return strings.HasPrefix(name, w) }) && !strings.Contains(out, name) && !(role == "tab" && strings.Contains(out, strings.TrimRight(name, " 0123456789"))) {
				t.Errorf("%s: %s %q is not in the outline:\n%s", dir, role, name, out)
			}
			if strings.HasPrefix(name, "Events of ") || strings.HasPrefix(name, "Related to ") {
				return // a host block
			}
			for _, c := range list(n, "children") {
				walk(c)
			}
		}
		for _, v := range a11y {
			walk(v)
		}
	}
}
