package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// overlayKind is what is open over the window.
type overlayKind int

const (
	noOverlay overlayKind = iota
	overPalette
	overColumns
	overFilters
	overValues
	overHelp
)

type overlay struct {
	kind    overlayKind
	palette *shell.Palette
	columns *shell.ColumnPicker
	filters *shell.FilterPicker
	values  *picksValues
	help    *helpPage
	// before had the keyboard when it was opened, "" for what the screen gives
	// it to by itself.
	before string
	// done runs once it is closed, nil for nothing.
	done func()
}

const (
	overRows = 12
	overList = "over:list"
)

// chosen is the ID of the row that the arrow keys are at while the keyboard is in
// the line above the rows.
func (o overlay) chosen() string {
	at := 0
	switch o.kind {
	case overPalette:
		at = o.palette.At
	case overColumns:
		at = o.columns.At
	case overFilters:
		at = o.filters.At
	case overValues:
		at = o.values.At
	case overHelp:
		return "" // its lines are only read
	}
	return "over:row-" + strconv.Itoa(at)
}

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

// reoffer gives the palette, if it is open, what there is to do by now.
func (a *App) reoffer(w *gui.Window) {
	if o := a.overlay; o.kind == overPalette && !o.palette.Only && !o.palette.ClustersOnly {
		o.palette.SetCommands(a.offered(w))
	}
}

func (a *App) openSwitcher(w *gui.Window) {
	a.openOverlay(w, overlay{kind: overPalette, palette: a.sh.OpenSwitcher()})
}

func (a *App) openColumns(w *gui.Window) {
	a.openOverlay(w, overlay{kind: overColumns, columns: shell.OpenColumns(a.columnsTable().Layout())})
}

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
		Padding: gui.NewPadding(overTop(w), look.SpaceL.Px(), look.SpaceL.Px(), look.SpaceL.Px()), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, HAlign: gui.HAlignCenter,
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
		Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
	})
}

func overBox(id, says string, width float32, c *look.Colors, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FixedFit, Width: width, Color: c.Surface, ColorBorder: c.Border, SizeBorder: look.PaletteBorder.Border(), Radius: look.PaletteRadius.Radius(),
		Shadow:  &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 90), OffsetY: look.Px(8), BlurRadius: look.Px(24)},
		Padding: look.PadAll(look.PalettePad), Spacing: look.PaletteGap.Gap(), A11YRole: gui.AccessRoleDialog, A11YCfg: gui.A11YCfg{A11YLabel: says},
		OnClick: func(ctx gui.EventCtx) { ctx.Consume() }, Content: content,
	})
}

// overSize is the width of an overlay and how many rows it has room for.
func overSize(w *gui.Window, count int) (width float32, rows int) {
	ww, wh := w.WindowSize()
	// Beside the rows are the field above them, a line of text below, and what is between.
	taken := overTop(w) + 2*look.PalettePad.Px() + 2*look.PaletteGap.Px() + look.Px(35+30) + look.SpaceL.Px()
	return min(look.PaletteWidth.Px(), float32(ww)-2*look.SpaceL.Px()), max(min(count, overRows, int((float32(wh)-taken)/look.PaletteRow.Px())), 1)
}

// overTop is how far below the top of the window an overlay begins.
func overTop(w *gui.Window) float32 {
	_, height := w.WindowSize()
	return min(float32(height)*0.1, look.Px(90))
}

// overRoom is what an overlay has for its content.
func overRoom(width float32) float32 {
	return width - 2*(look.PalettePad.Px()+look.PaletteBorder.Set())
}

// lineRoom is what a row of it has for the texts, with so many gaps between its parts.
func lineRoom(width float32, gaps int) float32 {
	return overRoom(width) - 2*look.PaletteRowPadX.Px() - look.SpaceXS.Px() - float32(gaps)*look.PaletteRowGap.Px()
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
		ID: id, Sizing: gui.FillFixed, Height: look.PaletteRow.Px(), Color: bg, Radius: look.PaletteRowRadius.Radius(), SizeBorder: gui.NoBorder, Padding: gui.NewPadding(0, look.PaletteRowPadX.Px()+look.SpaceXS.Px(), 0, look.PaletteRowPadX.Px()), // beside the scroll bar
		Spacing: look.PaletteRowGap.Gap(), VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: content,
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			do(ctx.Window)
			ctx.Window.InvalidateLayout()
		},
	})
}

