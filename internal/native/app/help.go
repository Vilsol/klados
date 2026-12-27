package app

import (
	"math"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/yamlview"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/keys"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// helpLine is a line of the help: commands, or keys that a part of the window has
// for itself while it has the keyboard. A command with the same key runs where no
// part takes it.
type helpLine struct {
	// ids are commands of commandList, with spaces in between; without them, chords
	// have " or " in between. mouse does it too.
	ids, chords, mouse string
	what               string
}

type helpGroup struct {
	name string
	// when says whether its chords do something on the screen that the help is opened
	// from; nil is always. A command says that itself.
	when  func(*App) bool
	lines []helpLine
}

// helpGroups are the help, in the order of what somebody looks for: first what is
// needed all day, then from the lists over the open object and its tabs to the
// window around them. A command that has a key by itself is in here.
func helpGroups() []helpGroup {
	return []helpGroup{
		{"Basics", nil, []helpLine{
			{ids: "command-palette", what: "Find a kind, an object, a cluster or a command"},
			{ids: "focus-search focus-search-ctrl", what: "Filter the list, or search the text"},
			{chords: "Enter", what: "Open"},
			{chords: "Escape", what: "Close what is on top, or clear the filter"},
			{ids: "back forward", mouse: "the mouse’s back and forward", what: "Back, forward"},
			{ids: "switch-cluster", what: "Switch cluster"},
			{ids: "clusters", what: "All clusters"},
			{ids: "namespaces", what: "Choose namespaces"},
			{ids: "port-forwards", what: "Port-forwards"},
			{ids: "shortcut-help", what: "This page"},
		}},
		{"Lists", (*App).inLists, []helpLine{
			{chords: "Up or Down or PgUp or PgDn or Home or End", what: "Go through the rows"},
			{chords: "Enter", what: "Open the row; again, go to its YAML"},
			{chords: "Space", mouse: "Ctrl and a click, or its box", what: "Select the row, or no longer"},
			{chords: "Shift+Up or Shift+Down", mouse: "Shift and a click", what: "Select all rows up to there"},
			{ids: "select-all", what: "Select all, or nothing"},
			{chords: "Menu or Shift+F10", mouse: "the right button", what: "What can be done with the row"},
			{ids: "delete-selected", what: "Delete what is selected"},
			{chords: "Delete", what: "In the list of clusters: disconnect"},
			{ids: "copy-resource-names", what: "Copy the names of what is selected"},
			{ids: "favorite", what: "Favourite: the kind, or the namespace or cluster in its list"},
			{chords: "Left or Right", what: "Scroll the columns; in the sidebar, close and open"},
			{ids: "latest-events", what: "Jump to the latest events"},
		}},
		{"The filter of a list", (*App).inLists, []helpLine{
			{chords: "Up or Down or Tab or Enter", what: "Go through what it offers, and take it"},
			{ids: "drop-word", what: "Take its last word out"},
			{ids: "filters", what: "Choose or save a filter"},
			{ids: "rename-filter delete-filter", what: "There: rename, delete a saved one"},
		}},
		{"The columns of a list", (*App).inLists, []helpLine{
			{ids: "columns", what: "Choose columns"},
			{chords: "Tab", what: "Go from the rows to the titles; there:"},
			{chords: "Left or Right or Home or End", what: "Go through the titles"},
			{chords: "Enter", what: "Sort by the column; again, the other way"},
			{chords: "Ctrl+Left or Ctrl+Right", what: "Move the column"},
			{chords: "Shift+Left or Shift+Right", what: "Make it narrower or wider"},
			{chords: "Menu or Shift+F10", mouse: "the right button", what: "Pin, hide, fit or sort it"},
		}},
		{"The field of the namespaces", (*App).inCluster, []helpLine{
			{chords: "Up or Down", what: "Open its list, and go through it"},
			{chords: "Enter", mouse: "a click", what: "Add the namespace, or take it out"},
			{chords: "Shift+Enter", what: "Show this one alone"},
		}},
		{"Objects", nil, []helpLine{
			{ids: "next-tab previous-tab", what: "Next, previous tab"},
			{ids: "whole", what: "Full size, or back"},
			{ids: "logs", what: "Logs of the pod, or back"},
			{ids: "terminal", what: "Terminal of the pod"},
			{ids: "shells", what: "Go to an open shell"},
			{ids: "create-resource", what: "Create an object"},
			{ids: "apply-manifest", what: "Apply a manifest"},
			{ids: "confirm-dialog", what: "Submit the form, or go to its next step"},
		}},
		{"Logs", func(a *App) bool { return a.logHere() != nil }, []helpLine{
			{chords: "Up or PgUp or Home", what: "Go up; at the first line, read older ones"},
			{chords: "End", what: "Go to the end, and follow it"},
			{chords: "/ or Ctrl+F", what: "Search"},
			{chords: "F3 or Shift+F3", what: "Next, previous line found"},
			{chords: "Ctrl+Up or Ctrl+Down", what: "Go from line to line"},
			{chords: "Enter", what: "Open the fields of a JSON line, or fold them"},
			{chords: "Shift+Up or Shift+Down or Ctrl+A", what: "Select lines, or all"},
			{chords: "Ctrl+C", what: "Copy"},
			{chords: "W or T", what: "Wrap the lines; show their times"},
		}},
		{"Terminal", (*App).terminalHere, []helpLine{
			{chords: "Ctrl+Shift+M", what: "Leave the terminal, which has all other keys"},
			{chords: "Ctrl+Shift+C or Ctrl+C", what: "Copy; the second one only what is selected"},
			{chords: "Ctrl+Shift+V or Shift+Insert", mouse: "the middle button", what: "Paste"},
			{chords: "Ctrl+Shift+F", what: "Search"},
			{chords: "Shift+PgUp or Shift+PgDn or Shift+Home or Shift+End", what: "Go through what it has shown"},
			{mouse: "Shift and the mouse", what: "Select where a program has the mouse for itself; with Alt, a block"},
			{mouse: "Ctrl and a click on a link", what: "Open it in the browser"},
		}},
		{"YAML", func(a *App) bool {
			_, below := a.belowTab().(*yamlview.View)
			return a.page != nil && a.page.on == detail.YAML || below
		}, []helpLine{
			{ids: "edit-yaml", what: "Edit it, or stop"},
			{chords: "Ctrl+S", what: "Save"},
			{ids: "format-yaml", what: "Format it"},
			{chords: "Escape", what: "Before Tab: leave the text; Tab alone indents"},
			{chords: "Ctrl+F", what: "Search"},
			{chords: "F3 or Shift+F3", what: "Next, previous match"},
			{chords: "F8 or Shift+F8", what: "Next, previous problem"},
			{chords: "Ctrl+Alt+G", what: "Go to a line"},
			{chords: "F5 or Ctrl+R", what: "Read it again"},
		}},
		{"Charts, and the timeline of the events", (*App).chartsHere, []helpLine{
			{chords: "Left or Right or Home or End", what: "Read the values at another time, on all charts; choose when the events were"},
			{chords: "+ or - or 0", what: "Zoom in and out, and show all again"},
			{chords: "Shift+Left or Shift+Right", what: "Move the chart; take in more or less of the time"},
			{chords: "Escape", what: "Show the events of all times again"},
		}},
		{"Bottom panel and windows", nil, []helpLine{
			{ids: "bottom-panel", what: "Open or close the bottom panel"},
			{ids: "to-bottom", what: "Open the logs, the terminal or the YAML there"},
			{ids: "pop-out", what: "Open them in a window of their own"},
			{ids: "bottom-higher bottom-lower", what: "Higher, lower"},
			{ids: "close-bottom-tab", what: "Close the tab"},
		}},
		{"The window", nil, []helpLine{
			{ids: "toggle-sidebar", what: "Show or hide the sidebar"},
			{ids: "next-part previous-part", what: "Next, previous part of the window"},
			{chords: "Tab or Shift+Tab", what: "Next, previous button, field or link"},
			{ids: "text-larger text-smaller", what: "Larger, smaller text"},
			{ids: "text-as-set", what: "Text as large as in the settings"},
			{ids: "settings", what: "Settings"},
			{ids: "quit", what: "Quit"},
		}},
	}
}

func (a *App) inCluster() bool { return a.sh.Place().Context != "" && !a.onSettings() }

func (a *App) inLists() bool { return a.listShown() || a.onClusters() }

func (a *App) terminalHere() bool {
	_, below := a.belowTab().(interface{ Grabs(*gui.Window) bool })
	return a.terminalShown() || below
}

func (a *App) chartsHere() bool {
	return a.page != nil && a.page.on == detail.Metrics || a.stream() != nil || a.sh.Place().Plugin == shell.ClusterOverview
}

// helpPage is the help while it is open.
type helpPage struct {
	groups []keys.Group
	query  string
}

func (a *App) openHelp(w *gui.Window) {
	if a.home {
		w.SetFocus(a.homeID()) // from the palette: some commands are about what has the keyboard
	}
	a.openOverlay(w, overlay{kind: overHelp, help: &helpPage{groups: a.helpNow()}})
}

// helpNow is the help with the keys that the commands have now. What there is
// nothing for on this screen is in it too, but dimmed: who looks a key up may be
// on the way to where it works.
func (a *App) helpNow() []keys.Group {
	of := map[string]shortcut{}
	for _, s := range a.shortcuts {
		of[s.id] = s
	}
	line := func(what string, all ...shortcut) keys.Line {
		l := keys.Line{What: what, Off: true}
		for _, s := range all {
			l.Keys, l.Words = append(l.Keys, s.Chords...), l.Words+" "+s.title
			l.Off = l.Off && s.when != nil && !s.when()
			if s.Problem != "" {
				l.Note, l.Problem = s.Problem, true
			} else if s.Own {
				l.Note = "Your key"
			}
		}
		return l
	}
	var out []keys.Group
	for _, g := range helpGroups() {
		group, off := keys.Group{Name: g.name}, g.when != nil && !g.when(a)
		for _, l := range g.lines {
			if l.ids == "" {
				group.Lines = append(group.Lines, keys.Line{Keys: keys.Chords(l.chords), Mouse: l.mouse, What: l.what, Off: off})
				continue
			}
			var all []shortcut
			own := false
			for id := range strings.FieldsSeq(l.ids) {
				s := of[id]
				delete(of, id)
				own = own || s.Own || s.Problem != ""
				if len(s.Chords) > 0 || s.Own || s.Problem != "" {
					all = append(all, s)
				}
			}
			if len(all) > 1 && own { // each has something to say of its key
				for _, s := range all {
					group.Lines = append(group.Lines, line(s.title, s))
				}
			} else if len(all) > 0 {
				made := line(l.what, all...)
				made.Mouse = l.mouse
				group.Lines = append(group.Lines, made)
			}
		}
		out = append(out, group)
	}
	others := keys.Group{Name: "Other commands"}
	for _, s := range a.shortcuts {
		if _, left := of[s.id]; left && (len(s.Chords) > 0 || s.Problem != "") {
			others.Lines = append(others.Lines, line(s.title, s))
		}
	}
	if len(others.Lines) > 0 {
		out = append(out, others)
	}
	return out
}

const (
	// helpWidth is the most that the help has use for, helpColumn the least that one
	// of two columns needs, as at the usual text size.
	helpWidth, helpColumn = 1180, 420
)

func (a *App) help(w *gui.Window, c *look.Colors) gui.View {
	p := a.overlay.help
	window, height := w.WindowSize()
	width := min(float32(window)-2*look.SpaceL.Px(), look.Px(helpWidth))
	groups := keys.Find(p.groups, p.query)
	// The scroll bar is over the right of it.
	inner, gap := overRoom(width)-look.PaletteRowPadX.Px()-look.SpaceXL.Px(), look.SpaceXXL.Px()
	columns := [][]keys.Group{groups}
	column := (inner - gap) / 2
	if column >= look.Px(helpColumn) {
		heights := make([]float32, len(groups))
		for i, g := range groups {
			heights[i] = helpHeight(w, g, column)
		}
		n := keys.Split(heights)
		columns = [][]keys.Group{groups[:n], groups[n:]}
	} else {
		column = inner
	}
	lines, off := make([]gui.View, len(columns)), false
	for i, part := range columns {
		var content []gui.View
		for _, g := range part {
			content = append(content, helpTitle(g.Name, c))
			for _, l := range g.Lines {
				off = off || l.Off
				content = append(content, helpRow(w, c, g.Name, l, column))
			}
		}
		lines[i] = gui.Column(gui.ContainerCfg{Sizing: gui.FixedFit, Width: column, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: content})
	}
	// Beside the lines are the field above them, a line of text below, and what is between.
	room := float32(height) - overTop(w) - 2*look.PalettePad.Px() - 2*look.PaletteGap.Px() - look.Px(35+25) - look.SpaceL.Px()
	step := look.Px(40)
	content := []gui.View{
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(0, 0, 0, look.PaletteRowPadX.Px()), Spacing: look.PaletteRowGap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: []gui.View{
			look.Strong("Keys", c.Fg, look.TextTitle.Set()),
			a.input(inputID, "Find a key by what it does, or by its name", p.query, func(t string) {
				p.query = t
				w.ScrollVerticalTo(helpID, 0)
			}, func(*gui.Window) {}, func(k gui.KeyCode, w *gui.Window) bool {
				by, ok := map[gui.KeyCode]float32{gui.KeyUp: step, gui.KeyDown: -step, gui.KeyPageUp: room - step, gui.KeyPageDown: step - room}[k]
				if ok {
					w.ScrollVerticalBy(helpID, by)
				} else if k == gui.KeyEscape {
					a.closeOverlay(w)
				}
				return ok || k == gui.KeyEscape || k == gui.KeyTab
			}),
			look.Button{ID: "over:change-keys", Label: "Change the keys…", Do: func(w *gui.Window) {
				a.closeOverlay(w)
				a.openSettings("", prefs.Keys)
			}}.View(c),
		}}),
	}
	if len(groups) == 0 {
		content = append(content, overNote("No key does that", c))
	} else {
		content = append(content, gui.Column(gui.ContainerCfg{
			ID: helpID, Sizing: gui.FillFit, MaxHeight: room, Scrollable: true, Padding: gui.NewPadding(0, look.SpaceXL.Px(), look.SpaceS.Px(), look.PaletteRowPadX.Px()), Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Keys"},
			Content: []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(gap), SizeBorder: gui.NoBorder, Content: lines})},
		}))
	}
	if off {
		content = append(content, overNote("Dimmed: not on this screen", c))
	}
	return overBox("over:keys", "Keys", width, c, content...)
}

