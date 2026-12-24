package app

import (
	"slices"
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

// chosen is the ID of the row that the arrow keys are at while the keyboard is in
// the line above the rows.
func (o overlay) chosen() string {
	at := 0
	switch o.kind {
	case overPalette:
		at = o.palette.At
	case overNamespaces:
		at = o.namespaces.At
	case overColumns:
		at = o.columns.At
	case overFilters:
		at = o.filters.At
	case overValues:
		at = o.values.At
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

func (a *App) openNamespaces(w *gui.Window) {
	a.openOverlay(w, overlay{kind: overNamespaces, namespaces: a.sh.OpenNamespaces()})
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
	return min(overWidth, float32(ww)-24), max(min(count, overRows, int(float32(wh-150)/look.Room(overRow))), 1)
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
		ID: id, Sizing: gui.FillFixed, Height: look.Room(overRow), Color: bg, Radius: gui.RadiusPx(4), SizeBorder: gui.NoBorder, Padding: gui.NewPadding(0, 18, 0, 10),
		Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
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
	content := []gui.View{look.Strong(title, c.Muted, 11)}
	if title == shell.PluginGroup {
		content = append(content, markOf(c))
	}
	return gui.Row(gui.ContainerCfg{
		ID: "over:group-" + title, Sizing: gui.FillFixed, Height: look.Room(overRow), Color: c.Surface, Padding: gui.NewPadding(6, 18, 0, 10), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleHeading, A11YCfg: gui.A11YCfg{A11YLabel: title}, Spacing: gui.SpacingPx(5), Content: content,
	})
}

func overRowsView(count int, height int, c *look.Colors, key func(int) string, view func(int) gui.View) gui.View {
	return rows(overList, count, look.Room(overRow), gui.VirtualListCfg{
		Sizing: gui.FillFixed, Height: float32(height) * look.Room(overRow), Color: c.Surface, A11YCfg: gui.A11YCfg{A11YLabel: "Matches"},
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
			ID: "over:text", Sizing: gui.FillFit, Padding: gui.NewPadding(6, 10, 4, 10), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: p.Text},
			Content: []gui.View{wrapped(p.Text, c.Fg, 13)},
		})}, content...)
	}
	if len(found) == 0 {
		content = append(content, box(gui.FillFit, c.Surface, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(10), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("Nothing matches", c.Muted)}})))
	} else {
		content = append(content, overRowsView(len(lines), height, c, func(i int) string {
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
				line = append(line, look.Dot(dotOf(c, f.Tone), 8))
			}
			title := look.CutMiddle(w, f.Title, 13, false, width*0.6)
			line = append(line, look.Text(title, c.Fg, 13), look.Text(look.Cut(w, f.Detail, 11, false, width-60-look.Width(w, title)*1.1-look.Width(w, f.Keys)), c.Muted, 11), look.Gap())
			if f.Keys != "" {
				line = append(line, look.Text(f.Keys, c.Muted, 11))
			} else if p.Only {
				line = append(line, look.Text(f.Kind, c.Muted, 11))
			}
			return overLine("over:row-"+strconv.Itoa(at), f.Title+", "+f.Kind+" "+f.Detail, at == p.At, false, c, func(w *gui.Window) { run(at, w) }, line...)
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
	hint := "Enter: only this one  ·  Space or a click: one more, or one less"
	if favorite := a.hint([2]string{"favorite", "favourite"}); favorite != "" {
		hint += "  ·  " + favorite
	}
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
	t := a.columnsTable()
	if t == nil {
		return overBox("over:columns", "Choose columns", 460, c, look.Small("There is no list", c.Muted))
	}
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
	foot := []gui.View{look.Button{ID: "over:reset", Label: "Reset", Says: "Reset the columns, their widths and the sort", Do: func(w *gui.Window) {
		t.ResetColumns()
		a.openColumns(w)
	}}.View(c)}
	if !a.onClusters() {
		compact := a.sh.Compact()
		foot = append(foot, look.Button{ID: "over:compact", Label: "Compact rows", On: compact, Do: func(*gui.Window) { a.sh.SetCompact(!compact) }}.View(c))
	}
	return overBox("over:columns", "Choose columns", width, c, append(content, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.NewPadding(4, 8, 2, 8), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
		Content: append(foot, look.Gap(), look.Text("Enter, Space or a click: show or hide", c.Muted, 11)),
	}))...)
}

func wrapped(s string, color gui.Color, size float32) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size = color, look.Size(size)
	return gui.Text(gui.TextCfg{Text: s, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})
}
