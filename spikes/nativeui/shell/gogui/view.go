package gogui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-gui-org/go-glyph"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

const (
	headerH = 48
	tabsH   = 34
	statusH = 24
	rowH    = 26
)

// IDs the scripted tests and the focus code use. go-gui scopes an ID by
// the IDs of its ancestors (id_resolve.go), so an ID that code addresses
// (SetFocus, ScrollToIndex, IsFocus) must be absolute: one with ":" in it
// is used as is.
const (
	IDSidebarSplit = "shell:sidebar-split"
	IDPanelSplit   = "shell:panel-split"
	IDNamespaces   = "shell:namespaces"
	IDClusters     = "shell:clusters"
	IDPaletteInput = "shell:palette-input"
	IDConfirmInput = "shell:confirm-input"
	IDContent      = "shell:content"
)

func (s *Shell) text(str string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color, st.Size = c, size
	return gui.Text(gui.TextCfg{Text: str, TextStyle: st})
}

func (s *Shell) bold(str string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color, st.Size = c, size
	st.Typeface = glyph.TypefaceBold
	return gui.Text(gui.TextCfg{Text: str, TextStyle: st})
}

func (s *Shell) muted(str string, size float32) gui.View { return s.text(str, s.C.Muted, size) }

func (s *Shell) fs(d float32) float32 { return float32(s.fontSize) + d }

// view is the window's view function.
func (s *Shell) view(w *gui.Window) gui.View {
	a := s.App
	if a.Theme != s.theme || a.FontSize() != s.fontSize {
		s.applyTheme()
	}
	if s.OnFrame != nil {
		s.OnFrame(w)
	}
	clear(s.textIDs)
	_, wh := w.WindowSize()
	a.SetWindowHeight(wh - headerH - tabsH - statusH)
	s.gc()
	s.scheduleTick(a.Tick())

	body := s.mainArea(w)
	if !a.SidebarCollapsed {
		body = s.withSidebar(w, body)
	}
	content := []gui.View{
		s.header(w),
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: []gui.View{body}}),
		s.statusBar(w),
	}
	content = append(content, s.overlays(w)...)
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   s.C.Bg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: content,
	})
}

// --- header ---

func (s *Shell) dot(st shell.ConnState) gui.View {
	c := map[shell.ConnState]gui.Color{shell.Connected: s.C.Healthy, shell.Connecting: s.C.Warning,
		shell.ConnError: s.C.Destructive, shell.Disconnected: s.C.MutedFg}[st]
	return gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: 10, Height: 10, Radius: gui.RadiusPx(5), Color: c,
		Padding: gui.PaddingNone, A11YRole: gui.AccessRoleImage, A11YCfg: gui.A11YCfg{A11YLabel: "connection " + st.String()}})
}

