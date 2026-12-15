package render

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// View draws v inside mock chrome of its slot, so it looks like where it
// lives in the app. It fills the space it is given.
func View(w *gui.Window, v tmpl.View, opt Options) gui.View {
	r := &renderer{w: w, opt: opt, id: v.Plugin + "/" + v.ID}
	if opt.Subject == "" {
		r.opt.Subject = "example"
	}
	var body gui.View
	switch v.Slot {
	case tmpl.SlotDetailTab:
		body = r.detailTab(v)
	case tmpl.SlotOverviewField:
		body = r.overviewField(v)
	case tmpl.SlotListColumn:
		body = r.listColumn(v)
	case tmpl.SlotContextMenu:
		body = r.contextMenu(v)
	case tmpl.SlotHeaderWidget:
		body = r.headerWidget(v)
	case tmpl.SlotStatusBar:
		body = r.statusBar(v)
	case tmpl.SlotCommandOverlay:
		return r.commandOverlay(v)
	default:
		body = column(12, text("unknown slot "+string(v.Slot), colError, 12), r.content(v))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   ColBg,
		Padding: gui.PaddingNone,
		Spacing: gui.NoSpacing,
		Content: []gui.View{body},
	})
}

func box(cfg gui.ContainerCfg, content ...gui.View) gui.View {
	if !cfg.Sizing.IsSet() {
		cfg.Sizing = gui.FillFit
	}
	if !cfg.Padding.IsSet() {
		cfg.Padding = gui.PaddingNone
	}
	cfg.Content = content
	return gui.Column(cfg)
}

func (r *renderer) detailTab(v tmpl.View) gui.View {
	tabs := []string{"Overview", "YAML", "Events", v.Label}
	views := make([]gui.View, len(tabs))
	for i, t := range tabs {
		active := i == len(tabs)-1
		c, under := ColMuted, gui.Color{}
		if active {
			c, under = ColFg, ColAccent
		}
		views[i] = gui.Column(gui.ContainerCfg{
			Sizing:  gui.FitFill,
			Padding: gui.NoPadding,
			Spacing: gui.NoSpacing,
			Content: []gui.View{
				gui.Row(gui.ContainerCfg{Sizing: gui.FitFill, Padding: gui.NewPadding(0, 14, 0, 14), VAlign: gui.VAlignMiddle, Content: []gui.View{text(t, c, 13)}}),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 2, Color: under, Padding: gui.NoPadding}),
			},
		})
	}
	return box(gui.ContainerCfg{Sizing: gui.FillFill, Spacing: gui.NoSpacing},
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 38, Color: ColBg, Padding: gui.NewPadding(0, 8, 0, 8), Spacing: gui.NoSpacing, Content: views}),
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: ColSurface, Padding: gui.NoPadding}),
		gui.Column(gui.ContainerCfg{
			ID:         r.id + ":panel",
			Scrollable: true,
			ScrollMode: gui.ScrollVerticalOnly,
			Sizing:     gui.FillFill,
			Padding:    gui.PadAll(20),
			Content:    []gui.View{r.content(v)},
		}),
	)
}

// overviewRows lays rows out as the overview card does: label, value.
func overviewRows(rows ...[2]gui.View) gui.View {
	out := make([]gui.View, len(rows))
	for i, rw := range rows {
		out[i] = gui.Row(gui.ContainerCfg{
			Sizing:  gui.FillFixed,
			Height:  rowH,
			Padding: gui.PaddingNone,
			Spacing: gui.SpacingPx(12),
			VAlign:  gui.VAlignMiddle,
			Content: []gui.View{
				gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: labelW, Padding: gui.PaddingNone, Content: []gui.View{rw[0]}}),
				rw[1],
			},
		})
	}
	return column(2, out...)
}

