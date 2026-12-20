package gogui

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/spikes/nativeui/shell"
)

// Colors are the app's tokens as go-gui colours, for the shell's own
// drawing; go-gui's widgets get them through the Theme.
type Colors struct {
	Dark                                             bool
	Bg, Fg, Muted, MutedFg, Border, Accent, AccentFg gui.Color
	Destructive, Surface, SurfaceHover, Warning      gui.Color
	Healthy, Creating                                gui.Color
	Scrim                                            gui.Color
}

func hex(v uint32) gui.Color { return gui.Hex(int(v)) }

// ColorsOf converts tokens.
func ColorsOf(t shell.Tokens) Colors {
	c := Colors{
		Dark: t.Dark, Bg: hex(t.Bg), Fg: hex(t.Fg), Muted: hex(t.Muted), MutedFg: hex(t.MutedFg),
		Border: hex(t.Border), Accent: hex(t.Accent), AccentFg: hex(t.AccentFg), Destructive: hex(t.Destructive),
		Surface: hex(t.Surface), SurfaceHover: hex(t.SurfaceHover), Warning: hex(t.Warning),
		Healthy: hex(t.StateHealthy), Creating: hex(t.StateCreating),
		Scrim: gui.RGBA(2, 6, 23, 150),
	}
	if !t.Dark {
		c.Scrim = gui.RGBA(15, 23, 42, 90)
	}
	return c
}

// ThemeOf builds go-gui's theme from the tokens: go-gui's own dark or
// light preset with the app's colours put into its colour slots, so its
// widgets (inputs, selects, switches, dialogs) follow the app's palette.
func ThemeOf(t shell.Tokens, fontSize float32) gui.Theme {
	base := gui.ThemeLight
	if t.Dark {
		base = gui.ThemeDark
	}
	cfg := base.Cfg
	cfg.Name = "klados-light"
	if t.Dark {
		cfg.Name = "klados-dark"
	}
	cfg.ColorBackground = hex(t.Bg)
	cfg.ColorPanel = hex(t.Surface)
	cfg.ColorInterior = hex(t.Bg)
	cfg.ColorHover = hex(t.SurfaceHover)
	cfg.ColorActive = hex(t.SurfaceHover)
	cfg.ColorBorder = hex(t.Border)
	if t.Dark {
		cfg.ColorBorder = hex(0x334155)
	}
	cfg.ColorSeparator = hex(t.Border)
	cfg.ColorAccent = hex(t.Accent)
	cfg.ColorTextOnAccent = hex(t.AccentFg)
	cfg.ColorError = hex(t.Destructive)
	cfg.ColorWarning = hex(t.Warning)
	cfg.ColorSuccess = hex(t.StateHealthy)
	cfg.ColorTextSecondary = hex(t.Muted)
	cfg.ColorTextPlaceholder = hex(t.MutedFg)
	cfg.TextStyleDef.Color = hex(t.Fg)
	if fontSize > 0 {
		cfg.TextStyleDef.Size = fontSize
	}
	return gui.ThemeMaker(cfg)
}
