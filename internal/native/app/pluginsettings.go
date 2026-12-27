package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/plugins"
	"github.com/Vilsol/klados/internal/ui/prefs"
)

// ofPlugin is before the name of a plugin whose settings are a page.
const ofPlugin = "plugin:"

// settingPages are the pages of the settings, for all clusters also those of
// plugins.
func (a *App) settingPages() []string {
	out := prefs.Pages(a.prefs.Of != "")
	if a.prefs.Of == "" {
		out = append(out, a.pluginPages()...)
	}
	return out
}

// pluginPages are first those with a template.
func (a *App) pluginPages() (out []string) {
	for _, e := range a.plugins.In(plugins.Settings, "") {
		out = append(out, ofPlugin+e.Plugin)
	}
	for _, name := range slices.Sorted(maps.Keys(a.plugins.Now.Schemas)) {
		if !slices.Contains(out, ofPlugin+name) {
			out = append(out, ofPlugin+name)
		}
	}
	return out
}

// schemaForm is the page of a plugin that has only a schema for its settings, nil
// for another page.
type schemaForm struct {
	*prefs.Schema // nil until what is set was read
	of, wrong     string
}

func (a *App) schemaForm() *schemaForm {
	name, ok := strings.CutPrefix(a.prefs.page, ofPlugin)
	schema := a.plugins.Now.Schemas[name]
	if !ok || schema == "" || a.prefs.Query != "" || slices.ContainsFunc(a.plugins.In(plugins.Settings, ""), func(e plugins.Entry) bool { return e.Plugin == name }) {
		return nil
	}
	f := a.prefs.schemas[name]
	if f != nil && (f.of == schema || f.unsaved()) {
		return f
	}
	f = &schemaForm{of: schema}
	if a.prefs.schemas == nil {
		a.prefs.schemas = map[string]*schemaForm{}
	}
	a.prefs.schemas[name] = f
	a.b.ReadPluginSettings(a.ctx, name, func(values string, err error) {
		if err == nil {
			f.Schema, err = prefs.NewSchema(ofPlugin+name, schema, values, func(values string, done func(error)) { a.b.SavePluginSettings(a.ctx, name, values, done) }, a.w.InvalidateLayout)
		}
		if err != nil {
			f.wrong = err.Error()
		}
		a.w.InvalidateLayout()
	})
	return f
}

func (f *schemaForm) unsaved() bool { return f.Schema != nil && f.Wrong != "" }

// readAgain has the forms begin with what is stored now, but for one with something
// that could not be.
func (a *App) readAgain() {
	maps.DeleteFunc(a.prefs.schemas, func(_ string, f *schemaForm) bool { return !f.unsaved() })
}

// schemaNotes are over the fields of such a form.
func (a *App) schemaNotes(c *look.Colors, name string, f *schemaForm) []gui.View {
	out := a.aboutPlugin(c, name)
	switch {
	case f.wrong != "":
		out = append(out, note(setID+"schema-note", f.wrong, toneBad, c))
	case f.Schema == nil:
		out = append(out, wrapped("Loading…", c.Muted, look.TextBody.Set()))
	case f.Wrong != "":
		out = append(out, note(setID+"schema-note", "Not saved: "+f.Wrong, toneBad, c))
	}
	return out
}

// aboutPlugin says whose the settings are.
func (a *App) aboutPlugin(c *look.Colors, name string) []gui.View {
	out := []gui.View{gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, Content: []gui.View{markOf(c), wrapped(plugins.Mark(name)+". They are the plugin's for every cluster, also in the desktop app.", c.Muted, look.TextSmall.Set())}}))}
	if info, ok := a.plugins.Plugin(name); ok && info.Second {
		out = append(out, note(setID+"second", "Another klados on this computer has this plugin open, and keeps its settings. Change them there, or close that one first: then they can be changed here.", toneWarn, c))
	}
	return out
}

func (a *App) settingsTitle(page string) string {
	name, ok := strings.CutPrefix(page, ofPlugin)
	if !ok {
		return page
	}
	if p, known := a.plugins.Plugin(name); known {
		if title := panelview.Head(panelview.Plain(p.DisplayName), 40); title != "" {
			return title
		}
	}
	return name
}

// pluginSettings is the template that a plugin has for its settings. They are in
// what the plugin stored, which is for all clusters, and not in config.json. All of
// them stay open: what was typed is there again when the user comes back.
func (a *App) pluginSettings(w *gui.Window, c *look.Colors, name string, width float32) []gui.View {
	open := a.slotsIn(&a.added.settings, "settings", a.plugins.In(plugins.Settings, ""), about{scope: a.ctx})
	p := open[slices.IndexFunc(open, func(p *slotPanel) bool { return p.e.Plugin == name })]
	p.looks()
	out := a.aboutPlugin(c, name)
	if why := p.trouble(); why != "" {
		return append(out, note(p.id+"-note", why, toneBad, c, look.Button{ID: p.id + "-again", Label: "Try again", Do: func(*gui.Window) { p.again() }}.View(c)))
	}
	// The last one stays while the plugin is loaded anew, with what was typed.
	if p.p.Model() == nil {
		text := "Loading…"
		if p.state.Status == realtime.PanelLive {
			text = "The plugin has nothing to set."
		}
		return append(out, wrapped(text, c.Muted, look.TextBody.Set()))
	}
	return append(out, p.drawn(w, c, func() gui.View {
		p.p.Width = min(width, look.SettingWidth.Px())
		return p.p.View(w)
	}))
}

// settingsPanel is the panel on the page of the settings, nil for none.
func (a *App) settingsPanel() *slotPanel {
	name, ok := strings.CutPrefix(a.prefs.page, ofPlugin)
	if !ok || !a.onSettings() || a.prefs.Query != "" {
		return nil
	}
	for _, p := range a.added.settings.list {
		if p.e.Plugin == name {
			return p
		}
	}
	return nil
}

// pluginLines are the ways to the settings of plugins, for a search.
func (a *App) pluginLines(_ *gui.Window, c *look.Colors) []setLine {
	var out []setLine
	for _, page := range a.settingPages()[len(prefs.Pages(a.prefs.Of != "")):] {
		title := a.settingsTitle(page)
		l := setLine{id: page, title: "Plugin " + title, words: page + " plugins settings", first: setID + "to-" + page}
		l.content = []gui.View{look.Button{ID: l.first, Label: "Its settings", Says: "Settings of the plugin " + title, Do: func(w *gui.Window) {
			a.prefs.Query = ""
			a.toSettings(page)
			a.home = true
		}}.View(c)}
		out = append(out, l)
	}
	return out
}
