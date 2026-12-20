// Package gogui is the klados app shell drawn with go-gui: header with
// the cluster switcher and namespace selector, the resizable sidebar, the
// tab strip, the routed content area, the bottom panel, the status bar,
// the command palette, toasts, dialogs, the settings page, keyboard
// shortcuts and themes. All state lives in package shell (the client
// core); this package draws it and maps go-gui's events onto it. Pages
// (the list, the detail view, the terminal ...) come from a Pages the
// application supplies, one instance per tab, kept while the tab lives.
package gogui

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// Page is one tab's or panel tab's content. It is created once and kept
// until its tab closes or navigates elsewhere, so widget state survives
// switching tabs.
type Page interface {
	View(w *gui.Window) gui.View
	Close()
}

// Pages makes the application's pages. Returning nil uses the shell's
// built-in page for the route (home, cluster overview, settings) or a
// placeholder.
type Pages interface {
	Page(s *Shell, tabID int, r shell.Route) Page
	PanelPage(s *Shell, t shell.PanelTab) Page
}

type tabPage struct {
	route shell.Route
	page  Page
}

// Shell is the go-gui half of the app.
type Shell struct {
	App   *shell.App
	Pages Pages
	C     Colors

	w        *gui.Window
	pending  atomic.Bool
	tabPages map[int]tabPage
	panels   map[int]Page
	theme    shell.Tokens
	fontSize int
	timer    *time.Timer
	timerMu  sync.Mutex
	// go-gui command IDs registered for global shortcuts.
	registered []string

	// IDs of focusable text widgets drawn this frame: unmodified
	// shortcuts ("?", "/") do not fire while one of them has focus.
	textIDs map[string]bool
	// Inline errors of settings fields.
	fieldErr map[string]string
	// Typed text of the confirmation dialog.
	confirmText string
	nsFilter    string
	// OnFrame, when set, runs at the start of every view build (the
	// demo's scripted tests step there).
	OnFrame func(w *gui.Window)
	// Readout lines for the status bar (the frame meter).
	Readout func() string
	// Windows other than the main one (pop-outs), for the status bar.
	Extra func() int
}

// New makes the shell over app. Call Attach with the window before it
// runs.
func New(app *shell.App, pages Pages) *Shell {
	s := &Shell{App: app, Pages: pages, tabPages: map[int]tabPage{}, panels: map[int]Page{},
		textIDs: map[string]bool{}, fieldErr: map[string]string{}}
	s.applyTheme()
	return s
}

// Post runs fn on the UI thread; it is shell.New's post.
func (s *Shell) Post(fn func()) {
	if w := s.w; w != nil {
		w.QueueCommand(func(*gui.Window) { fn() })
	}
}

// Redraw asks for a frame from any goroutine; one queued at a time.
func (s *Shell) Redraw() {
	w := s.w
	if w == nil || !s.pending.CompareAndSwap(false, true) {
		return
	}
	w.QueueCommand(func(w *gui.Window) {
		s.pending.Store(false)
		w.UpdateWindow()
	})
}

// Window is the main window.
func (s *Shell) Window() *gui.Window { return s.w }

// WindowCfg is the main window's configuration: size from session.json,
// the view, the key bridge.
func (s *Shell) WindowCfg(title string) gui.WindowCfg {
	wd, ht := 1600, 1000
	if g := s.App.Window; g.W >= 640 && g.H >= 400 {
		wd, ht = g.W, g.H
	}
	return gui.WindowCfg{
		State:   s,
		Title:   title,
		Width:   wd,
		Height:  ht,
		BgColor: s.C.Bg,
		OnInit: func(w *gui.Window) {
			s.w = w
			w.SetView(s.view)
			s.syncCommands()
			// X11 only: a Wayland client cannot place its window.
			if g := s.App.Window; g.X != 0 || g.Y != 0 {
				w.SetPosition(g.X, g.Y)
			}
		},
		OnEvent:        s.onEvent,
		OnCloseRequest: s.onCloseRequest,
		Timings:        true,
	}
}

