package app

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/bottom"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// IDs of what can have the keyboard.
const (
	listID     = "list:kind"
	yamlID     = "object:yaml"
	logsID     = "object:logs"
	driftID    = "object:drift"
	sideID     = "side:rows"
	sideFilter = "side:filter"
	clusterID  = "clusters:rows"
	clusterBox = "clusters:filter"
	pageButton = "page:connect"
	pageID     = "page:message"
	objectPane = "object:pane"
	inputID    = "over:input"
	helpID     = "over:help"
)

// command is something the window does, from a key, the palette or both.
type command struct {
	title string
	keys  string // as the help writes them
	key   gui.Shortcut
	do    func(*gui.Window)
	// when says whether there is something to do; nil is always.
	when func() bool
	// anywhere: also while a picker is open. inDialog: also in a dialog.
	anywhere, inDialog bool
}

func ctrl(k gui.KeyCode) gui.Shortcut { return gui.Shortcut{Key: k, Modifiers: gui.ModCtrl} }
func alt(k gui.KeyCode) gui.Shortcut  { return gui.Shortcut{Key: k, Modifiers: gui.ModAlt} }

func (a *App) commandList() []command {
	inCluster := func() bool { return a.sh.Place().Context != "" }
	return []command{
		{title: "Find a kind, a cluster or a command", keys: "Ctrl+K", key: ctrl(gui.KeyK), anywhere: true, do: a.togglePalette},
		{title: "Switch cluster", keys: "Alt+C", key: alt(gui.KeyC), do: a.openSwitcher},
		{title: "Choose namespaces", keys: "Alt+N", key: alt(gui.KeyN), when: inCluster, do: a.openNamespaces},
		{title: "Make the namespace a favourite, or no longer", keys: "Ctrl+D", key: ctrl(gui.KeyD), anywhere: true, when: func() bool { return a.atNamespace() != "" }, do: func(*gui.Window) { a.sh.ToggleFavorite(a.atNamespace()) }},
		{title: "Choose or save a filter", keys: "Alt+F", key: alt(gui.KeyF), when: func() bool { return a.listShown() && a.stream() == nil }, do: a.openFilters},
		{title: "Rename the saved filter", keys: "F2", key: gui.Shortcut{Key: gui.KeyF2}, anywhere: true, when: a.onOwnFilter, do: a.renameFilter},
		{title: "Delete the saved filter", keys: "Shift+Delete", key: gui.Shortcut{Key: gui.KeyDelete, Modifiers: gui.ModShift}, anywhere: true, when: a.onOwnFilter, do: a.deleteFilter},
		{title: "Choose columns", keys: "Alt+O", key: alt(gui.KeyO), when: a.listShown, do: a.openColumns},
		{title: "Create an object", keys: "Ctrl+N", key: ctrl(gui.KeyN), when: a.kindsKnown, do: a.openCreate},
		{title: "Apply a manifest", keys: "Ctrl+O", key: ctrl(gui.KeyO), when: a.kindsKnown, do: a.openApply},
		{title: "Show the list of clusters", keys: "Alt+Home", key: alt(gui.KeyHome), do: func(*gui.Window) { a.sh.Go(shell.Place{}) }},
		{title: "Go back", keys: "Alt+Left", key: alt(gui.KeyLeft), when: func() bool { return a.sh.CanGoBack() }, do: func(*gui.Window) { a.sh.Back() }},
		{title: "Go forward", keys: "Alt+Right", key: alt(gui.KeyRight), when: func() bool { return a.sh.CanGoForward() }, do: func(*gui.Window) { a.sh.Forward() }},
		{title: "Show or hide the sidebar", keys: "Ctrl+B", key: ctrl(gui.KeyB), when: inCluster, do: a.toggleSidebar},
		{title: "Give the object, or the bottom panel, all the room, or take it back", keys: "Alt+Enter", key: alt(gui.KeyEnter), when: func() bool { return a.sh.Object() != nil || a.canSizeBottom() }, do: func(w *gui.Window) {
			if a.inBottom() && a.canSizeBottom() {
				a.wholeBottom(w)
			} else {
				a.sh.SetFull(!a.sh.Place().Full)
			}
		}},
		{title: "Edit the YAML of the object, or stop editing it", keys: "Ctrl+E", key: ctrl(gui.KeyE), when: a.canEdit, do: a.editYAML},
		{title: "Show the logs of the pod, or what was there before", keys: "Alt+L", key: alt(gui.KeyL), when: a.hasLogs, do: func(w *gui.Window) { a.showLogs(w, !a.logsShown()) }},
		{title: "Show the terminal of the pod", keys: "Alt+T", key: alt(gui.KeyT), when: a.hasTerminal, do: a.showTerminal},
		{title: "Go to an open shell", keys: "Alt+S", key: alt(gui.KeyS), when: a.hasShells, do: a.openShells},
		{title: "Go to the next tab of the object, or of the bottom panel", keys: "Ctrl+PgDn", key: ctrl(gui.KeyPageDown), when: a.hasTabs, do: func(w *gui.Window) { a.stepTab(w, 1) }},
		{title: "Go to the tab before", keys: "Ctrl+PgUp", key: ctrl(gui.KeyPageUp), when: a.hasTabs, do: func(w *gui.Window) { a.stepTab(w, -1) }},
		{title: "Open or close the bottom panel", keys: "Ctrl+J", key: ctrl(gui.KeyJ), do: func(w *gui.Window) { a.openBottom(w, !a.bottom.Open()) }},
		{title: "Move the logs or the terminal to the bottom panel", keys: "Alt+J", key: alt(gui.KeyJ), when: a.canGoToBottom, do: a.toBottom},
		{title: "Make the bottom panel higher", keys: "Alt+Up", key: alt(gui.KeyUp), when: a.canSizeBottom, do: func(w *gui.Window) { a.sizeBottom(w, bottom.Step) }},
		{title: "Make the bottom panel lower", keys: "Alt+Down", key: alt(gui.KeyDown), when: a.canSizeBottom, do: func(w *gui.Window) { a.sizeBottom(w, -bottom.Step) }},
		{title: "Close the tab of the bottom panel", keys: "Ctrl+W", key: ctrl(gui.KeyW), when: func() bool { return a.inBottom() && a.bottom.On() != nil }, do: func(w *gui.Window) { a.closeBelow(w, a.bottom.On()) }},
		{title: "Go to the next part of the window", keys: "F6", key: gui.Shortcut{Key: gui.KeyF6}, do: func(w *gui.Window) { a.nextPane(w, 1) }},
		{title: "Go to the part of the window before", keys: "Shift+F6", key: gui.Shortcut{Key: gui.KeyF6, Modifiers: gui.ModShift}, do: func(w *gui.Window) { a.nextPane(w, -1) }},
		{title: "Take the last word out of the filter", keys: "Backspace", key: gui.Shortcut{Key: gui.KeyBackspace}, when: func() bool { return a.listShown() && a.list.WordBefore() }, do: func(w *gui.Window) { a.list.DropWord(w) }},
		{title: "Jump to the latest events", keys: "Alt+E", key: alt(gui.KeyE), when: a.eventsPaused, do: a.followEvents},
		{title: "Submit the form, or go to its next step", keys: "Ctrl+Enter", key: ctrl(gui.KeyEnter), inDialog: true, when: func() bool { return a.form() != nil }, do: func(w *gui.Window) { a.form()(w) }},
		{title: "Quit", keys: "Ctrl+Q", key: ctrl(gui.KeyQ), anywhere: true, do: a.quit},
	}
}

