package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	sideGrip, objectGrip = "side:grip", "object:grip"
	// gripStep is how much a key makes of a width, as at the usual text size.
	gripStep = 16
	// oldWidth was that of a sidebar that nobody sized, and was kept all the same.
	oldWidth = 232
)

// newSide has the sidebar as the last run left it, and keeps what becomes of it. Its width
// is as at the usual text size, 0 until the user sized it.
func (a *App) newSide() {
	side := &a.sh.Sidebar
	a.svc.Session.Read(func(s *session.Session) {
		if s.SidebarWidth > 0 && s.SidebarWidth != oldWidth {
			a.sideWidth = min(max(float32(s.SidebarWidth), minSide), maxSide)
		}
		side.Hidden, side.Open, side.Favorites = s.SidebarCollapsed, maps.Clone(s.SidebarOpen), slices.Clone(s.FavoriteKinds)
	})
	side.Kept = a.keepSide
}

func (a *App) keepSide() {
	side := &a.sh.Sidebar
	open := maps.Clone(side.Open)
	a.svc.Session.Update(func(s *session.Session) {
		s.SidebarWidth, s.SidebarCollapsed, s.SidebarOpen, s.FavoriteKinds = int(a.sideWidth+0.5), side.Hidden, open, side.Favorites
	})
}

// sidePx is how wide the sidebar is on the screen.
func (a *App) sidePx() float32 {
	if a.sideWidth == 0 {
		return look.SideWidth.Px()
	}
	return look.Px(a.sideWidth)
}

func (a *App) sizeSide(width float32) {
	if a.sideWidth = min(max(width/look.Scale(), minSide), maxSide); width == look.SideWidth.Px() {
		a.sideWidth = 0
	}
	a.keepSide()
}

// favorite is what the keys are at that can be a favourite: a namespace in the list
// of them, or a kind.
func (a *App) favorite() (namespace, gvr string) {
	switch {
	case a.names != nil:
		return a.atNamespace(), ""
	case a.overlay.kind != noOverlay:
	case a.w.FocusID() == sideID:
		return "", a.sh.Sidebar.Kind(a.sh.Snapshot())
	case a.listShown() && strings.HasPrefix(a.w.FocusID(), listID):
		return "", a.sh.List().GVR
	}
	return "", ""
}

// atCluster is the cluster that the keys are at in their list, "" for none.
func (a *App) atCluster() cluster.ContextID {
	if a.overlay.kind != noOverlay || a.w.FocusID() != clusterID {
		return ""
	}
	if l := shell.Clusters(a.sh.Snapshot().Contexts, a.clusters.filter, a.clusters.order, a.clusters.favorites); a.clusters.at.At < len(l) {
		return l[a.clusters.at.At].ID
	}
	return ""
}

func (a *App) toggleFavorite(*gui.Window) {
	if id := a.atCluster(); id != "" {
		a.toggleCluster(id)
	} else if namespace, gvr := a.favorite(); namespace != "" {
		a.sh.ToggleFavorite(namespace)
	} else {
		a.sh.Sidebar.ToggleFavorite(gvr)
	}
}

// rows is a list of rows of one height, of which those in view are made. The
// keyboard is somewhere else: with what has it, reveal shows the cursor.
func rows(id string, count int, height float32, cfg gui.VirtualListCfg) gui.View {
	return rowsOf(id, count, func(int) float32 { return height }, cfg)
}

// rowsOf are rows of any height.
func rowsOf(id string, count int, height func(int) float32, cfg gui.VirtualListCfg) gui.View {
	cfg.ID, cfg.ItemCount, cfg.FocusDisabled = id, count, true
	cfg.ItemHeight = func(i int, _ float32) float32 { return height(i) }
	if cfg.Sizing == (gui.Sizing{}) {
		cfg.Sizing = gui.FillFill
	}
	cfg.Padding, cfg.SizeBorder, cfg.Radius = gui.PaddingNone, gui.NoBorder, gui.NoRadius
	return gui.VirtualList(cfg)
}

func reveal(w *gui.Window, id string, at int) {
	w.QueueCommand(func(w *gui.Window) {
		w.ScrollIndexIntoView(id, at)
		w.InvalidateLayout()
	})
}

