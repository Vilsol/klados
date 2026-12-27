package tmpl

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/detail"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// Tool is a widget of the window in a host block: the log of a pod, its shells,
// the editor of an object.
type Tool interface {
	// Draw is the widget in the width there is. One that is Tall fills the
	// height it is given, another is as high as what is in it.
	Draw(w *gui.Window, width float32) gui.View
	Tall() bool
	// FocusID is what has its keyboard.
	FocusID() string
	Types(*gui.Window) bool
	Escape(*gui.Window) bool
	Shortcut(*gui.Event, *gui.Window) bool
	// Unsaved says whether something that was typed would be lost with it.
	Unsaved() bool
	// Rest stops what it reads for as long as nobody looks.
	Rest(on bool)
}

// Tools open the widgets of the window for the host blocks of a panel, until ctx
// ends; id is the start of the IDs in it. A nil one is not there, and the block
// says so.
type Tools struct {
	Logs func(ctx context.Context, w *gui.Window, id string, of realtime.ObjectRef, d *model.BlockLogs) Tool
	// LogsOf are those of the pods of the context that the selector of d finds.
	LogsOf func(ctx context.Context, w *gui.Window, id, context string, d *model.BlockLogs) Tool
	Shell  func(ctx context.Context, w *gui.Window, id string, of realtime.ObjectRef, d *model.BlockTerminal) Tool
	// YAML is told why the object cannot be edited, "" if it can.
	YAML func(ctx context.Context, w *gui.Window, id string, of realtime.ObjectRef, locked func() string) Tool
}

const (
	gvrSecrets = "core.v1.secrets"
	noTool     = "this place does not show it"
	leavesYAML = "Escape, then Tab, leaves the editor"
)

func init() {
	Register("logs", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockLogs)
		if d.Selector != nil {
			return at.severalLogs(b.Key, d)
		}
		return at.host(b.Key, detail.Logs, "Logs of ", "", d.Pod, func(at Place, id string, h *hosted) []gui.View {
			open := at.Panel.opt.Tools.Logs
			if open == nil {
				return at.unavailable(noTool)
			}
			return at.tool(id, h, logStart(d), func(ctx context.Context) Tool { return open(ctx, at.Window, id+":log", h.To(), d) })
		})
	})
	Register("terminal", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockTerminal)
		return at.host(b.Key, detail.Terminal, "Terminal of ", "", d.Pod, func(at Place, id string, h *hosted) []gui.View {
			open, why := at.Panel.opt.Tools.Shell, ""
			switch {
			case open == nil:
				return at.unavailable(noTool)
			case len(d.Command) > 1:
				why = "This version of klados cannot start a command with arguments here."
			case d.ReadOnly != nil:
				why = panelview.Plain(d.ReadOnly.Reason)
			}
			if why != "" && (h.tool == nil || !h.tool.Tall()) {
				return []gui.View{at.Text(why, Ink{Color: at.Colors.Muted})}
			}
			start := panelview.Or(d.Container, "") + " " + strings.Join(d.Command, " ")
			return at.tool(id, h, start, func(ctx context.Context) Tool { return open(ctx, at.Window, id+":shell", h.To(), d) })
		})
	})
	Register("yaml", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockYaml)
		return at.host(b.Key, detail.YAML, "YAML of ", "", d.For, func(at Place, id string, h *hosted) []gui.View { return at.yaml(id, h, b, d) })
	})
}

func (at Place) unavailable(why string) []gui.View {
	return []gui.View{at.Text(because("Not available", why), Ink{Color: at.Colors.Muted})}
}

// tool is a widget of the window, opened once: again for another start.
func (at Place) tool(id string, h *hosted, start string, open func(context.Context) Tool) []gui.View {
	p := at.Panel
	if h.tool != nil && h.start != start && !h.tool.Unsaved() {
		h.close()
		h.tool = nil
	}
	if h.tool == nil {
		var ctx context.Context
		ctx, h.close = context.WithCancel(p.ctx)
		h.tool, h.start = open(ctx), start
	}
	t := h.tool
	t.Rest(false)
	focus := t.FocusID()
	if p.shown[focus] == p.frame {
		return []gui.View{at.Text("It is shown above.", Ink{Color: at.Colors.Muted})}
	}
	p.shown[focus] = p.frame
	cfg := bare(gui.ContainerCfg{
		ID: id + ":tool", Clip: true, Color: at.Colors.Bg, ColorBorder: at.Colors.Border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Padding: gui.PadAll(1),
		Content: []gui.View{t.Draw(at.Window, at.Width-2*look.TableBorder.Set()-2)},
	})
	if t.Tall() {
		_, height := at.Window.WindowSize()
		cfg.Sizing, cfg.Height = gui.FillFixed, max(float32(height)*0.6, look.Px(256))
	}
	return []gui.View{gui.Column(cfg)}
}

