package app

import (
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/gallery"
	"github.com/Vilsol/klados/internal/ui/list"
)

const demoID = "gallery:"

// objectDemos show the components of the page of an object, the bottom panel and the
// dialogs, drawn as the window draws them.
var objectDemos = map[string]func(w *gui.Window, c *look.Colors, width float32) []gallery.Demo{
	"object": func(w *gui.Window, c *look.Colors, width float32) []gallery.Demo {
		where := []gui.View{look.Small("Pod", c.Muted), look.Small("in", c.Muted), (*App)(nil).link(demoID+"namespace", "shop", "Namespace shop", c, func() {})}
		name := []gui.View{look.Strong("web-7d9c", c.Fg, look.ObjectText.Set()), demoButton(c, "copy", look.Button{Label: "Copy name", Bare: true}), look.Gap(), demoButton(c, "close", look.Button{Icon: gui.IconClose, Says: "Close", Bare: true})}
		return []gallery.Demo{
			{State: "Its name", View: headOf(width, name, where)},
			{State: "What can be done with it", View: actionBar(width, []gui.View{
				demoButton(c, "forward", look.Button{Label: "Forward Port"}), demoButton(c, "restart", look.Button{Label: "Restart"}), look.Gap(), demoButton(c, "delete", look.Button{Label: "Delete", Danger: true}),
			})},
		}
	},
	"tab": func(w *gui.Window, c *look.Colors, _ float32) []gallery.Demo {
		tab := func(id, label string, t objectTab) gui.View {
			t.id, t.label, t.do = demoID+"tab-"+id, label, func(*gui.Window) {}
			return t.view(c)
		}
		return []gallery.Demo{
			{State: "The open one", View: tab("open", "Overview", objectTab{on: true})},
			{State: "Another one", View: tab("other", "Events", objectTab{})},
			{State: "With a button for the bottom panel", View: tab("logs", "Logs", objectTab{button: demoTabButton(c, "below", gui.IconLinkExternal)})},
			{State: "Of a plugin", View: tab("plugin", "Costs", objectTab{from: "From the plugin costs"})},
		}
	},
	"tab-button": func(w *gui.Window, c *look.Colors, _ float32) []gallery.Demo {
		return []gallery.Demo{
			{State: "Into the bottom panel", View: demoTabButton(c, "to-bottom", gui.IconLinkExternal)},
			{State: "Into a window", View: demoTabButton(c, "to-window", gui.IconBrowser)},
			{State: "Close", View: demoTabButton(c, "to-close", gui.IconClose)},
		}
	},
	"tab-bottom": func(w *gui.Window, c *look.Colors, width float32) []gallery.Demo {
		bar := func(id string, names ...string) gui.View {
			items := make([]gui.View, len(names))
			for i, name := range names {
				id := id + name
				items[i] = belowTab{
					id: demoID + id, icon: gui.IconTextAlignLeft, kind: "Logs: ", name: name, where: "app, prod", says: "Logs of " + name, on: i == 0, open: true, do: func(*gui.Window) {},
					buttons: []gui.View{demoTabButton(c, "out-"+id, gui.IconBrowser), demoTabButton(c, "close-"+id, gui.IconClose)},
				}.view(w, c, belowTabWidth(width, len(names)))
			}
			tabs := gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFill, Clip: true, Content: items}))
			return gui.Column(bareRow(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Content: []gui.View{belowBar(c, []gui.View{tabs})}}))
		}
		return []gallery.Demo{{State: "One", View: bar("one-", "web-7d9c")}, {State: "Too many for the room", View: bar("many-", "web-7d9c", "db-0", "cache-5f7b", "queue-1")}}
	},
	"notice": func(w *gui.Window, c *look.Colors, width float32) []gallery.Demo {
		say := func(id, text string, tone list.Tone, do ...gui.View) gui.View {
			return gui.Column(bareRow(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Content: []gui.View{note(demoID+id, text, tone, c, do...)}}))
		}
		return []gallery.Demo{
			{State: "Bad", View: say("bad", gone, list.Bad)},
			{State: "With something to do about it", View: say("again", "The view ended.", list.Warn, demoButton(c, "again", look.Button{Label: "Try again"}))},
		}
	},
	"page": func(w *gui.Window, c *look.Colors, width float32) []gallery.Demo {
		part := func(text string) gui.View {
			return gui.Row(bareRow(gui.ContainerCfg{Sizing: gui.FillFit, Color: c.Surface, Content: []gui.View{look.Small(text, c.Fg)}}))
		}
		body := pageBody(c, demoID+"page", gui.A11YCfg{A11YLabel: "A page"}, []gui.View{pageTitle(w, c, "Costs", "Plugin costs", width/2), part("One part"), part("Another part")})
		return []gallery.Demo{{View: gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFixed, Width: width, Height: look.Px(160), Padding: gui.PaddingNone, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius, Clip: true, Content: []gui.View{body},
		})}}
	},
	"pill": func(w *gui.Window, c *look.Colors, _ float32) []gallery.Demo {
		pill := func(word string, tone list.Tone, on bool) gui.View {
			return roundSwitch(c, demoID+word, word, c.Tones[tone], on, func() {})
		}
		return []gallery.Demo{{State: "On", View: pill("Warning", list.Bad, true)}, {State: "Off", View: pill("Normal", list.Info, false)}}
	},
	"manifest": func(w *gui.Window, c *look.Colors, width float32) []gallery.Demo {
		line := func(id, mark, title, says string, tone list.Tone, on bool) gui.View {
			cfg := gui.ContainerCfg{ID: demoID + id, Color: c.Bg}
			if on {
				cfg.Color, cfg.A11YState = c.Selected, gui.AccessStateSelected
			}
			return gui.Column(bareRow(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Content: []gui.View{manifestLine(w, c, cfg, mark, title, says, c.Tones[tone].Text, width)}}))
		}
		return []gallery.Demo{
			{State: "The chosen one", View: line("chosen", "+", "Deployment shop/web", "would be created", list.OK, true)},
			{State: "Another one", View: line("another", "~", "ConfigMap shop/web", "would be changed", list.Info, false)},
		}
	},
}

func demoButton(c *look.Colors, id string, b look.Button) gui.View {
	b.ID, b.Do = demoID+"object-"+id, func(*gui.Window) {}
	return b.View(c)
}

func demoTabButton(c *look.Colors, id, icon string) gui.View {
	return smallTabButton(c, demoID+"tab-button-"+id, icon, "A small button", func(*gui.Window) {})
}

func init() {
	for id, demos := range objectDemos {
		gallery.Register(id, func(w *gui.Window, width float32) []gallery.Demo { return demos(w, look.Current(), width) })
	}
}