// overHeading is a row above those of a group.
func overHeading(title string, c *look.Colors) gui.View {
	content := []gui.View{look.Strong(title, c.Muted, look.TextSmall.Set())}
	if title == shell.PluginGroup {
		content = append(content, markOf(c))
	}
	return gui.Row(gui.ContainerCfg{
		ID: "over:group-" + title, Sizing: gui.FillFixed, Height: look.PaletteHead.Px(), Color: c.Surface, Padding: gui.PadVH(0, look.PaletteRowPadX.Px()), SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleHeading, A11YCfg: gui.A11YCfg{A11YLabel: title}, Spacing: look.SpaceS.Gap(), Content: content,
	})
}

func overRowsView(count int, height int, c *look.Colors, key func(int) string, view func(int) gui.View) gui.View {
	row := look.PaletteRow.Px()
	return overLines(count, func(int) float32 { return row }, float32(height)*row, c, key, view)
}

// overLines are lines of any height, of which so much shows.
func overLines(count int, height func(int) float32, shows float32, c *look.Colors, key func(int) string, view func(int) gui.View) gui.View {
	return rowsOf(overList, count, height, gui.VirtualListCfg{
		Sizing: gui.FillFixed, Height: shows, Color: c.Surface, A11YCfg: gui.A11YCfg{A11YLabel: "Matches"},
		ItemKey: key, ItemView: func(i int, _ float32) gui.View { return view(i) },
	})
}

func (a *App) palette(w *gui.Window, c *look.Colors) gui.View {
	p := a.overlay.palette
	found := a.sh.Found(p)
	p.Move(0, len(found))
	lines := p.Rows(found)
	width, height := overSize(w, len(lines))
	run := func(i int, w *gui.Window) {
		if i < len(found) {
			// First closed: what is done may open another one.
			a.closeOverlay(w)
			found[i].Do()
		}
	}
	says, placeholder := "Find a kind, an object, a cluster or a command", "Find a kind, an object, a cluster or a command"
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
	}, func(w *gui.Window) { run(p.At, w) }, func(k gui.KeyCode, w *gui.Window) bool {
		took := a.pickerKeys(&p.Cursor, len(found), height)(k, w)
		if at := slices.IndexFunc(lines, func(r shell.Row) bool { return r.Heading == "" && r.At == p.At }); took && a.overlay.palette == p {
			if p.At == 0 {
				at = 0
			}
			reveal(w, overList, at)
		}
		return took
	})}
	if p.Text != "" {
		content = append([]gui.View{gui.Row(gui.ContainerCfg{
			ID: "over:text", Sizing: gui.FillFit, Padding: look.Pad(look.SpaceXS, look.PaletteRowPadX), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: p.Text},
			Content: []gui.View{wrapped(p.Text, c.Fg, look.TextBody.Set())},
		})}, content...)
	}
	if len(found) == 0 {
		content = append(content, overNote("Nothing matches", c))
	} else {
		row, head, shows := look.PaletteRow.Px(), look.PaletteHead.Px(), float32(0)
		heightOf := func(i int) float32 {
			if lines[i].Heading != "" {
				return head
			}
			return row
		}
		for i := 0; i < len(lines) && shows+heightOf(i) <= float32(height)*row+head; i++ {
			shows += heightOf(i) // so that the last one is whole
		}
		content = append(content, overLines(len(lines), heightOf, shows, c, func(i int) string {
			if lines[i].Heading != "" {
				return "# " + lines[i].Heading
			}
			return strconv.Itoa(lines[i].At) + found[lines[i].At].Title
		}, func(i int) gui.View {
			if h := lines[i].Heading; h != "" {
				return overHeading(h, c)
			}
			at := lines[i].At
			f := found[at]
			line := []gui.View{}
			if f.Later != nil {
				f.Detail = strings.TrimSuffix(f.Detail+". "+f.Later(), ". ")
			}
			if f.Kind == "Plugin" {
				line = append(line, markOf(c))
			}
			if f.Kind == "Cluster" {
				line = append(line, look.Dot(dotOf(c, f.Tone), look.DotSize.Set()))
			}
			end := f.Keys
			if end == "" && p.Only {
				end = f.Kind
			}
			size := look.PaletteText.Set()
			room := lineRoom(width, len(line)+3) - look.Width(w, end)
			if len(line) > 0 {
				room -= look.IconLarge.Px()
			}
			title := look.CutMiddle(w, f.Title, size, false, max(room*0.7, room-look.Width(w, f.Detail)))
			line = append(line, look.Text(title, c.Fg, size), look.Small(look.Cut(w, f.Detail, look.TextSmall.Set(), false, room-look.TextWidth(w, title, size, false)), c.Muted), look.Gap())
			if end != "" {
				line = append(line, look.Small(end, c.Muted))
			}
			return overLine("over:row-"+strconv.Itoa(at), f.Title+", "+f.Kind+" "+f.Detail, at == p.At, false, c, func(w *gui.Window) { run(at, w) }, line...)
		}))
	}
	return overBox("over:palette", says, width, c, content...)
}

