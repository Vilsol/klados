// Package app is the native client's window, drawn with go-gui: header,
// sidebar, the list of clusters, lists, an object and its YAML, the pickers and
// the status bar. What does not draw or map events is in internal/ui/shell and
// what that builds on, with tests that need no toolkit.
//
// IDs have a ":" so that go-gui takes them as they are, wherever they are.
package app

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/native/fonts"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/list"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/native/widgets/usage"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/session"
	uibackend "github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/bottom"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	// ID is the Wayland app id and the X11 class: window rules, and later the
	// .desktop file, go by it. The desktop app is "klados".
	ID = "klados-native"
	// A window that was never sized, and how small one gets.
	firstWidth, firstHeight = 1280, 800
	minWidth, minHeight     = 480, 320
	mostSize                = 16384 // of what a graphics card draws at once
)

// Mark is what every screen shows, and Title the window's title, so that nobody
// takes this window for the desktop app's, or a client that changes clusters
// for one that does not.
func Mark(writes bool) string {
	if writes {
		return "Native preview, changes clusters"
	}
	return "Native preview, read-only"
}

func Title(writes bool) string {
	return "Klados (" + strings.ToLower(Mark(writes)[:1]) + Mark(writes)[1:] + ")"
}

// App is the client. Its fields belong to the UI goroutine.
type App struct {
	// menuRefused is what the open menu of a row does not offer, and why, as it was
	// known when that menu, by its list and number, was opened.
	menuRefused struct {
		of  *list.List
		n   int
		why map[string]string
	}

	svc   *boot.Services
	net   *safety
	title string
	// locale is what the templates of plugins are asked for.
	locale string

	ctx context.Context // of the window
	end context.CancelFunc
	b   *inproc.Backend
	sh  *shell.Shell

	seen shell.Place
	// home: the keyboard is to go to what is on screen now, once that is drawn.
	home bool
	// lastHome is where it was to go in the last frame, wasHome that it was
	// there.
	lastHome string
	wasHome  bool
	// sent: it is on its way there.
	sent bool

	// The widgets of the list and the object on screen.
	listOf *shell.List
	list   *list.List
	events eventsPage
	// page is the open object, nil for none, and held what stays on screen
	// while it loads. chosen is the tab of each kind, as the user left it.
	page   *page
	pages  int
	held   held
	chosen map[string]string
	// createForms are the forms that plugins have for new objects of a kind.
	createForms func(gvr string) []createForm
	makerPanel  panelOpener                             // nil: the backend's
	tabsOf      func(*resource.Descriptor) []detail.Tab // detail.Tabs
	entering    bool                                    // its tab is to get the keyboard once there is something in it
	yaml        *yamlview.View                          // of page, once it was shown
	goal        goal
	logs        logsTab
	usage       usage.Shown // of the charts of every object
	term        terminalTab
	bottom      *bottom.Panel[*bottomTab]
	below       below
	popped      []*popped // the tabs in windows of their own
	saves       []*saving // the logs that are downloaded
	panels      *panelview.Session
	toasts      tmpl.Toasts
	plugins     *plugins.Store
	manage      *plugins.Manager
	manages     managing
	added       added
	// fontMissed: it was said that no font has some characters.
	fontMissed bool

	w         *gui.Window
	now       func() time.Time
	shortcuts []shortcut
	// logsLeft were open in the bottom panel in the last run, and are not yet.
	logsLeft []session.BottomLog

	overlay overlay
	// names is the list of the namespaces while it is open, below its field, which
	// has the keyboard then; namesBefore had it before, "" for what the screen gives
	// it to by itself. namesOn: the field had the keyboard in the last frame.
	names       *shell.NamespacePicker
	namesBefore string
	namesOn     bool
	// change is asked about, or being done, in a dialog; nil for none.
	change *shell.Change
	// doing are those that were begun without a question, until they end.
	doing []*shell.Change
	// more is the menu of the actions that the toolbar has no room for.
	more look.Menu
	// toSize: the dialog's field for a size is to get the keyboard once it is
	// there.
	toSize bool
	// dialog is that of a template, nil for none.
	dialog *dialog
	// draft is a manifest that is applied, or an object that is created, nil for
	// none.
	draft *draft
	// question is asked about an edit, nil for none.
	question *question
	// waiting is one to ask once change is over.
	waiting *question
	prefs   settingsPage
	// sheet is a small dialog with fields, nil for none.
	sheet *sheet
	// forwardAt is the row of the port-forwards that the keys are at.
	forwardAt shell.Cursor
	// clusters is the list of them.
	clusters               clusterList
	sideWidth, objectWidth float32
	// overThere: the sidebar is shown over a window too narrow for it.
	overThere bool
	grip      string // what is being dragged
	// gripped was pressed last, at grippedAt.
	gripped   string
	grippedAt time.Time
	// room is that of the list and the object, which the sidebar leaves.
	room float32
}