func (s *Shell) header(w *gui.Window) gui.View {
	a := s.App
	ctxOpts := make([]gui.SelectOption, 0, len(a.Contexts))
	for _, c := range a.Contexts {
		ctxOpts = append(ctxOpts, gui.SelectOption{Label: c.DisplayName, Value: c.ID})
	}
	var sel []string
	if a.Active != "" {
		sel = []string{a.Active}
	}
	items := []gui.View{
		s.bold("Klados", s.C.Accent, s.fs(3)),
		s.tip(w, "tip-conn", "Connection: "+a.Conn(a.Active).State.String(), s.dot(a.Conn(a.Active).State)),
		gui.Select(gui.SelectCfg{
			ID:          IDClusters,
			Placeholder: "No cluster selected",
			Options:     ctxOpts,
			Selected:    sel,
			MinWidth:    240,
			A11YCfg:     gui.A11YCfg{A11YLabel: "Cluster"},
			OnSelect: func(v []string, ctx gui.EventCtx) {
				if len(v) > 0 {
					a.Navigate(shell.Route{Kind: shell.RouteCluster, Context: v[0]})
				}
			},
		}),
	}
	if c := a.Conn(a.Active); a.Active != "" && c.State == shell.Connected {
		nsOpts := make([]gui.SelectOption, 0, len(c.Namespaces))
		for _, n := range c.Namespaces {
			nsOpts = append(nsOpts, gui.SelectOption{Label: n, Value: n})
		}
		items = append(items, gui.Select(gui.SelectCfg{
			ID:             IDNamespaces,
			Placeholder:    "All Namespaces",
			Options:        nsOpts,
			Selected:       slices.Clone(a.SelectedNamespaces()),
			SelectMultiple: true,
			MinWidth:       256,
			MaxWidth:       256,
			A11YCfg:        gui.A11YCfg{A11YLabel: "Namespaces"},
			OnSelect:       func(v []string, ctx gui.EventCtx) { a.SetNamespaces(v) },
		}))
		if len(a.SelectedNamespaces()) > 0 {
			items = append(items, s.button("ns-all", "All", "Select all namespaces", func() { a.SetNamespaces(nil) }))
		}
	}
	right := []gui.View{}
	if a.Prefs.ReadOnly {
		right = append(right, s.badge("READ-ONLY", s.C.Warning))
	}
	right = append(right,
		s.button("hdr-palette", "Ctrl+K", "Command palette", a.OpenPalette),
		s.button("hdr-theme", themeIcon(a.Prefs.Theme), "Theme: "+firstNonEmpty(a.Prefs.Theme, "system")+" (Ctrl+Shift+T)", a.CycleTheme),
		s.button("hdr-settings", "Settings", "Settings (Ctrl+,)", func() { a.OpenTab(shell.Route{Kind: shell.RouteSettings}) }),
	)
	items = append(items, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, Spacing: gui.SpacingSmall, Content: right}))
	return gui.Row(gui.ContainerCfg{
		Sizing:     gui.FillFixed,
		Height:     headerH,
		Color:      s.C.Surface,
		Padding:    gui.NewPadding(0, 12, 0, 12),
		Spacing:    gui.SpacingMedium,
		VAlign:     gui.VAlignMiddle,
		SizeBorder: gui.NoBorder,
		A11YRole:   gui.AccessRoleToolbar,
		A11YCfg:    gui.A11YCfg{A11YLabel: "Header"},
		Content:    items,
	})
}

func themeIcon(t string) string {
	switch t {
	case "light":
		return "Light"
	case "dark":
		return "Dark"
	}
	return "System"
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Shell) badge(str string, c gui.Color) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.NewPadding(2, 8, 2, 8), Radius: gui.RadiusPx(4),
		ColorBorder: c, SizeBorder: gui.BorderPx(1), Content: []gui.View{s.text(str, c, s.fs(-2))}})
}

// button is a small labelled button with a tooltip.
func (s *Shell) button(id, label, tip string, run func()) gui.View {
	b := gui.Button(gui.ButtonCfg{
		ID:      id,
		Label:   label,
		Padding: gui.NewPadding(4, 10, 4, 10),
		A11YCfg: gui.A11YCfg{A11YLabel: tip},
		OnClick: func(ctx gui.EventCtx) { run(); ctx.Consume() },
	})
	if tip == "" {
		return b
	}
	return s.tip(s.w, "tip-"+id, tip, b)
}

// tip wraps v in a tooltip; go-gui keys tooltip state by ID (or by its
// text when no ID is given), so every tooltip gets its own.
func (s *Shell) tip(w *gui.Window, id, text string, v gui.View) gui.View {
	return gui.WithTooltip(w, gui.WithTooltipCfg{ID: id, Text: text, Content: []gui.View{v}})
}

// --- sidebar ---

