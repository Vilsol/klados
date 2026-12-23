package app

import (
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// overlayKind is what is open over the window.
type overlayKind int

const (
	noOverlay overlayKind = iota
	overPalette
	overNamespaces
	overColumns
	overFilters
	overValues
	overHelp
)

type overlay struct {
	kind       overlayKind
	palette    *shell.Palette
	namespaces *shell.NamespacePicker
	columns    *shell.ColumnPicker
	filters    *shell.FilterPicker
	values     *picksValues
	// before had the keyboard when it was opened, "" for what the screen gives
	// it to by itself.
	before string
	// done runs once it is closed, nil for nothing.
	done func()
}

const (
	overRow   = 30
	overRows  = 12
	overWidth = 620
	overList  = "over:list"
)

func (o overlay) over() {
	if o.done != nil {
		o.done()
	}
}

func (a *App) openOverlay(w *gui.Window, o overlay) {
	if a.overlay.kind != noOverlay {
		o.before = a.overlay.before
		a.overlay.over()
	} else if !a.wasHome && !a.home {
		o.before = w.FocusID()
	}
	a.overlay, a.home = o, true
	reveal(w, overList, 0)
}

func (a *App) togglePalette(w *gui.Window) {
	if a.overlay.kind == overPalette {
		a.closeOverlay(w)
		return
	}
	a.openOverlay(w, overlay{kind: overPalette, palette: a.sh.OpenPalette(a.offered(w))})
}

func (a *App) openSwitcher(w *gui.Window) {
	a.openOverlay(w, overlay{kind: overPalette, palette: a.sh.OpenSwitcher()})
}

func (a *App) openNamespaces(w *gui.Window) {
	a.openOverlay(w, overlay{kind: overNamespaces, namespaces: a.sh.OpenNamespaces()})
}

func (a *App) openColumns(w *gui.Window) {
	a.openOverlay(w, overlay{kind: overColumns, columns: shell.OpenColumns(a.sh.List().Table.Layout())})
}

func (a *App) openHelp(w *gui.Window) { a.openOverlay(w, overlay{kind: overHelp}) }

// closeOverlay gives the keyboard back to what had it.
func (a *App) closeOverlay(w *gui.Window) {
	before := a.overlay.before
	a.overlay.over()
	a.overlay, a.home = overlay{}, before == ""
	if before != "" {
		w.SetFocus(before)
	}
	a.lastHome, a.wasHome = a.homeID(), false
	w.InvalidateLayout()
}

func (a *App) overlays(w *gui.Window, c *look.Colors) []gui.View {
	var content gui.View
	switch a.overlay.kind {
	case overPalette:
		content = a.palette(w, c)
	case overNamespaces:
		content = a.namespaces(w, c)
	case overColumns:
		content = a.columns(w, c)
	case overFilters:
		content = a.filters(w, c)
	case overValues:
		content = a.values(w, c)
	case overHelp:
		content = a.help(w, c)
	default:
		return nil
	}
	// A float fits its content, so it is told the size of the window.
	width, height := w.WindowSize()
	return []gui.View{gui.Column(gui.ContainerCfg{
		ID: "over:scrim", Float: true, FloatZIndex: 100, Sizing: gui.FixedFixed, Width: float32(width), Height: float32(height), Color: c.Scrim,
		Padding: gui.NewPadding(min(float32(height)*0.1, 90), 12, 12, 12), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), HAlign: gui.HAlignCenter,
		OnClick: func(ctx gui.EventCtx) {
			a.closeOverlay(ctx.Window)
			ctx.Consume()
		},
		OnMouseScroll: func(ctx gui.EventCtx) { ctx.Consume() },
		Content:       []gui.View{content},
	})}
}

// scrim dims the window behind a dialog, which go-gui keeps out of reach.
func (a *App) scrim(w *gui.Window, c *look.Colors) gui.View {
	width, height := w.WindowSize()
	return gui.Row(gui.ContainerCfg{
		ID: "change:scrim", Float: true, FloatZIndex: 100, Sizing: gui.FixedFixed, Width: float32(width), Height: float32(height), Color: c.Scrim,
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
	})
}