func card(heading string, content ...gui.View) gui.View {
	return box(gui.ContainerCfg{
		Sizing:  gui.FixedFit,
		Width:   560,
		Color:   ColSurface.WithOpacity(0.5),
		Radius:  gui.RadiusPx(8),
		Padding: gui.PadAll(16),
		Spacing: gui.SpacingPx(10),
	}, append([]gui.View{title(heading, 14)}, content...)...)
}

func (r *renderer) overviewField(v tmpl.View) gui.View {
	return box(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PadAll(24)},
		card("Overview", overviewRows(
			[2]gui.View{text("Name", ColMuted, 13), text(r.opt.Subject, ColFg, 13)},
			[2]gui.View{text("Created", ColMuted, 13), text("12d", ColFg, 13)},
			[2]gui.View{text(v.Label, ColMuted, 13), r.content(v)},
		)),
	)
}

func (r *renderer) listColumn(v tmpl.View) gui.View {
	nameW := float32(220)
	hdr := gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: rowH, Color: ColSurface, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: []gui.View{
		cell(nameW, "", text("Name", ColMuted, 12)),
		cell(140, "", text("Status", ColMuted, 12)),
		cell(0, "", text(v.Label, ColMuted, 12)),
	}})
	rw := gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: rowH, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: []gui.View{
		cell(nameW, "", text(r.opt.Subject, ColFg, 13)),
		cell(140, "", text("Ready", colOK, 13)),
		cell(0, "", r.content(v)),
	}})
	return box(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PadAll(24)},
		box(gui.ContainerCfg{Sizing: gui.FixedFit, Width: 640, ColorBorder: ColSurface, SizeBorder: gui.BorderPx(1)}, hdr, rw),
	)
}

func menuItem(label gui.View, onClick func(gui.EventCtx)) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  30,
		Padding: gui.NewPadding(0, 12, 0, 12),
		VAlign:  gui.VAlignMiddle,
		OnClick: onClick,
		Hover:   gui.HoverStyle{Color: ColSurfaceHover},
		Content: []gui.View{label},
	})
}

func (r *renderer) contextMenu(v tmpl.View) gui.View {
	items := []gui.View{
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.NewPadding(0, 12, 4, 12), Content: []gui.View{text(r.opt.Subject, ColMuted, 11)}}),
		menuItem(text("Open", ColFg, 13), nil),
		menuItem(text("Edit YAML", ColFg, 13), nil),
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: ColSurfaceHover, Padding: gui.NoPadding}),
	}
	switch {
	case v.Error != "" || v.Action == nil:
		items = append(items, menuItem(r.content(v), nil))
	default:
		a := *v.Action
		c := ColFg
		if a.Disabled {
			c = ColMutedFg
		}
		item := menuItem(text(a.Label, c, 13), func(ctx gui.EventCtx) {
			r.run(ctx.Window, a)
			ctx.Consume()
		})
		items = append(items, tip(r.w, r.id+":menu", a.DisabledReason, item))
	}
	items = append(items,
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: ColSurfaceHover, Padding: gui.NoPadding}),
		menuItem(text("Delete", colError, 13), nil),
	)
	menu := box(gui.ContainerCfg{
		Sizing:      gui.FixedFit,
		Width:       240,
		Color:       ColSurface,
		ColorBorder: ColSurfaceHover,
		SizeBorder:  gui.BorderPx(1),
		Radius:      gui.RadiusPx(6),
		Padding:     gui.NewPadding(8, 0, 6, 0),
		Spacing:     gui.SpacingPx(2),
		Shadow:      &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 140), BlurRadius: 16, OffsetY: 4},
	}, items...)
	return box(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.NewPadding(40, 0, 0, 80)}, menu)
}

