package app

import (
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/gallery"
	"github.com/Vilsol/klados/internal/ui/keys"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
)

// frameDemos show the components of the frame of the window, by their ids in look, on the
// page of the settings where the user changes them.
var frameDemos = map[string]func(*gui.Window, float32) []gallery.Demo{
	"header": func(w *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		return []gallery.Demo{{View: demoWide(width, headerBar(demoID+"header", w, c,
			[]gui.View{beside(look.SpaceS, views(c, demoButton("back", gui.IconArrowLeft, ""), demoButton("forward", gui.IconArrowRight, ""))...), clusterField(w, c, demoID+"header-cluster", "prod", "A cluster in the header", c.Healthy, look.Px(200), demoNothing)},
			[]gui.View{demoButton("settings", gui.IconGear, "").View(c), look.Badge("Read-only", c.Tones[list.Warn])},
		))}}
	},
	"picker": func(w *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		names := []gui.View{
			namespaceLine(w, c, demoID+"namespace-1", shell.NamespaceRow{Label: "default", Name: "default", Selected: true}, true, min(look.Px(260), width), nil, demoNothing),
			namespaceLine(w, c, demoID+"namespace-2", shell.NamespaceRow{Label: "kube-system", Name: "kube-system", Note: "used last"}, false, min(look.Px(260), width), nil, demoNothing),
		}
		return []gallery.Demo{
			{State: "The cluster", View: clusterField(w, c, demoID+"cluster", "prod", "A cluster", c.Healthy, look.Px(260), demoNothing)},
			{State: "The namespaces", View: pickerFrame(demoID+"namespaces", "Namespaces", c, min(look.PickerWidth.Px(), width), c.Border, gui.AccessStateNone, func(ctx gui.EventCtx) { ctx.Consume() },
				space(look.PickerPadX.Px()), look.Text("All namespaces", c.Muted, look.PickerText.Set()), look.Gap(), look.Small("▾", c.Muted))},
			{State: "Their list", View: demoWide(min(look.Px(260), width), names...)},
		}
	},
	"sidebar": func(w *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		width = min(look.SideWidth.Px(), width)
		var lines []gui.View
		for i, l := range []sideLine{
			{SideRow: shell.SideRow{Label: "Workloads", Title: true, Open: true}},
			{SideRow: shell.SideRow{Label: "Pods", GVR: "demo", Available: true, Depth: 1}, shown: true},
			{SideRow: shell.SideRow{Label: "Deployments", GVR: "demo", Available: true, Depth: 1}},
			{SideRow: shell.SideRow{Label: "Networking", Title: true}},
		} {
			l.Key, l.click = demoID+"side-"+string(rune('a'+i)), demoNothing
			lines = append(lines, l.view(w, c, width))
		}
		return []gallery.Demo{{View: demoWide(width, lines...)}}
	},
	"title-bar": func(_ *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		return []gallery.Demo{{View: demoWide(width, titleBar(c, look.Strong("Deployments", c.Fg, look.TitleBarText.Set()), look.Small("apps/v1", c.Muted), look.Gap(), demoButton("create", gui.IconPlus, "Create").View(c)), look.Rule(c))}}
	},
	"status-bar": func(_ *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		return []gallery.Demo{{View: demoWide(width, statusBar(demoID+"status", c, look.Dot(c.Healthy, look.DotSmall.Set()), look.Small("connected", c.Link), look.Small("·  Kubernetes v1.36.0", c.Muted), look.Gap(), look.Small("?: the keys", c.Muted)))}}
	},
	"palette": func(w *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		line := func(id, title, end string, at bool) gui.View {
			return overLine(demoID+id, title, at, false, c, demoNothing, look.Text(title, c.Fg, look.PaletteText.Set()), look.Small("prod", c.Muted), look.Gap(), look.Small(end, c.Muted))
		}
		return []gallery.Demo{{View: overBox(demoID+"palette", "The palette", min(look.PaletteWidth.Px(), width), c,
			typeIn(look.Field(c, false), demoID+"palette-field", "Find a kind or a command", "", "", func(string) {}, demoNothing, func(gui.KeyCode, *gui.Window) bool { return false }),
			overHeading("A group", c), line("line-1", "Pods", "Alt+1", true), line("line-2", "Deployments", "Alt+2", false),
		)}}
	},
	"key": func(w *gui.Window, _ float32) (out []gallery.Demo) {
		for _, chord := range keys.Chords("Ctrl+K or Ctrl+Shift+Delete") {
			out = append(out, gallery.Demo{View: chordView(w, look.Current(), chord, look.Current().Fg)})
		}
		return out
	},
	"setting": func(w *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		setting := func(id, title, help, choice string) setLine {
			return setLine{id: demoID + id, title: title, help: help, content: []gui.View{look.Button{ID: demoID + id, Label: choice, On: true, Do: demoNothing}.View(c), look.Button{ID: demoID + id + "-other", Label: "Another", Do: demoNothing}.View(c)}}
		}
		none := ""
		return []gallery.Demo{
			{State: "The list of pages", View: demoWide(min(look.SettingNavWidth.Px(), width),
				settingsNavLine(w, c, demoID+"page-1", "General", true, false, func() {}), settingsNavLine(w, c, demoID+"page-2", "Appearance", false, false, func() {}))},
			{State: "A page", View: demoWide(width, settingsBody(settingViews(c, []setLine{
				setting("start", "At the start", "What klados shows when it starts. A cluster that was connected when klados ended is connected again.", "The last cluster"),
				setting("rows", "Rows of a list", "Compact ones are lower, so that more of them have room.", "Usual"),
			}, &none)...))},
		}
	},
	"cluster": func(w *gui.Window, width float32) []gallery.Demo {
		c := look.Current()
		room := width - 2*(look.ClusterPadX.Px()+1) - look.DotSize.Px() - clusterButtonsWidth(w) - 3*look.ClusterGap.Px()
		cols, widths := []list.Column{{ID: list.NameID}}, []float32{max(room, look.Px(60))}
		if status := look.Px(130); room > 2*status {
			cols, widths = append(cols, list.Column{ID: "Status"}), []float32{room - status - look.ClusterGap.Px(), status}
		}
		kc := cluster.KubeContext{ID: demoID + "cluster", Name: "prod", DisplayName: "prod", Cluster: "prod", User: "you", SourceLabel: "work.yaml", SourcePath: "~/.kube/work.yaml"}
		nothing := func() {}
		return []gallery.Demo{{View: demoWide(width, clusterRow(w, c, kc, cols, widths, nil, false, true, clusterDoes{open: nothing, connect: nothing, disconnect: nothing, star: nothing, menu: demoNothing}))}}
	},
}

const demoID = "demo:"

func init() {
	for id, demos := range frameDemos {
		gallery.Register(id, func(at gallery.Stand) []gallery.Demo { return demos(at.Window, at.Width) })
	}
}

func demoNothing(*gui.Window) {}

func demoButton(id, icon, label string) look.Button {
	return look.Button{ID: demoID + id, Icon: icon, Label: label, Says: strings.TrimSpace("A button " + label), Bare: label == "", Do: demoNothing}
}

// demoWide has views below each other across a width.
func demoWide(width float32, views ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{Sizing: gui.FixedFit, Width: width, Color: look.Current().Surface, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: views})
}
