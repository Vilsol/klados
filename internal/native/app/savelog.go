package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podlogs"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// saving is a log on its way into a file. It belongs to the window: it goes on
// wherever the user goes.
type saving struct {
	name string
	logs.Written
	stop context.CancelFunc
}

// saveLogs downloads all of the logs that a view shows, from the cluster and not
// from what was read of them, or else saves the lines that there are to see in it.
func (a *App) saveLogs(w *gui.Window, v *podlogs.View, whole bool) {
	of, name := v.Model.Whole()
	if !whole {
		a.sh.SaveText(name, v.Model.Log.ShownText(), chooseFile("Save the log"), func(err error) { a.tell(w, "error", "The log was not saved", err.Error()) })
		return
	}
	if len(of) == 0 {
		return
	}
	ctx, stop := context.WithCancel(a.ctx)
	s := &saving{name: name, stop: stop}
	a.saves = append(a.saves, s)
	end := func() {
		stop()
		a.saves = slices.DeleteFunc(a.saves, func(o *saving) bool { return o == s })
		a.redraw()
	}
	s.stop = func() {
		end()
		a.sh.Say("The download of " + name + " was stopped")
	}
	id := cluster.ContextID(of[0].Pod.Context)
	a.b.SaveLog(ctx, id, of, v.Model.Log.Timestamps(), name, chooseFile("Save the log"), func(w logs.Written) {
		s.Written = w
		a.redraw()
	}, func(path string, w logs.Written, err error) {
		switch end(); {
		case err != nil:
			a.tell(a.w, "error", "The log was not saved", err.Error())
		case path != "":
			says := "Saved to " + shell.AtHome(path) + ": " + written(w)
			if w.Without > 0 {
				says += ", without " + counted(w.Without, "container") + " that the cluster has no log of"
			}
			a.sh.Say(says)
		}
	})
	a.redraw()
}

func written(w logs.Written) string { return counted(int(w.Lines), "line") + ", " + size(w.Bytes) }

func size(bytes int64) string {
	if bytes < 1<<20 {
		return fmt.Sprintf("%d KB", (bytes+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
}

func (a *App) stopSaves(*gui.Window) {
	for _, s := range slices.Clone(a.saves) {
		s.stop()
	}
}

// savesLink says in the status bar how far the downloads are, and stops them.
func (a *App) savesLink(c *look.Colors) (out []gui.View) {
	for i, s := range a.saves {
		says := "Downloading " + s.name
		if s.Lines > 0 {
			says += ": " + written(s.Written)
		}
		out = append(out, look.Small("·  "+says, c.Muted), a.link(fmt.Sprint("status:save-", i), "Stop", "Stop the download of "+s.name, c, s.stop))
	}
	return out
}