func helpTitle(name string, c *look.Colors) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: "help:" + name, Sizing: gui.FillFixed, Height: helpHead(), Padding: gui.NewPadding(0, 0, look.SpaceXS.Px(), 0), SizeBorder: gui.NoBorder, VAlign: gui.VAlignBottom,
		A11YRole: gui.AccessRoleHeading, A11YCfg: gui.A11YCfg{A11YLabel: name}, Content: []gui.View{look.Strong(name, c.Fg, look.TextBody.Set())},
	})
}

// helpHead is how high the title of a group is, with the room above it.
func helpHead() float32 { return look.Px(38) }

// chordWidth is the room that the boxes of a chord take.
func chordWidth(w *gui.Window, chord keys.Chord) (width float32) {
	for i, part := range chord.Parts() {
		if i > 0 {
			width += look.TextWidth(w, "+", look.KeyText.Set(), false) + 2*look.KeyGap.Px()
		}
		width += keyWidth(w, part)
	}
	return width
}

func keyWidth(w *gui.Window, part string) float32 {
	return max(look.TextWidth(w, sign(part), look.KeyText.Set(), false)+2*(look.KeyPadX.Px()+look.KeyBorder.Set()), look.KeyHeight.Px())
}

// sign is what is on a key: an arrow for those that have one.
func sign(part string) string {
	if arrow := map[string]string{"Up": "↑", "Down": "↓", "Left": "←", "Right": "→"}[part]; arrow != "" {
		return arrow
	}
	return part
}

