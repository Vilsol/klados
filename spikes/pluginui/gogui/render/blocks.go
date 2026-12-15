package render

import (
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// Options are what the host gives a rendered view.
type Options struct {
	// Now is the clock ages are formatted against; nil is time.Now.
	Now func() time.Time
	// OnOpen follows a ref (a ref value or an open action).
	OnOpen func(tmpl.VRef)
	// OnCommand runs a command action once confirmed; an error is shown
	// as a toast.
	OnCommand func(tmpl.VAction) error
	// Subject names the object the slot chrome's mock rows show; empty is
	// "example".
	Subject string
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

type renderer struct {
	w   *gui.Window
	opt Options
	// id prefixes every widget and tooltip ID, so two views drawn in one
	// window keep their scroll and hover state apart.
	id string
}

// Content draws v without slot chrome: the blocks, the value or the action.
func Content(w *gui.Window, v tmpl.View, opt Options) gui.View {
	r := &renderer{w: w, opt: opt, id: v.Plugin + "/" + v.ID}
	return r.content(v)
}

func (r *renderer) content(v tmpl.View) gui.View {
	switch {
	case v.Error == "pending":
		return text("Loading…", ColMuted, 13)
	case v.Error != "":
		return errorBox(v.Error)
	case v.Action != nil:
		return r.actions(r.id+":action", []tmpl.VAction{*v.Action})
	case v.Value != nil:
		return r.value(r.id+":value", *v.Value, 13)
	}
	return r.blocks(r.id, v.Blocks)
}

func errorBox(msg string) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing:      gui.FillFit,
		Color:       colError.WithOpacity(0.12),
		ColorBorder: colError.WithOpacity(0.6),
		SizeBorder:  gui.BorderPx(1),
		Radius:      gui.RadiusPx(6),
		Padding:     gui.PadAll(12),
		Spacing:     gui.SpacingPx(4),
		Content: []gui.View{
			text("The plugin could not show this view", colError, 13),
			wrapText(msg, ColFg, 13),
		},
	})
}

func (r *renderer) blocks(id string, bs []tmpl.VBlock) gui.View {
	out := make([]gui.View, 0, len(bs))
	for i, b := range bs {
		out = append(out, r.block(fmt.Sprintf("%s.%d", id, i), b))
	}
	return column(18, out...)
}

func (r *renderer) block(id string, b tmpl.VBlock) gui.View {
	switch b.Type {
	case "section":
		return column(10, title(b.Title, 14), r.blocks(id, b.Blocks))
	case "fields":
		if b.Inline {
			return r.statRow(id, b.Fields)
		}
		return r.fieldGrid(id, b.Fields)
	case "table":
		if b.Table == nil {
			return text("table without data", colError, 12)
		}
		return r.table(id, *b.Table)
	case "text":
		if b.Text == nil {
			return column(0)
		}
		return tip(r.w, id, b.Text.Tooltip, wrapText(b.Text.Text, toneColor(b.Text.Tone), 13))
	case "actions":
		return r.actions(id, b.Actions)
	}
	return text("unknown block "+strconv.Quote(b.Type), colError, 12)
}

// statRow: inline fields, each a small muted label above its value.
func (r *renderer) statRow(id string, fs []tmpl.VField) gui.View {
	stats := make([]gui.View, len(fs))
	for i, f := range fs {
		stats[i] = gui.Column(gui.ContainerCfg{
			Sizing:  gui.FitFit,
			Padding: gui.PaddingNone,
			Spacing: gui.SpacingPx(4),
			Content: []gui.View{
				text(f.Label, ColMuted, 11),
				r.value(fmt.Sprintf("%s.%d", id, i), f.Value, 14),
			},
		})
	}
	return gui.Wrap(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.NewPadding(10, 14, 10, 14),
		Spacing: gui.SpacingPx(32),
		Color:   ColSurface,
		Radius:  gui.RadiusPx(6),
		Content: stats,
	})
}

const labelW = 160

func (r *renderer) fieldGrid(id string, fs []tmpl.VField) gui.View {
	rows := make([]gui.View, len(fs))
	for i, f := range fs {
		rows[i] = gui.Row(gui.ContainerCfg{
			Sizing:  gui.FillFit,
			Padding: gui.PaddingNone,
			Spacing: gui.SpacingPx(12),
			Content: []gui.View{
				gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: labelW, Padding: gui.PaddingNone, Content: []gui.View{text(f.Label, ColMuted, 13)}}),
				gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, VAlign: gui.VAlignMiddle, Content: []gui.View{r.value(fmt.Sprintf("%s.%d", id, i), f.Value, 13)}}),
			},
		})
	}
	return column(8, rows...)
}

