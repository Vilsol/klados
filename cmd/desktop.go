//go:build !headless

package cmd

import (
	"context"
	"crypto/rand"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Vilsol/slox"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/Vilsol/klados/internal/desktop/portal"
	"github.com/Vilsol/klados/internal/fakecluster"
	"github.com/Vilsol/klados/internal/logging"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
)

func init() {
	runDesktop = desktopMain
}

// wailsDesktop implements server.Desktop with real native integrations:
// file dialogs and pop-out OS windows for bottom-panel tabs.
type wailsDesktop struct {
	ctx       context.Context
	app       *application.App
	hub       *server.Hub
	serverURL string
	token     string
	// opening serialises OpenPanelWindow. A window's hooks, on the main thread
	// that it waits for, take mu and never this.
	opening sync.Mutex
	mu      sync.Mutex
	// Panel IDs whose window we are closing ourselves (pop-in). The
	// WindowClosing hook can't tell a programmatic close from the user
	// clicking the X, and emitting panel:closed for a pop-in would close the
	// tab we just restored to the bottom panel.
	popIns map[string]struct{}
	// The main window is closed, or klados quits without a question.
	ended bool
}

// quitTitle is over the question whether klados leaves something half done.
const quitTitle = "Quit now?"

// mayQuit is asked before klados ends in any way, on the main thread. Only macOS has one that closes no window, Cmd+Q:
// the user is asked beside it, with what halfDone says, and klados quits when they agreed.
func (d *wailsDesktop) mayQuit(halfDone func() string, asks func(text string) bool, quit func()) bool {
	d.mu.Lock()
	ended := d.ended
	d.mu.Unlock()
	if ended {
		return true
	}
	text := halfDone()
	if text == "" {
		return true
	}
	go func() {
		if asks(text) {
			d.unasked()
			quit()
		}
	}()
	return false
}

// unasked has klados end without a question from now on.
func (d *wailsDesktop) unasked() {
	d.mu.Lock()
	d.ended = true
	d.mu.Unlock()
}

// The names of the windows; that of a tab goes on with the ID of the tab.
const (
	mainWindow  = "main"
	panelWindow = "panel-"
)

// suppressClose marks panelID's next window close as programmatic.
func (d *wailsDesktop) suppressClose(panelID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.popIns == nil {
		d.popIns = make(map[string]struct{})
	}
	d.popIns[panelID] = struct{}{}
}

// consumeSuppressed reports whether panelID's close was programmatic, clearing
// the mark so a later user-initiated close still emits panel:closed.
func (d *wailsDesktop) consumeSuppressed(panelID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.popIns[panelID]; !ok {
		return false
	}
	delete(d.popIns, panelID)
	return true
}

// suppressed is consumeSuppressed that leaves the mark.
func (d *wailsDesktop) suppressed(panelID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.popIns[panelID]
	return ok
}

func (d *wailsDesktop) BrowseKubeconfigFile() (string, error) {
	return d.openFile("Import Kubeconfig", portal.Filter{Name: "All files", Patterns: []string{"*"}})
}

func (d *wailsDesktop) BrowsePluginFile() (string, error) {
	return d.openFile("Install Plugin", portal.Filter{Name: "Klados plugin archives", Patterns: []string{"*.oci.tar.gz"}})
}

func (d *wailsDesktop) BrowseManifestFile() (string, error) {
	path, err := d.openFile("Open Manifest", portal.Filter{Name: "YAML files", Patterns: []string{"*.yaml", "*.yml"}})
	if err != nil || path == "" {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (d *wailsDesktop) OpenURL(url string) error {
	return openURL(d.app, url)
}

func (d *wailsDesktop) ShowFile(path string) error {
	return showFile(d.app, path)
}

func (d *wailsDesktop) OpenPanelWindow(panelID, title string) error {
	d.opening.Lock()
	defer d.opening.Unlock()

	windowName := panelWindow + panelID

	if existing, ok := d.app.Window.GetByName(windowName); ok {
		existing.Focus()
		return nil
	}

	win := d.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:   windowName,
		Title:  title,
		Width:  800,
		Height: 500,
		URL:    fmt.Sprintf("%s/?panel=%s&%s=%s", d.serverURL, url.QueryEscape(panelID), server.TokenParam, d.token),
	})
	fillsAny(win)

	followPage(d.ctx, win, func() bool { return d.suppressed(panelID) }, nil)
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if d.consumeSuppressed(panelID) {
			return
		}
		d.hub.Emit("panel:closed", panelID)
	})

	win.Show()

	d.mu.Lock()
	ended := d.ended
	d.mu.Unlock()
	if ended {
		return d.ClosePanelWindow(panelID)
	}
	return nil
}

