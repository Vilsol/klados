package shell

import (
	"fmt"
	"strconv"
	"strings"
)

// FieldKind is the control a setting is edited with.
type FieldKind int

const (
	FieldText FieldKind = iota
	FieldNumber
	FieldToggle
	FieldSelect
	FieldRadio
	FieldSlider
	FieldSegmented
)

// Option is a choice of a select, radio or segmented field.
type Option struct{ Value, Label string }

// Field is one setting bound to Prefs: the toolkit layer draws the control
// and calls Set; the value goes to config.json through UpdatePrefs.
type Field struct {
	ID, Section, Label, Help string
	Kind                     FieldKind
	Options                  []Option
	Min, Max, Step           int
	Get                      func(Prefs) string
	// Set validates s and writes it into p.
	Set func(p *Prefs, s string) error
}

func boolStr(b bool) string { return strconv.FormatBool(b) }

func intField(lo, hi int, dst func(*Prefs) *int) func(*Prefs, string) error {
	return func(p *Prefs, s string) error {
		v, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return fmt.Errorf("%q is not a number", s)
		}
		if v < lo || v > hi {
			return fmt.Errorf("%d is outside %d to %d", v, lo, hi)
		}
		*dst(p) = v
		return nil
	}
}

func oneOf(opts []Option, dst func(*Prefs) *string) func(*Prefs, string) error {
	return func(p *Prefs, s string) error {
		for _, o := range opts {
			if o.Value == s {
				*dst(p) = s
				return nil
			}
		}
		return fmt.Errorf("%q is not a choice", s)
	}
}

func toggle(dst func(*Prefs) *bool) func(*Prefs, string) error {
	return func(p *Prefs, s string) error {
		v, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		*dst(p) = v
		return nil
	}
}

var (
	themeOpts   = []Option{{"system", "System"}, {"light", "Light"}, {"dark", "Dark"}}
	startupOpts = []Option{{"last", "Reopen the last cluster"}, {"chooser", "Show the cluster chooser"}, {"specific", "Open a specific cluster"}}
	sweepOpts   = []Option{{"always", "Always"}, {"onDemand", "On demand"}, {"auto", "Automatic"}}
)

// SettingsFields are the General and Appearance pages' controls
// (frontend/src/routes/settings), one of each kind go-gui has.
func (a *App) SettingsFields() []Field {
	ctxOpts := []Option{{"", "(none)"}}
	for _, c := range a.Contexts {
		ctxOpts = append(ctxOpts, Option{c.ID, c.DisplayName})
	}
	accentOpts := []Option{{"", "Default"}}
	for _, c := range AccentPresets {
		accentOpts = append(accentOpts, Option{c, c})
	}
	return []Field{
		{ID: "theme", Section: "Appearance", Label: "Theme", Kind: FieldSegmented, Options: themeOpts,
			Get: func(p Prefs) string { return firstNonEmpty(p.Theme, "system") },
			Set: oneOf(themeOpts, func(p *Prefs) *string { return &p.Theme })},
		{ID: "fontSize", Section: "Appearance", Label: "Font size", Kind: FieldSlider, Min: 10, Max: 24, Step: 1,
			Get: func(p Prefs) string { return strconv.Itoa(max(p.FontSize, 0)) },
			Set: intField(10, 24, func(p *Prefs) *int { return &p.FontSize })},
		{ID: "accent", Section: "Appearance", Label: "Accent colour", Kind: FieldSelect, Options: accentOpts,
			Get: func(p Prefs) string { return p.AccentColor },
			Set: func(p *Prefs, s string) error {
				if s != "" {
					if _, err := ParseHex(s); err != nil {
						return err
					}
				}
				p.AccentColor = s
				return nil
			}},
		{ID: "compactRows", Section: "Appearance", Label: "Compact rows", Kind: FieldToggle,
			Get: func(p Prefs) string { return boolStr(p.CompactRows) },
			Set: toggle(func(p *Prefs) *bool { return &p.CompactRows })},
		{ID: "startup", Section: "General", Label: "On startup", Kind: FieldRadio, Options: startupOpts,
			Get: func(p Prefs) string { return firstNonEmpty(p.StartupBehavior, "last") },
			Set: oneOf(startupOpts, func(p *Prefs) *string { return &p.StartupBehavior })},
		{ID: "startupCluster", Section: "General", Label: "Startup cluster", Kind: FieldSelect, Options: ctxOpts,
			Get: func(p Prefs) string { return p.StartupCluster },
			Set: oneOf(ctxOpts, func(p *Prefs) *string { return &p.StartupCluster })},
		{ID: "readOnly", Section: "General", Label: "Read-only mode", Help: "Refuse every change to every cluster", Kind: FieldToggle,
			Get: func(p Prefs) string { return boolStr(p.ReadOnly) },
			Set: toggle(func(p *Prefs) *bool { return &p.ReadOnly })},
		{ID: "metadataFirst", Section: "General", Label: "Load lists as metadata first", Kind: FieldToggle,
			Get: func(p Prefs) string { return boolStr(p.MetadataFirst) },
			Set: toggle(func(p *Prefs) *bool { return &p.MetadataFirst })},
		{ID: "fullSweep", Section: "General", Label: "Full sweep", Kind: FieldRadio, Options: sweepOpts,
			Get: func(p Prefs) string { return firstNonEmpty(p.FullSweep, "always") },
			Set: oneOf(sweepOpts, func(p *Prefs) *string { return &p.FullSweep })},
		{ID: "volumeImage", Section: "Volume Browser", Label: "Image", Kind: FieldText,
			Get: func(p Prefs) string { return p.VolumeImage },
			Set: func(p *Prefs, s string) error {
				s = strings.TrimSpace(s)
				if strings.ContainsAny(s, " \t") {
					return fmt.Errorf("an image reference has no spaces")
				}
				p.VolumeImage = s
				return nil
			}},
		{ID: "volumeDeadline", Section: "Volume Browser", Label: "Active deadline (seconds)", Kind: FieldNumber, Min: 0, Max: 86400,
			Get: func(p Prefs) string { return strconv.Itoa(p.VolumeDeadline) },
			Set: intField(0, 86400, func(p *Prefs) *int { return &p.VolumeDeadline })},
	}
}

// SetField validates and saves one field.
func (a *App) SetField(f Field, s string) error {
	var verr error
	err := a.UpdatePrefs(func(p *Prefs) { verr = f.Set(p, s) })
	if verr != nil {
		return verr
	}
	return err
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