// sidebar has the kinds of the cluster on screen.
func (a *App) sidebar(w *gui.Window, c *look.Colors, width float32) gui.View {
	side := &a.sh.Sidebar
	snap := a.sh.Snapshot()
	side.SetPlugins(a.sideGroups())
	list := side.Rows(snap)
	focused := w.IsFocus(sideID)
	at, on := side.At(list), ""
	if at >= 0 && at < len(list) {
		on = "side:" + list[at].Key
	}
	shown := a.sh.Place().GVR
	if a.sh.Place().Plugin != (shell.PluginPage{}) || a.sh.Place().Page != "" {
		shown = ""
	}
	open := func(r shell.SideRow) {
		switch {
		case r.To != "":
			a.overThere, a.home = false, true
			a.forwardTo(r.Forward)
		case r.Page != (shell.PluginPage{}):
			a.overThere = false
			a.sh.OpenPlugin(r.Page)
		case r.Available:
			a.overThere = false
			if r.GVR == shown && a.sh.Object() == nil {
				a.home = true
			}
			a.sh.OpenKind(r.GVR)
		}
	}
	click := func(i int, w *gui.Window) {
		if i >= len(list) {
			return
		}
		r := list[i]
		if side.Cursor = r.Key; r.Leaf() {
			open(r)
		} else {
			side.Toggle(r.Key)
		}
		w.InvalidateLayout()
	}
	content := []gui.View{
		box(gui.FillFit, c.Surface, gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFit, Padding: look.Pad(look.SpaceM, look.SidePadX), SizeBorder: gui.NoBorder,
			Content: []gui.View{a.input(sideFilter, "Filter kinds", side.Filter, func(t string) {
				side.Filter, side.Cursor = t, ""
			}, func(w *gui.Window) {
				if r, ok := shell.First(side.Rows(snap)); ok {
					side.Filter, side.Cursor = "", r.Key
					open(r)
					if r.GVR != "" {
						side.Reveal(snap, r.GVR)
					}
					reveal(w, "side:list", side.At(side.Rows(snap)))
				}
			}, func(k gui.KeyCode, w *gui.Window) bool {
				switch k {
				case gui.KeyEscape:
					side.Filter = ""
					w.SetFocus(sideID)
				case gui.KeyDown:
					w.SetFocus(sideID)
				default:
					return false
				}
				return true
			})},
		})),
	}
	if len(list) == 0 {
		content = append(content, gui.Column(gui.ContainerCfg{
			Sizing: gui.FillFill, Padding: look.Pad(look.SpaceM, look.SidePadX), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("No kind has that in its name", c.Muted)},
		}))
	} else {
		content = append(content, rows("side:list", len(list), look.SideRow.Px(), gui.VirtualListCfg{
			Color: c.Surface, A11YCfg: gui.A11YCfg{A11YLabel: "Kinds"},
			ItemKey: func(i int) string { return list[i].Key },
			ItemView: func(i int, _ float32) gui.View {
				return a.sideRow(w, c, list[i], width, focused && i == at, a.sideShows(list[i], shown), func(w *gui.Window) { click(i, w) })
			},
		}))
	}
	return gui.Column(gui.ContainerCfg{
		ID: sideID, Sizing: gui.FixedFill, Width: width, Color: c.Surface, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
		SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true, Focusable: true, A11YRole: gui.AccessRoleTree, A11YCfg: gui.A11YCfg{A11YLabel: "Kinds"}, A11YActive: on,
		OnKeyDown: func(ctx gui.EventCtx) {
			if ctx.Event.Modifiers != 0 {
				return
			}
			switch ctx.Event.KeyCode {
			case gui.KeyUp:
				side.Move(list, -1)
			case gui.KeyDown:
				side.Move(list, 1)
			case gui.KeyPageUp:
				side.Move(list, -15)
			case gui.KeyPageDown:
				side.Move(list, 15)
			case gui.KeyHome:
				side.Move(list, -len(list))
			case gui.KeyEnd:
				side.Move(list, len(list))
			case gui.KeyLeft:
				side.Out(list)
			case gui.KeyRight:
				side.In(list)
			case gui.KeyEnter, gui.KeySpace, gui.KeyKPEnter:
				click(at, ctx.Window)
			case gui.KeyBackspace:
				side.Type(snap, "")
			default:
				return
			}
			ctx.Consume()
			reveal(ctx.Window, "side:list", side.At(side.Rows(snap)))
		},
		OnChar: func(ctx gui.EventCtx) {
			// Typing filters, as in the list of clusters.
			r := ctx.Event.CharCode
			if r <= ' ' || r == '?' || r == 0x7f || ctx.Event.Modifiers&(gui.ModCtrl|gui.ModAlt|gui.ModSuper) != 0 {
				return
			}
			if r == '/' {
				ctx.Window.SetFocus(sideFilter)
			} else {
				side.Type(snap, string(rune(r)))
				reveal(ctx.Window, "side:list", side.At(side.Rows(snap)))
			}
			ctx.Consume()
		},
		Content: content,
	})
}

