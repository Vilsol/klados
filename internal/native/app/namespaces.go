package app

import (
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	namesID   = "header:namespaces"
	namesList = "namespaces:list"
	namesRow  = "namespaces:row-"
	// namesWidth is the least width of the list, as at the usual text size.
	namesWidth = 300
)

// namespaces is the field that says which namespaces are on screen, and the way
// to others: what is typed into it filters the list below it.
func (a *App) namespaces(w *gui.Window, c *look.Colors, width float32) gui.View {
	on := w.IsFocus(namesID)
	if on && !a.namesOn && a.names == nil {
		w.QueueCommand(selectText) // Tab came to it
	}
	if !on {
		a.names = nil // the user went elsewhere
	}
	a.namesOn = on
	open := a.names != nil

	border := c.Border
	if on {
		border = c.Accent
	}
	cross := !open && len(a.sh.Snapshot().Selected) > 0 && width >= look.Px(130)
	inner := width - 2*look.PickerBorder.Set()
	room, height := inner-look.Width(w, "▾")-look.PickerPadX.Px(), look.PickerHeight.Px()-2*look.PickerBorder.Set()
	if cross {
		room -= starWidth(w)
	}
	pad := gui.NewPadding(0, look.SpaceXXS.Px(), 0, look.PickerPadX.Px())
	size := look.PickerText.Set()
	text, placeholder, chosen := a.sh.NamespaceText(), a.sh.Selection(), ""
	if open {
		text, placeholder = a.names.Text(), look.Cut(w, "Search namespaces…", size, false, room-pad.Left-pad.Right)
		chosen = namesRow + strconv.Itoa(a.names.At)
	}
	// The box has the focus ring; that of the input is cut off.
	line := []gui.View{gui.Input(gui.InputCfg{
		ID: namesID, Text: text, Placeholder: placeholder, A11YCfg: gui.A11YCfg{A11YLabel: "Namespaces"}, A11YActive: chosen,
		Sizing: gui.FixedFixed, Width: room, Height: height, NoMinWidthFloor: true, Padding: pad, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		TextStyle: look.PlainStyle(c.Fg, size), PlaceholderStyle: look.PlainStyle(c.Muted, size), Colors: gui.ColorSet{Base: c.Bg, Hover: c.Bg, Focus: c.Bg, Border: c.Bg, BorderFocus: c.Bg},
		OnTextChanged: func(t string, ctx gui.EventCtx) {
			a.showNamespaces(ctx.Window)
			a.names.Type(t)
			reveal(ctx.Window, namesList, 0)
		},
		OnEnter: a.onNamespaceKey, OnKeyDown: a.onNamespaceKey,
	})}
	press := func(ctx gui.EventCtx) {
		if a.names != nil {
			a.closeNamespaces(ctx.Window)
		} else {
			a.openNamespaces(ctx.Window)
		}
		ctx.Consume()
	}
	if !open {
		ink := c.Muted
		if len(a.sh.Snapshot().Selected) > 0 {
			ink = c.Fg
		}
		// It lies over the input, whose text may be longer than there is room for.
		line = append(line, gui.Row(gui.ContainerCfg{
			ID: namesID + "-shown", Sizing: gui.FixedFixed, Width: room, Height: height, Color: c.Bg, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Padding: pad,
			VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorIBeam}, OnClick: press,
			Content: []gui.View{look.Text(look.Cut(w, a.sh.Selection(), size, false, room-pad.Left-pad.Right), ink, size)},
		}))
	}
	content := []gui.View{gui.Canvas(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: room, Height: height, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Content: line,
	})}
	if cross {
		content = append(content, starButton(namesID+"-clear", gui.IconClose, "Clear: all namespaces", c, func() { a.sh.SelectNamespaces() }))
	}
	content = append(content, look.Gap(), look.Small("▾", c.Muted))
	state := gui.AccessStateNone
	if open {
		state = gui.AccessStateExpanded
		content = append(content, a.namespaceList(w, c, width))
	}
	return pickerFrame(namesID+"-field", "Namespaces: "+a.sh.Selection(), c, width, border, state, press, content...)
}

