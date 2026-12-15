package render

import (
	"fmt"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// value draws one VValue; id is its place in the view, for tooltip state.
func (r *renderer) value(id string, v tmpl.VValue, size float32) gui.View {
	if v.State != tmpl.StateNone {
		return r.state(id, v, size)
	}
	switch v.Kind {
	case tmpl.KindBadge:
		return tip(r.w, id, v.Tooltip, badge(v.Text, v.Tone))
	case tmpl.KindAge:
		return r.age(id, v, size)
	case tmpl.KindProgress:
		return tip(r.w, id, v.Tooltip, progress(v))
	case tmpl.KindRef:
		return r.ref(id, v, size)
	case tmpl.KindChips:
		chips := make([]gui.View, len(v.Chips))
		for i, c := range v.Chips {
			chips[i] = r.value(fmt.Sprintf("%s.%d", id, i), c, size)
		}
		return tip(r.w, id, v.Tooltip, gui.Wrap(gui.ContainerCfg{
			Sizing:  gui.FillFit,
			Padding: gui.PaddingNone,
			Spacing: gui.SpacingPx(6),
			Content: chips,
		}))
	}
	return tip(r.w, id, v.Tooltip, text(v.Text, toneColor(v.Tone), size))
}

// state draws a value the host could not compute as the list draws cell
// states.
func (r *renderer) state(id string, v tmpl.VValue, size float32) gui.View {
	glyph, c := "—", ColMutedFg
	switch v.State {
	case tmpl.StateError:
		glyph, c = "!", colError
	case tmpl.StatePending:
		glyph, c = "…", ColMuted
	}
	why := v.Error
	if why == "" {
		why = string(v.State)
	}
	return tip(r.w, id, why, text(glyph, c, size))
}

func badge(s string, t tmpl.Tone) gui.View {
	st := gui.CurrentTheme().TextStyleBodySmall
	st.Size = 12
	fill := ColSurfaceHover
	st.Color = ColFg
	if t != "" && t != tmpl.ToneNeutral {
		fill = toneColor(t).WithOpacity(0.18)
		st.Color = toneColor(t)
	} else if t == tmpl.ToneNeutral {
		st.Color = ColMuted
	}
	return gui.Badge(gui.BadgeCfg{Label: s, Color: fill, TextStyle: st, Padding: gui.NewPadding(2, 8, 2, 8)})
}

func (r *renderer) age(id string, v tmpl.VValue, size float32) gui.View {
	t, err := time.Parse(time.RFC3339, v.Time)
	if err != nil {
		return tip(r.w, id, "unparseable time "+v.Time, text("!", colError, size))
	}
	tt := v.Tooltip
	if tt == "" {
		tt = t.UTC().Format("2006-01-02 15:04:05 UTC")
	}
	return tip(r.w, id, tt, text(FormatAge(t, r.opt.now()), toneColor(v.Tone), size))
}

// FormatAge is t relative to now: "5d" in the past, "in 30d" in the future.
func FormatAge(t, now time.Time) string {
	d := now.Sub(t)
	future := d < 0
	if future {
		d = -d
	}
	if d < time.Second {
		return "now"
	}
	var s string
	switch {
	case d < time.Minute:
		s = fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		s = fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		s = fmt.Sprintf("%dh", int(d/time.Hour))
	case d < 365*24*time.Hour:
		s = fmt.Sprintf("%dd", int(d/(24*time.Hour)))
	default:
		s = fmt.Sprintf("%dy", int(d/(365*24*time.Hour)))
	}
	if future {
		return "in " + s
	}
	return s
}

func progress(v tmpl.VValue) gui.View {
	var f float32
	if v.Fraction != nil {
		f = float32(min(max(*v.Fraction, 0), 1))
	}
	c := toneColor(v.Tone)
	if v.Tone == "" {
		c = ColAccent
	}
	return row(10,
		gui.ProgressBar(gui.ProgressBarCfg{
			Percent:  f,
			Width:    180,
			Height:   8,
			Sizing:   gui.FixedFixed,
			Color:    ColSurfaceHover,
			ColorBar: c,
			Radius:   gui.RadiusPx(4),
		}),
		text(v.Text, ColMuted, 12),
	)
}

func (r *renderer) ref(id string, v tmpl.VValue, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color = ColLink
	st.Size = size
	st.Underline = true
	label := v.Text
	if label == "" && v.Ref != nil {
		label = v.Ref.Name
	}
	var onClick func(gui.EventCtx)
	if v.Ref != nil && r.opt.OnOpen != nil {
		ref, open := *v.Ref, r.opt.OnOpen
		onClick = func(ctx gui.EventCtx) {
			open(ref)
			ctx.Consume()
		}
	}
	tt := v.Tooltip
	if tt == "" && v.Ref != nil {
		tt = "Open " + RefString(*v.Ref)
	}
	return tip(r.w, id, tt, gui.Row(gui.ContainerCfg{
		Sizing:  gui.FitFit,
		Padding: gui.PaddingNone,
		OnClick: onClick,
		Hover:   gui.HoverStyle{Cursor: gui.CursorPointingHand},
		Content: []gui.View{gui.Text(gui.TextCfg{Text: label, TextStyle: st})},
	}))
}

// RefString names a ref for people: "secrets shop/shop-tls".
func RefString(ref tmpl.VRef) string {
	kind := ref.GVR
	if kind == "" {
		kind = ref.Kind
		if ref.Group != "" {
			kind += "." + ref.Group
		}
	}
	name := ref.Name
	if ref.Namespace != "" {
		name = ref.Namespace + "/" + name
	}
	return kind + " " + name
}