func (s *Shell) withSidebar(w *gui.Window, main gui.View) gui.View {
	a := s.App
	ww, _ := w.WindowSize()
	total := float32(max(ww, 1))
	return gui.Splitter(gui.SplitterCfg{
		ID:          IDSidebarSplit,
		Orientation: gui.SplitterHorizontal,
		Sizing:      gui.FillFill,
		Ratio:       gui.SomeF(float32(a.SidebarWidth) / total),
		HandleSize:  gui.SomeF(4),
		ColorHandle: s.C.Border,
		Focusable:   true,
		A11YCfg:     gui.A11YCfg{A11YLabel: "Sidebar width"},
		First:       gui.SplitterPaneCfg{MinSize: shell.SidebarMin, MaxSize: shell.SidebarMax, Content: []gui.View{s.sidebar(w)}},
		Second:      gui.SplitterPaneCfg{MinSize: 300, Content: []gui.View{main}},
		OnChange: func(r float32, _ gui.SplitterCollapsed, ctx gui.EventCtx) {
			a.SetSidebarWidth(int(r*total + 0.5))
		},
	})
}

func (s *Shell) navItem(w *gui.Window, id, label string, active, enabled bool, onClick func(), menu []gui.MenuItemCfg, onMenu func(string)) gui.View {
	c := s.C.Fg
	bg := gui.Color{}
	if active {
		bg, c = s.C.SurfaceHover, s.C.Accent
	}
	if !enabled {
		c = s.C.MutedFg
	}
	row := gui.Row(gui.ContainerCfg{
		ID:           id,
		Sizing:       gui.FillFixed,
		Height:       rowH,
		Color:        bg,
		Radius:       gui.RadiusPx(4),
		Padding:      gui.NewPadding(0, 8, 0, 20),
		VAlign:       gui.VAlignMiddle,
		Focusable:    enabled,
		ClickOnEnter: true,
		ClickOnSpace: true,
		Disabled:     !enabled,
		Hover:        gui.HoverStyle{Color: s.C.SurfaceHover},
		A11YRole:     gui.AccessRoleLink,
		A11YCfg:      gui.A11YCfg{A11YLabel: label},
		OnClick: func(ctx gui.EventCtx) {
			if enabled {
				onClick()
			}
			ctx.Consume()
		},
		Content: []gui.View{s.text(label, c, s.fs(0))},
	})
	if len(menu) == 0 {
		return row
	}
	return gui.ContextMenu(w, gui.ContextMenuCfg{
		Padding: gui.PaddingNone,
		ID:      id + "-menu",
		Items:   menu,
		Sizing:  gui.FillFit,
		Action:  func(item string, ctx gui.EventCtx) { onMenu(item) },
		Content: []gui.View{row},
	})
}

