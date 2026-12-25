// Package podlogs is the Logs tab of a pod, or of the pods of a workload: the log
// widget over what internal/ui/podlogs reads, with a bar for the container, or the
// pods, and how it is shown, and what there is to say about the log.
//
//	v := podlogs.Open(ctx, w, backend, ref, podlogs.Options{ID: "logs", Shown: &shown})
//	…
//	v.View(w)             // in the view function
//	v.Focus(w)            // the keyboard to the log
//	v.Shortcut(event, w)  // for the keys that nothing else took: true if it was one
//
// It reads from Open until ctx ends; there is nothing to close.
package podlogs

import (
	"cmp"
	"context"
	"strconv"
	"time"

	"github.com/go-gui-org/go-gui/gui"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/logview"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	model "github.com/Vilsol/klados/internal/ui/podlogs"
)

// oneLine is the width from which the bar has everything in one line.
const oneLine = 1000

// podsHeight is that of the pods to choose from, at most, and podsMargin what is
// beside them.
const podsHeight, podsMargin = 108, 110

// allContainers is what the menu calls them; no container has such a name.
const allContainers = "*"

// Shown is how a user wants logs to be shown, of whatever pod.
type Shown struct{ Timestamps, Wrap, Plain bool }

// Options of a View.
type Options struct {
	// ID is unique in the window, and the start of the IDs in it.
	ID string
	// Container to begin with, "" for the first one.
	Container string
	// Previous begins with the log of before the last restart. Lines is how many are
	// read of each container at first, 0 for klados' own number, and Once: what is
	// written after that is not read.
	Previous bool
	Lines    int
	Once     bool
	// Shown is read once, and changed as the user changes it.
	Shown *Shown
	// Changed runs after something changed, to draw again.
	Changed func()
	// OnSave has all of the logs that the view shows saved, or only the lines that
	// there are to see in it; nil for not here.
	OnSave func(w *gui.Window, v *View, whole bool)
	// Below shows the log in the bottom panel, nil for not from here.
	Below func(w *gui.Window)
}

// View is the widget. It belongs to the UI goroutine.
type View struct {
	Model *model.View
	// Width is the room there will be, 0 for enough.
	Width float32
	opt   Options
	log   *logview.Log
	menu  look.Menu // of the containers
	save  look.Menu
	// choosing: the pods and containers are there to switch off.
	choosing bool
}

// Open reads the log of the pod in w, until ctx ends. The backend's functions
// run on w's goroutine.
func Open(ctx context.Context, w *gui.Window, b backend.Backend, ref realtime.ObjectRef, opt Options) *View {
	return show(model.Open(ctx, b, ref, options(w, opt)), "Log of pod "+ref.Name, opt)
}

// OpenWorkload reads the logs of the pods of a workload; what is that for the user:
// "deployment web".
func OpenWorkload(ctx context.Context, w *gui.Window, b backend.Backend, ref realtime.ObjectRef, what string, opt Options) *View {
	return show(model.OpenWorkload(ctx, b, ref, what, options(w, opt)), "Logs of "+what, opt)
}

// OpenSelected reads those of the pods of a namespace with some labels.
func OpenSelected(ctx context.Context, w *gui.Window, b backend.Backend, id, namespace string, with map[string]string, opt Options) *View {
	selector := labels.SelectorFromSet(with)
	return show(model.OpenSelected(ctx, b, id, namespace, selector, options(w, opt)), "Logs of "+cmp.Or(selector.String(), "all pods")+" in "+namespace, opt)
}

func options(w *gui.Window, opt Options) model.Options {
	post := func(fn func()) { w.QueueCommand(func(*gui.Window) { fn() }) }
	return model.Options{
		Container: opt.Container, Previous: opt.Previous, Lines: opt.Lines, Once: opt.Once, Changed: opt.Changed, Post: post,
		After: func(d time.Duration, fn func()) { time.AfterFunc(d, func() { post(fn) }) },
	}
}

func show(m *model.View, label string, opt Options) *View {
	v := &View{Model: m, opt: opt}
	log := m.Log
	log.SetTimestamps(opt.Shown.Timestamps)
	log.SetWrap(opt.Shown.Wrap)
	log.SetFormats(!opt.Shown.Plain)
	v.log = logview.New(log, logview.Options{ID: v.id("text"), Label: label, OnStart: func() { m.LoadOlder(false) }, OnKey: v.onLetter})
	return v
}

