package gogui

import (
	"fmt"
	"sort"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// Z order of the shell's floating layers.
const (
	zToasts  = 50
	zScrim   = 90
	zPalette = 100
)

func (s *Shell) overlays(w *gui.Window) []gui.View {
	a := s.App
	var out []gui.View
	if len(a.Toasts.List()) > 0 {
		out = append(out, s.toasts(w))
	}
	if a.Confirm != nil && !w.DialogIsVisible() {
		s.openConfirm(w)
	}
	if w.DialogIsVisible() {
		// go-gui's dialog draws no backdrop; this layer dims the page
		// and swallows clicks (the dialog routes keys to itself).
		out = append(out, s.scrim(nil))
	}
	switch {
	case a.Palette.Open:
		out = append(out, s.scrim(a.ClosePalette), s.palette(w))
	case a.Help:
		out = append(out, s.scrim(func() { a.Help = false }), s.help(w))
	}
	return out
}

// scrim is a translucent full-window layer: it dims what is under it and
// takes every click (dismiss runs on a click, when set).
func (s *Shell) scrim(dismiss func()) gui.View {
	ww, wh := s.w.WindowSize()
	return gui.Column(gui.ContainerCfg{
		ID:          "shell-scrim",
		Color:       s.C.Scrim,
		Sizing:      gui.FixedFixed,
		Width:       float32(ww),
		Height:      float32(wh),
		Float:       true,
		FloatZIndex: zScrim,
		Padding:     gui.PaddingNone,
		OnClick: func(ctx gui.EventCtx) {
			if dismiss != nil {
				dismiss()
			}
			ctx.Consume()
		},
		OnMouseScroll: func(ctx gui.EventCtx) { ctx.Consume() },
	})
}

// --- palette ---

func (s *Shell) palette(w *gui.Window) gui.View {
	a := s.App
	s.TextField(IDPaletteInput)
	if !w.IsFocus(IDPaletteInput) {
		w.QueueCommand(func(w *gui.Window) {
			if a.Palette.Open {
				w.SetFocus(IDPaletteInput)
			}
		})
	}
	rows := []gui.View{}
	lastCat := ""
	for i, m := range a.Palette.Results {
		if m.Category != lastCat && a.Palette.Query == "" {
			lastCat = m.Category
			rows = append(rows, gui.Row(gui.ContainerCfg{Padding: gui.NewPadding(6, 12, 2, 12), Content: []gui.View{s.muted(m.Category, s.fs(-2))}}))
		}
		sel := i == a.Palette.Sel
		bg := gui.Color{}
		if sel {
			bg = s.C.SurfaceHover
		}
		keys := ""
		if ks := a.Cmds.KeysOf(m.ID); len(ks) > 0 {
			keys = ks[0].String()
		}
		idx := i
		rows = append(rows, gui.Row(gui.ContainerCfg{
			ID:       fmt.Sprintf("shell:pal-%d", i),
			Sizing:   gui.FillFixed,
			Height:   30,
			Color:    bg,
			Radius:   gui.RadiusPx(4),
			Padding:  gui.NewPadding(0, 12, 0, 12),
			VAlign:   gui.VAlignMiddle,
			Hover:    gui.HoverStyle{Color: s.C.SurfaceHover},
			A11YRole: gui.AccessRoleListItem,
			A11YState: func() gui.AccessState {
				if sel {
					return gui.AccessStateSelected
				}
				return gui.AccessStateNone
			}(),
			A11YCfg: gui.A11YCfg{A11YLabel: m.Title},
			OnClick: func(ctx gui.EventCtx) { a.RunPalette(idx); ctx.Consume() },
			Content: []gui.View{
				s.highlight(m.Title, m.Pos, sel),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Padding: gui.PaddingNone, Spacing: gui.SpacingMedium, Content: []gui.View{
					s.muted(m.Category, s.fs(-2)), s.mono(keys, s.C.MutedFg, s.fs(-2)),
				}}),
			},
		}))
	}
	if len(rows) == 0 {
		rows = append(rows, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(12), Content: []gui.View{s.muted("No results", s.fs(0))}}))
	}
	ww, wh := w.WindowSize()
	return gui.Column(gui.ContainerCfg{
		Sizing:      gui.FixedFixed,
		Width:       float32(ww),
		Height:      float32(wh),
		Float:       true,
		FloatZIndex: zPalette,
		HAlign:      gui.HAlignCenter,
		VAlign:      gui.VAlignTop,
		Padding:     gui.NewPadding(80, 0, 0, 0),
		Content: []gui.View{gui.Column(gui.ContainerCfg{
			ID:          "shell-palette",
			Sizing:      gui.FixedFit,
			Width:       640,
			Color:       s.C.Surface,
			ColorBorder: s.C.Border,
			SizeBorder:  gui.BorderPx(1),
			Radius:      gui.RadiusPx(8),
			Padding:     gui.PadAll(8),
			Spacing:     gui.SpacingSmall,
			A11YRole:    gui.AccessRoleDialog,
			A11YCfg:     gui.A11YCfg{A11YLabel: "Command palette"},
			OnClick:     func(ctx gui.EventCtx) { ctx.Consume() },
			Content: []gui.View{
				gui.Input(gui.InputCfg{
					ID:            IDPaletteInput,
					Text:          a.Palette.Query,
					Placeholder:   "Type a command or a resource kind…",
					Sizing:        gui.FillFit,
					A11YCfg:       gui.A11YCfg{A11YLabel: "Command"},
					OnTextChanged: func(t string, ctx gui.EventCtx) { a.SetPaletteQuery(t) },
					OnEnter:       func(ctx gui.EventCtx) { a.RunPalette(-1) },
					OnKeyDown:     s.paletteKeys,
				}),
				gui.Column(gui.ContainerCfg{ID: "shell-palette-results", Sizing: gui.FillFit, MaxHeight: 440, Scrollable: true,
					Padding: gui.PaddingNone, Spacing: gui.NoSpacing, A11YRole: gui.AccessRoleList, Content: rows}),
			},
		})},
	})
}