func (a *App) sideRow(w *gui.Window, c *look.Colors, r shell.SideRow, width float32, cursor, shown bool, click func(*gui.Window)) gui.View {
	l := sideLine{SideRow: r, cursor: cursor, shown: shown, dot: dotOf(c, r.Tone), click: click}
	starID := "side:star-" + r.Key
	if favorite := a.sh.Sidebar.IsFavorite(r.GVR); r.GVR != "" && r.Plugin == "" && (cursor || w.IsHovered("side:"+r.Key) || w.IsHovered(starID)) {
		star, does := gui.IconStarO, "Make "+r.Label+" a favourite"
		if favorite {
			star, does = gui.IconStar, r.Label+" is no longer a favourite"
		}
		l.star = starButton(starID, star, does, c, func() { a.sh.Sidebar.ToggleFavorite(r.GVR) })
	}
	if r.Plugin != "" && !r.Title {
		l.more = a.sideMore(w, c, r)
	}
	return l.view(w, c, width)
}

// sideLine is a line of the sidebar.
type sideLine struct {
	shell.SideRow
	cursor, shown bool
	// dot is the colour of a forward.
	dot gui.Color
	// star is at its end, nil for none, and more what the plugin of it has there.
	star  gui.View
	more  []gui.View
	click func(*gui.Window)
}

func (l sideLine) view(w *gui.Window, c *look.Colors, width float32) gui.View {
	in, gap := float32(l.Depth)*look.SideIndent.Px(), look.SpaceS.Px()
	room := width - in - 2*look.SidePadX.Px() - 2
	ink, size, bold := c.Fg, look.SideText.Set(), false
	role, state := gui.AccessRoleTreeItem, gui.AccessStateNone
	var content []gui.View
	if l.Forward != "" {
		content = append(content, look.Dot(l.dot, look.DotSmall.Set()), space(gap))
		room -= look.DotSmall.Px() + gap
	}
	if !l.Leaf() {
		sign := "▸"
		if l.Open {
			sign, state = "▾", gui.AccessStateExpanded
		}
		// As wide as the kinds below it are further in, so that the names are in a line.
		content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: look.SideIndent.Px(), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{look.Small(sign, c.Muted)}}))
		if l.Title {
			ink, size, bold = c.Muted, look.SideTitleText.Set(), true
		}
		room -= look.SideIndent.Px()
	}
	if l.star != nil {
		room -= gap + starWidth(w)
	}
	switch {
	case l.shown:
		ink, bold, state = c.Link, true, gui.AccessStateSelected
	case l.GVR != "" && !l.Available:
		ink = c.Muted
	}
	label := look.Cut(w, l.Label, size, bold, room)
	if bold {
		content = append(content, look.Strong(label, ink, size))
	} else {
		content = append(content, look.Text(label, ink, size))
	}
	says := l.Label
	if l.State != "" {
		says += ", " + l.State
	}
	switch {
	case l.Plugin != "" && l.Title:
		content = append(content, space(gap), markOf(c))
		says += ", from plugins"
	case l.Plugin != "":
		for _, v := range l.more {
			content = append(content, space(gap), v)
		}
		says += ". " + plugins.Mark(l.Plugin)
	case l.star != nil:
		content = append(content, look.Gap(), l.star)
	}
	if l.GVR != "" && !l.Available {
		says += ", not served by this cluster"
		const note = "not served"
		if l.star == nil && look.Cut(w, l.Label, size, bold, room-look.Width(w, note)-gap) == l.Label {
			content = append(content, look.Gap(), look.Small(note, c.Muted))
		}
	}
	cfg := gui.ContainerCfg{
		ID: "side:" + l.Key, Sizing: gui.FillFixed, Height: look.SideRow.Px(), Color: c.Surface, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		Padding: gui.NewPadding(0, look.SidePadX.Px()+1, 0, in+look.SidePadX.Px()+1), Spacing: gui.NoSpacing, VAlign: gui.VAlignMiddle, Clip: true,
		A11YRole: role, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: content,
		OnClick: func(ctx gui.EventCtx) {
			l.click(ctx.Window)
			ctx.Consume()
		},
	}
	hot := false
	if !l.Leaf() || l.Available {
		cfg.Hover, hot = gui.HoverStyle{Cursor: gui.CursorPointingHand}, w.IsHovered(cfg.ID)
	}
	if l.shown || l.cursor || hot {
		// What marks it begins where its group does, and only these rows have it: the
		// sidebar is drawn anew with every frame of a list.
		bg, border := c.Surface, c.Surface
		if l.shown || hot {
			bg, border = c.Hover, c.Hover
		}
		if l.cursor {
			border = c.Accent
		}
		cfg.Padding, cfg.Content = gui.NewPadding(0, 0, 0, in), []gui.View{gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFill, Color: bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: look.SideRadius.Radius(), Padding: gui.PadVH(0, look.SidePadX.Px()), Spacing: gui.NoSpacing, VAlign: gui.VAlignMiddle, Clip: true, Content: content,
		})}
	}
	return gui.Row(cfg)
}