// commands registers the keys that work wherever the keyboard is: go-gui asks
// for them before it asks the widget.
func (a *App) commands(w *gui.Window) {
	for _, c := range a.commandList() {
		err := w.RegisterCommand(gui.Command{
			ID: "app:" + c.title, Label: c.title, Shortcut: c.key, Global: true,
			CanExecute: func(w *gui.Window) bool {
				return !a.shellHasKeys(w) && (c.anywhere || a.overlay.kind == noOverlay) && (c.inDialog || !a.modal()) && (c.when == nil || c.when())
			},
			Execute: func(_ *gui.Event, w *gui.Window) {
				c.do(w)
				w.InvalidateLayout()
			},
		})
		if err != nil {
			panic(err) // two commands with one key
		}
	}
}

// offered are the commands that the palette has: also those without a key.
func (a *App) offered(w *gui.Window) []shell.Command {
	var out []shell.Command
	add := func(title, keys string, do func(*gui.Window)) {
		out = append(out, shell.Command{Title: title, Keys: keys, Kind: "Command", Do: func() { do(w) }})
	}
	snap := a.sh.Snapshot()
	if kc, ok := snap.Context(snap.Active); ok {
		if len(snap.Selected) > 0 {
			add("Show all namespaces", "", func(*gui.Window) { a.sh.SelectNamespaces() })
		}
		c := shell.ConnectionOf(kc)
		if !c.Up || c.Retry {
			add("Connect "+kc.DisplayName, "", func(*gui.Window) { a.sh.Store.Connect(kc.ID) })
		}
		if c.Up {
			add("Disconnect "+kc.DisplayName, "", func(w *gui.Window) { a.disconnect(w, kc.ID) })
		}
	}
	out = append(append(out, a.offerActs(w)...), a.offerEvents()...)
	if a.listShown() && a.sh.ReadOnly() == "" {
		for _, op := range shell.Ops(a.sh.List().GVR) {
			title := op.Label + " the selection"
			if op.Do == services.BulkLabel || op.Do == services.BulkAnnotate {
				title = "Edit the " + strings.ToLower(op.Label) + " of the selection"
			}
			add(title, "", func(w *gui.Window) { a.ask(w, op.Do, a.sh.List().Chosen()) })
		}
	}
	out = append(out, a.offerPlugins(w)...)
	add("Manage plugins", "", a.openPlugins)
	out = append(out, a.offerFilters(w)...)
	if a.canExport() {
		add("Export the list as YAML", "", a.exportAs("yaml"))
		add("Export the list as JSON", "", a.exportAs("json"))
	}
	if a.detailsToLoad() {
		add("Load details", "", a.loadDetails)
	}
	if a.hasFilter() {
		add("Save the filter", "", a.nameFilter)
	}
	if a.listShown() {
		add("Reset the columns", "", func(*gui.Window) { a.sh.List().Table.ResetColumns() })
		if a.sh.Compact() {
			add("Use higher rows", "", func(*gui.Window) { a.sh.SetCompact(false) })
		} else {
			add("Use compact rows", "", func(*gui.Window) { a.sh.SetCompact(true) })
		}
	}
	if a.canGoToBottom() || a.bottom.Open() {
		shells := a.term.shells
		add("Larger text in logs and terminals", "", func(*gui.Window) { shells.SetSize(shells.Size() + 1) })
		add("Smaller text in logs and terminals", "", func(*gui.Window) { shells.SetSize(shells.Size() - 1) })
	}
	for _, l := range a.sh.Leftovers() {
		if l.Verb != "" {
			add(l.Verb+": "+l.Title, "", func(w *gui.Window) { a.cleanUp(w, l) })
		}
	}
	for _, c := range a.commandList()[1:] {
		if c.when == nil || c.when() {
			add(c.title, c.keys, c.do)
		}
	}
	if look.Current().Dark {
		add("Use light colours for now", "", func(w *gui.Window) { w.SetTheme(look.ThemeLight) })
	} else {
		add("Use dark colours for now", "", func(w *gui.Window) { w.SetTheme(look.ThemeDark) })
	}
	add("Show the keys", "?", a.openHelp)
	return out
}

