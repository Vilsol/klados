package app

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// terminalTab is the tab beside the logs of a pod, and the shells of the window.
type terminalTab struct {
	// on: the user looks at terminals, whatever pod they go to.
	on     bool
	shells *podshell.Shells
	view   *podshell.Tab // of the pod on screen, once it was shown
	// come: the user came to see it, so it gets the keyboard once it is there.
	come bool
}

func (a *App) newShells(w *gui.Window) {
	size := 0
	a.svc.Session.Read(func(s *session.Session) { size = s.TerminalFontSize })
	a.term.shells = podshell.New(a.ctx, w, a.b, podshell.Options{
		ID: "object:terminal", Refused: a.sh.ReadOnly, OnLink: a.openLink, FontSize: size,
		Changed: func() {
			a.openTerminal()
			w.InvalidateLayout()
		},
		OnFontSize: func(px int) { a.svc.Session.Update(func(s *session.Session) { s.TerminalFontSize = px }) },
	})
}

// openLink opens a page in the user's browser.
func (a *App) openLink(w *gui.Window, uri string) {
	platform := w.NativePlatformBackend()
	go func() { // it may last as long as the browser
		if err := platform.OpenURI(uri); err != nil {
			w.QueueCommand(func(*gui.Window) { a.sh.Say("The link could not be opened: " + err.Error()) })
		}
	}()
}

// terminalShown says whether a terminal is on screen, or what there is to say in
// its place.
func (a *App) terminalShown() bool { return a.term.on && a.term.view != nil && a.hasLogs() }

// shellHasKeys says whether all keys are those of a shell.
func (a *App) shellHasKeys(w *gui.Window) bool {
	return a.yaml != nil && a.terminalShown() && a.term.view.Grabs(w)
}

func (a *App) openTerminal() {
	if !a.term.on || a.yaml == nil || !a.hasLogs() {
		return
	}
	if a.term.view == nil {
		o := a.sh.Object()
		a.term.view = a.term.shells.Tab(o.Ctx, o.Ref)
	}
	a.home = a.home || a.termComes()
}

// termComes says whether the terminal is what the user came to see, and there.
func (a *App) termComes() bool {
	return a.term.come && a.yaml != nil && a.terminalShown() && a.term.view.HasText()
}

func (a *App) showTerminal(w *gui.Window) {
	a.term.on, a.term.come, a.logs.on = true, true, false
	if a.openTerminal(); !a.termComes() {
		w.SetFocus(objectPane)
	}
	w.InvalidateLayout()
}

// goToShell shows a pod with a shell of it.
func (a *App) goToShell(w *gui.Window, i int) {
	all := a.term.shells.Model.All()
	if i >= len(all) {
		return
	}
	x := all[i]
	a.term.shells.Model.Show(x)
	a.sh.Go(shell.Place{
		Context: x.In.Context, GVR: podsGVR, Object: shell.ObjectID{GVR: podsGVR, Namespace: x.In.Namespace, Name: x.In.Pod}, Full: a.sh.Place().Full,
	})
	a.showTerminal(w)
}

// openShells lists the shells of the window.
func (a *App) openShells(w *gui.Window) {
	var all []shell.Command
	for i, x := range a.term.shells.Model.All() {
		kind := "Open"
		if x.Ended() {
			kind = "Ended"
		}
		all = append(all, shell.Command{Title: x.Title(), Detail: x.Where(), Kind: kind, Do: func() { a.goToShell(w, i) }})
	}
	a.openOverlay(w, overlay{kind: overPalette, palette: a.sh.OpenChoice(all)})
}

func (a *App) hasShells() bool { return len(a.term.shells.Model.All()) > 0 }

// openShellsLink says in the status bar how many shells are open, so that none is
// forgotten.
func (a *App) openShellsLink(w *gui.Window, c *look.Colors) []gui.View {
	n := a.term.shells.Model.Open()
	if n == 0 {
		return nil
	}
	says := counted(n, "shell") + " open"
	return []gui.View{look.Small("·", c.Muted), a.link("status:shells", says, says+". Go to one", c, func() { a.openShells(w) })}
}