func (v *View) id(part string) string { return v.opt.ID + ":" + part }

// SetID is for a log that goes to another part of the window, as it is.
func (v *View) SetID(id string) {
	v.opt.ID = id
	v.log.SetID(v.id("text"))
}

// SetFontSize changes the size of the text.
func (v *View) SetFontSize(px int) { v.log.Size = float32(px) }

// HasText says whether there is a log to give the keyboard to.
func (v *View) HasText() bool { return v.Model.Log.S.Len() > 0 }

// Draws counts the frames the log was drawn for, for tests.
func (v *View) Draws() int { return v.log.Draws }

// FocusID is what has the keyboard then.
func (v *View) FocusID() string { return v.id("text") }

// Focus gives the log the keyboard.
func (v *View) Focus(w *gui.Window) { w.SetFocus(v.FocusID()) }

// Types reports whether keys without Ctrl go into a field.
func (v *View) Types(w *gui.Window) bool { return v.log.Types(w) }

// Escape is for what the log did not need it for.
func (v *View) Escape(*gui.Window) bool { return false }

// Shortcut handles the keys that work wherever the focus is on the screen.
func (v *View) Shortcut(ev *gui.Event, w *gui.Window) bool {
	return ev.Type == gui.EventKeyDown && v.HasText() && v.log.Shortcut(ev, w)
}

// onLetter has the keys of the log that are letters, as less has them.
func (v *View) onLetter(c rune, w *gui.Window) bool {
	switch c {
	case '/':
		v.log.OpenFind(w)
	case 'w':
		v.setWrap(!v.Model.Log.Wrap())
	case 't':
		v.setTimestamps(!v.Model.Log.Timestamps())
	default:
		return false
	}
	return true
}

func (v *View) setWrap(on bool) {
	v.opt.Shown.Wrap = on
	v.Model.Log.SetWrap(on)
}

func (v *View) setTimestamps(on bool) {
	v.opt.Shown.Timestamps = on
	v.Model.Log.SetTimestamps(on)
}

// View is the widget, as large as there is room.
func (v *View) View(w *gui.Window) gui.View {
	c := look.Current()
	v.Model.Rest(false)
	n := v.Model.Notice()
	content := []gui.View{v.toolbar(w, c, n), look.Rule(c)}
	if v.choosing {
		content = append(content, v.pods(c), look.Rule(c))
	}
	if v.HasText() {
		if n.Tone != model.Quiet {
			content = append(content, v.banner(c, n), look.Rule(c))
		}
		content = append(content, v.log.View(w))
	} else {
		message := []gui.View{wrapped(n.Text, toneColor(c, n.Tone), 14, 560, gui.TextAlignCenter)}
		if n.Retry {
			message = append(message, v.retry(c))
		}
		content = append(content, gui.Column(gui.ContainerCfg{
			// The keyboard that was in the text stays while another one is read.
			ID: v.FocusID(), Focusable: true, FocusSkip: true, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PadAll(24), Spacing: gui.SpacingPx(12),
			SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
			A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: n.Text}, Content: message,
		}))
	}
	return gui.Column(gui.ContainerCfg{
		ID: v.opt.ID, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true, Content: content,
	})
}

func toneColor(c *look.Colors, t model.Tone) gui.Color {
	return [...]gui.Color{model.Quiet: c.Muted, model.Warn: c.Warn, model.Bad: c.Bad}[t]
}

func wrapped(text string, color gui.Color, size, width float32, align gui.TextAlignment) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size, style.Align = color, look.Size(size), align
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: width, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})
}

func (v *View) retry(c *look.Colors) gui.View {
	return look.Button{ID: v.id("retry"), Label: "Try again", Do: func(*gui.Window) { v.Model.Retry() }}.View(c)
}

func (v *View) banner(c *look.Colors, n model.Notice) gui.View {
	content := []gui.View{wrapped(n.Text, toneColor(c, n.Tone), 12, 0, gui.TextAlignLeft)}
	if n.Retry {
		content = append(content, v.retry(c))
	}
	return gui.Row(gui.ContainerCfg{
		ID: v.id("banner"), Sizing: gui.FillFit, Color: c.Surface, Padding: gui.NewPadding(5, 10, 5, 10), Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle,
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: n.Text}, Content: content,
	})
}

