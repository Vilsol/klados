package app

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/podshell"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/detail"
	model "github.com/Vilsol/klados/internal/ui/podshell"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// podsGVR is the kind that has shells.
const podsGVR = "core.v1.pods"

// terminalTab is what the terminals of every pod share.
type terminalTab struct {
	shells *podshell.Shells
	view   *podshell.Tab // of the pod on screen, once it was shown
	// come is the pod whose shell the user went to: its terminal gets the
	// keyboard once it is there.
	come realtime.ObjectRef
}

func (a *App) newShells(w *gui.Window) {
	size := 0
	a.svc.Session.Read(func(s *session.Session) { size = s.TerminalFontSize })
	a.term.shells = podshell.New(a.ctx, w, a.b, podshell.Options{
		ID: "object:terminal", Refused: a.noShell, OnLink: a.openLink, FontSize: size,
		Changed:    a.redraw,
		OnGo:       a.goToShell,
		OnFontSize: func(px int) { a.svc.Session.Update(func(s *session.Session) { s.TerminalFontSize = px }) },
	})
}

// noShell is why no shell may be opened in a pod, "" if one may.
func (a *App) noShell(pod realtime.ObjectRef) string {
	if why := a.sh.ReadOnly(); why != "" {
		return why
	}
	return a.sh.Refused(cluster.ContextID(pod.Context), "exec", pod.GVR, realtime.ObjectKey{Namespace: pod.Namespace, Name: pod.Name})
}

// openLink opens a page in the user's browser.
func (a *App) openLink(w *gui.Window, uri string) {
	platform := w.NativePlatformBackend()
	go func() { // it may last as long as the browser
		defer caught.Panic(a.ctx, "opening a link", nil)
		if err := platform.OpenURI(uri); err != nil {
			w.QueueCommand(func(*gui.Window) { a.sh.Say("The link could not be opened: " + err.Error()) })
		}
	}()
}

// terminalShown says whether a terminal is on screen, or what there is to say in
// its place.
func (a *App) terminalShown() bool { return a.page != nil && a.page.on == detail.Terminal }

// shellHasKeys says whether all keys are those of a shell.
func (a *App) shellHasKeys(w *gui.Window) bool {
	return a.terminalShown() && a.term.view.Grabs(w) || a.panelGrabs(w) || a.belowGrabs(w)
}

// termComes says whether the terminal is what the user came to see, and there.
func (a *App) termComes() bool {
	return a.terminalShown() && a.page.o.Ref == a.term.come && a.term.view.HasText()
}

// hasTerminal says whether the open object can have shells.
func (a *App) hasTerminal() bool { return a.page.has(detail.Terminal) }

// showTerminal is for a user who asks for the terminal of the open pod: a shell opens if
// there is none. Where the tab is only that of the object before, or one on the way
// through the tabs, nothing opens by itself.
func (a *App) showTerminal(w *gui.Window) {
	if a.page == nil {
		return
	}
	a.goal = goal{of: a.page.o.ID}
	a.choose(w, detail.Terminal)
	if len(a.page.tabs) == 0 {
		return // the tab opens with the goal, once it is there
	}
	if a.goal.of == a.page.o.ID && a.terminalShown() { // it was open
		a.term.view.Model.Want("")
	}
	a.goal = goal{}
}

// ref is the pod of a shell.
func ref(x *model.Session) realtime.ObjectRef {
	return realtime.ObjectRef{Context: string(x.In.Context), GVR: podsGVR, Namespace: x.In.Namespace, Name: x.In.Pod}
}

// goToShell shows a shell: in the bottom panel if it is there, or else its pod.
func (a *App) goToShell(w *gui.Window, x *model.Session) {
	a.term.shells.Model.Show(x)
	pod := ref(x)
	if x.Docked {
		a.goBelow(w, a.shellsBelow(pod))
		return
	}
	a.chosen[podsGVR] = detail.Terminal
	a.term.come = pod
	a.sh.Go(shell.Place{
		Context: x.In.Context, GVR: podsGVR, Object: shell.ObjectID{GVR: podsGVR, Namespace: x.In.Namespace, Name: x.In.Pod}, Full: a.sh.Place().Full,
	})
	if a.page != nil && a.page.o.Ref == a.term.come {
		a.choose(w, detail.Terminal) // of the page that was open
	}
}

// openShells lists the shells of the window.
func (a *App) openShells(w *gui.Window) {
	var all []shell.Command
	for _, x := range a.term.shells.Model.All() {
		kind, where := "Open", x.Where()
		if x.Ended() {
			kind = "Ended"
		}
		if x.Docked {
			where += ", in the bottom panel"
			if t := a.shellsOf(ref(x)); t != nil && a.windowOf(t.tab) != nil {
				where = strings.TrimSuffix(where, "the bottom panel") + "a window of its own"
			}
		}
		all = append(all, shell.Command{Title: x.Title(), Detail: where, Kind: kind, Do: func() { a.goToShell(w, x) }})
	}
	a.openOverlay(w, overlay{kind: overPalette, palette: a.sh.OpenChoice(all)})
}

func (a *App) hasShells() bool { return len(a.term.shells.Model.All()) > 0 }

// openShellsLink says in the status bar how many shells are open, so that none is
// forgotten, and which logs are downloaded.
func (a *App) openShellsLink(w *gui.Window, c *look.Colors) []gui.View {
	n := a.term.shells.Model.Open()
	if n == 0 {
		return a.savesLink(c)
	}
	says := counted(n, "shell") + " open"
	return append([]gui.View{look.Small("·", c.Muted), a.link("status:shells", says, says+". Go to one", c, func() { a.openShells(w) })}, a.savesLink(c)...)
}