// has says whether the keyboard is in the tool of the block.
func (h *hosted) has(w *gui.Window) bool {
	return h.tool != nil && (strings.HasPrefix(w.FocusID(), h.id+":") || strings.HasPrefix(w.FocusID(), h.tool.FocusID()))
}

// Tool is the widget of the window that has the keyboard, nil for none.
func (p *Panel) Tool(w *gui.Window) Tool {
	for _, h := range p.hosts {
		if h.frame == p.frame && h.has(w) {
			return h.tool
		}
	}
	return nil
}

// Unsaved is a widget with something typed that would be lost with the panel, nil
// for none.
func (p *Panel) Unsaved() Tool {
	for _, h := range p.hosts {
		if h.tool != nil && h.tool.Unsaved() {
			return h.tool
		}
	}
	return nil
}

// yaml is the object as text, and an editor where it can be edited. One that is
// open stays when it no longer can, with what was typed, and does not save.
func (at Place) yaml(id string, h *hosted, b *panelview.Block, d *model.BlockYaml) []gui.View {
	p, muted := at.Panel, Ink{Color: at.Colors.Muted}
	editable, of := panelview.Or(d.Editable, false), h.To()
	switch h.locked = ""; {
	case !editable:
		h.locked = "the panel no longer offers editing"
	case d.ReadOnly != nil:
		h.locked = panelview.Plain(d.ReadOnly.Reason)
	default:
		h.locked = p.opt.Site.Edits(of.GVR)
	}
	open := p.opt.Tools.YAML
	if h.tool != nil || h.locked == "" && open != nil && (of.GVR != gvrSecrets || h.open[id]) {
		return at.tool(id, h, "", func(ctx context.Context) Tool {
			return open(ctx, at.Window, id+":yaml", of, func() string { return h.locked })
		})
	}
	var out []gui.View
	switch {
	case !editable:
	case h.locked != "":
		out = append(out, at.Text("Not editable: "+h.locked, muted))
	case open == nil:
		out = append(out, at.Text("Not editable: "+noTool, muted))
	default:
		out = append(out, at.fit(none, at.pressed(id+":values", "Show the values and edit", "", "", func(w *gui.Window) {
			h.open[id] = true
			w.InvalidateLayout()
		})))
	}
	if h.text == nil {
		language := "yaml"
		h.text = &model.BlockCode{K: d.K, Language: &language, Source: d.For}
	}
	return append(out, at.source(id, h, b, h.text)...)
}

// logStart is what a log is read anew for if it changes.
func logStart(d *model.BlockLogs) string {
	return fmt.Sprint(panelview.Or(d.Container, ""), panelview.Or(d.Previous, false), panelview.Or(d.Follow, true), panelview.Or(d.Timestamps, false), panelview.Or(d.Tail, 0))
}

// severalLogs is the log of the pods with some labels.
func (at Place) severalLogs(k string, b *model.BlockLogs) gui.View {
	p, site, d, open := at.Panel, at.Panel.opt.Site, b.Selector, at.Panel.opt.Tools.LogsOf
	why := site.Pods(detail.Logs)
	switch {
	case why != "":
	case d.Namespace == "":
		why = "it names no namespace"
	case open == nil:
		why = noTool
	}
	if why != "" {
		return at.Text(because("Not available", why), Ink{Color: at.Colors.Muted})
	}
	var labels []string
	for _, key := range slices.Sorted(maps.Keys(d.Labels)) {
		labels = append(labels, key+"="+d.Labels[key])
	}
	name := "Logs of " + or(panelview.Plain(strings.Join(labels, ", ")), "all pods") + " in " + panelview.Plain(d.Namespace)
	key, id := hostKey{k, detail.Logs, realtime.ObjectRef{}}, at.ID(k)
	h := p.hosts[key]
	if h == nil {
		h = &hosted{}
		p.hosts[key] = h
	}
	h.frame, h.id = p.frame, id
	log := at.tool(id, h, name+logStart(b), func(ctx context.Context) Tool { return open(ctx, at.Window, id+":logs", site.Object.Context, b) })
	return at.group(gui.ContainerCfg{ID: id, Spacing: look.SpaceXS.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: name}},
		append([]gui.View{at.Text(name, Ink{Color: at.Colors.Muted})}, log...)...)
}
