package shell

import (
	"fmt"
	"strconv"
	"strings"
)

// Tokens are the app's colour tokens (packages/ui/src/lib/theme.css) as
// 0xRRGGBB values; the toolkit layer turns them into its colours.
type Tokens struct {
	Dark                                         bool
	Bg, Fg, Muted, MutedFg, Border, Accent       uint32
	AccentFg, Destructive, Surface, SurfaceHover uint32
	StateCreating, StateStarting, StateHealthy   uint32
	Warning                                      uint32
}

// LightPalette and DarkPalette are theme.css's values.
var (
	LightPalette = Tokens{
		Bg: 0xffffff, Fg: 0x0f172a, Muted: 0x64748b, MutedFg: 0x94a3b8, Border: 0xe2e8f0,
		Accent: 0x3b82f6, AccentFg: 0xffffff, Destructive: 0xef4444, Surface: 0xf8fafc, SurfaceHover: 0xf1f5f9,
		StateCreating: 0xf59e0b, StateStarting: 0x9575cd, StateHealthy: 0x22c55e, Warning: 0xf59e0b,
	}
	DarkPalette = Tokens{
		Dark: true,
		Bg:   0x0f172a, Fg: 0xf8fafc, Muted: 0x94a3b8, MutedFg: 0x64748b, Border: 0x1e293b,
		Accent: 0x3b82f6, AccentFg: 0xffffff, Destructive: 0xef4444, Surface: 0x1e293b, SurfaceHover: 0x334155,
		StateCreating: 0xf59e0b, StateStarting: 0x9575cd, StateHealthy: 0x22c55e, Warning: 0xf59e0b,
	}
)

// AccentPresets are the Appearance page's swatches.
var AccentPresets = []string{"#3b82f6", "#8b5cf6", "#ec4899", "#ef4444", "#f97316", "#eab308", "#22c55e", "#14b8a6"}

// ParseHex reads "#rrggbb" or "rrggbb".
func ParseHex(s string) (uint32, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return 0, fmt.Errorf("colour %q: want #rrggbb", s)
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, fmt.Errorf("colour %q: %w", s, err)
	}
	return uint32(v), nil
}

// ResolveTheme picks the palette for config's Theme ("system", "light",
// "dark") with systemDark the desktop's preference, and applies the accent
// override (config.AccentColor, ignored when malformed).
func ResolveTheme(theme string, systemDark bool, accent string) Tokens {
	p := DarkPalette
	switch theme {
	case "light":
		p = LightPalette
	case "system", "":
		if !systemDark {
			p = LightPalette
		}
	}
	if accent != "" {
		if v, err := ParseHex(accent); err == nil {
			p.Accent = v
		}
	}
	return p
}
