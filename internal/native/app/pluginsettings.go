package app

import (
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
		for _, e := range a.plugins.In(plugins.Settings, "") {
			out = append(out, ofPlugin+e.Plugin)
		}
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
	out := []gui.View{gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Spacing: gui.SpacingPx(6), VAlign: gui.VAlignMiddle, Content: []gui.View{markOf(c), look.Small(plugins.Mark(name)+". They are the plugin's for every cluster, also in the desktop app.", c.Muted)}}))}
	if info, ok := a.plugins.Plugin(name); ok && info.Second {
		out = append(out, note(p.id+"-second", "Another klados on this computer has this plugin open, and keeps its settings. Change them there, or close that one first: then they can be changed here.", toneWarn, c))
	}
	if why := p.trouble(); why != "" {
		return append(out, note(p.id+"-note", why, toneBad, c, look.Button{ID: p.id + "-again", Label: "Try again", Do: func(*gui.Window) { p.again() }}.View(c)))
	}
	// The last one stays while the plugin is loaded anew, with what was typed.
	if p.p.Model() == nil {
		text := "Loading…"
		if p.state.Status == realtime.PanelLive {
			text = "The plugin has nothing to set."
		}
		return append(out, wrapped(text, c.Muted, 13))
	}
	return append(out, p.drawn(w, c, func() gui.View {
		p.p.Width = min(width, look.Room(760))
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