// onEvent has what nothing else took.
func (a *App) onEvent(e *gui.Event, w *gui.Window) {
	if e.IsHandled || a.sh == nil {
		return
	}
	if a.modal() {
		if e.Type == gui.EventKeyDown && e.KeyCode == gui.KeyEscape {
			if a.question != nil {
				a.answer(w, false)
			} else if a.change != nil {
				a.leaveChange(w)
			} else if a.dialog != nil {
				a.leaveDialog(func() {})
			} else if a.draft != nil {
				a.draft.escape(w)
			}
			e.IsHandled = true
		}
		return
	}
	if (e.Type == gui.EventKeyDown || e.Type == gui.EventChar) && a.shellHasKeys(w) {
		return
	}
	switch e.Type {
	case gui.EventMouseDown:
		switch e.MouseButton {
		case gui.MouseBack:
			a.away(w, a.sh.Back)
		case gui.MouseForward:
			a.away(w, a.sh.Forward)
		default:
			// The press took the keyboard from where it was.
			a.home = a.home || w.FocusID() == ""
		}
	case gui.EventKeyDown:
		if a.overlay.kind != noOverlay {
			if e.KeyCode == gui.KeyEscape {
				a.closeOverlay(w)
				e.IsHandled = true
			}
			return
		}
		e.IsHandled = a.onKey(e, w)
	case gui.EventChar:
		if a.overlay.kind != noOverlay || a.inText(w) {
			return
		}
		switch e.CharCode {
		case '?':
			a.openHelp(w)
			e.IsHandled = true
		case '/':
			a.focusFilter(w)
			e.IsHandled = true
		}
	}
}