// Run opens the window and returns once it is closed, by the user or because
// ctx ended, with nothing of the client using svc any more.
func Run(ctx context.Context, svc *boot.Services, title string) {
	a := New(svc, title)
	a.locale = boot.Locale(os.Getenv)
	w := gui.NewWindow(a.WindowCfg())
	defer context.AfterFunc(ctx, w.Close)()
	a.logStart(ctx)
	backend.RunApp(gui.NewApp(), w) // until this window closes, whatever others there are
	a.Close(w)
}

// New is the client over running services. Close ends it.
func New(svc *boot.Services, title string) *App {
	a := &App{svc: svc, title: title, locale: "en", home: true, chosen: map[string]string{}, tabsOf: detail.Tabs, panels: panelview.NewSession(), now: time.Now}
	a.net = a.newNet()
	return a
}

// WindowCfg is the main window.
func (a *App) WindowCfg() gui.WindowCfg {
	var size session.WindowState
	a.svc.Session.Read(func(s *session.Session) { size = s.Window })
	if size.Width < minWidth || size.Height < minHeight || max(size.Width, size.Height) > mostSize {
		size.Width, size.Height = firstWidth, firstHeight
	}
	return a.net.contain(gui.WindowCfg{
		Title:     a.title,
		WMClass:   ID,
		Width:     size.Width,
		Height:    size.Height,
		MinWidth:  minWidth,
		MinHeight: minHeight,
		OnInit:    a.init,
		OnEvent:   a.onEvent,

		OnCloseRequest: a.net.quitOf(a.quit),
	})
}

func (a *App) init(w *gui.Window) {
	a.w, a.net.w = w, w
	caught.OnPanic(a.tellOf)
	slox.Debug(a.svc.App.Ctx(), "startup", "at", "window")
	gui.SetTheme(look.ThemeDark)
	post := func(fn func()) { w.QueueCommand(func(*gui.Window) { fn() }) }
	ctx, end := context.WithCancel(a.svc.App.Ctx())
	a.ctx, a.end = ctx, end
	a.b = inproc.New(a.svc, post)
	a.dress(w)
	fonts.OnMissing(func(kind string) { a.missesFont(w, kind) })
	a.sh = shell.New(ctx, a.b, post, shell.Options{
		RowHeight: look.Room(list.RowHeight), CompactRowHeight: look.Room(list.CompactRowHeight), Gutter: list.Gutter,
		Changed:   func() { a.changed(w) },
		Stay:      func(again func()) bool { return a.stays(w, again) },
		Leftovers: func(l *shell.Leftovers) { a.tellLeftovers(w, l) },
		Columns: func(gvr string) []panelview.PluginColumn {
			if a.plugins == nil {
				return nil
			}
			return a.plugins.Columns(gvr)
		},
		Tab:          a.tabToKeep,
		OpenForward:  func(f uibackend.Forward) { a.openLink(w, shell.ForwardURL(f)) },
		ForwardEnded: func(f uibackend.Forward) { a.forwardEnded(w, f) },
		News: func(l *shell.List) {
			if l == a.listOf && a.list != nil {
				a.list.Changed(w)
				a.eventsNews(w)
			}
		},
	})
	a.followPlugins(w)
	a.newSide()
	a.newShells(w)
	a.newBottom()
	a.newRestore()
	a.commands(w)
	a.b.OnTopics(ctx, []string{"config:followed"}, func(realtime.TopicEvent) { a.settingsFollowed(w) })
	w.SetView(a.net.view(a.view))
	a.tellDrawing(w)
}