// keyRows are the chords by the lines that they fit into.
func keyRows(w *gui.Window, l keys.Line, width float32) (out [][]keys.Chord) {
	left := float32(0)
	for _, chord := range l.Keys {
		need := chordWidth(w, chord) + look.SpaceM.Px()
		if left < need {
			out, left = append(out, nil), width
		}
		out[len(out)-1] = append(out[len(out)-1], chord)
		left -= need
	}
	return out
}

// helpKeys are the keys of a line, by the lines that they take in a column, and how
// wide they are.
func helpKeys(w *gui.Window, l keys.Line, column float32) (on [][]keys.Chord, width float32) {
	most := column * 0.45
	on = keyRows(w, l, most)
	width = min(look.Width(w, l.Mouse)+2, most)
	for _, chords := range on {
		all := float32(0)
		for _, chord := range chords {
			all += chordWidth(w, chord) + look.SpaceM.Px()
		}
		width = max(width, all)
	}
	return on, max(width, look.Width(w, "None"))
}

// helpHeight is about how high a group is.
func helpHeight(w *gui.Window, g keys.Group, column float32) float32 {
	height, small := helpHead(), look.TextSmall.Px()*1.25
	for _, l := range g.Lines {
		on, beside := helpKeys(w, l, column)
		text := float32(math.Ceil(float64(look.TextWidth(w, l.What, look.TextBody.Set(), false)/(column-beside-look.SpaceL.Px())))) * look.TextBody.Px() * 1.25
		if l.Note != "" {
			text += small
		}
		rows := len(on)
		if l.Mouse != "" {
			rows++
		}
		height += max(text, float32(rows)*(look.KeyHeight.Px()+look.SpaceXS.Px())) + 2*look.SpaceXS.Px()
	}
	return height
}

