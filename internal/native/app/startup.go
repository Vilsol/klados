package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/Vilsol/slox"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/list"
)

// logStart writes to the debug log when the window first shows the clusters,
// and when a whole list. `mise run native:startup` reads it.
func (a *App) logStart(ctx context.Context) {
	if !slog.Default().Enabled(ctx, slog.LevelDebug) {
		return
	}
	said := map[string]bool{}
	gui.OnPresented = func(*gui.Window, time.Duration) {
		at := ""
		switch {
		case !a.sh.Ready():
		case a.sh.Place().Context == "":
			at = "clusters"
		case a.list != nil && whole(a.list.T):
			at = "list"
		}
		if at != "" && !said[at] {
			said[at] = true
			slox.Debug(ctx, "startup", "at", at)
		}
	}
}

// whole: t is up to date, with every row there is room for.
func whole(t *list.Table) bool {
	missing := false
	t.Rows(func(_ int, _ float32, row *list.Row) { missing = missing || row == nil })
	return t.Total() > 0 && !missing && t.Status().Label == "Live"
}