// space is room of a width between two things in a row.
func space(width float32) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: width, Height: 1, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder})
}

// starButton is a small button in a row, for the mouse: the row has a key for it.
func starButton(id, star, says string, c *look.Colors, do func()) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FitFit, Padding: look.Pad(look.SpaceXXS, look.SpaceXS), SizeBorder: gui.NoBorder, Radius: look.ButtonRadius.Radius(), Hover: gui.HoverStyle{Color: c.Border, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleButton, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Icon(star, c.Muted, look.IconSmall.Set())},
		OnClick: func(ctx gui.EventCtx) {
			do()
			ctx.Consume()
			ctx.Window.InvalidateLayout()
		},
	})
}

// starWidth is the room that a starButton needs.
func starWidth(*gui.Window) float32 { return look.Size(look.IconSmall.Set()+2) + 2*look.SpaceXS.Px() }

// input is a line to type into. key sees the keys first.
func (a *App) input(id, placeholder, value string, typed func(string), enter func(*gui.Window), key func(gui.KeyCode, *gui.Window) bool) gui.View {
	chosen := ""
	switch id {
	case inputID:
		chosen = a.overlay.chosen()
	case clusterBox:
		chosen = a.clusters.on
	}
	return typeIn(look.Field(look.Current(), id == sideFilter || id == setSearch), id, placeholder, value, chosen, typed, enter, key)
}

// typeIn is an input that looks as cfg.
func typeIn(cfg gui.InputCfg, id, placeholder, value, chosen string, typed func(string), enter func(*gui.Window), key func(gui.KeyCode, *gui.Window) bool) gui.View {
	cfg.ID, cfg.Text, cfg.Placeholder, cfg.Sizing, cfg.NoMinWidthFloor = id, value, placeholder, gui.FillFit, true
	cfg.A11YCfg, cfg.A11YActive = gui.A11YCfg{A11YLabel: placeholder}, chosen
	cfg.OnTextChanged = func(t string, ctx gui.EventCtx) {
		typed(t)
		ctx.Window.InvalidateLayout()
	}
	cfg.OnEnter = func(ctx gui.EventCtx) {
		enter(ctx.Window)
		ctx.Consume()
		ctx.Window.InvalidateLayout()
	}
	cfg.OnKeyDown = func(ctx gui.EventCtx) {
		if ctx.Event.Modifiers&(gui.ModCtrl|gui.ModAlt|gui.ModSuper) == 0 && key(ctx.Event.KeyCode, ctx.Window) {
			ctx.Consume()
			ctx.Window.InvalidateLayout()
		}
	}
	return gui.Input(cfg)
}