// Attach records the window (before OnInit, so goroutines can post).
func (s *Shell) Attach(w *gui.Window) { s.w = w }

func (s *Shell) onCloseRequest(w *gui.Window) {
	s.SaveGeometry(w)
	s.CloseAll()
	w.Close()
}

// SaveGeometry records the window's size (and its position where the
// platform tells it: X11, not Wayland) in session.json.
func (s *Shell) SaveGeometry(w *gui.Window) {
	wd, ht := w.WindowSize()
	g := shell.Geometry{W: wd, H: ht}
	if x, y, ok := w.Position(); ok {
		g.X, g.Y = x, y
	}
	s.App.SetWindow(g)
}

// CloseAll closes every page.
func (s *Shell) CloseAll() {
	for id, tp := range s.tabPages {
		tp.page.Close()
		delete(s.tabPages, id)
	}
	for id, p := range s.panels {
		p.Close()
		delete(s.panels, id)
	}
}

func (s *Shell) applyTheme() {
	s.theme = s.App.Theme
	s.fontSize = s.App.FontSize()
	s.C = ColorsOf(s.theme)
	gui.SetTheme(ThemeOf(s.theme, float32(s.fontSize)))
}

// scheduleTick arms one timer for the next toast expiry.
func (s *Shell) scheduleTick(next time.Time) {
	if next.IsZero() {
		return
	}
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(time.Until(next)+10*time.Millisecond, func() {
		s.Post(func() { s.scheduleTick(s.App.Tick()) })
	})
}

// pageFor returns the tab's page, making it when the tab is new or its
// route changed, and closes pages of tabs that are gone.
func (s *Shell) pageFor(t shell.Tab) Page {
	if tp, ok := s.tabPages[t.ID]; ok && tp.route == t.Route {
		return tp.page
	} else if ok {
		tp.page.Close()
	}
	var p Page
	if s.Pages != nil {
		p = s.Pages.Page(s, t.ID, t.Route)
	}
	if p == nil {
		p = s.builtinPage(t.Route)
	}
	s.tabPages[t.ID] = tabPage{route: t.Route, page: p}
	return p
}

func (s *Shell) panelPage(t shell.PanelTab) Page {
	if p, ok := s.panels[t.ID]; ok {
		return p
	}
	var p Page
	if s.Pages != nil {
		p = s.Pages.PanelPage(s, t)
	}
	if p == nil {
		p = viewPage(func(*gui.Window) gui.View { return s.muted("no content for this panel tab", 13) })
	}
	s.panels[t.ID] = p
	return p
}

// PanelPageOf returns an existing panel tab's page (pop-out windows draw
// it), or nil.
func (s *Shell) PanelPageOf(id int) Page { return s.panels[id] }

func (s *Shell) gc() {
	live := map[int]bool{}
	for _, t := range s.App.Tabs {
		live[t.ID] = true
	}
	for id, tp := range s.tabPages {
		if !live[id] {
			tp.page.Close()
			delete(s.tabPages, id)
		}
	}
	plive := map[int]bool{}
	for _, t := range s.App.Panel.Tabs {
		plive[t.ID] = true
	}
	for id, p := range s.panels {
		if !plive[id] {
			p.Close()
			delete(s.panels, id)
		}
	}
}

// viewPage is a Page from a function, with nothing to close.
type viewPage func(*gui.Window) gui.View

func (v viewPage) View(w *gui.Window) gui.View { return v(w) }
func (viewPage) Close()                        {}

// ViewPage wraps a view function as a Page.
func ViewPage(fn func(*gui.Window) gui.View) Page { return viewPage(fn) }

// TextField marks id as a text widget for this frame (see textIDs).
func (s *Shell) TextField(id string) { s.textIDs[id] = true }

// ActivePage is the active tab's page (nil without tabs).
func (s *Shell) ActivePage() Page {
	a := s.App
	if a.ActiveTab < 0 || a.ActiveTab >= len(a.Tabs) {
		return nil
	}
	if tp, ok := s.tabPages[a.Tabs[a.ActiveTab].ID]; ok {
		return tp.page
	}
	return nil
}
