// Package builtin holds klados' own detail panels that are UI templates
// (docs/BUILTIN_PANELS.md): files of the vocabulary that plugins have, embedded
// in the binary, checked by the same loader and evaluated by the same panel
// manager. A descriptor's detailPanels name them by their id. They have no
// manifest, and nobody can disable them; what they may do is Allows and Opens.
//
// A template that does not load fails TestTemplates, never a start: whoever
// opens its tab is told that klados has no such template.
package builtin

import (
	"embed"
	"slices"
	"sync"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

//go:embed *.yaml fragments/*.yaml
var files embed.FS

// Set is the templates, loaded once.
var Set = sync.OnceValue(func() *ui.Set { return ui.Load(ui.Input{App: files}) })

// Banner is what stands above the tabs of an object of a kind: its own banner, or
// that of every kind.
func Banner(gvr string) string {
	id := ""
	for _, s := range Set().Slots {
		if s.Slot == "detailBanner" && (s.GVR == gvr || s.GVR == "*" && id == "") {
			id = s.ID
		}
	}
	return id
}

// What the templates may do besides reading what the user may read. One that
// does more fails TestTemplatesDoWhatTheyMay, and RunAction refuses it.
var (
	// writes are the kinds that a verb may change, "*" for all: the overview edits
	// labels and annotations.
	writes = map[string][]string{"patch": {"*"}}
	// panels are those of the app that they open.
	panels = []string{"portForward", "logs", "terminal"}
)

// What they have besides, where a plugin has its module: code of the binary
// (internal/services/pluginaction_drain.go and pluginaction_helm.go).
var (
	// Commands are those that an action may run, and whether they change the cluster.
	Commands = map[string]bool{"drain": true, "cancelDrain": false, "helmRollback": true, "helmUninstall": true, "helmTest": true}
	// Functions are the data functions.
	Functions = map[string]types.DataFunction{
		"drain":         {Name: "drain", DependsOn: types.DataFunctionDependsOnObject, Refresh: new("15s")},
		"helmFailed":    {Name: "helmFailed", Refresh: new("1m")},
		"helmRelease":   {Name: "helmRelease", DependsOn: types.DataFunctionDependsOnObject},
		"helmTexts":     {Name: "helmTexts", DependsOn: types.DataFunctionDependsOnObject},
		"helmHooks":     {Name: "helmHooks", DependsOn: types.DataFunctionDependsOnObject},
		"helmPlan":      {Name: "helmPlan", DependsOn: types.DataFunctionDependsOnObject},
		"helmResources": {Name: "helmResources", DependsOn: types.DataFunctionDependsOnObject, Refresh: new("30s")},
	}
)

// Allows is what a manifest's permissions are for a plugin (ui.Permissions).
func Allows(gvr, verb string) bool {
	return slices.Contains([]string{"get", "list", "watch"}, verb) || slices.Contains(writes[verb], gvr) || slices.Contains(writes[verb], "*")
}

// Opens tells whether a template may open that panel of the app.
func Opens(panel string) bool { return slices.Contains(panels, panel) }