func (s *Shell) sidebar(w *gui.Window) gui.View {
	a := s.App
	r := a.Route()
	ctx := a.Active
	items := []gui.View{}
	if ctx != "" {
		items = append(items, s.navItem(w, "nav-overview", "Overview", r.Kind == shell.RouteCluster, true,
			func() { a.Navigate(shell.Route{Kind: shell.RouteCluster, Context: ctx}) }, nil, nil))
		c := a.Conn(ctx)
		switch c.State {
		case shell.Connecting:
			items = append(items, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(8), Content: []gui.View{s.muted("Connecting…", s.fs(-1))}}))
		case shell.ConnError:
			items = append(items, gui.Column(gui.ContainerCfg{Padding: gui.PadAll(8), Sizing: gui.FillFit, Content: []gui.View{
				s.text("Cannot connect", s.C.Destructive, s.fs(-1)),
				gui.Text(gui.TextCfg{Text: c.Err, TextStyle: s.style(s.C.Muted, s.fs(-2)), Mode: gui.TextModeWrap}),
			}}))
		}
		for _, g := range c.Sidebar {
			open := a.Expanded[g.Name]
			arrow := "▸ "
			if open {
				arrow = "▾ "
			}
			name := g.Name
			items = append(items, gui.Row(gui.ContainerCfg{
				ID:           "grp-" + name,
				Sizing:       gui.FillFixed,
				Height:       rowH,
				Padding:      gui.NewPadding(0, 8, 0, 6),
				VAlign:       gui.VAlignMiddle,
				Focusable:    true,
				ClickOnEnter: true,
				ClickOnSpace: true,
				Hover:        gui.HoverStyle{Color: s.C.SurfaceHover},
				A11YRole:     gui.AccessRoleButton,
				A11YState:    expandedState(open),
				A11YCfg:      gui.A11YCfg{A11YLabel: name},
				OnClick:      func(ctx gui.EventCtx) { a.ToggleGroup(name); ctx.Consume() },
				Content:      []gui.View{s.text(arrow+name, s.C.Muted, s.fs(-1))},
			}))
			if !open {
				continue
			}
			for _, it := range g.Items {
				route := shell.Route{Kind: shell.RouteList, Context: ctx, GVR: it.GVR}
				gvr := it.GVR
				items = append(items, s.navItem(w, "nav-"+it.GVR, it.Title, r.Kind == shell.RouteList && r.GVR == it.GVR, it.Enabled,
					func() { a.Navigate(route) },
					[]gui.MenuItemCfg{gui.MenuItemText("open", "Open"), gui.MenuItemText("tab", "Open in New Tab"), gui.MenuSeparator(), gui.MenuItemText("copy", "Copy GVR")},
					func(item string) {
						switch item {
						case "open":
							a.Navigate(route)
						case "tab":
							a.OpenTab(route)
						case "copy":
							w.SetClipboard(gvr)
							a.Toast(shell.ToastSuccess, "Copied "+gvr, "")
						}
					}))
			}
		}
		items = append(items, s.navItem(w, "nav-events", "Event Stream", r.Kind == shell.RouteEvents, true,
			func() { a.Navigate(shell.Route{Kind: shell.RouteEvents, Context: ctx}) }, nil, nil))
	} else {
		items = append(items, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(8), Content: []gui.View{s.muted("No cluster selected", s.fs(-1))}}))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   s.C.Surface,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{
			gui.Column(gui.ContainerCfg{
				ID:         "shell-sidebar",
				Sizing:     gui.FillFill,
				Scrollable: true,
				Padding:    gui.NewPadding(6, 6, 6, 6),
				Spacing:    gui.SpacingPx(1),
				A11YRole:   gui.AccessRoleGroup,
				A11YCfg:    gui.A11YCfg{A11YLabel: "Resources"},
				Content:    items,
			}),
			gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PadAll(6), Spacing: gui.SpacingPx(1), Content: []gui.View{
				s.navItem(w, "nav-clusters", "Clusters", r.Kind == shell.RouteHome, true, func() { a.Navigate(shell.Route{Kind: shell.RouteHome}) }, nil, nil),
				s.navItem(w, "nav-settings", "Settings", r.Kind == shell.RouteSettings, true, func() { a.Navigate(shell.Route{Kind: shell.RouteSettings}) }, nil, nil),
			}}),
		},
	})
}

func expandedState(open bool) gui.AccessState {
	if open {
		return gui.AccessStateExpanded
	}
	return gui.AccessStateNone
}

func (s *Shell) style(c gui.Color, size float32) gui.TextStyle {
	st := gui.CurrentTheme().TextStyleBody
	st.Color, st.Size = c, size
	return st
}

// --- main area: tabs, content, panel ---