// Tables longer than this are drawn by a VirtualList this many rows high.
const plainRowsMax = 12

func (r *renderer) table(id string, t tmpl.VTable) gui.View {
	widths := columnWidths(t)
	var parts []gui.View
	if t.Title != "" {
		parts = append(parts, title(t.Title, 13))
	}
	header := make([]gui.View, len(t.Columns))
	for i, c := range t.Columns {
		header[i] = cell(widths[i], c.Align, text(c.Label, ColMuted, 12))
	}
	parts = append(parts, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: rowH, Color: ColSurface, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: header,
	}))
	rowView := func(i int) gui.View {
		rw := t.Rows[i]
		cells := make([]gui.View, len(t.Columns))
		for j := range t.Columns {
			var v gui.View = text("", ColFg, 13)
			if j < len(rw.Cells) {
				v = r.value(fmt.Sprintf("%s.r%s.%d", id, rw.Key, j), rw.Cells[j], 13)
			}
			cells[j] = cell(widths[j], t.Columns[j].Align, v)
		}
		return gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFixed, Height: rowH, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, Content: cells,
		})
	}
	switch {
	case len(t.Rows) == 0:
		empty := t.Empty
		if empty == "" {
			empty = "No rows"
		}
		parts = append(parts, gui.Row(gui.ContainerCfg{
			Sizing: gui.FillFixed, Height: rowH, Padding: gui.NewPadding(0, 8, 0, 8), VAlign: gui.VAlignMiddle,
			Content: []gui.View{text(empty, ColMuted, 13)},
		}))
	case t.Source == "view" || len(t.Rows) > plainRowsMax:
		parts = append(parts, gui.VirtualList(gui.VirtualListCfg{
			ID:         r.id + ":" + id,
			ItemCount:  len(t.Rows),
			Sizing:     gui.FillFixed,
			Height:     float32(min(len(t.Rows), plainRowsMax) * rowH),
			Color:      ColBg,
			SizeBorder: gui.NoBorder,
			OverscanPx: rowH,
			Padding:    gui.PaddingNone,
			ItemHeight: func(int, float32) float32 { return rowH },
			ItemView:   func(i int, _ float32) gui.View { return rowView(i) },
		}))
	default:
		rows := make([]gui.View, len(t.Rows))
		for i := range t.Rows {
			rows[i] = rowView(i)
		}
		parts = append(parts, column(0, rows...))
	}
	if t.Truncated || t.Total > len(t.Rows) && len(t.Rows) > 0 {
		parts = append(parts, text(fmt.Sprintf("Showing %d of %d", len(t.Rows), t.Total), colWarn, 12))
	}
	if t.Footer != "" {
		parts = append(parts, text(t.Footer, ColMuted, 12))
	}
	return column(6, parts...)
}

// columnWidths guesses widths from the text: the widest column fills what
// is left, the others take their longest text. The model carries no widths.
func columnWidths(t tmpl.VTable) []float32 {
	chars := make([]int, len(t.Columns))
	for i, c := range t.Columns {
		chars[i] = utf8.RuneCountInString(c.Label)
	}
	for _, rw := range t.Rows {
		for j, v := range rw.Cells {
			if j < len(chars) {
				chars[j] = max(chars[j], cellChars(v))
			}
		}
	}
	widest := 0
	for i, n := range chars {
		if n > chars[widest] {
			widest = i
		}
	}
	ws := make([]float32, len(chars))
	for i, n := range chars {
		ws[i] = float32(min(max(n, 4), 48))*7.5 + 24
	}
	if len(ws) > 0 {
		ws[widest] = 0
	}
	return ws
}

func cellChars(v tmpl.VValue) int {
	switch v.Kind {
	case tmpl.KindAge:
		return 7
	case tmpl.KindProgress:
		return 30
	case tmpl.KindBadge:
		return utf8.RuneCountInString(v.Text) + 3
	case tmpl.KindChips:
		n := 0
		for _, c := range v.Chips {
			n += cellChars(c) + 2
		}
		return n
	}
	return utf8.RuneCountInString(v.Text)
}

// cell is one table cell; width 0 fills.
func cell(width float32, align string, content gui.View) gui.View {
	cfg := gui.ContainerCfg{
		Sizing:  gui.FixedFill,
		Width:   width,
		Clip:    true,
		Padding: gui.NewPadding(0, 8, 0, 8),
		VAlign:  gui.VAlignMiddle,
		Content: []gui.View{content},
	}
	if width == 0 {
		cfg.Sizing, cfg.MinWidth = gui.FillFill, 120
	}
	if align == "end" {
		cfg.HAlign = gui.HAlignEnd
	}
	return gui.Row(cfg)
}