// away closes what is open over the window, and goes.
func (a *App) away(w *gui.Window, to func()) {
	if a.overlay.kind != noOverlay {
		a.closeOverlay(w)
		return
	}
	to()
}

func (a *App) onKey(e *gui.Event, w *gui.Window) bool {
	if e.KeyCode == gui.KeyEscape && e.Modifiers == 0 {
		return a.escape(w)
	}
	if a.inBottom() {
		return a.onBottomKey(e, w)
	}
	if a.onListKey(e, w) {
		return true
	}
	if a.onTabKey(e, w) || a.onToolKey(e, w) {
		return true
	}
	inYAML := a.page != nil && (a.sh.Place().Full || !a.beside() || strings.HasPrefix(w.FocusID(), "object:"))
	if inYAML && a.tab().Shortcut(e, w) {
		return true
	}
	if e.KeyCode == gui.KeyF && e.Modifiers == gui.ModCtrl {
		a.focusFilter(w)
		return true
	}
	// Read the object again also from beside it.
	return a.page != nil && a.tab().Shortcut(e, w)
}

// escape closes what is on top: the sidebar over a narrow window, a filter,
// the object.
func (a *App) escape(w *gui.Window) bool {
	switch id := w.FocusID(); {
	case a.overThere:
		a.overThere, a.home = false, true
	case a.inBottom():
		a.leaveBottom(w)
	case strings.HasPrefix(id, "object:") && a.page != nil && a.tab().Escape(w):
	case id == sideID && a.sh.Sidebar.Filter != "":
		a.sh.Sidebar.Filter = ""
	case id == sideID:
		a.home = true
	case a.listShown() && a.sh.List().Table.PickedCount() > 0:
		a.sh.List().Table.Unpick()
	case a.sh.Object() != nil:
		a.sh.CloseObject()
	case a.clearRange():
	case a.sh.Place().Context == "" && a.clusters.filter != "":
		a.clusters.filter = ""
	default:
		return false
	}
	w.InvalidateLayout()
	return true
}

func (a *App) inText(w *gui.Window) bool {
	if a.tab().Types(w) || a.belowTab().Types(w) {
		return true
	}
	switch id := w.FocusID(); id {
	case sideFilter, clusterBox, inputID, listID + ":filter", yamlID + ":text:find", yamlID + ":text:line", driftID + ":text:find", driftID + ":text:line":
		return true
	}
	return false
}

func (a *App) focusFilter(w *gui.Window) {
	switch {
	case w.FocusID() == sideID:
		w.SetFocus(sideFilter)
	case a.sh.Place().Context == "":
		a.bottom.Whole = false
		w.SetFocus(clusterBox)
	case a.listShown():
		a.bottom.Whole = false
		a.list.FocusFilter(w)
	}
}

// openRow opens an object of the list; the one that is open gets the keyboard.
func (a *App) openRow(w *gui.Window, key realtime.ObjectKey) {
	l := a.sh.List()
	if l == nil {
		return
	}
	id := shell.ObjectID{GVR: l.GVR, Namespace: key.Namespace, Name: key.Name}
	if o := a.sh.Object(); o != nil && o.ID == id && a.page != nil {
		a.tab().Focus(w)
		return
	}
	a.sh.OpenObject(id)
}