func (s *Shell) mainArea(w *gui.Window) gui.View {
	a := s.App
	content := s.content(w)
	if a.Panel.Collapsed || len(a.Panel.Tabs) == 0 {
		return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
			Content: []gui.View{s.tabStrip(w), content, s.panelBar(w, false)}})
	}
	avail := float32(max(a.WindowH, 1))
	split := gui.Splitter(gui.SplitterCfg{
		ID:          IDPanelSplit,
		Orientation: gui.SplitterVertical,
		Sizing:      gui.FillFill,
		Ratio:       gui.SomeF(1 - float32(a.Panel.Height)/avail),
		HandleSize:  gui.SomeF(4),
		ColorHandle: s.C.Border,
		Focusable:   true,
		A11YCfg:     gui.A11YCfg{A11YLabel: "Bottom panel height"},
		First:       gui.SplitterPaneCfg{MinSize: 100, Content: []gui.View{content}},
		Second:      gui.SplitterPaneCfg{MinSize: shell.PanelMin, MaxSize: float32(a.PanelMax()), Content: []gui.View{s.panel(w)}},
		OnChange: func(r float32, _ gui.SplitterCollapsed, ctx gui.EventCtx) {
			a.SetPanelHeight(int((1-r)*avail + 0.5))
		},
	})
	return gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
		Content: []gui.View{s.tabStrip(w), split}})
}

func (s *Shell) tabStrip(w *gui.Window) gui.View {
	a := s.App
	tabs := []gui.View{}
	for i, t := range a.Tabs {
		active := i == a.ActiveTab
		title := a.TabTitle(t.Route)
		if t.Route.Context != "" && t.Route.Kind != shell.RouteCluster {
			title += " · " + a.Label(t.Route.Context)
		}
		bg, fg := s.C.Surface, s.C.Muted
		if active {
			bg, fg = s.C.Bg, s.C.Fg
		}
		idx, id := i, t.ID
		tab := gui.Row(gui.ContainerCfg{
			ID:           fmt.Sprintf("tab-%d", id),
			Sizing:       gui.FitFill,
			MaxWidth:     260,
			Color:        bg,
			Padding:      gui.NewPadding(0, 4, 0, 12),
			Spacing:      gui.SpacingSmall,
			VAlign:       gui.VAlignMiddle,
			Clip:         true,
			Focusable:    true,
			ClickOnEnter: true,
			Hover:        gui.HoverStyle{Color: s.C.SurfaceHover},
			A11YRole:     gui.AccessRoleTabItem,
			A11YState:    selectedState(active),
			A11YCfg:      gui.A11YCfg{A11YLabel: title},
			OnClick:      func(ctx gui.EventCtx) { a.ActivateTab(idx); ctx.Consume() },
			OnAnyClick: func(ctx gui.EventCtx) {
				if ctx.Event != nil && ctx.Event.MouseButton == gui.MouseMiddle {
					a.CloseTab(idx)
					ctx.Consume()
				}
			},
			Content: []gui.View{
				s.text(title, fg, s.fs(-1)),
				gui.Button(gui.ButtonCfg{ID: fmt.Sprintf("tab-close-%d", id), Label: "×", Padding: gui.NewPadding(0, 6, 0, 6),
					A11YCfg: gui.A11YCfg{A11YLabel: "Close tab " + title},
					OnClick: func(ctx gui.EventCtx) { a.CloseTab(idx); ctx.Consume() }}),
			},
		})
		path := t.Route.Path()
		tabs = append(tabs, gui.ContextMenu(w, gui.ContextMenuCfg{
			Padding: gui.PaddingNone,
			ID:      fmt.Sprintf("tab-menu-%d", id),
			Items:   []gui.MenuItemCfg{gui.MenuItemText("close", "Close"), gui.MenuItemText("others", "Close Others"), gui.MenuItemText("right", "Move Right"), gui.MenuSeparator(), gui.MenuItemText("copy", "Copy Path")},
			Action: func(item string, ctx gui.EventCtx) {
				switch item {
				case "close":
					a.CloseTab(idx)
				case "others":
					for j := len(a.Tabs) - 1; j >= 0; j-- {
						if a.Tabs[j].ID != id {
							a.CloseTab(j)
						}
					}
				case "right":
					a.MoveTab(idx, min(idx+1, len(a.Tabs)-1))
				case "copy":
					w.SetClipboard(path)
				}
			},
			Content: []gui.View{s.tip(w, fmt.Sprintf("tip-tab-%d", id), path, tab)},
		}))
	}
	tabs = append(tabs, s.button("tab-new", "+", "New tab (Ctrl+T)", func() { a.OpenTab(a.Route().Cluster()) }))
	nav := []gui.View{
		s.button("nav-back", "←", "Back (Alt+Left)", a.Back),
		s.button("nav-fwd", "→", "Forward (Alt+Right)", a.Forward),
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:   gui.FillFixed,
		Height:   tabsH,
		Color:    s.C.Surface,
		Padding:  gui.NewPadding(0, 4, 0, 4),
		Spacing:  gui.SpacingPx(2),
		VAlign:   gui.VAlignMiddle,
		A11YRole: gui.AccessRoleTab,
		A11YCfg:  gui.A11YCfg{A11YLabel: "Tabs"},
		Content:  append(nav, tabs...),
	})
}

