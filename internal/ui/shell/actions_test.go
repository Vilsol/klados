package shell

import (
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/resource"
)

// Every action of a kind is on the page or left out on purpose, and asks what
// the web app asks: change both.
func TestActions_AreTheWebApps(t *testing.T) {
	svelte, err := os.ReadFile("../../../frontend/src/lib/components/panels/ActionsToolbar.svelte")
	testza.AssertNoError(t, err)
	web := string(svelte)
	reg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, resource.RegisterBuiltin(reg, resource.NewEnricherRegistry(), nil))
	used := map[string]bool{"drain": true}
	for _, d := range reg.List() {
		for _, a := range d.Actions {
			_, ok := acts[a.Name]
			testza.AssertTrue(t, ok || a.Name == "drain", a.Name)
			used[a.Name] = true
		}
	}
	testza.AssertLen(t, used, len(acts)+1)
	for name, act := range acts {
		testza.AssertContains(t, web, `case "`+name+`":`)
		testza.AssertTrue(t, strings.Contains(web, act.says), act.says)
	}
}
