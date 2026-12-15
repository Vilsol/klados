package main

import (
	"errors"
	"fmt"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/editor"
	"github.com/Vilsol/klados/spikes/nativeui/editor/schema"
)

// installSchema wires completion, hover and validation for the open
// object's kind, from the schema klados' schema service built.
func (a *App) installSchema(w *gui.Window, k kindInfo, m map[string]any) {
	sch := schema.New(m)
	if sch == nil {
		a.schema = "schema: empty"
		return
	}
	a.ed.SetCompleter(&schema.Completer{Default: sch})
	a.sess.SetLinter(func(text string) ([]editor.Diagnostic, error) {
		return schema.Validate(text, func(string, string) *schema.Schema { return sch })
	})
	a.sess.Lint(a.ed.Wake)
	a.schema = "schema: " + k.Kind
}

// lintStatus describes validation for the status bar.
func (a *App) lintStatus() string {
	switch {
	case errors.Is(a.sess.LintErr, schema.ErrTooLarge):
		return fmt.Sprintf("not validated (over %d MB)", schema.MaxValidateBytes>>20)
	case a.sess.LintTime > 0:
		return fmt.Sprintf("validated in %.1f ms", float64(a.sess.LintTime.Microseconds())/1000)
	}
	return ""
}
