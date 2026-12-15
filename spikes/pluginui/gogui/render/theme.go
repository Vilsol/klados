// Package render draws a resolved plugin view model (tmpl.View) with
// go-gui. It evaluates nothing: every value arrives computed, and only ages
// are formatted, against the clock in Options.
package render

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

// The app's dark tokens (packages/ui/src/lib/theme.css), as the native
// spike uses them.
var (
	ColBg           = gui.Hex(0x0f172a)
	ColFg           = gui.Hex(0xf8fafc)
	ColMuted        = gui.Hex(0x94a3b8)
	ColMutedFg      = gui.Hex(0x64748b)
	ColBorder       = gui.Hex(0x1e293b)
	ColSurface      = gui.Hex(0x1e293b)
	ColSurfaceHover = gui.Hex(0x334155)
	ColAccent       = gui.Hex(0x3b82f6)
	ColLink         = gui.Hex(0x60a5fa)

	colOK    = gui.Hex(0x22c55e)
	colWarn  = gui.Hex(0xf59e0b)
	colError = gui.Hex(0xef4444)
	colInfo  = gui.Hex(0x60a5fa)

	colBackdrop = gui.Hex(0x070b16)
)

const rowH = 28

// toneColor is the text colour of a tone; an unset tone is the foreground.
func toneColor(t tmpl.Tone) gui.Color {
	switch t {
	case tmpl.ToneNeutral:
		return ColMuted
	case tmpl.ToneOK:
		return colOK
	case tmpl.ToneWarn:
		return colWarn
	case tmpl.ToneError:
		return colError
	case tmpl.ToneInfo:
		return colInfo
	}
	return ColFg
}

func text(s string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color = c
	st.Size = size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

func wrapText(s string, c gui.Color, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleBody
	st.Color = c
	st.Size = size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st, Mode: gui.TextModeWrap, Sizing: gui.FillFit})
}

func title(s string, size float32) gui.View {
	st := gui.CurrentTheme().TextStyleTitleSmall
	st.Color = ColFg
	st.Size = size
	return gui.Text(gui.TextCfg{Text: s, TextStyle: st})
}

// tip wraps v in a hover tooltip when s is set. id keeps the hover state of
// equal texts in different places apart.
func tip(w *gui.Window, id, s string, v gui.View) gui.View {
	if s == "" {
		return v
	}
	return gui.WithTooltip(w, gui.WithTooltipCfg{ID: "tip:" + id, Text: s, Content: []gui.View{v}})
}

func row(spacing float32, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing:  gui.FitFit,
		Padding: gui.PaddingNone,
		Spacing: gui.SpacingPx(spacing),
		VAlign:  gui.VAlignMiddle,
		Content: content,
	})
}

func column(spacing float32, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing:  gui.FillFit,
		Padding: gui.PaddingNone,
		Spacing: gui.SpacingPx(spacing),
		Content: content,
	})
}
