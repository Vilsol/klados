package app

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// IDs of what can have the keyboard.
const (
	listID     = "list:kind"
	listFilter = listID + ":filter"
	yamlID     = "object:yaml"
	logsID     = "object:logs"
	driftID    = "object:drift"
	sideID     = "side:rows"
	sideFilter = "side:filter"
	clusterID  = "clusters:rows"
	// clusterFirst adds a kubeconfig where there is none.
	clusterFirst = "clusters:first"
	clusterBox   = "clusters:filter"
	pageButton   = "page:connect"
	pageID       = "page:message"
	objectPane   = "object:pane"
	inputID      = "over:input"
	helpID       = "over:help"
)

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
	if a.listShown() && a.sh.Locked(a.sh.List().GVR) == "" {
		for _, op := range shell.Ops(a.sh.List().GVR) {
			title := op.Label + " the selection"
			if op.Do == services.BulkLabel || op.Do == services.BulkAnnotate {
				title = "Edit the " + strings.ToLower(op.Label) + " of the selection"
			}
			add(title, "", func(w *gui.Window) { a.ask(w, op.Do, a.sh.List().Chosen()) })
		}
	}
	out = append(out, a.offerPlugins(w)...)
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
	for _, s := range a.shortcuts {
		if !s.unlisted && (s.when == nil || s.when()) {
			add(s.title, s.Resolved.String(), s.do)
		}
	}
	return out
}

// onEvent has what nothing else took.
func (a *App) onEvent(e *gui.Event, w *gui.Window) {
	if e.IsHandled || a.sh == nil {
		return
	}
	if e.Type == gui.EventVisibilityChanged && a.list != nil {
		a.list.Changed(w)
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
			} else if a.sheet != nil {
				a.closeSheet(w)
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
		e.IsHandled = a.lateKey(e, w)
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
	if a.onTabKey(e, w) || a.onToolKey(e, w) {
		return true
	}
	inYAML := a.page != nil && (a.sh.Place().Full || !a.beside() || strings.HasPrefix(w.FocusID(), "object:"))
	if inYAML && a.tab().Shortcut(e, w) {
		return true
	}
	if a.lateKey(e, w) {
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
	case a.sh.Place().Object != (shell.ObjectID{}): // also while its cluster is not there
		a.sh.CloseObject()
	case a.clearRange():
	case a.onSettings() && a.prefs.Query != "":
		a.prefs.Query = ""
	case a.onSettings():
		a.sh.ClosePage()
	case a.onClusters() && a.clusters.filter != "":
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
	case setSearch, sideFilter, clusterBox, inputID, listFilter, yamlID + ":text:find", yamlID + ":text:line", driftID + ":text:find", driftID + ":text:line":
		return true
	}
	if p := a.settingsPanel(); p != nil && p.p.AtForm(w) != nil {
		return true
	}
	return strings.HasPrefix(w.FocusID(), setID+"field-")
}

func (a *App) focusFilter(w *gui.Window) {
	switch {
	case w.FocusID() == sideID:
		w.SetFocus(sideFilter)
	case a.onSettings():
		a.bottom.Whole = false
		w.SetFocus(setSearch)
	case a.onClusters():
		a.bottom.Whole = false
		w.SetFocus(clusterBox)
	case a.listShown():
		a.bottom.Whole = false
		a.list.FocusFilter(w)
	case a.listComes():
		// Also if the keyboard was still to go to what is on screen now.
		a.bottom.Whole, a.home, a.sent = false, false, false
		w.SetFocus(listFilter)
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
	a.markOpened()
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
	case a.onSettings():
		if a.prefs.key != "" {
			return setID + "key-" + a.prefs.key // it waits for them
		}
		if a.prefs.narrow(a.w) || a.prefs.Query != "" {
			return setSearch
		}
		return setNav
	case a.onForwards():
		return fwdRows
	case a.onClusters() && a.sh.Ready() && len(a.sh.Snapshot().Contexts) == 0:
		return clusterFirst
	case a.onClusters():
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
	if a.modal() || a.net.trying > 0 {
		return // the dialog keeps it, or net does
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
		to = a.net.reachable(to)
		// After what a menu that closes now has queued: to put it back.
		a.sent = true
		w.QueueCommand(func(w *gui.Window) {
			if a.sent {
				a.sent = false
				w.SetFocus(to)
				w.InvalidateLayout()
			}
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
	p := a.sh.Place()
	if a.onSettings() {
		panes = []string{a.homeID()}
	} else if p.Context == "" {
		if panes = []string{clusterBox, clusterID}; p.Plugin != (shell.PluginPage{}) {
			panes = []string{pluginsID}
		}
	}
	if a.onSettings() || p.Context == "" {
		if whole {
			panes = nil
		}
	} else {
		if a.sideShown(w) {
			panes = append(panes, sideID)
		}
		if a.onForwards() && !whole {
			panes = append(panes, fwdRows)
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