// arrived gives the keyboard to what the user came to see. The list keeps it
// while they go through its rows.
func (a *App) arrived(w *gui.Window, from, to shell.Place) {
	if a.sh.Notice() != "" && a.belowGrabs(w) {
		return // the user did not go, and types into a shell of another cluster
	}
	a.bottom.Whole = false
	inList := strings.HasPrefix(w.FocusID(), listID)
	if inList && from.Context == to.Context && from.GVR == to.GVR && a.beside() {
		return
	}
	a.home = true
}

// homeID is what gets the keyboard on this screen. It is always there: while
// something is on its way, what stands in for it has the keyboard.
func (a *App) homeID() string {
	p := a.sh.Place()
	switch {
	case a.overlay.kind == overHelp:
		return helpID
	case a.overlay.kind != noOverlay:
		return inputID
	case a.bottom.Whole:
		return a.belowFocus()
	case p.Plugin != (shell.PluginPage{}):
		return a.pluginFocus()
	case p.Context == "":
		return clusterID
	case a.termComes():
		return a.term.view.FocusID()
	case a.page != nil && (!a.beside() || !a.listShown() || p.Object.GVR != p.GVR):
		if t := a.tab(); t.HasText() {
			return t.FocusID()
		}
		return objectPane
	case a.listShown():
		return listID + ":rows"
	}
	if page, ok := a.sh.Page(); ok && page.Connect != "" {
		return pageButton
	}
	return pageID
}

// keepFocus has the keyboard somewhere: where the user came to, or, if what
// had it is gone, there too.
func (a *App) keepFocus(w *gui.Window) {
	if a.modal() {
		return // the dialog keeps it
	}
	a.home = a.home || a.termComes()
	id, to := w.FocusID(), a.homeID()
	if strings.HasPrefix(id, picksID) && (!a.listShown() || a.sh.List().Table.PickedCount() == 0) {
		a.home = true // the bar is gone, with the button that had it
	}
	if to != a.lastHome && a.wasHome && (id == a.lastHome || id == "") && !a.shellHasKeys(w) {
		// What the user came to has changed: a list took the place of the
		// button that connects. What is typed into a shell stays there, and so
		// does the keyboard on what the user went to meanwhile.
		a.home = true
	}
	a.lastHome, a.wasHome = to, id == to || a.home || a.sent
	if a.termComes() && id == to {
		// It is there. From now on the keyboard goes where it goes.
		a.term.come = realtime.ObjectRef{}
		a.home, a.lastHome, a.wasHome = false, a.homeID(), false
	}
	if id != "" && !a.home {
		return
	}
	a.home = false
	switch id {
	case to:
	case "":
		// After what a menu that closes now has queued: to put it back.
		a.sent = true
		w.QueueCommand(func(w *gui.Window) {
			a.sent = false
			w.SetFocus(to)
			w.InvalidateLayout()
		})
	default:
		// At once: queued, it would come after a click of the user meanwhile.
		w.SetFocus(to)
	}
}

// nextPane goes to the sidebar, the list, the object and the bottom panel in
// turn.
func (a *App) nextPane(w *gui.Window, by int) {
	var panes []string
	whole := a.bottom.Whole
	if p := a.sh.Place(); p.Context == "" {
		if panes = []string{clusterBox, clusterID}; p.Plugin != (shell.PluginPage{}) {
			panes = []string{pluginsID}
		}
		if whole {
			panes = nil
		}
	} else {
		if a.sideShown(w) {
			panes = append(panes, sideID)
		}
		if p.Plugin != (shell.PluginPage{}) && !whole {
			panes = append(panes, a.pluginFocus())
		}
		if a.stream() != nil && a.listShown() && !whole {
			panes = append(panes, eventsTime)
		}
		if a.listShown() && (a.page == nil || a.beside()) && !whole {
			panes = append(panes, listID+":rows")
		}
		if a.page != nil && a.tab().HasText() && !whole {
			panes = append(panes, a.tab().FocusID())
		}
	}
	if a.bottom.Shown() {
		panes = append(panes, a.belowFocus())
	}
	if len(panes) == 0 {
		return
	}
	at := -1
	for i, id := range panes {
		prefix, _, _ := strings.Cut(id, ":")
		if strings.HasPrefix(w.FocusID(), prefix+":") {
			at = i
		}
	}
	if at < 0 && by < 0 {
		at = 0
	}
	w.SetFocus(panes[(at+by+len(panes))%len(panes)])
}