func selectedState(on bool) gui.AccessState {
	if on {
		return gui.AccessStateSelected
	}
	return gui.AccessStateNone
}

func (s *Shell) content(w *gui.Window) gui.View {
	a := s.App
	var v gui.View
	if a.ActiveTab < 0 || a.ActiveTab >= len(a.Tabs) {
		v = s.homePage(w)
	} else {
		v = s.pageFor(a.Tabs[a.ActiveTab]).View(w)
	}
	return gui.Column(gui.ContainerCfg{ID: IDContent, Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
		Clip: true, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: a.TabTitle(a.Route())}, Content: []gui.View{v}})
}

// panelBar is the collapsed panel's strip: its tabs, click to expand.
func (s *Shell) panelBar(w *gui.Window, _ bool) gui.View {
	a := s.App
	if len(a.Panel.Tabs) == 0 {
		return gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 0, Padding: gui.PaddingNone})
	}
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 28, Color: s.C.Surface, Padding: gui.NewPadding(0, 8, 0, 8),
		VAlign: gui.VAlignMiddle, Spacing: gui.SpacingSmall, Content: []gui.View{
			s.button("panel-expand", fmt.Sprintf("▴ Panel (%d)", len(a.Panel.Tabs)), "Show the bottom panel (Ctrl+J)", a.TogglePanel),
		}})
}

