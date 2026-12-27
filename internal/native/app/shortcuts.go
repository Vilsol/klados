package app

import (
	"strings"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/bottom"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/keys"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// command is something the window does, from a key, the palette or both. While
// the keyboard is in a shell none has a key; in a text only those whose keys
// the text has no use for (keys.Chord.Types); while a picker or a dialog is
// open those that say so.
type command struct {
	// id is what config.json keeps the user's keys under: the web app's, if that
	// has the command.
	id, group, title string
	// keys are chords with " or " in between, "" for none.
	keys string
	do   func(*gui.Window)
	// when says whether there is something to do; nil is always.
	when func() bool
	// anywhere: also while a picker is open. inDialog: also in a dialog. inText:
	// also in a text that has a use for its keys.
	anywhere, inDialog, inText bool
	// unlisted: the palette does without it.
	unlisted bool
}

// The groups of the help, the web app's first.
const (
	general    = "General"
	navigation = "Navigation"
	resources  = "Resources"
	inObject   = "Object"
	inPanel    = "Bottom panel"
)

func (a *App) commandList() []command {
	inCluster := func() bool { return a.sh.Place().Context != "" && !a.onSettings() }
	return append([]command{
		{id: "command-palette", group: general, title: "Find a kind, an object, a cluster or a command", keys: "Ctrl+K", anywhere: true, unlisted: true, do: a.togglePalette},
		{id: "shortcut-help", group: general, title: "Show the keys", keys: "?", do: a.openHelp},
		{id: "focus-search", group: general, title: "Filter what is listed", keys: "/", do: a.focusFilter},
		{id: "focus-search-ctrl", group: general, title: "Filter what is listed, or search the text", keys: "Ctrl+F", unlisted: true, do: a.focusFilter},
		{id: "confirm-dialog", group: general, title: "Submit the form, or go to its next step", keys: "Ctrl+Enter", inDialog: true, when: func() bool { return a.form() != nil }, do: func(w *gui.Window) { a.form()(w) }},
		{id: "next-part", group: general, title: "Go to the next part of the window", keys: "F6", do: func(w *gui.Window) { a.nextPane(w, 1) }},
		{id: "previous-part", group: general, title: "Go to the part of the window before", keys: "Shift+F6", do: func(w *gui.Window) { a.nextPane(w, -1) }},
		{id: "settings", group: general, title: "Settings", keys: "Ctrl+,", do: func(*gui.Window) { a.openSettings("", a.prefs.page) }},
		{id: "cluster-settings", group: general, title: "Settings of this cluster", when: func() bool { return a.sh.Place().Context != "" }, do: func(*gui.Window) { a.openSettings(a.sh.Place().Context, prefs.Cluster) }},
		{id: "change-keys", group: general, title: "Change the keys", do: func(*gui.Window) { a.openSettings("", prefs.Keys) }},
		{id: "quit", group: general, title: "Quit", keys: "Ctrl+Q", anywhere: true, do: a.quit},
		{id: "text-larger", group: general, title: "Make the text larger", keys: "Ctrl++ or Ctrl+=", anywhere: true, when: func() bool { return a.textSize() < maxText }, do: func(w *gui.Window) { a.setTextSize(w, a.textSize()+1) }},
		{id: "text-smaller", group: general, title: "Make the text smaller", keys: "Ctrl+-", anywhere: true, when: func() bool { return a.textSize() > minText }, do: func(w *gui.Window) { a.setTextSize(w, a.textSize()-1) }},
		{id: "text-as-set", group: general, title: "Make the text as large as in the settings", keys: "Ctrl+0", anywhere: true, do: func(w *gui.Window) { a.setTextSize(w, 0) }},
		{id: "theme-system", group: general, title: "Use the colours of the system", when: func() bool { return a.theme() != "system" }, do: func(w *gui.Window) { a.setTheme(w, "system") }},
		{id: "theme-light", group: general, title: "Use light colours", when: func() bool { return a.theme() != "light" }, do: func(w *gui.Window) { a.setTheme(w, "light") }},
		{id: "theme-dark", group: general, title: "Use dark colours", when: func() bool { return a.theme() != "dark" }, do: func(w *gui.Window) { a.setTheme(w, "dark") }},

		{id: "toggle-sidebar", group: navigation, title: "Show or hide the sidebar", keys: "Ctrl+B", when: inCluster, do: a.toggleSidebar},
		{id: "switch-cluster", group: navigation, title: "Switch cluster", keys: "Alt+C", do: a.openSwitcher},
		{id: "clusters", group: navigation, title: "Show the list of clusters", keys: "Alt+Home", do: func(*gui.Window) { a.sh.Go(shell.Place{}) }},
		{id: "add-kubeconfig", group: navigation, title: "Add a kubeconfig", do: a.addKubeconfig},
		{id: "namespaces", group: navigation, title: "Choose namespaces", keys: "Alt+N", when: inCluster, do: a.openNamespaces},
		{id: "favorite", group: navigation, title: "Make the kind, or the namespace or cluster in its list, a favourite, or no longer", keys: "Ctrl+D", anywhere: true, when: func() bool { namespace, gvr := a.favorite(); return namespace+gvr+string(a.atCluster()) != "" }, do: a.toggleFavorite},
		{id: "port-forwards", group: navigation, title: "Show the port-forwards", keys: "Alt+P", when: inCluster, do: func(*gui.Window) { a.sh.OpenPage(shell.Forwards) }},
		{id: "plugins", group: navigation, title: "Manage plugins", do: a.openPlugins},
		{id: "back", group: navigation, title: "Go back", keys: "Alt+Left", when: func() bool { return a.sh.CanGoBack() }, do: func(*gui.Window) { a.sh.Back() }},
		{id: "forward", group: navigation, title: "Go forward", keys: "Alt+Right", when: func() bool { return a.sh.CanGoForward() }, do: func(*gui.Window) { a.sh.Forward() }},

		{id: "create-resource", group: resources, title: "Create an object", keys: "Ctrl+N or Ctrl+Shift+N", when: a.kindsKnown, do: a.openCreate},
		{id: "apply-manifest", group: resources, title: "Apply a manifest", keys: "Ctrl+O or Ctrl+Shift+A", when: a.kindsKnown, do: a.openApply},
		{id: "forward-port", group: resources, title: "Forward a port", when: func() bool { return a.sh.Place().Context != "" && a.sh.NoForwards() == "" }, do: func(w *gui.Window) {
			a.forward(w, realtime.ObjectRef{Context: string(a.sh.Place().Context), GVR: "core.v1.services", Namespace: a.namespaceNow()}, 0)
		}},
		{id: "browse-volume-with", group: resources, title: "Browse the volume of the claim with other options", when: func() bool { return a.claim().Name != "" && a.sh.ReadOnly() == "" }, do: func(w *gui.Window) { a.browseWith(w, a.claim()) }},
		{id: "browse-volume", group: resources, title: "Browse the volume of the claim", when: func() bool { return a.claim().Name != "" && a.sh.ReadOnly() == "" }, do: func(w *gui.Window) { a.browse(w, a.claim()) }},
		{id: "delete-selected", group: resources, title: "Delete what is selected", keys: "Delete", when: a.inRows, do: func(w *gui.Window) { a.ask(w, services.BulkDelete, a.sh.List().Chosen()) }},
		{id: "select-all", group: resources, title: "Select all that the filter finds, or nothing", keys: "Ctrl+A", when: a.inRows, do: func(*gui.Window) { a.sh.List().Table.PickAll() }},
		{id: "copy-resource-names", group: resources, title: "Copy the names of what is selected", keys: "Ctrl+Shift+C", when: a.inRows, do: func(w *gui.Window) { a.copyNames(w, a.sh.List().Chosen()) }},
		{id: "filters", group: resources, title: "Choose or save a filter", keys: "Alt+F", when: func() bool { return a.listShown() && a.stream() == nil }, do: a.openFilters},
		{id: "rename-filter", group: resources, title: "Rename the saved filter", keys: "F2", anywhere: true, when: a.onOwnFilter, do: a.renameFilter},
		{id: "delete-filter", group: resources, title: "Delete the saved filter", keys: "Shift+Delete", anywhere: true, inText: true, when: a.onOwnFilter, do: a.deleteFilter},
		{id: "drop-word", group: resources, title: "Take the last word out of the filter", keys: "Backspace", inText: true, when: func() bool { return a.listShown() && a.list.WordBefore() }, do: func(w *gui.Window) { a.list.DropWord(w) }},
		{id: "columns", group: resources, title: "Choose columns", keys: "Alt+O", when: func() bool { return a.listShown() || a.onClusters() }, do: a.openColumns},
		{id: "latest-events", group: resources, title: "Jump to the latest events", keys: "Alt+E", when: a.eventsPaused, do: a.followEvents},

		{id: "whole", group: inObject, title: "Give the object, or the bottom panel, all the room, or take it back", keys: "Alt+Enter", when: func() bool { return a.sh.Object() != nil || a.canSizeBottom() }, do: func(w *gui.Window) {
			if a.inBottom() && a.canSizeBottom() {
				a.wholeBottom(w)
			} else {
				a.sh.SetFull(!a.sh.Place().Full)
			}
		}},
		{id: "next-tab", group: inObject, title: "Go to the next tab of the object, or of the bottom panel", keys: "Ctrl+PgDn", when: a.hasTabs, do: func(w *gui.Window) { a.stepTab(w, 1) }},
		{id: "previous-tab", group: inObject, title: "Go to the tab before", keys: "Ctrl+PgUp", when: a.hasTabs, do: func(w *gui.Window) { a.stepTab(w, -1) }},
		{id: "edit-yaml", group: inObject, title: "Edit the YAML of the object, or stop editing it", keys: "Ctrl+E", when: a.canEdit, do: a.editYAML},
		{id: "format-yaml", group: inObject, title: "Format the YAML that is edited", keys: "Alt+Shift+F", inDialog: true, when: func() bool { return a.edited() != nil }, do: func(w *gui.Window) { a.edited().Format(w) }},
		{id: "logs", group: inObject, title: "Show the logs of the pod, or what was there before", keys: "Alt+L", when: a.hasLogs, do: func(w *gui.Window) { a.showLogs(w, !a.logsShown()) }},
		{id: "terminal", group: inObject, title: "Show the terminal of the pod", keys: "Alt+T", when: a.hasTerminal, do: a.showTerminal},
		{id: "shells", group: inObject, title: "Go to an open shell", keys: "Alt+S", when: a.hasShells, do: a.openShells},
		{id: "download-log", group: inObject, title: "Download the whole log", when: func() bool { return a.logHere() != nil && a.logHere().HasText() }, do: func(w *gui.Window) { a.saveLogs(w, a.logHere(), true) }},
		{id: "download-shown-log", group: inObject, title: "Save the lines of the log that are shown", when: func() bool { return a.logHere() != nil && a.logHere().HasText() }, do: func(w *gui.Window) { a.saveLogs(w, a.logHere(), false) }},
		{id: "stop-log-downloads", group: inObject, title: "Stop the downloads of logs", when: func() bool { return len(a.saves) > 0 }, do: a.stopSaves},

		{id: "bottom-panel", group: inPanel, title: "Open or close the bottom panel", keys: "Ctrl+J", do: func(w *gui.Window) { a.openBottom(w, !a.bottom.Open()) }},
		{id: "to-bottom", group: inPanel, title: "Open the logs, the terminal or the YAML of the page in the bottom panel", keys: "Alt+J", when: a.canGoToBottom, do: a.toBottom},
		{id: "yaml-below", group: inPanel, title: "Show the YAML of the object in the bottom panel, too", when: func() bool { return a.page.has(detail.YAML) }, do: func(w *gui.Window) { a.goBelow(w, a.yamlBelow(w, a.page.o.Ref)) }},
		{id: "bottom-higher", group: inPanel, title: "Make the bottom panel higher", keys: "Alt+Up", when: a.canSizeBottom, do: func(w *gui.Window) { a.sizeBottom(w, bottom.Step) }},
		{id: "bottom-lower", group: inPanel, title: "Make the bottom panel lower", keys: "Alt+Down", when: a.canSizeBottom, do: func(w *gui.Window) { a.sizeBottom(w, -bottom.Step) }},
		{id: "close-bottom-tab", group: inPanel, title: "Close the tab of the bottom panel", keys: "Ctrl+W", when: func() bool { return a.inBottom() && a.bottom.On() != nil }, do: func(w *gui.Window) { a.closeBelow(w, a.bottom.On()) }},
	}, a.windowCommands()...)
}

// widgetKey is one that a part of the window has for itself, while it has the
// keyboard. A command with the same key runs where no part takes it.
type widgetKey struct {
	// chords have " or " in between; mouse is what does it too.
	chords, mouse, what string
}

type widgetGroup struct {
	name string
	keys []widgetKey
}

// widgetGroups are in the help below the commands.
var widgetGroups = []widgetGroup{
	{"Everywhere", []widgetKey{
		{"Tab or Shift+Tab", "", "The next or previous part, button or link"},
		{"Escape", "", "Close what is on top; clear the filter"},
		{"", "Mouse back, forward", "Go back, go forward"},
	}},
	{"In the rows of a list", []widgetKey{
		{"Up or Down or PgUp or PgDn or Home or End", "", "Go through the rows"},
		{"Enter", "", "Open the row; again, go to its YAML"},
		{"Left or Right", "", "Scroll the columns; close and open in the sidebar"},
		{"Space", "Ctrl and a click, or its box", "Select the row, or no longer"},
		{"Shift+Up or Shift+Down", "Shift and a click", "Select all rows up to there"},
		{"Menu or Shift+F10", "the right button", "What can be done with the row"},
		{"Delete", "", "In the list of clusters: disconnect"},
		{"Menu", "its … button", "In the list of clusters: what can be done with one"},
		{"Tab", "", "Go to the titles of the columns; there:"},
		{"Left or Right or Home or End", "", "Go through the titles"},
		{"Enter", "", "Sort by the column; again, the other way"},
		{"Ctrl+Left or Ctrl+Right", "", "Move the column"},
		{"Shift+Left or Shift+Right", "", "Make the column narrower or wider"},
		{"Menu or Shift+F10", "", "Pin, hide, fit or sort the column"},
	}},
	{"In a filter", []widgetKey{
		{"Up or Down or Tab or Enter", "", "Go through what the filter offers, and take it"},
	}},
	{"In the YAML", []widgetKey{
		{"F5 or Ctrl+R", "", "Read it again"},
		{"Ctrl+F", "", "Search it"},
		{"F3 or Shift+F3", "", "The next and previous match"},
		{"Ctrl+Alt+G", "", "Go to a line"},
		{"Ctrl+S", "", "Save what is edited"},
		{"F8 or Shift+F8", "", "The next and previous problem in it"},
		{"Escape", "", "While it is edited, before Tab: leave it; Tab alone indents"},
	}},
	{"In a log", []widgetKey{
		{"Up or PgUp or Home", "", "Go up; at its first line, read older ones"},
		{"End", "", "Go to the end, and follow it"},
		{"/ or Ctrl+F or F3 or Shift+F3", "", "Search it; the next and previous line found"},
		{"Shift+Up or Shift+Down or Ctrl+A or Ctrl+C", "", "Select lines, or all of them; copy"},
		{"W or T", "", "Wrap the lines; show their times"},
		{"Ctrl+Up or Ctrl+Down", "", "Go from line to line"},
		{"Enter", "", "Open the fields of a line that is JSON, or fold them again"},
	}},
	{"In a terminal", []widgetKey{
		{"Ctrl+Shift+M", "", "Leave it, before Tab: it has all other keys; then those above work"},
		{"Ctrl+Shift+C or Ctrl+C", "", "Copy, the second one what is selected"},
		{"Ctrl+Shift+V or Shift+Insert", "the middle button", "Paste"},
		{"Ctrl+Shift+F", "", "Search it"},
		{"Shift+PgUp or Shift+PgDn or Shift+Home or Shift+End", "", "Go through what it has shown"},
		{"", "Shift and the mouse", "Select where a program has the mouse for itself; with Alt, a block"},
		{"", "Ctrl and a click on a link", "Open it in the browser"},
	}},
	{"On a chart, or in the timeline of the events", []widgetKey{
		{"Left or Right or Home or End", "", "Read the values at another time, on all charts; choose when the events were"},
		{"+ or - or 0", "", "Zoom in and out, and show all again"},
		{"Shift+Left or Shift+Right", "", "Move the chart; take in more or less of the time"},
		{"Escape", "", "Show the events of all times again"},
	}},
}

// shortcut is a command with the keys it has now.
type shortcut struct {
	command
	keys.Resolved
	// late are those of its keys that a part of the window may have a use for:
	// the command gets them only if that did not.
	late []keys.Chord
}

// settleKeys gives every command its keys: those of the user are in the
// settings (keybindings).
func (a *App) settleKeys() {
	widgets := map[keys.Chord]bool{}
	for _, g := range widgetGroups {
		for _, k := range g.keys {
			for _, c := range keys.Chords(k.chords) {
				widgets[c] = true
			}
		}
	}
	list := a.commandList()
	bindings := make([]keys.Binding, len(list))
	for i, c := range list {
		bindings[i] = keys.Binding{ID: c.id, Title: c.title, Keys: c.keys}
	}
	for i, r := range keys.Resolve(bindings, a.b.Settings("").Keybindings) {
		s := shortcut{command: list[i], Resolved: r}
		for _, c := range r.Chords {
			if widgets[c] || c.Char() != "" {
				s.late = append(s.late, c)
			}
		}
		a.shortcuts = append(a.shortcuts, s)
	}
}

// keyOf is the key of a command for a hint, "" if it has none.
func (a *App) keyOf(id string) string {
	for _, s := range a.shortcuts {
		if s.id == id && len(s.Chords) > 0 {
			return s.Chords[0].String()
		}
	}
	return ""
}

// hint is a line of what some commands are for, with their keys.
func (a *App) hint(parts ...[2]string) string {
	var out []string
	for _, p := range parts {
		if k := a.keyOf(p[0]); k != "" {
			out = append(out, k+": "+p[1])
		}
	}
	return strings.Join(out, "  ·  ")
}

var codes = map[string]gui.KeyCode{
	" ": gui.KeySpace, "Enter": gui.KeyEnter, "Backspace": gui.KeyBackspace, "Delete": gui.KeyDelete, "Insert": gui.KeyInsert, "Home": gui.KeyHome, "End": gui.KeyEnd,
	"PageUp": gui.KeyPageUp, "PageDown": gui.KeyPageDown, "ArrowUp": gui.KeyUp, "ArrowDown": gui.KeyDown, "ArrowLeft": gui.KeyLeft, "ArrowRight": gui.KeyRight, "ContextMenu": gui.KeyMenu, "Tab": gui.KeyTab,
	"F1": gui.KeyF1, "F2": gui.KeyF2, "F3": gui.KeyF3, "F4": gui.KeyF4, "F5": gui.KeyF5, "F6": gui.KeyF6, "F7": gui.KeyF7, "F8": gui.KeyF8, "F9": gui.KeyF9, "F10": gui.KeyF10, "F11": gui.KeyF11, "F12": gui.KeyF12,
}

// keyCode is a chord as go-gui has it.
func keyCode(c keys.Chord) gui.Shortcut {
	code, ok := codes[c.Key]
	if !ok {
		r, _ := utf8.DecodeRuneInString(strings.ToUpper(c.Key))
		code = gui.KeyCode(r) // go-gui's are ASCII
	}
	var mods gui.Modifier
	for mod, on := range map[gui.Modifier]bool{gui.ModCtrl: c.Ctrl, gui.ModAlt: c.Alt, gui.ModShift: c.Shift, gui.ModSuper: c.Super} {
		if on {
			mods |= mod
		}
	}
	return gui.Shortcut{Key: code, Modifiers: mods}
}

// chordOf is a chord that was pressed, not ok for one that is not over yet, or that
// types something: the character comes after it.
func chordOf(e *gui.Event) (c keys.Chord, ok bool) {
	c = keys.Chord{Ctrl: e.Modifiers&gui.ModCtrl != 0, Alt: e.Modifiers&gui.ModAlt != 0, Shift: e.Modifiers&gui.ModShift != 0, Super: e.Modifiers&gui.ModSuper != 0}
	if e.Type == gui.EventChar {
		c.Shift, c.Key = false, strings.ToLower(string(rune(e.CharCode)))
		return c, e.CharCode > ' ' && e.CharCode < 0x7f && !c.Ctrl && !c.Alt && !c.Super
	}
	for key, code := range codes {
		if code == e.KeyCode {
			c.Key = key
			return c, true
		}
	}
	if e.KeyCode == gui.KeyEscape {
		return keys.Chord{Key: "Escape"}, true
	}
	c.Key = strings.ToLower(string(rune(e.KeyCode)))
	return c, e.KeyCode > ' ' && e.KeyCode < 0x7f && (c.Ctrl || c.Alt || c.Super)
}

// can says whether c runs from chord now.
func (a *App) can(w *gui.Window, c command, chord keys.Chord) bool {
	return !a.shellHasKeys(w) && !a.takesKey(w) && (c.inText || !chord.Types() || !a.inText(w)) &&
		(c.anywhere || a.overlay.kind == noOverlay) && (c.inDialog || !a.modal()) && (c.when == nil || c.when())
}

// commands registers the keys that work wherever the keyboard is: go-gui asks
// for them before it asks the widget.
func (a *App) commands(w *gui.Window) {
	a.settleKeys()
	for _, s := range a.shortcuts {
		for _, chord := range s.Chords {
			if s.isLate(chord) {
				continue
			}
			err := w.RegisterCommand(gui.Command{
				ID: commandID(s, chord), Label: s.title, Shortcut: keyCode(chord), Global: true,
				CanExecute: func(w *gui.Window) bool { return a.can(w, s.command, chord) },
				Execute: func(_ *gui.Event, w *gui.Window) {
					s.do(w)
					w.InvalidateLayout()
				},
			})
			if err != nil {
				panic(err) // Resolve gave two commands one key
			}
		}
	}
}

func commandID(s shortcut, c keys.Chord) string { return "app:" + s.id + ":" + c.String() }

func (s shortcut) isLate(c keys.Chord) bool {
	for _, l := range s.late {
		if l == c {
			return true
		}
	}
	return false
}

// lateKey runs the command of a key that nothing on screen took.
func (a *App) lateKey(e *gui.Event, w *gui.Window) bool {
	for _, s := range a.shortcuts {
		for _, chord := range s.late {
			hit := e.Type == gui.EventChar && chord.Char() != "" && e.CharCode < utf8.RuneSelf && strings.EqualFold(string(rune(e.CharCode)), chord.Char())
			if e.Type == gui.EventKeyDown && chord.Char() == "" {
				hit = keyCode(chord) == gui.Shortcut{Key: e.KeyCode, Modifiers: e.Modifiers & (gui.ModCtrl | gui.ModAlt | gui.ModShift | gui.ModSuper)}
			}
			if hit && a.can(w, s.command, chord) {
				s.do(w)
				w.InvalidateLayout()
				return true
			}
		}
	}
	return false
}

// inRows says whether the keyboard is in the rows of the list, or on what is
// said about the selected ones.
func (a *App) inRows() bool {
	id := a.w.FocusID()
	return a.listShown() && a.stream() == nil && (id == listID+":rows" || strings.HasPrefix(id, picksID))
}

// claim is the volume claim that is open, or selected in the list.
func (a *App) claim() realtime.ObjectRef {
	if o := a.sh.Object(); o != nil && o.ID.GVR == shell.Claims {
		return o.Ref
	}
	if l := a.sh.List(); a.listShown() && l.GVR == shell.Claims {
		if chosen := l.Chosen(); len(chosen) == 1 {
			return realtime.ObjectRef{Context: string(a.sh.Place().Context), GVR: l.GVR, Namespace: chosen[0].Namespace, Name: chosen[0].Name}
		}
	}
	return realtime.ObjectRef{}
}

func (a *App) openHelp(w *gui.Window) { a.openOverlay(w, overlay{kind: overHelp}) }

func (a *App) help(w *gui.Window, c *look.Colors) gui.View {
	width, _ := overSize(w, 1)
	_, height := w.WindowSize()
	var lines []gui.View
	add := func(keys, what, note string, ink gui.Color) {
		text := []gui.View{wrapped(what, c.Muted, 12)}
		if note != "" {
			text = append(text, wrapped(note, ink, 11))
		}
		lines = append(lines, gui.Row(gui.ContainerCfg{
			ID: "help:" + keys + " " + what, Sizing: gui.FillFit, Padding: gui.NewPadding(3, 10, 3, 10), Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder,
			A11YRole: gui.AccessRoleListItem, A11YCfg: gui.A11YCfg{A11YLabel: strings.TrimSpace(keys + ": " + what + " " + note)},
			Content: []gui.View{
				gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width * 0.4, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(keys, c.Fg, 12)}}),
				gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: text}),
			},
		}))
	}
	title := func(s string) {
		lines = append(lines, gui.Row(gui.ContainerCfg{
			ID: "help:" + s, Sizing: gui.FillFit, Padding: gui.NewPadding(10, 10, 3, 10), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleHeading, A11YCfg: gui.A11YCfg{A11YLabel: s},
			Content: []gui.View{look.Strong(s, c.Fg, 12)},
		}))
	}
	group := ""
	for _, s := range a.shortcuts {
		if s.group != group {
			group = s.group
			title(group)
		}
		switch keys := s.Resolved.String(); {
		case s.Problem != "":
			if keys == "" {
				keys = "None"
			}
			add(keys, s.title, s.Problem, c.Warn)
		case s.Own:
			add(keys, s.title, "Your key", c.Link)
		case keys != "":
			add(keys, s.title, "", c.Muted)
		}
	}
	for _, g := range widgetGroups {
		title(g.name)
		for _, k := range g.keys {
			on := keys.Resolved{Chords: keys.Chords(k.chords)}.String()
			if k.mouse != "" && on != "" {
				on += ", " + k.mouse
			} else {
				on += k.mouse
			}
			add(strings.ReplaceAll(on, " or ", ", "), k.what, "", c.Muted)
		}
	}
	return overBox("over:keys", "Keys", width, c,
		gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(4, 10, 4, 10), Spacing: gui.SpacingPx(2), SizeBorder: gui.NoBorder, Content: []gui.View{
			look.Strong("Keys", c.Fg, 15),
			look.Button{ID: "over:change-keys", Label: "Change the keys…", Do: func(w *gui.Window) {
				a.closeOverlay(w)
				a.openSettings("", prefs.Keys)
			}}.View(c),
		}}),
		gui.Column(gui.ContainerCfg{
			ID: helpID, Sizing: gui.FillFit, MaxHeight: float32(height) - 200, Scrollable: true, Focusable: true, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
			SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Keys"}, Content: lines,
			OnKeyDown: func(ctx gui.EventCtx) {
				page := float32(height) - 260
				by, ok := map[gui.KeyCode]float32{gui.KeyUp: 40, gui.KeyDown: -40, gui.KeyPageUp: page, gui.KeyPageDown: -page}[ctx.Event.KeyCode]
				switch k := ctx.Event.KeyCode; {
				case ok:
					ctx.Window.ScrollVerticalBy(helpID, by)
				case k == gui.KeyEscape, k == gui.KeyEnter:
					a.closeOverlay(ctx.Window)
				case k == gui.KeyTab:
				default:
					return
				}
				ctx.Consume()
			},
		}),
	)
}