func (v *View) toolbar(w *gui.Window, c *look.Colors, n model.Notice) gui.View {
	log := v.Model.Log
	toggle := func(id, label string, on bool, set func(bool)) gui.View {
		return v.toggle(id, label, "", c.Muted, on, set)
	}
	says := v.start()
	if v.HasText() && n.Tone == model.Quiet && n.Text != "" && says == "" {
		says = n.Text
	}
	older, _ := v.Model.Older()
	whose := v.containers
	if v.Model.Set() {
		whose = v.choose
	}
	first := []gui.View{
		whose(w, c),
		gui.Row(gui.ContainerCfg{
			ID: v.id("says"), Sizing: gui.FillFit, Padding: gui.NewPadding(0, 4, 0, 4), SizeBorder: gui.NoBorder, Clip: true,
			A11YRole: gui.AccessRoleStaticText, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says},
			Content: []gui.View{look.Small(says, c.Muted)},
		}),
		look.Button{ID: v.id("all"), Label: "From the start", Says: "Read the log from its start", Disabled: !older, Do: func(w *gui.Window) {
			v.Model.LoadOlder(true)
			log.ToStart()
			v.Focus(w)
		}}.View(c),
	}
	if v.opt.OnSave != nil {
		save := look.Button{ID: v.id("save"), Label: "Download…", Says: "Download the log", Disabled: !v.HasText()}
		if save.Disabled {
			first = append(first, save.View(c))
		} else {
			first = append(first, v.save.View(w, c, save, []gui.MenuItemCfg{gui.MenuItemText("whole", "The whole log"), gui.MenuItemText("shown", "Lines shown here: "+list.Count(log.Lines()))},
				func(w *gui.Window, id string) { v.opt.OnSave(w, v, id == "whole") }))
		}
	}
	first = append(first,
		look.Button{ID: v.id("find"), Label: "Find", Says: "Search the log", Disabled: !v.HasText(), Do: v.log.OpenFind}.View(c),
	)
	if v.opt.Below != nil {
		first = append(first, look.Button{ID: v.id("below"), Icon: gui.IconArrowDown, Says: "Open in the bottom panel", Bare: true, Do: v.opt.Below}.View(c))
	}
	toggles := []gui.View{
		toggle("previous", "Previous", v.Model.Previous(), v.Model.SetPrevious),
		toggle("times", "Timestamps", log.Timestamps(), v.setTimestamps),
		toggle("wrap", "Word wrap", log.Wrap(), v.setWrap),
		toggle("formats", "Formats", log.Formats(), func(on bool) {
			v.opt.Shown.Plain = !on
			log.SetFormats(on)
		}),
	}
	if v.Width == 0 || v.Width >= oneLine {
		return look.Strip(v.id("bar"), c, append(first, toggles...)...)
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		Content: []gui.View{look.Strip(v.id("bar"), c, first...), look.Strip(v.id("bar-2"), c, toggles...)},
	})
}

// start is what there is to say about the first line, while that is in view.
func (v *View) start() string {
	log := v.Model.Log
	there, reading := v.Model.Older()
	switch {
	case reading:
		return "Reading older lines…"
	case v.Model.OlderErr() != nil && !log.Follow():
		return "Older lines could not be read: " + cluster.Cause(v.Model.OlderErr())
	case !v.HasText() || log.Follow() || !log.AtStart():
		return ""
	case there:
		return "Scroll up for older lines"
	case log.S.Full() || v.Model.Missing():
		return "Klados keeps no more than " + list.Count(log.S.Len()) + " lines here: older ones are not shown"
	}
	if v.Model.Set() {
		return "This is the start of the logs"
	}
	return "This is the start of the log"
}

