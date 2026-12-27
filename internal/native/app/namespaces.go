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
	// nameField is how high the field is, namesWidth the least width of its list.
	nameField  = 28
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

	text, placeholder := a.sh.NamespaceText(), a.sh.Selection()
	if open {
		text, placeholder = a.names.Text(), "Search namespaces…"
	}
	border := c.Border
	if on {
		border = c.Accent
	}
	cross := !open && len(a.sh.Snapshot().Selected) > 0 && width >= 130
	room, height := width-24, look.Room(nameField)-2
	if cross {
		room -= look.Size(11) + 10
	}
	style := look.PlainStyle(c.Fg, 12)
	faint := look.PlainStyle(c.Muted, 12)
	chosen := ""
	if open {
		chosen = namesRow + strconv.Itoa(a.names.At)
	}
	// The box has the focus ring; that of the input is cut off.
	line := []gui.View{gui.Input(gui.InputCfg{
		ID: namesID, Text: text, Placeholder: placeholder, A11YCfg: gui.A11YCfg{A11YLabel: "Namespaces"}, A11YActive: chosen,
		Sizing: gui.FixedFixed, Width: room, Height: height, NoMinWidthFloor: true, Padding: gui.NewPadding(0, 2, 0, 8), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		TextStyle: style, PlaceholderStyle: faint, Colors: gui.ColorSet{Base: c.Bg, Hover: c.Bg, Focus: c.Bg, Border: c.Bg, BorderFocus: c.Bg},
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
			ID: namesID + "-shown", Sizing: gui.FixedFixed, Width: room, Height: height, Color: c.Bg, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Padding: gui.NewPadding(0, 2, 0, 8),
			VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorIBeam}, OnClick: press,
			Content: []gui.View{look.Text(look.Cut(w, a.sh.Selection(), 12, false, room-10), ink, 12)},
		}))
	}
	content := []gui.View{gui.Canvas(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: room, Height: height, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true, Content: line,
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
	return gui.Row(gui.ContainerCfg{
		ID: namesID + "-field", Sizing: gui.FixedFixed, Width: width, Height: height + 2, Color: c.Bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4),
		Padding: gui.NewPadding(0, 6, 0, 0), Spacing: gui.NoSpacing, VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleCombobox, A11YState: state,
		A11YCfg: gui.A11YCfg{A11YLabel: "Namespaces: " + a.sh.Selection()}, OnClick: press, Content: content,
	})
}

// namespaceList lies below the field, over the content.
func (a *App) namespaceList(w *gui.Window, c *look.Colors, width float32) gui.View {
	p := a.names
	found := a.sh.NamespaceRows(p)
	p.Move(0, len(found))
	window, height := overSize(w, len(found))
	width = min(max(width, look.Room(namesWidth)), window)
	content := []gui.View{rows(namesList, len(found), look.Room(overRow), gui.VirtualListCfg{
		Sizing: gui.FillFixed, Height: float32(height) * look.Room(overRow), Color: c.Surface, A11YCfg: gui.A11YCfg{A11YLabel: "Namespaces"},
		ItemKey: func(i int) string { return "n:" + found[i].Name }, ItemView: func(i int, _ float32) gui.View { return a.namespaceRow(w, c, i, found[i], width) },
	})}
	note := func(s string) {
		content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(4, 10, 4, 10), SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(s, c.Muted, 11)}}))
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
		ID: "namespaces:over", Float: true, FloatAutoFlip: true, FloatAnchor: gui.FloatBottomLeft, FloatTieOff: gui.FloatTopLeft, FloatOffsetY: 4, FloatZIndex: 50,
		Sizing: gui.FixedFit, Width: width, Color: c.Surface, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(6), Padding: gui.PadAll(4), Spacing: gui.NoSpacing,
		Shadow: &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 80), OffsetY: 4, BlurRadius: 14}, Content: content,
		OnClick: func(ctx gui.EventCtx) { ctx.Consume() }, OnMouseScroll: func(ctx gui.EventCtx) { ctx.Consume() },
	})
}

func (a *App) namespaceRow(w *gui.Window, c *look.Colors, i int, r shell.NamespaceRow, width float32) gui.View {
	p := a.names
	box := gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: look.Size(14), Height: look.Size(14), Color: c.Bg, ColorBorder: c.Thumb, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(3), Padding: gui.PaddingNone,
		HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
	}
	state, bg := gui.AccessStateNone, c.Surface
	if r.Selected {
		state, box.Color, box.ColorBorder, box.Content = gui.AccessStateSelected, c.Fill, c.Fill, []gui.View{look.Icon(gui.IconCheck, look.White, 9)}
	}
	if i == p.At {
		bg = c.Selected
	}
	line := []gui.View{gui.Row(box), look.Text(look.Cut(w, r.Label, 13, false, width-100-look.Width(w, r.Note)), c.Fg, 13), look.Gap()}
	if r.Note != "" {
		line = append(line, look.Text(r.Note, c.Muted, 11))
	}
	if r.Name != "" && (r.Favorite || i == p.At) {
		star, says := gui.IconStarO, "Make "+r.Name+" a favourite"
		if r.Favorite {
			star, says = gui.IconStar, r.Name+" is no longer a favourite"
		}
		line = append(line, starButton("namespaces:star-"+strconv.Itoa(i), star, says, c, func() { a.sh.ToggleFavorite(r.Name) }))
	}
	return gui.Row(gui.ContainerCfg{
		ID: namesRow + strconv.Itoa(i), Sizing: gui.FillFixed, Height: look.Room(overRow), Color: bg, Radius: gui.RadiusPx(4), SizeBorder: gui.NoBorder, Padding: gui.NewPadding(0, 14, 0, 8),
		Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle, Clip: true, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: strings.TrimSpace(r.Label + " " + r.Note)}, Content: line,
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			p.At = i
			a.chose(ctx.Window, a.sh.ChooseNamespace(p, r, false))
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