func (s *Shell) panel(w *gui.Window) gui.View {
	a := s.App
	tabs := []gui.View{}
	for i, t := range a.Panel.Tabs {
		active := i == a.Panel.Active
		bg, fg := s.C.Surface, s.C.Muted
		if active {
			bg, fg = s.C.Bg, s.C.Fg
		}
		idx, id := i, t.ID
		title := t.Title()
		if t.PoppedOut {
			title += " (own window)"
		}
		tabs = append(tabs, gui.Row(gui.ContainerCfg{
			ID:        fmt.Sprintf("ptab-%d", id),
			Sizing:    gui.FitFill,
			Color:     bg,
			Padding:   gui.NewPadding(0, 4, 0, 10),
			Spacing:   gui.SpacingSmall,
			VAlign:    gui.VAlignMiddle,
			Focusable: true,
			A11YRole:  gui.AccessRoleTabItem,
			A11YState: selectedState(active),
			A11YCfg:   gui.A11YCfg{A11YLabel: title},
			OnClick:   func(ctx gui.EventCtx) { a.Panel.Active = idx; ctx.Consume(); w.UpdateWindow() },
			Content: []gui.View{
				s.text(title, fg, s.fs(-1)),
				gui.Button(gui.ButtonCfg{ID: fmt.Sprintf("ptab-close-%d", id), Label: "×", Padding: gui.NewPadding(0, 6, 0, 6),
					A11YCfg: gui.A11YCfg{A11YLabel: "Close " + title},
					OnClick: func(ctx gui.EventCtx) { a.ClosePanelTab(id); ctx.Consume() }}),
			},
		}))
	}
	right := []gui.View{
		s.button("panel-popout", "Pop out", "Open this tab in its own window", func() {
			if a.Hooks.PopOutPanel != nil {
				a.Hooks.PopOutPanel()
			}
		}),
		s.button("panel-hide", "▾", "Hide the panel (Ctrl+J)", a.TogglePanel),
	}
	tabs = append(tabs, gui.Row(gui.ContainerCfg{Sizing: gui.FillFill, HAlign: gui.HAlignEnd, VAlign: gui.VAlignMiddle,
		Padding: gui.PaddingNone, Spacing: gui.SpacingSmall, Content: right}))
	var body gui.View = s.muted("", 12)
	if t, ok := a.ActivePanelTab(); ok {
		if t.PoppedOut {
			body = gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Content: []gui.View{
				s.muted("Shown in its own window.", s.fs(0)),
				s.button("panel-popin", "Bring back", "Close the window and show the tab here", func() {
					a.SetPoppedOut(t.ID, false)
				}),
			}})
		} else {
			body = s.panelPage(t).View(w)
		}
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:   gui.FillFill,
		Color:    s.C.Bg,
		Padding:  gui.PaddingNone,
		Spacing:  gui.NoSpacing,
		A11YRole: gui.AccessRoleGroup,
		A11YCfg:  gui.A11YCfg{A11YLabel: "Bottom panel"},
		Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 30, Color: s.C.Surface, Padding: gui.NewPadding(0, 4, 0, 4),
				Spacing: gui.SpacingPx(2), VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleTab, Content: tabs}),
			gui.Column(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Clip: true, Content: []gui.View{body}}),
		},
	})
}

// --- status bar ---

func (s *Shell) statusBar(w *gui.Window) gui.View {
	a := s.App
	parts := []string{}
	if a.Active != "" {
		parts = append(parts, a.Label(a.Active)+" · "+a.Conn(a.Active).State.String())
		parts = append(parts, a.NamespaceLabel())
	}
	parts = append(parts, a.Route().Path())
	if s.Extra != nil {
		if n := s.Extra(); n > 0 {
			parts = append(parts, fmt.Sprintf("%d pop-out window(s)", n))
		}
	}
	left := strings.Join(parts, "   ·   ")
	right := ""
	if s.Readout != nil {
		right = s.Readout()
	}
	return gui.Row(gui.ContainerCfg{
		Sizing:   gui.FillFixed,
		Height:   statusH,
		Color:    s.C.Surface,
		Padding:  gui.NewPadding(0, 10, 0, 10),
		VAlign:   gui.VAlignMiddle,
		A11YRole: gui.AccessRoleGroup,
		Content: []gui.View{
			s.text(left, s.C.Muted, s.fs(-2)),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Padding: gui.PaddingNone, Content: []gui.View{
				s.mono(right, s.C.Muted, s.fs(-3)),
			}}),
		},
	})
}

func (s *Shell) mono(str string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleCodeSmall
	st.Color, st.Size = c, size
	return gui.Text(gui.TextCfg{Text: str, TextStyle: st})
}

// Helpers the application's pages use to look like the shell.

// Button is a small button with a tooltip.
func (s *Shell) Button(id, label, tip string, run func()) gui.View {
	return s.button(id, label, tip, run)
}

// Muted is secondary text.
func (s *Shell) Muted(str string) gui.View { return s.muted(str, s.fs(-1)) }

// Title is a page title.
func (s *Shell) Title(str string) gui.View { return s.bold(str, s.C.Fg, s.fs(5)) }

// KV is a label and value row.
func (s *Shell) KV(k, v string) gui.View { return s.kv(k, v) }

// Badge is an outlined label.
func (s *Shell) Badge(str string, c gui.Color) gui.View { return s.badge(str, c) }