func (r *renderer) headerWidget(v tmpl.View) gui.View {
	bar := gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  44,
		Color:   ColSurface,
		Padding: gui.NewPadding(0, 16, 0, 16),
		Spacing: gui.SpacingPx(16),
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{
			title("klados", 14),
			text("prod-eu-1", ColMuted, 13),
			text("Nodes", ColFg, 13),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, VAlign: gui.VAlignMiddle, Padding: gui.PaddingNone, Content: []gui.View{r.content(v)}}),
		},
	})
	return box(gui.ContainerCfg{Sizing: gui.FillFill}, bar, mockPage())
}

func (r *renderer) statusBar(v tmpl.View) gui.View {
	bar := gui.Row(gui.ContainerCfg{
		Sizing:  gui.FillFixed,
		Height:  26,
		Color:   ColSurface,
		Padding: gui.NewPadding(0, 10, 0, 10),
		Spacing: gui.SpacingPx(16),
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{
			text("● prod-eu-1 · connected", ColMuted, 12),
			gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, VAlign: gui.VAlignMiddle, Padding: gui.PaddingNone, Content: []gui.View{r.content(v)}}),
		},
	})
	return box(gui.ContainerCfg{Sizing: gui.FillFill}, mockPage(), bar)
}

// mockPage stands for the app's page around a bar.
func mockPage() gui.View {
	return box(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PadAll(24), Spacing: gui.SpacingPx(8)},
		text("Page content", ColMutedFg, 13),
	)
}

func (r *renderer) commandOverlay(v tmpl.View) gui.View {
	modal := box(gui.ContainerCfg{
		Sizing:      gui.FixedFit,
		Width:       820,
		Color:       ColBg,
		ColorBorder: ColSurfaceHover,
		SizeBorder:  gui.BorderPx(1),
		Radius:      gui.RadiusPx(10),
		Padding:     gui.PadAll(0),
		Spacing:     gui.NoSpacing,
		Shadow:      &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 160), BlurRadius: 24, OffsetY: 8},
	},
		gui.Row(gui.ContainerCfg{
			Sizing:  gui.FillFixed,
			Height:  48,
			Padding: gui.NewPadding(0, 12, 0, 20),
			VAlign:  gui.VAlignMiddle,
			Content: []gui.View{
				title(v.Label, 16),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, HAlign: gui.HAlignEnd, Padding: gui.PaddingNone, Content: []gui.View{
					gui.Button(gui.ButtonCfg{ID: r.id + ":close", Label: "✕", Variant: gui.ButtonGhost}),
				}}),
			},
		}),
		gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 1, Color: ColSurface, Padding: gui.NoPadding}),
		gui.Column(gui.ContainerCfg{
			ID:         r.id + ":overlay",
			Scrollable: true,
			ScrollMode: gui.ScrollVerticalOnly,
			Sizing:     gui.FillFit,
			MaxHeight:  760,
			Padding:    gui.PadAll(20),
			Content:    []gui.View{r.content(v)},
		}),
	)
	// The app behind, dimmed (a container's Opacity fades only its own
	// fill, not its children, so the mock is drawn in dim colours); the
	// modal floats over it.
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFill,
		Color:   colBackdrop,
		Padding: gui.PaddingNone,
		Content: []gui.View{
			box(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing},
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFixed, Height: 44, Color: gui.Hex(0x111827), Padding: gui.NewPadding(0, 16, 0, 16), Spacing: gui.SpacingPx(16), VAlign: gui.VAlignMiddle,
					Content: []gui.View{text("klados", ColMutedFg.WithOpacity(0.6), 14), text("prod-eu-1", ColMutedFg.WithOpacity(0.6), 13)}}),
				box(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PadAll(24)}, text("Page content", ColMutedFg.WithOpacity(0.4), 13)),
			),
			gui.Column(gui.ContainerCfg{
				Float:        true,
				FloatAnchor:  gui.FloatTopCenter,
				FloatTieOff:  gui.FloatTopCenter,
				FloatOffsetY: 60,
				Sizing:       gui.FitFit,
				Padding:      gui.PaddingNone,
				Content:      []gui.View{modal},
			}),
		},
	})
}