func overBox(id, says string, width float32, c *look.Colors, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FixedFit, Width: width, Color: c.Surface, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8),
		Shadow:  &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 90), OffsetY: 8, BlurRadius: 24},
		Padding: gui.PadAll(8), Spacing: gui.SpacingPx(6), A11YRole: gui.AccessRoleDialog, A11YCfg: gui.A11YCfg{A11YLabel: says},
		OnClick: func(ctx gui.EventCtx) { ctx.Consume() }, Content: content,
	})
}

// overSize is the width of an overlay and how many rows it has room for.
func overSize(w *gui.Window, count int) (width float32, rows int) {
	ww, wh := w.WindowSize()
	return min(overWidth, float32(ww)-24), max(min(count, overRows, (wh-150)/overRow), 1)
}

// pickerKeys are the keys of a line that filters a list below it.
func (a *App) pickerKeys(cursor *shell.Cursor, count, page int) func(gui.KeyCode, *gui.Window) bool {
	return func(k gui.KeyCode, w *gui.Window) bool {
		by, ok := map[gui.KeyCode]int{gui.KeyUp: -1, gui.KeyDown: 1, gui.KeyPageUp: -page, gui.KeyPageDown: page}[k]
		switch {
		case ok:
			cursor.Move(by, count)
			reveal(w, overList, cursor.At)
		case k == gui.KeyEscape:
			a.closeOverlay(w)
		case k == gui.KeyTab: // stays inside
		default:
			return false
		}
		return true
	}
}

// overLine is a row of a picker.
func overLine(id, says string, cursor, selected bool, c *look.Colors, do func(*gui.Window), content ...gui.View) gui.View {
	bg := c.Surface
	if cursor {
		bg = c.Selected
	}
	state := gui.AccessStateNone
	if cursor || selected {
		state = gui.AccessStateSelected
	}
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFixed, Height: overRow, Color: bg, Radius: gui.RadiusPx(4), SizeBorder: gui.NoBorder, Padding: gui.NewPadding(0, 18, 0, 10),
		Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Selected, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: content,
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			do(ctx.Window)
			ctx.Window.InvalidateLayout()
		},
	})
}

func overRowsView(count int, height int, c *look.Colors, key func(int) string, view func(int) gui.View) gui.View {
	return rows(overList, count, overRow, gui.VirtualListCfg{
		Sizing: gui.FillFixed, Height: float32(height * overRow), Color: c.Surface, A11YCfg: gui.A11YCfg{A11YLabel: "Matches"},
		ItemKey: key, ItemView: func(i int, _ float32) gui.View { return view(i) },
	})
}

func (a *App) palette(w *gui.Window, c *look.Colors) gui.View {
	p := a.overlay.palette
	found := a.sh.Found(p)
	p.Move(0, len(found))
	width, height := overSize(w, len(found))
	run := func(i int, w *gui.Window) {
		if i < len(found) {
			// First closed: what is done may open another one.
			a.closeOverlay(w)
			found[i].Do()
		}
	}
	says, placeholder := "Find a kind, a cluster or a command", "Find a kind, a cluster or a command"
	if p.ClustersOnly {
		says, placeholder = "Switch cluster", "Switch to a cluster"
	} else if p.Says != "" {
		says, placeholder = p.Says, p.Says
	} else if p.Only {
		says, placeholder = "Shells", "Go to a shell"
	}
	content := []gui.View{a.input(inputID, placeholder, p.Query(), func(t string) {
		p.SetQuery(t)
		reveal(w, overList, 0)
	}, func(w *gui.Window) { run(p.At, w) }, a.pickerKeys(&p.Cursor, len(found), height))}
	if len(found) == 0 {
		content = append(content, box(gui.FillFit, c.Surface, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(10), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("Nothing matches", c.Muted)}})))
	} else {
		content = append(content, overRowsView(len(found), height, c, func(i int) string { return found[i].Kind + found[i].Title + found[i].Detail + found[i].Keywords }, func(i int) gui.View {
			f := found[i]
			line := []gui.View{}
			if f.Later != nil {
				f.Detail = strings.TrimSuffix(f.Detail+". "+f.Later(), ". ")
			}
			if f.Kind == "Plugin" {
				line = append(line, markOf(c))
			}
			if f.Kind == "Cluster" {
				line = append(line, look.Dot(dotOf(c, f.Tone), 8))
			}
			title := look.CutMiddle(w, f.Title, 13, false, width*0.6)
			line = append(line, look.Text(title, c.Fg, 13), look.Text(look.Cut(w, f.Detail, 11, false, width*0.35), c.Muted, 11), look.Gap())
			if f.Keys != "" {
				line = append(line, look.Text(f.Keys, c.Muted, 11))
			} else if !p.ClustersOnly {
				line = append(line, look.Text(f.Kind, c.Muted, 11))
			}
			return overLine("over:row-"+strconv.Itoa(i), f.Title+", "+f.Kind+" "+f.Detail, i == p.At, false, c, func(w *gui.Window) { run(i, w) }, line...)
		}))
	}
	return overBox("over:palette", says, width, c, content...)
}