func helpRow(w *gui.Window, c *look.Colors, group string, l keys.Line, column float32) gui.View {
	ink, state := c.Fg, gui.AccessStateNone
	if l.Off {
		ink, state = c.Muted, gui.AccessStateDisabled
	}
	text := []gui.View{wrapped(l.What, ink, look.TextBody.Set())}
	if l.Note != "" {
		tone := c.Link
		if l.Problem {
			tone = c.Warn
		}
		text = append(text, wrapped(l.Note, tone, look.TextSmall.Set()))
	}
	var on []gui.View
	all, beside := helpKeys(w, l, column)
	for _, chords := range all {
		var line []gui.View
		for _, chord := range chords {
			line = append(line, chordView(w, c, chord, ink))
		}
		on = append(on, gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Content: line}))
	}
	if l.Mouse != "" {
		on = append(on, look.Small(look.Cut(w, l.Mouse, look.TextSmall.Set(), false, beside), c.Muted))
	}
	name := keys.Resolved{Chords: l.Keys}.String()
	if name != "" && l.Mouse != "" {
		name += " or "
	}
	if name += l.Mouse; name == "" {
		name = "None"
		on = append(on, look.Small(name, c.Muted))
	}
	return gui.Row(gui.ContainerCfg{
		ID: "help:" + group + " " + name + " " + l.What, Sizing: gui.FillFit, Padding: gui.PadVH(look.SpaceXS.Px(), 0), Spacing: look.SpaceL.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
		A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: strings.TrimSpace(name + ": " + l.What + " " + l.Note)},
		Content: []gui.View{
			gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Content: text}),
			gui.Column(gui.ContainerCfg{Sizing: gui.FixedFit, Width: beside, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, HAlign: gui.HAlignRight, Content: on}),
		},
	})
}

// chordView is a chord with a box for each of its keys, as the web app's help has
// them.
func chordView(w *gui.Window, c *look.Colors, chord keys.Chord, ink gui.Color) gui.View {
	var content []gui.View
	for i, part := range chord.Parts() {
		if i > 0 {
			content = append(content, look.Text("+", c.Muted, look.KeyText.Set()))
		}
		content = append(content, gui.Row(gui.ContainerCfg{
			Sizing: gui.FixedFixed, Width: keyWidth(w, part), Height: look.KeyHeight.Px(), Color: c.Bg, ColorBorder: c.Border, SizeBorder: look.KeyBorder.Border(), Radius: look.KeyRadius.Radius(),
			Padding: gui.PaddingNone, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Content: []gui.View{look.Text(sign(part), ink, look.KeyText.Set())},
		}))
	}
	return gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: look.KeyGap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: content})
}