// containers is the button with the container that is shown, and the menu of
// them.
func (v *View) containers(w *gui.Window, c *look.Colors) gui.View {
	all := v.Model.Containers()
	name, one := v.Model.Container()
	label := "All containers"
	var items []gui.MenuItemCfg
	for _, k := range all {
		if k.Name == name && one {
			label = k.Label()
		}
		items = append(items, gui.MenuItemText(k.Name, k.Label()))
	}
	if len(all) > 1 {
		items = append(items, gui.MenuSeparator(), gui.MenuItemText(allContainers, "All containers"))
	}
	if len(all) == 0 {
		label = "No container"
	}
	return v.menu.View(w, c, look.Button{
		ID: v.id("container"), Label: look.Cut(w, label, 12, false, 200) + "  ▾", Says: "Container: " + label, Disabled: len(all) < 2,
	}, items, func(w *gui.Window, name string) {
		if name == allContainers {
			v.Model.ShowAll()
		} else {
			v.Model.Show(name)
		}
		v.Focus(w)
	})
}

func (v *View) toggle(id, label, says string, ink gui.Color, on bool, set func(bool)) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Size, style.Color = look.Size(12), ink
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Padding: gui.NewPadding(0, 8, 0, 0), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Checkbox(gui.CheckboxCfg{
			ID: v.id(id), Label: label, Selected: on, TextStyleLabel: style, Size: gui.SomeF(14), Radius: gui.RadiusPx(3), A11YCfg: gui.A11YCfg{A11YLabel: says},
			OnClick: func(ctx gui.EventCtx) {
				set(!on)
				ctx.Consume()
				ctx.Window.InvalidateLayout()
			},
		})},
	})
}

// choose is the button with the number of pods, which shows them.
func (v *View) choose(_ *gui.Window, c *look.Colors) gui.View {
	says, arrow := v.Model.Says(), "  ▾"
	if v.choosing {
		arrow = "  ▴"
	}
	return look.Button{ID: v.id("pods"), Label: says + arrow, Says: "Pods and containers: " + says, On: v.choosing, Do: func(w *gui.Window) {
		v.choosing = !v.choosing
		w.InvalidateLayout()
	}}.View(c)
}

// pods are the switches of the pods, each with the letters and the colour of its
// lines, and those of the containers.
func (v *View) pods(c *look.Colors) gui.View {
	var switches []gui.View
	allOn := true
	for i, p := range v.Model.Pods() {
		label, says := p.Mark+" "+p.Short, "Pod "+p.Mark+" "+p.Name
		if p.Gone {
			label, says = label+" (gone)", says+", which is gone"
		}
		ink := c.Muted
		if n, ok := p.Ink.Index(); ok {
			ink = c.ANSI[n]
		}
		allOn = allOn && !p.Off
		switches = append(switches, v.toggle("pod-"+strconv.Itoa(i), label, says, ink, !p.Off, func(on bool) { v.Model.Switch(p.Name, on) }))
	}
	if containers := v.Model.Containers(); len(containers) > 1 {
		for i, k := range containers {
			on := !v.Model.OffContainer(k.Name)
			allOn = allOn && on
			switches = append(switches, v.toggle("container-"+strconv.Itoa(i), k.Label(), "Container "+k.Label(), c.Fg, on, func(on bool) { v.Model.SwitchContainer(k.Name, on) }))
		}
	}
	all := look.Button{ID: v.id("pods-all"), Label: "All on", Says: "Switch all pods and containers on", Do: func(*gui.Window) { v.Model.SwitchAll(true) }}
	if allOn {
		all = look.Button{ID: v.id("pods-all"), Label: "All off", Says: "Switch all pods off", Do: func(*gui.Window) { v.Model.SwitchAll(false) }}
	}
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Color: c.Surface, Padding: gui.NewPadding(6, 10, 6, 10), Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		Content: []gui.View{all.View(c), gui.Column(gui.ContainerCfg{
			ID: v.id("switches"), Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, ScrollbarCfgX: &gui.ScrollbarCfg{Overflow: gui.ScrollbarHidden}, Clip: true, Sizing: gui.FillFit, MaxHeight: podsHeight, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Pods and containers to show"}, Content: []gui.View{gui.Wrap(gui.ContainerCfg{
				Sizing: gui.FixedFit, Width: max(v.Width-podsMargin, 160), Padding: gui.NewPadding(3, 0, 3, 0), Spacing: gui.SpacingPx(6), SizeBorder: gui.NoBorder, Content: switches,
			})},
		})},
	})
}