func (a *App) namespaces(w *gui.Window, c *look.Colors) gui.View {
	p := a.overlay.namespaces
	snap := a.sh.Snapshot()
	found := p.Rows(snap.Namespaces, snap.Selected, a.sh.Favorites())
	p.Move(0, len(found))
	width, height := overSize(w, len(found))
	width = min(width, 460)
	keys := a.pickerKeys(&p.Cursor, len(found), height)
	content := []gui.View{a.input(inputID, "Find a namespace", p.Filter(), func(t string) {
		p.SetFilter(t)
		reveal(w, overList, 0)
	}, func(w *gui.Window) {
		if p.At < len(found) {
			if name := found[p.At].Name; name != "" {
				a.sh.SelectNamespaces(name)
			} else {
				a.sh.SelectNamespaces()
			}
			a.closeOverlay(w)
		}
	}, func(k gui.KeyCode, w *gui.Window) bool {
		if k == gui.KeySpace {
			if p.At < len(found) {
				a.sh.ToggleNamespace(found[p.At].Name)
			}
			return true
		}
		return keys(k, w)
	})}
	if len(found) == 0 {
		content = append(content, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(10), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("No namespace has that in its name", c.Muted)}}))
	} else {
		content = append(content, overRowsView(len(found), height, c, func(i int) string { return "n:" + found[i].Name }, func(i int) gui.View {
			f := found[i]
			var mark []gui.View
			if f.Selected {
				mark = append(mark, look.Icon(gui.IconCheck, c.Link, 13))
			}
			line := []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: 16, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: mark}), look.Text(look.Cut(w, f.Label, 13, false, width-100-float32(len(f.Note))*7), c.Fg, 13), look.Gap()}
			if f.Note != "" {
				line = append(line, look.Text(f.Note, c.Muted, 11))
			}
			if f.Name != "" && (f.Favorite || i == p.At) {
				star, says := gui.IconStarO, "Make "+f.Name+" a favourite"
				if f.Favorite {
					star, says = gui.IconStar, f.Name+" is no longer a favourite"
				}
				line = append(line, look.Button{ID: "over:star-" + strconv.Itoa(i), Icon: star, Says: says, Bare: true, Do: func(*gui.Window) { a.sh.ToggleFavorite(f.Name) }}.View(c))
			}
			return overLine("over:row-"+strconv.Itoa(i), strings.TrimSpace(f.Label+" "+f.Note), i == p.At, f.Selected, c, func(*gui.Window) { a.sh.ToggleNamespace(f.Name) }, line...)
		}))
	}
	hint := "Enter: only this one  ·  Space or a click: one more, or one less  ·  Ctrl+D: favourite"
	if snap.Namespaces.Status.State == realtime.StateForbidden {
		hint = "You may not list the namespaces: type the name of one"
	} else if n := len(snap.Namespaces.Names); n > height {
		hint = list.Count(n) + " namespaces  ·  " + hint
	}
	return overBox("over:namespaces", "Choose namespaces", width, c, append(content, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.NewPadding(2, 10, 2, 10), SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(hint, c.Muted, 11)},
	}))...)
}