func (a *App) columns(w *gui.Window, c *look.Colors) gui.View {
	p := a.overlay.columns
	t := a.columnsTable()
	if t == nil {
		return overBox("over:columns", "Choose columns", look.Px(460), c, look.Small("There is no list", c.Muted))
	}
	found := p.Rows(t.Layout())
	p.Move(0, len(found))
	width, height := overSize(w, len(found))
	width = min(width, look.Px(460))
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
		content = append(content, overNote("No column has that in its name", c))
	} else {
		content = append(content, overRowsView(len(found), height, c, func(i int) string { return "c:" + found[i].ID }, func(i int) gui.View {
			col := found[i]
			ink, note := c.Muted, "hidden"
			var mark []gui.View
			if col.Shown {
				ink, note, mark = c.Fg, "shown", append(mark, look.Icon(gui.IconCheck, c.Link, look.IconMedium.Set()))
			}
			fixed := col.Shown && !col.CanHide()
			if fixed && col.Pinned {
				note = "pinned"
			} else if fixed {
				note = "always shown"
			}
			size, room := look.PaletteText.Set(), lineRoom(width, 2)-look.IconLarge.Px()
			if fixed {
				room -= look.Width(w, note) + look.PaletteRowGap.Px()
			}
			line := []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: look.IconLarge.Px(), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: mark}), look.Text(look.Cut(w, col.Title, size, false, room), ink, size), look.Gap()}
			if fixed {
				line = append(line, look.Small(note, c.Muted))
			}
			return overLine("over:row-"+strconv.Itoa(i), col.Title+", "+note, i == p.At, col.Shown, c, func(*gui.Window) { toggle(i) }, line...)
		}))
	}
	foot := []gui.View{look.Button{ID: "over:reset", Label: "Reset", Says: "Reset the columns, their widths and the sort", Do: func(w *gui.Window) {
		t.ResetColumns()
		a.openColumns(w)
	}}.View(c)}
	if !a.onClusters() {
		compact := a.sh.Compact()
		foot = append(foot, look.Button{ID: "over:compact", Label: "Compact rows", On: compact, Do: func(*gui.Window) { a.sh.SetCompact(!compact) }}.View(c))
	}
	return overBox("over:columns", "Choose columns", width, c, append(content, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: look.PaletteRowGap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
		Content: []gui.View{beside(look.SpaceM, foot...), gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{wrapped("Enter, Space or a click: show or hide", c.Muted, look.TextSmall.Set())}})},
	}))...)
}

// overNote is a line of text where the rows are, or below them.
func overNote(text string, c *look.Colors) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: look.Pad(look.SpaceXS, look.PaletteRowPadX), SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(text, c.Muted, look.TextSmall.Set())}})
}

func wrapped(s string, color gui.Color, size float32) gui.View {
	return gui.Text(gui.TextCfg{Text: s, TextStyle: look.PlainStyle(color, size), Mode: gui.TextModeWrap, Sizing: gui.FillFit})
}
