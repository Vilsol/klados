package list

import (
	"github.com/go-gui-org/go-gui/gui"

	core "github.com/Vilsol/klados/internal/ui/list"
)

// ToneColors draw a badge: text on a fill, with a line around it.
type ToneColors struct{ Text, Fill, Line gui.Color }

// Colors of the list. Text has a contrast of 4.5:1 or more on everything it
// is drawn on (TestContrast).
type Colors struct {
	Bg, Fg, Muted, Header, Border, Line gui.Color
	// Hover, Selected and SelectedIdle (the list has no focus) are drawn over
	// Bg.
	Hover, Selected, SelectedIdle gui.Color
	Accent, Placeholder           gui.Color
	Thumb, ThumbHot               gui.Color
	Tones                         [6]ToneColors // by core.Tone
	// States of containers.
	Creating, Starting, Healthy, Bad gui.Color
}

func tone(text, base gui.Color) ToneColors {
	return ToneColors{Text: text, Fill: base.WithOpacity(0.16), Line: base.WithOpacity(0.45)}
}

// Dark and Light are klados' colours (packages/ui/src/lib/theme.css). The text
// of badges and what is muted differ where those are too faint to read well.
var (
	Dark = Colors{
		Bg: gui.Hex(0x0f172a), Fg: gui.Hex(0xf8fafc), Muted: gui.Hex(0xa3b1c6), Header: gui.Hex(0xa3b1c6),
		Border: gui.Hex(0x334155), Line: gui.Hex(0x1e293b),
		Hover: gui.Hex(0x1e293b), Selected: gui.Hex(0x1d3a70), SelectedIdle: gui.Hex(0x1c2d4f),
		Accent: gui.Hex(0x3b82f6), Placeholder: gui.Hex(0x273449),
		Thumb: gui.Hex(0x475569), ThumbHot: gui.Hex(0x64748b),
		Tones: [6]ToneColors{
			core.NoTone:  tone(gui.Hex(0xf8fafc), gui.Hex(0x94a3b8)),
			core.Neutral: tone(gui.Hex(0xcbd5e1), gui.Hex(0x94a3b8)),
			core.OK:      tone(gui.Hex(0x86efac), gui.Hex(0x4ade80)),
			core.Info:    tone(gui.Hex(0x93c5fd), gui.Hex(0x3b82f6)),
			core.Warn:    tone(gui.Hex(0xfcd34d), gui.Hex(0xfbbf24)),
			core.Bad:     tone(gui.Hex(0xfecaca), gui.Hex(0xef4444)),
		},
		Creating: gui.Hex(0xf59e0b), Starting: gui.Hex(0x9575cd), Healthy: gui.Hex(0x22c55e), Bad: gui.Hex(0xef4444),
	}
	Light = Colors{
		Bg: gui.Hex(0xffffff), Fg: gui.Hex(0x0f172a), Muted: gui.Hex(0x526074), Header: gui.Hex(0x526074),
		Border: gui.Hex(0xcbd5e1), Line: gui.Hex(0xe8edf3),
		Hover: gui.Hex(0xf1f5f9), Selected: gui.Hex(0xdbeafe), SelectedIdle: gui.Hex(0xe8eef7),
		Accent: gui.Hex(0x2563eb), Placeholder: gui.Hex(0xe2e8f0),
		Thumb: gui.Hex(0xb6c2d1), ThumbHot: gui.Hex(0x94a3b8),
		Tones: [6]ToneColors{
			core.NoTone:  tone(gui.Hex(0x0f172a), gui.Hex(0x64748b)),
			core.Neutral: tone(gui.Hex(0x3f4d60), gui.Hex(0x64748b)),
			core.OK:      tone(gui.Hex(0x166534), gui.Hex(0x16a34a)),
			core.Info:    tone(gui.Hex(0x1d4ed8), gui.Hex(0x3b82f6)),
			core.Warn:    tone(gui.Hex(0x854d0e), gui.Hex(0xd97706)),
			core.Bad:     tone(gui.Hex(0xa31818), gui.Hex(0xef4444)),
		},
		Creating: gui.Hex(0xf59e0b), Starting: gui.Hex(0x9575cd), Healthy: gui.Hex(0x22c55e), Bad: gui.Hex(0xef4444),
	}
)