// missesFont says once that text on screen has characters that no font can draw.
func (a *App) missesFont(w *gui.Window, kind string) {
	if a.fontMissed {
		return
	}
	a.fontMissed = true
	slox.Warn(a.ctx, "no font on this system has some of the characters to be drawn", "first", kind)
	// This is in the middle of a frame.
	w.QueueCommand(func(w *gui.Window) {
		a.tell(w, "warn", "Some characters cannot be shown", "No font on this system has them; the first were of the kind: "+kind+". Install fonts that do, such as Noto Sans CJK or Noto Color Emoji, and start klados again.")
	})
}

// changed makes the widgets those of what is on screen.
func (a *App) changed(w *gui.Window) {
	if a.sh == nil {
		return
	}
	if a.change != nil && a.change.Clean() {
		a.leaveChange(w)
	}
	a.ended(w)
	a.slotsChanged()
	if l := a.sh.List(); l != a.listOf || (l != nil && a.list == nil && l.Table != nil) {
		if a.list != nil {
			a.list.Close()
			a.list = nil
		}
		if a.listOf = l; l != nil && l.Table != nil {
			opt := list.Options{ID: listID, Label: a.sh.Label(l.GVR), OnOpen: a.openRow, OnColumns: a.openColumns, Menu: a.rowMenu, OnMenu: a.onRowMenu, OnCell: a.onPluginCell, Facets: l.Facets}
			if l.Events != nil {
				opt.Box = eventsText
			} else {
				opt.Tools = a.listTools
			}
			a.list = list.New(l.Table, opt)
			a.list.Changed(w)
		}
	}
	a.showPage(w)
	a.markOpened()
	if p := a.sh.Place(); p != a.seen {
		if a.arrived(w, a.seen, p); a.seen.Context != p.Context {
			a.dress(w) // the cluster may have an accent of its own
		}
		a.seen = p
	}
	a.comeBackBelow(w)
	a.sh.Keep()
	a.redraw()
}

// markOpened has the row of the open object stand out. One that was clicked does by
// itself, until it is known whether the user stays with another object.
func (a *App) markOpened() {
	switch l := a.listOf; {
	case l == nil || l.Table == nil:
	case a.page == nil:
		l.Table.SetOpened("")
	case a.page.o.ID.GVR == l.GVR && a.page.o.Seen.Record != nil:
		l.Table.SetOpened(a.page.o.Seen.Record.UID)
	}
}

// Close ends the client after its window w: first what is on screen, then the
// backend. The window's size is kept in session-native.json.
func (a *App) Close(w *gui.Window) {
	caught.OnPanic(nil)
	if a.sh != nil {
		a.sh.Keep()
		a.keepBelow()
	}
	if a.list != nil {
		a.list.Close()
	}
	if a.dialog != nil {
		a.dialog.close()
	}
	if a.draft != nil {
		a.draft.end()
	}
	if a.page != nil {
		a.page.close()
	}
	for _, p := range slices.Clone(a.added.shown) {
		p.close()
	}
	a.release()
	if a.end != nil {
		a.end()
		a.b.Close()
	}
	width, height := w.WindowSize()
	a.svc.Session.Update(func(s *session.Session) {
		s.Window = session.WindowState{Width: width, Height: height}
	})
}