// pickerFrame is what is around the field of the namespaces.
func pickerFrame(id, says string, c *look.Colors, width float32, border gui.Color, state gui.AccessState, press func(gui.EventCtx), content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FixedFixed, Width: width, Height: look.PickerHeight.Px(), Color: c.Bg, ColorBorder: border, SizeBorder: look.PickerBorder.Border(), Radius: look.PickerRadius.Radius(),
		Padding: gui.NewPadding(0, look.PickerPadX.Px(), 0, 0), Spacing: gui.NoSpacing, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleCombobox, A11YState: state,
		A11YCfg: gui.A11YCfg{A11YLabel: says}, OnClick: press, Content: content,
	})
}

// namespaceList lies below the field, over the content.
func (a *App) namespaceList(w *gui.Window, c *look.Colors, width float32) gui.View {
	p := a.names
	found := a.sh.NamespaceRows(p)
	p.Move(0, len(found))
	window, height := overSize(w, len(found))
	width = min(max(width, look.Px(namesWidth)), window)
	content := []gui.View{rows(namesList, len(found), look.PickerRow.Px(), gui.VirtualListCfg{
		Sizing: gui.FillFixed, Height: float32(height) * look.PickerRow.Px(), Color: c.Surface, A11YCfg: gui.A11YCfg{A11YLabel: "Namespaces"},
		ItemKey: func(i int) string { return "n:" + found[i].Name }, ItemView: func(i int, _ float32) gui.View {
			return a.namespaceRow(w, c, i, found[i], width-2*(look.MenuPad.Px()+look.MenuBorder.Set()))
		},
	})}
	note := func(s string) {
		content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: look.Pad(look.SpaceXS, look.PickerPadX), SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(s, c.Muted, look.TextSmall.Set())}}))
	}
	if why := a.sh.NamespaceNote(); why != "" {
		note(why)
	} else if len(found) == 1 {
		note("No namespace has that in its name")
	} else if n := len(a.sh.Snapshot().Namespaces.Names); n > height {
		note(list.Count(n) + " namespaces  ·  Shift+Enter: only this one")
	} else {
		note("Shift+Enter: only this one")
	}
	return gui.Column(gui.ContainerCfg{
		ID: "namespaces:over", Float: true, FloatAutoFlip: true, FloatAnchor: gui.FloatBottomLeft, FloatTieOff: gui.FloatTopLeft, FloatOffsetY: look.SpaceXS.Px(), FloatZIndex: 50,
		Sizing: gui.FixedFit, Width: width, Color: c.Surface, ColorBorder: c.Border, SizeBorder: look.MenuBorder.Border(), Radius: look.MenuRadius.Radius(), Padding: look.PadAll(look.MenuPad), Spacing: gui.NoSpacing,
		Shadow: &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 80), OffsetY: look.Px(4), BlurRadius: look.Px(14)}, Content: content,
		OnClick: func(ctx gui.EventCtx) { ctx.Consume() }, OnMouseScroll: func(ctx gui.EventCtx) { ctx.Consume() },
	})
}

func (a *App) namespaceRow(w *gui.Window, c *look.Colors, i int, r shell.NamespaceRow, width float32) gui.View {
	p := a.names
	var star gui.View
	if r.Name != "" && (r.Favorite || i == p.At) {
		sign, says := gui.IconStarO, "Make "+r.Name+" a favourite"
		if r.Favorite {
			sign, says = gui.IconStar, r.Name+" is no longer a favourite"
		}
		star = starButton("namespaces:star-"+strconv.Itoa(i), sign, says, c, func() { a.sh.ToggleFavorite(r.Name) })
	}
	return namespaceLine(w, c, namesRow+strconv.Itoa(i), r, i == p.At, width, star, func(w *gui.Window) {
		p.At = i
		a.chose(w, a.sh.ChooseNamespace(p, r, false))
	})
}

