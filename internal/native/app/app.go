// Package app is the native client's window: navigation, screens, dialogs and
// shortcuts, drawn with go-gui. What does not draw or map events belongs in
// internal/ui, with tests that need no toolkit.
//
// Now it is one window with a placeholder that lists the kubeconfig contexts.
// The shell (N1.7) replaces view.go and takes its data from internal/ui/state;
// until then App reads boot.Services itself, which nothing after it may do.
//
// The widgets go beside this package: internal/native/widgets/list (N1.5) and
// internal/native/widgets/editor (N1.6).
package app

import (
	"context"

	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/boot"
)

const (
	// ID is the Wayland app id and the X11 class: window rules, and later the
	// .desktop file, go by it. The desktop app is "klados".
	ID = "klados-native"
	// Title is the window's title, so that nobody takes this window for the
	// desktop app's.
	Title = "Klados (native preview, read-only)"
	// Mark is what every screen shows.
	Mark = "Native preview, read-only"
)

// App is the client. Its fields belong to the UI goroutine.
type App struct {
	svc      *boot.Services
	title    string
	contexts []cluster.KubeContext
	stop     []func()
}

// Run opens the window and returns once it is closed, by the user or because
// ctx ended, with nothing of the client using svc any more.
func Run(ctx context.Context, svc *boot.Services, title string) {
	a := New(svc, title)
	w := gui.NewWindow(a.WindowCfg())
	defer context.AfterFunc(ctx, w.Close)()
	backend.Run(w)
	a.Close(w)
}

// New is the client over running services. Close ends it.
func New(svc *boot.Services, title string) *App {
	return &App{svc: svc, title: title}
}

// WindowCfg is the main window.
func (a *App) WindowCfg() gui.WindowCfg {
	var size session.WindowState
	a.svc.Session.Read(func(s *session.Session) { size = s.Window })
	return gui.WindowCfg{
		Title:   a.title,
		WMClass: ID,
		Width:   size.Width,
		Height:  size.Height,
		OnInit:  a.init,
	}
}

func (a *App) init(w *gui.Window) {
	gui.SetTheme(gui.ThemeDark)
	a.contexts = a.svc.Cluster.ListContexts()
	// A topic's handler runs where the event is emitted, maybe under the
	// emitter's lock, so it only passes the news on.
	a.stop = append(a.stop, a.svc.Hub.On("kubeconfigs:updated", func([]byte) {
		w.QueueCommand(func(w *gui.Window) {
			a.contexts = a.svc.Cluster.ListContexts()
			w.UpdateWindow()
		})
	}))
	w.SetView(a.view)
}

// Close ends the client after its window w: it hears of no more events, and
// the window's size is kept in session-native.json.
func (a *App) Close(w *gui.Window) {
	for _, stop := range a.stop {
		stop()
	}
	a.stop = nil
	width, height := w.WindowSize()
	a.svc.Session.Update(func(s *session.Session) {
		s.Window = session.WindowState{Width: width, Height: height}
	})
}