func (d *wailsDesktop) ClosePanelWindow(panelID string) error {
	win, ok := d.app.Window.GetByName(panelWindow + panelID)
	if !ok {
		return nil
	}
	// Mark before closing: Close may run the WindowClosing hook synchronously,
	// and the mark must already be visible to it. Neither call may hold d.mu —
	// the hook takes it too.
	d.suppressClose(panelID)
	win.Close()
	return nil
}

// closePanelWindows closes the windows of tabs, now and any later one: they get what
// they show from the main window, which is closed.
func (d *wailsDesktop) closePanelWindows() {
	d.unasked()
	for _, win := range d.app.Window.GetAll() {
		if panelID, ok := strings.CutPrefix(win.Name(), panelWindow); ok {
			_ = d.ClosePanelWindow(panelID)
		}
	}
}

// desktopMain runs the unified server on loopback and wraps it in a Wails
// window. The webview loads the same SPA over the same transport the hosted
// deployment uses — Wails provides the native window, dialogs, and pop-outs.
func desktopMain(assets embed.FS) (err error) {
	ctx := logging.Setup()
	title := "Klados"
	if fakeClusterSpec != "" {
		stop, err := fakecluster.Start(ctx, fakeClusterSpec, fakeClusterState)
		if err != nil {
			return err
		}
		defer stop()
		title = "Klados - FAKE CLUSTER (synthetic objects)"
	}
	// After fakecluster.Start, which moves the state folder.
	ctx, logFile := logging.ToFile(ctx, "klados")
	defer func() { logFile.Close(err) }()

	cfg, sess, release, err := services.LoadState(ctx)
	if err != nil {
		return err
	}
	defer release()

	caps := server.Capabilities{
		PortForwarding: true,
		OSWindows:      true,
		NativeDialogs:  true,
		Mode:           "desktop",
		LogFile:        logFile.Path(),
	}
	hub := server.NewHub(ctx)
	deps, err := server.Bootstrap(ctx, hub, cfg, sess, caps)
	if err != nil {
		return err
	}
	shutdown := sync.OnceFunc(deps.Shutdown)
	defer shutdown()

	staticAssets, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		return fmt.Errorf("embedded frontend assets missing: %w", err)
	}

	confirmRenderer, exitRenderer := configureWebKitRenderer(ctx)
	defer exitRenderer()

	halfDone := func() string { return services.LeftHalfDone(deps.Plugin.Operations()) }
	var win *application.WebviewWindow
	desktop := &wailsDesktop{ctx: ctx, hub: hub, token: rand.Text()}
	app := application.New(application.Options{
		Name:        "klados",
		Description: "Kubernetes Desktop IDE",
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		ShouldQuit: func() bool {
			return desktop.mayQuit(halfDone, func(text string) bool { return asksToQuit(win, text) }, desktop.app.Quit)
		},
		// A production build of Wails says these to nobody. After a fatal one, which a
		// panic in a callback is too, it exits by itself.
		WarningHandler: func(msg string) { slox.Warn(ctx, "window shell", "warning", msg) },
		ErrorHandler: func(err error) {
			slox.Error(ctx, "window shell", "error", err)
			if _, fatal := errors.AsType[*application.FatalError](err); fatal {
				logFile.Close(errors.New("the window shell failed"))
			}
		},
	})

	desktop.app = app

	authToken := desktop.token
	if os.Getenv("KLADOS_DISABLE_AUTH_TOKEN") == "1" {
		authToken = ""
		slox.Warn(ctx, "KLADOS_DISABLE_AUTH_TOKEN=1: the loopback API accepts requests without the per-launch token; any local process can reach it")
	}

	srv := server.New(ctx, hub, deps, server.Options{
		Addr:         "127.0.0.1:0",
		Assets:       staticAssets,
		Desktop:      desktop,
		LoopbackOnly: true,
		AuthToken:    authToken,
		// Set by `wails3 dev`; routes the frontend through Vite for HMR
		// while the API stays same-origin on the local server.
		DevServerURL: os.Getenv("FRONTEND_DEVSERVER_URL"),
		Capabilities: caps,
	})
	if err := srv.Start(ctx); err != nil {
		return err
	}
	defer func() { _ = srv.Stop() }()
	desktop.serverURL = fmt.Sprintf("http://127.0.0.1:%d", srv.Port())

	var saved session.WindowState
	sess.Read(func(s *session.Session) { saved = s.Window })
	size := openedSize(saved)
	winOpts := application.WebviewWindowOptions{
		Name:            mainWindow,
		Title:           title,
		Width:           size.Width,
		Height:          size.Height,
		DevToolsEnabled: true,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(27, 38, 54),
		URL:              fmt.Sprintf("%s/?%s=%s", desktop.serverURL, server.TokenParam, desktop.token),
	}

	applyWebviewDiagnostics(ctx, &winOpts)

	win = app.Window.NewWithOptions(winOpts)
	win.RegisterHook(events.Linux.WindowLoadFinished, func(*application.WindowEvent) { confirmRenderer() })

	followPage(ctx, win, func() bool { return false }, halfDone)
	win.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		savePlace(win, screensOf(app), sess)
		desktop.closePanelWindows() // Wails ends klados with its last window
	})
	// Quitting runs no hook of a window.
	app.OnShutdown(func() { savePlace(win, screensOf(app), sess) })
	if runtime.GOOS == "darwin" {
		// The process ends inside of app.Run: nothing deferred runs.
		app.OnShutdown(func() {
			_ = srv.Stop()
			shutdown()
			logFile.Close(nil)
		})
	}

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		quitOnSignal(ctx, func() { desktop.unasked(); app.Quit() }, func() { logFile.Close(errors.New("quitting took too long")) })
		reopen(app, win, saved)
	})
	return app.Run()
}