// paletteKeys: arrows move, Escape closes, Tab stays inside (the focus
// trap: the palette's input is its only stop).
func (s *Shell) paletteKeys(ctx gui.EventCtx) {
	a := s.App
	e := ctx.Event
	if e == nil {
		return
	}
	switch e.KeyCode {
	case gui.KeyDown:
		a.MovePalette(1)
	case gui.KeyUp:
		a.MovePalette(-1)
	case gui.KeyEscape:
		a.ClosePalette()
	case gui.KeyTab:
		if e.Modifiers&gui.ModShift != 0 {
			a.MovePalette(-1)
		} else {
			a.MovePalette(1)
		}
	default:
		return
	}
	ctx.Consume()
	ctx.Window.ScrollToView(fmt.Sprintf("shell:pal-%d", a.Palette.Sel))
	ctx.Window.UpdateWindow()
}

// highlight draws title with the fuzzy match's runes in the accent.
func (s *Shell) highlight(title string, pos []int, sel bool) gui.View {
	fg := s.C.Fg
	if len(pos) == 0 {
		return s.text(title, fg, s.fs(0))
	}
	parts := []gui.View{}
	at := 0
	hit := map[int]bool{}
	for _, p := range pos {
		hit[p] = true
	}
	run, runHit := "", false
	flush := func() {
		if run == "" {
			return
		}
		c := fg
		if runHit {
			c = s.C.Accent
		}
		parts = append(parts, s.text(run, c, s.fs(0)))
		run = ""
	}
	for i, r := range title {
		h := hit[i]
		if h != runHit {
			flush()
			runHit = h
		}
		run += string(r)
		at = i
	}
	_ = at
	flush()
	return gui.Row(gui.ContainerCfg{Sizing: gui.FitFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: parts})
}

// --- toasts ---

func (s *Shell) toasts(w *gui.Window) gui.View {
	a := s.App
	items := []gui.View{}
	for _, t := range a.Toasts.List() {
		border, title := s.C.Border, s.C.Fg
		switch t.Level {
		case shell.ToastSuccess:
			border = s.C.Accent
		case shell.ToastError:
			border, title = s.C.Destructive, s.C.Destructive
		}
		id := t.ID
		body := []gui.View{s.text(t.Message, title, s.fs(0))}
		if t.Details != "" {
			body = append(body, gui.Text(gui.TextCfg{Text: t.Details, TextStyle: s.style(s.C.Muted, s.fs(-2)), Mode: gui.TextModeWrap}))
		}
		items = append(items, gui.Row(gui.ContainerCfg{
			ID:          fmt.Sprintf("toast-%d", id),
			Sizing:      gui.FixedFit,
			Width:       360,
			Color:       s.C.Surface,
			ColorBorder: border,
			SizeBorder:  gui.BorderPx(1),
			Radius:      gui.RadiusPx(6),
			Padding:     gui.PadAll(10),
			Spacing:     gui.SpacingSmall,
			A11YRole:    gui.AccessRoleGroup,
			A11YState:   gui.AccessStateLive,
			A11YCfg:     gui.A11YCfg{A11YLabel: t.Message, A11YDescription: t.Details},
			OnHover: func(ctx gui.EventCtx) {
				a.Toasts.SetHovered(id, true, a.Now())
			},
			Content: []gui.View{
				gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(2), Content: body}),
				gui.Button(gui.ButtonCfg{ID: fmt.Sprintf("toast-x-%d", id), Label: "×", Padding: gui.NewPadding(0, 6, 0, 6),
					A11YCfg: gui.A11YCfg{A11YLabel: "Dismiss"},
					OnClick: func(ctx gui.EventCtx) { a.Toasts.Dismiss(id); ctx.Consume(); ctx.Window.UpdateWindow() }}),
			},
		}))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:       gui.FitFit,
		Float:        true,
		FloatZIndex:  zToasts,
		FloatAnchor:  gui.FloatBottomRight,
		FloatTieOff:  gui.FloatBottomRight,
		FloatOffsetX: -16,
		FloatOffsetY: -(statusH + 12),
		Padding:      gui.PaddingNone,
		Spacing:      gui.SpacingSmall,
		Content:      items,
	})
}

