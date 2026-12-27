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
	sideRow              = 26
	sideGrip, objectGrip = "side:grip", "object:grip"
	// sideWidth is that of a sidebar that was never sized, and gripStep how much
	// a key makes of it.
	sideWidth, gripStep = 232, 16
)

// newSide has the sidebar as the last run left it, and keeps what becomes of it.
func (a *App) newSide() {
	a.sideWidth = sideWidth
	side := &a.sh.Sidebar
	a.svc.Session.Read(func(s *session.Session) {
		if s.SidebarWidth > 0 {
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
		s.SidebarWidth, s.SidebarCollapsed, s.SidebarOpen, s.FavoriteKinds = int(a.sideWidth), side.Hidden, open, side.Favorites
	})
}

func (a *App) sizeSide(width float32) {
	a.sideWidth = min(max(width, minSide), maxSide)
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
	cfg.ID, cfg.ItemCount, cfg.FocusDisabled = id, count, true
	cfg.ItemHeight = func(int, float32) float32 { return height }
	if cfg.Sizing == (gui.Sizing{}) {
		cfg.Sizing = gui.FillFill
	}
	cfg.Padding, cfg.SizeBorder, cfg.Radius = gui.PaddingNone, gui.NoBorder, gui.RadiusPx(0)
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
			Sizing: gui.FillFit, Padding: gui.NewPadding(8, 8, 6, 8), SizeBorder: gui.NoBorder,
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
			Sizing: gui.FillFill, Padding: gui.PadAll(12), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("No kind has that in its name", c.Muted)},
		}))
	} else {
		content = append(content, rows("side:list", len(list), look.Room(sideRow), gui.VirtualListCfg{
			Color: c.Surface, A11YCfg: gui.A11YCfg{A11YLabel: "Kinds"},
			ItemKey: func(i int) string { return list[i].Key },
			ItemView: func(i int, _ float32) gui.View {
				return a.sideRow(w, c, list[i], width, focused && i == at, a.sideShows(list[i], shown), func(w *gui.Window) { click(i, w) })
			},
		}))
	}
	return gui.Column(gui.ContainerCfg{
		ID: sideID, Sizing: gui.FixedFill, Width: width, Color: c.Surface, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true, Focusable: true, A11YRole: gui.AccessRoleTree, A11YCfg: gui.A11YCfg{A11YLabel: "Kinds"}, A11YActive: on,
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
	indent := 10 + float32(r.Depth)*14
	room := width - indent - 28
	ink, size, bold := c.Fg, float32(13), false
	role, state := gui.AccessRoleTreeItem, gui.AccessStateNone
	var content []gui.View
	if r.Forward != "" {
		content = append(content, look.Dot(dotOf(c, r.Tone), 7))
		room -= 14
	}
	if !r.Leaf() {
		sign := "▸"
		if r.Open {
			sign, state = "▾", gui.AccessStateExpanded
		}
		content = append(content, look.Small(sign, c.Muted))
		if r.Title {
			ink, size, bold = c.Muted, 12, true
		}
		room -= 16
	}
	switch {
	case shown:
		ink, bold, state = c.Link, true, gui.AccessStateSelected
	case r.GVR != "" && !r.Available:
		ink = c.Muted
	}
	label := look.Cut(w, r.Label, size, bold, room)
	if bold {
		content = append(content, look.Strong(label, ink, size))
	} else {
		content = append(content, look.Text(label, ink, size))
	}
	says := r.Label
	if r.State != "" {
		says += ", " + r.State
	}
	starID := "side:star-" + r.Key
	if favorite := a.sh.Sidebar.IsFavorite(r.GVR); r.GVR != "" && r.Plugin == "" && (cursor || w.IsHovered("side:"+r.Key) || w.IsHovered(starID)) {
		star, does := gui.IconStarO, "Make "+r.Label+" a favourite"
		if favorite {
			star, does = gui.IconStar, r.Label+" is no longer a favourite"
		}
		content = append(content, look.Gap(), starButton(starID, star, does, c, func() { a.sh.Sidebar.ToggleFavorite(r.GVR) }))
	}
	if r.Plugin != "" {
		if r.Title {
			content = append(content, markOf(c))
			says += ", from plugins"
		} else {
			content = append(content, a.sideMore(w, c, r)...)
			says += ". " + plugins.Mark(r.Plugin)
		}
	}
	if r.GVR != "" && !r.Available {
		says += ", not served by this cluster"
		if len(content) > 1 {
		} else if look.Cut(w, r.Label, size, bold, room-look.Size(64)) == r.Label {
			content = append(content, look.Gap(), look.Text("not served", c.Muted, 11))
		}
	}
	bg, border := c.Surface, c.Surface
	if shown {
		bg = c.Hover
		border = bg
	}
	if cursor {
		border = c.Accent
	}
	cfg := gui.ContainerCfg{
		ID: "side:" + r.Key, Sizing: gui.FillFixed, Height: look.Room(sideRow), Color: bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(0),
		Padding: gui.NewPadding(0, 14, 0, indent), Spacing: gui.SpacingPx(6), VAlign: gui.VAlignMiddle, Clip: true,
		A11YRole: role, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: content,
		OnClick: func(ctx gui.EventCtx) {
			click(ctx.Window)
			ctx.Consume()
		},
	}
	if !r.Leaf() || r.Available {
		cfg.Hover = gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand}
	}
	return gui.Row(cfg)
}

// starButton is a small button in a row, for the mouse: the row has a key for it.
func starButton(id, star, says string, c *look.Colors, do func()) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FitFit, Padding: gui.NewPadding(2, 4, 2, 4), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(3), Hover: gui.HoverStyle{Color: c.Border, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleButton, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Icon(star, c.Muted, 11)},
		OnClick: func(ctx gui.EventCtx) {
			do()
			ctx.Consume()
			ctx.Window.InvalidateLayout()
		},
	})
}

// input is a line to type into. key sees the keys first.
func (a *App) input(id, placeholder, value string, typed func(string), enter func(*gui.Window), key func(gui.KeyCode, *gui.Window) bool) gui.View {
	c := look.Current()
	faint := gui.CurrentTheme().TextStyleBody
	text := faint
	text.Size, faint.Size, text.Color, faint.Color = look.Size(13), look.Size(13), c.Fg, c.Muted
	chosen := ""
	switch id {
	case inputID:
		chosen = a.overlay.chosen()
	case clusterBox:
		chosen = a.clusters.on
	}
	return gui.Input(gui.InputCfg{
		ID: id, Text: value, Placeholder: placeholder, Sizing: gui.FillFit, A11YCfg: gui.A11YCfg{A11YLabel: placeholder}, A11YActive: chosen,
		TextStyle: text, PlaceholderStyle: faint, Padding: gui.NewPadding(4, 8, 4, 8),
		Colors: gui.ColorSet{Base: c.Bg, Border: c.Border, BorderFocus: c.Accent},
		OnTextChanged: func(t string, ctx gui.EventCtx) {
			typed(t)
			ctx.Window.InvalidateLayout()
		},
		OnEnter: func(ctx gui.EventCtx) {
			enter(ctx.Window)
			ctx.Consume()
			ctx.Window.InvalidateLayout()
		},
		OnKeyDown: func(ctx gui.EventCtx) {
			if ctx.Event.Modifiers&(gui.ModCtrl|gui.ModAlt|gui.ModSuper) == 0 && key(ctx.Event.KeyCode, ctx.Window) {
				ctx.Consume()
				ctx.Window.InvalidateLayout()
			}
		},
	})
}