// reopen moves the window, which Wails has put into the middle of a screen, to where it was.
func reopen(app *application.App, win *application.WebviewWindow, saved session.WindowState) {
	// Until it exists it takes no place, and Wails does not say when it does.
	for application.InvokeSyncWithResult(win.NativeWindow) == nil {
		time.Sleep(time.Millisecond)
	}
	fillsAny(win)
	screens := screensOf(app)
	if x, y, ok := openedAt(saved, screens); ok {
		win.SetPosition(x, y)
	}
	if saved.Maximised && len(screens) > 0 {
		win.Maximise()
	}
}

// savePlace keeps where the window is, for the next start.
func savePlace(win shownWindow, screens []application.Rect, sess *session.Session) {
	var saved session.WindowState
	sess.Read(func(s *session.Session) { saved = s.Window })
	saved = placeOf(win, saved, screens)
	sess.Update(func(s *session.Session) { s.Window = saved })
	_ = sess.Save()
}

// quitTimeout is how long klados may take to end after a signal. Helm alone may have
// 15 s of it (services.HelmService.Shutdown).
const quitTimeout = 25 * time.Second

// quitOnSignal has klados end as if the user quit when the session ends or
// something stops it, which would otherwise end the process at once: Wails has a
// handler for that and does not start it. A second signal does end it at once, and
// after quitTimeout it ends with gaveUp.
func quitOnSignal(ctx context.Context, quit, gaveUp func()) {
	received := make(chan os.Signal, 1)
	signal.Notify(received, os.Interrupt, syscall.SIGTERM)
	go func() {
		slox.Info(ctx, "quitting", "signal", (<-received).String())
		signal.Stop(received)
		time.AfterFunc(quitTimeout, func() {
			gaveUp()
			os.Exit(1)
		})
		quit()
	}()
}