// --- dialogs ---

// openConfirm shows the core's pending confirmation as a go-gui dialog
// (which traps focus and routes keys to itself); a typed confirmation
// gets an input and an enabled-only-when-typed button.
func (s *Shell) openConfirm(w *gui.Window) {
	a := s.App
	c := a.Confirm
	s.confirmText = ""
	w.Dialog(gui.DialogCfg{
		ID:         "shell-confirm",
		DialogType: gui.DialogCustom,
		Title:      c.Title,
		Width:      460,
		FocusID:    firstNonEmpty(map[bool]string{true: IDConfirmInput}[c.Typed != ""], "shell-confirm-cancel"),
		OnCancelNo: func(w *gui.Window) { a.ResolveConfirm(false, "") },
		CustomView: func(w *gui.Window) gui.View {
			cur := a.Confirm
			if cur == nil {
				return s.muted("", 12)
			}
			content := []gui.View{gui.Text(gui.TextCfg{Text: cur.Body, TextStyle: s.style(s.C.Fg, s.fs(0)), Mode: gui.TextModeWrap})}
			if cur.Typed != "" {
				s.TextField(IDConfirmInput)
				content = append(content,
					s.muted("Type "+cur.Typed+" to confirm:", s.fs(-1)),
					gui.Input(gui.InputCfg{ID: IDConfirmInput, Text: s.confirmText, Sizing: gui.FillFit,
						A11YCfg:       gui.A11YCfg{A11YLabel: "Type " + cur.Typed + " to confirm"},
						OnTextChanged: func(t string, ctx gui.EventCtx) { s.confirmText = t },
						OnEnter: func(ctx gui.EventCtx) {
							if cur.Allowed(s.confirmText) {
								w.DialogDismiss()
								a.ResolveConfirm(true, s.confirmText)
							}
						}}))
			}
			label := firstNonEmpty(cur.Action, "Confirm")
			content = append(content, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Spacing: gui.SpacingSmall, Padding: gui.PaddingNone, Content: []gui.View{
				gui.Button(gui.ButtonCfg{ID: "shell-confirm-cancel", Label: "Cancel", OnClick: func(ctx gui.EventCtx) {
					w.DialogDismiss()
					a.ResolveConfirm(false, "")
					ctx.Consume()
				}}),
				gui.Button(gui.ButtonCfg{ID: "shell-confirm-ok", Label: label, Disabled: !cur.Allowed(s.confirmText),
					Color: map[bool]gui.Color{true: s.C.Destructive, false: s.C.Accent}[cur.Destructive],
					OnClick: func(ctx gui.EventCtx) {
						w.DialogDismiss()
						a.ResolveConfirm(true, s.confirmText)
						ctx.Consume()
					}}),
			}}))
			return gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingMedium, Content: content})
		},
	})
}

// ShowModal opens a plain modal with custom content (the demo's form).
func (s *Shell) ShowModal(w *gui.Window, title string, focus string, body func(w *gui.Window) gui.View) {
	w.Dialog(gui.DialogCfg{ID: "shell-modal", DialogType: gui.DialogCustom, Title: title, Width: 520, FocusID: focus, CustomView: body})
}

func (s *Shell) help(w *gui.Window) gui.View {
	a := s.App
	type row struct{ cat, title, keys string }
	var rows []row
	for _, m := range a.Cmds.Query("", 0) {
		ks := a.Cmds.KeysOf(m.ID)
		if len(ks) == 0 {
			continue
		}
		rows = append(rows, row{m.Category, m.Title, ks[0].String()})
	}
	rows = append(rows, row{"View", "Command Palette", "Ctrl+K"}, row{"View", "Close overlay / back to list", "Escape"},
		row{"View", "Move focus", "Tab / Shift+Tab"})
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].cat < rows[j].cat })
	views := []gui.View{s.bold("Keyboard Shortcuts", s.C.Fg, s.fs(3))}
	for _, r := range rows {
		views = append(views, gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Content: []gui.View{
			gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: 90, Padding: gui.PaddingNone, Content: []gui.View{s.muted(r.cat, s.fs(-1))}}),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Content: []gui.View{s.text(r.title, s.C.Fg, s.fs(0))}}),
			s.mono(r.keys, s.C.Accent, s.fs(-1)),
		}}))
	}
	ww, wh := w.WindowSize()
	return gui.Column(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: float32(ww), Height: float32(wh), Float: true, FloatZIndex: zPalette, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
		Content: []gui.View{gui.Column(gui.ContainerCfg{ID: "shell-help", Sizing: gui.FixedFit, Width: 520, Color: s.C.Surface,
			ColorBorder: s.C.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8), Padding: gui.PadAll(16), Spacing: gui.SpacingSmall,
			A11YRole: gui.AccessRoleDialog, A11YCfg: gui.A11YCfg{A11YLabel: "Keyboard shortcuts"},
			OnClick: func(ctx gui.EventCtx) { ctx.Consume() }, Content: views})}})
}
