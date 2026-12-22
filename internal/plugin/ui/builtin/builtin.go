// Package builtin holds klados' own detail panels that are UI templates
// (docs/BUILTIN_PANELS.md): files of the vocabulary that plugins have, embedded
// in the binary, checked by the same loader and evaluated by the same panel
// manager. A descriptor's detailPanels name them by their id. They have no
// manifest and no permissions to declare, and nobody can disable them.
//
// A template that does not load fails TestTemplates, never a start: whoever
// opens its tab is told that klados has no such template.
package builtin

import (
	"embed"
	"sync"

	"github.com/Vilsol/klados/internal/plugin/ui"
)

//go:embed *.yaml
var files embed.FS

// Set is the templates, loaded once.
var Set = sync.OnceValue(func() *ui.Set { return ui.Load(ui.Input{App: files}) })