// namespaceLine is a line of the list, with a star at its end or nil.
func namespaceLine(w *gui.Window, c *look.Colors, id string, r shell.NamespaceRow, at bool, width float32, star gui.View, do func(*gui.Window)) gui.View {
	box := gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: look.CheckSize.Px(), Height: look.CheckSize.Px(), Color: c.Bg, ColorBorder: c.Thumb, SizeBorder: look.CheckBorder.Border(), Radius: look.CheckRadius.Radius(), Padding: gui.PaddingNone,
		HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
	}
	state, bg := gui.AccessStateNone, c.Surface
	if r.Selected {
		state, box.Color, box.ColorBorder, box.Content = gui.AccessStateSelected, c.Fill, c.Fill, []gui.View{look.Icon(gui.IconCheck, look.White, look.CheckSize.Set()*0.65)}
	}
	if at {
		bg = c.Selected
	}
	size := look.PickerText.Set()
	room := width - 2*look.PickerPadX.Px() - look.CheckSize.Px() - 2*look.PickerGap.Px()
	if r.Note != "" {
		room -= look.Width(w, r.Note) + look.PickerGap.Px()
	}
	if star != nil {
		room -= starWidth(w) + look.PickerGap.Px()
	}
	line := []gui.View{gui.Row(box), look.Text(look.Cut(w, r.Label, size, false, room), c.Fg, size), look.Gap()}
	if r.Note != "" {
		line = append(line, look.Small(r.Note, c.Muted))
	}
	if star != nil {
		line = append(line, star)
	}
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFixed, Height: look.PickerRow.Px(), Color: bg, Radius: look.PickerRadius.Radius(), SizeBorder: gui.NoBorder, Padding: gui.PadVH(0, look.PickerPadX.Px()),
		Spacing: look.PickerGap.Gap(), VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: strings.TrimSpace(r.Label + " " + r.Note)}, Content: line,
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			do(ctx.Window)
		},
	})
}

// showNamespaces opens the list, if it is not, and gives the field the keyboard.
func (a *App) showNamespaces(w *gui.Window) {
	if a.names == nil {
		a.names, a.namesBefore = a.sh.OpenNamespaces(), ""
		if !a.wasHome && !a.home {
			a.namesBefore = w.FocusID()
		}
		reveal(w, namesList, a.names.At)
	}
	a.home, a.sent, a.namesOn = false, false, true
	w.SetFocus(namesID)
}

// openNamespaces does it with the text selected: what is typed takes its place.
func (a *App) openNamespaces(w *gui.Window) {
	a.showNamespaces(w)
	selectText(w)
}

// closeNamespaces gives the keyboard back to what had it.
func (a *App) closeNamespaces(w *gui.Window) {
	if a.names = nil; a.namesBefore == "" {
		a.home = true
	} else {
		w.SetFocus(a.namesBefore)
	}
	w.InvalidateLayout()
}

// selectText selects the text of the field, by the key for that: the toolkit has no
// other way.
func selectText(w *gui.Window) {
	if w.IsFocus(namesID) {
		w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyA, Modifiers: gui.ModCtrl})
	}
}

func (a *App) onNamespaceKey(ctx gui.EventCtx) {
	key, ok := chordOf(ctx.Event)
	if !ok {
		return
	}
	w := ctx.Window
	if a.names == nil {
		if key.String() == "Down" || key.String() == "Up" {
			a.openNamespaces(w)
			ctx.Consume()
		}
		return
	}
	_, page := overSize(w, overRows)
	took, closes := a.sh.NamespaceKey(a.names, key, page)
	switch {
	case took && key.Key == "Enter":
		a.chose(w, closes)
	case took && closes:
		a.closeNamespaces(w)
	case took:
		reveal(w, namesList, a.names.At)
		w.InvalidateLayout()
	case closes:
		a.names = nil // and Tab goes on
	}
	if took {
		ctx.Consume()
	}
}

// chose shows and says what is on screen now. What was typed is selected, for the
// next name.
func (a *App) chose(w *gui.Window, closes bool) {
	w.Announce("Namespaces: " + a.sh.Selection())
	if closes {
		a.closeNamespaces(w)
		return
	}
	w.QueueCommand(selectText)
	w.InvalidateLayout()
}

// atNamespace is the one that the keys are at in the list, "" for none.
func (a *App) atNamespace() string {
	if a.names != nil {
		if found := a.sh.NamespaceRows(a.names); a.names.At < len(found) {
			return found[a.names.At].Name
		}
	}
	return ""
}