// atNamespace is the one that the keys are at in the picker, "" for none.
func (a *App) atNamespace() string {
	if p := a.overlay.namespaces; a.overlay.kind == overNamespaces {
		snap := a.sh.Snapshot()
		if found := p.Rows(snap.Namespaces, snap.Selected, a.sh.Favorites()); p.At < len(found) {
			return found[p.At].Name
		}
	}
	return ""
}

func (a *App) columns(w *gui.Window, c *look.Colors) gui.View {
	p := a.overlay.columns
	l := a.sh.List()
	if l == nil || l.Table == nil {
		return overBox("over:columns", "Choose columns", 460, c, look.Small("There is no list", c.Muted))
	}
	t := l.Table
	found := p.Rows(t.Layout())
	p.Move(0, len(found))
	width, height := overSize(w, len(found))
	width = min(width, 460)
	toggle := func(i int) {
		if i < len(found) {
			t.ShowColumn(found[i].ID, !found[i].Shown)
		}
	}
	keys := a.pickerKeys(&p.Cursor, len(found), height)
	content := []gui.View{a.input(inputID, "Find a column", p.Filter(), func(t string) {
		p.SetFilter(t)
		reveal(w, overList, 0)
	}, func(*gui.Window) { toggle(p.At) }, func(k gui.KeyCode, w *gui.Window) bool {
		if k == gui.KeySpace {
			toggle(p.At)
			return true
		}
		return keys(k, w)
	})}
	if len(found) == 0 {
		content = append(content, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(10), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("No column has that in its name", c.Muted)}}))
	} else {
		content = append(content, overRowsView(len(found), height, c, func(i int) string { return "c:" + found[i].ID }, func(i int) gui.View {
			col := found[i]
			ink, note := c.Muted, "hidden"
			var mark []gui.View
			if col.Shown {
				ink, note, mark = c.Fg, "shown", append(mark, look.Icon(gui.IconCheck, c.Link, 13))
			}
			fixed := col.Shown && !col.CanHide()
			if fixed && col.Pinned {
				note = "pinned"
			} else if fixed {
				note = "always shown"
			}
			line := []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: 16, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: mark}), look.Text(look.Cut(w, col.Title, 13, false, width-150), ink, 13), look.Gap()}
			if fixed {
				line = append(line, look.Text(note, c.Muted, 11))
			}
			return overLine("over:row-"+strconv.Itoa(i), col.Title+", "+note, i == p.At, col.Shown, c, func(*gui.Window) { toggle(i) }, line...)
		}))
	}
	compact := a.sh.Compact()
	return overBox("over:columns", "Choose columns", width, c, append(content, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.NewPadding(4, 8, 2, 8), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
		Content: []gui.View{
			look.Button{ID: "over:reset", Label: "Reset", Says: "Reset the columns, their widths and the sort", Do: func(w *gui.Window) {
				t.ResetColumns()
				a.openColumns(w)
			}}.View(c),
			look.Button{ID: "over:compact", Label: "Compact rows", On: compact, Do: func(*gui.Window) { a.sh.SetCompact(!compact) }}.View(c),
			look.Gap(), look.Text("Enter, Space or a click: show or hide", c.Muted, 11),
		},
	}))...)
}

// keysOfWidgets are those that a part of the window has for itself.
var keysOfWidgets = [][2]string{
	{"/ or Ctrl+F", "Filter what is listed; in the YAML, Ctrl+F searches"},
	{"Up, Down, Tab, Enter", "Go through what the filter offers, and take it"},
	{"Escape", "Close what is on top; clear the filter"},
	{"Up, Down, Page Up, Page Down, Home, End", "Go through the rows"},
	{"Enter", "Open the row; again, go to its YAML"},
	{"Left, Right", "Scroll the columns; close and open in the sidebar"},
	{"Space, Ctrl and a click, or its box", "Select the row, or no longer"},
	{"Shift+Up, Shift+Down, Shift and a click", "Select all rows up to there"},
	{"Ctrl+A", "Select all that the filter finds, or nothing"},
	{"Delete", "Delete what is selected; disconnect the selected cluster"},
	{"Menu, Shift+F10 or the right button", "What can be done with the row"},
	{"Ctrl+Shift+C", "Copy the names of what is selected"},
	{"Tab from the rows", "Go to the titles of the columns; there:"},
	{"Left, Right, Home, End", "Go through the titles"},
	{"Enter", "Sort by the column; again, the other way"},
	{"Ctrl+Left, Ctrl+Right", "Move the column"},
	{"Shift+Left, Shift+Right", "Make the column narrower or wider"},
	{"Menu or Shift+F10", "Pin, hide, fit or sort the column"},
	{"Tab, Shift+Tab", "The next or previous part, button or link"},
	{"F5 or Ctrl+R", "Read the YAML again"},
	{"F3, Shift+F3", "The next and previous match in the YAML"},
	{"Ctrl+Alt+G", "Go to a line of the YAML"},
	{"Ctrl+S", "Save the YAML that is edited"},
	{"F8, Shift+F8", "The next and previous problem in it"},
	{"Escape, then Tab", "Leave the YAML that is edited; Tab alone indents"},
	{"Up, Page Up, Home in a log", "Go up; at its first line, read older ones"},
	{"End", "Go to the end of the log, and follow it"},
	{"Left, Right, Home, End on a chart", "Read the values at another time, on all charts"},
	{"+, -, 0", "Zoom in and out, and show all again; Shift+Left and Shift+Right move it"},
	{"Ctrl+Shift+M, then Tab", "Leave the terminal, which has all other keys; then the keys above work"},
	{"Ctrl+Shift+C, or Ctrl+C on a selection", "Copy from the terminal"},
	{"Ctrl+Shift+V, Shift+Insert, the middle button", "Paste into it"},
	{"Ctrl+Shift+F", "Search the terminal"},
	{"Shift+Page Up, Shift+Page Down, Shift+Home, Shift+End", "Go through what it has shown"},
	{"Shift and the mouse", "Select where a program has the mouse for itself; with Alt, a block"},
	{"Ctrl and a click on a link", "Open it in the browser"},
	{"/ or Ctrl+F, F3, Shift+F3", "Search the log; the next and previous line found"},
	{"Shift+Up, Shift+Down, Ctrl+A, Ctrl+C", "Select lines of the log, or all of them; copy"},
	{"W, T", "Wrap the lines of the log; show their times"},
	{"Left, Right in the timeline of the events", "Choose when they were; with Shift, take in more or less"},
	{"Escape", "Show the events of all times again"},
	{"Mouse back, forward", "Go back, go forward"},
}

func (a *App) help(w *gui.Window, c *look.Colors) gui.View {
	width, _ := overSize(w, 1)
	_, height := w.WindowSize()
	var lines []gui.View
	add := func(keys, what string) {
		lines = append(lines, gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: gui.NewPadding(3, 10, 3, 10), Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder,
			Content: []gui.View{
				gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width * 0.4, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(keys, c.Fg, 12)}}),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(what, c.Muted, 12)}}),
			},
		}))
	}
	for _, k := range a.commandList() {
		add(k.keys, k.title)
	}
	for _, k := range keysOfWidgets {
		add(k[0], k[1])
	}
	return overBox("over:keys", "Keys", width, c,
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(4, 10, 4, 10), SizeBorder: gui.NoBorder, Content: []gui.View{look.Strong("Keys", c.Fg, 15)}}),
		gui.Column(gui.ContainerCfg{
			ID: helpID, Sizing: gui.FillFit, MaxHeight: float32(height) - 180, Scrollable: true, Focusable: true, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
			SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Keys"}, Content: lines,
			OnKeyDown: func(ctx gui.EventCtx) {
				switch ctx.Event.KeyCode {
				case gui.KeyEscape, gui.KeyEnter:
					a.closeOverlay(ctx.Window)
				case gui.KeyUp:
					ctx.Window.ScrollVerticalBy(helpID, 40)
				case gui.KeyDown:
					ctx.Window.ScrollVerticalBy(helpID, -40)
				case gui.KeyTab:
				default:
					return
				}
				ctx.Consume()
			},
		}),
	)
}

func wrapped(s string, color gui.Color, size float32) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size = color, size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})
}
