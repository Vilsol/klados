// Package podlogs is the Logs tab of a pod: the log widget over what
// internal/ui/podlogs reads, with a bar for the container and how it is shown,
// and what there is to say about the log.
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
	"context"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/logview"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	model "github.com/Vilsol/klados/internal/ui/podlogs"
)

// oneLine is the width from which the bar has everything in one line.
const oneLine = 900

// allContainers is what the menu calls them; no container has such a name.
const allContainers = "*"

// Shown is how a user wants logs to be shown, of whatever pod.
type Shown struct{ Timestamps, Wrap, PlainLevels bool }

// Options of a View.
type Options struct {
	// ID is unique in the window, and the start of the IDs in it.
	ID string
	// Container to begin with, "" for the first one.
	Container string
	// Shown is read once, and changed as the user changes it.
	Shown *Shown
	// Changed runs after something changed, to draw again.
	Changed func()
}

// View is the widget. It belongs to the UI goroutine.
type View struct {
	Model *model.View
	// Width is the room there will be, 0 for enough.
	Width float32
	opt   Options
	log   *logview.Log
	// Where the button with the containers is.
	menuX, menuY float32
}

// Open reads the log of the pod in w, until ctx ends. The backend's functions
// run on w's goroutine.
func Open(ctx context.Context, w *gui.Window, b backend.Backend, ref realtime.ObjectRef, opt Options) *View {
	v := &View{opt: opt}
	post := func(fn func()) { w.QueueCommand(func(*gui.Window) { fn() }) }
	v.Model = model.Open(ctx, b, ref, model.Options{
		Container: opt.Container, Changed: opt.Changed, Post: post,
		After: func(d time.Duration, fn func()) { time.AfterFunc(d, func() { post(fn) }) },
	})
	log := v.Model.Log
	log.SetTimestamps(opt.Shown.Timestamps)
	log.SetWrap(opt.Shown.Wrap)
	log.SetLevels(!opt.Shown.PlainLevels)
	v.log = logview.New(log, logview.Options{ID: v.id("text"), Label: "Log of pod " + ref.Name, OnStart: func() { v.Model.LoadOlder(false) }, OnKey: v.onLetter})
	return v
}

func (v *View) id(part string) string { return v.opt.ID + ":" + part }

// HasText says whether there is a log to give the keyboard to.
func (v *View) HasText() bool { return v.Model.Log.S.Len() > 0 }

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
	n := v.Model.Notice()
	content := []gui.View{v.toolbar(w, c, n), look.Rule(c)}
	if v.HasText() {
		if n.Tone != model.Quiet {
			content = append(content, v.banner(c, n), look.Rule(c))
		}
		content = append(content, v.log.View(w))
	} else {
		message := []gui.View{wrapped(n.Text, toneColor(c, n.Tone), 14, gui.TextAlignCenter)}
		if n.Retry {
			message = append(message, v.retry(c))
		}
		content = append(content, gui.Column(gui.ContainerCfg{
			ID: v.id("message"), Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PadAll(24), Spacing: gui.SpacingPx(12),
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

func wrapped(text string, color gui.Color, size float32, align gui.TextAlignment) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Color, style.Size, style.Align = color, size, align
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 640, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	})
}

func (v *View) retry(c *look.Colors) gui.View {
	return look.Button{ID: v.id("retry"), Label: "Try again", Do: func(*gui.Window) { v.Model.Retry() }}.View(c)
}

func (v *View) banner(c *look.Colors, n model.Notice) gui.View {
	content := []gui.View{wrapped(n.Text, toneColor(c, n.Tone), 12, gui.TextAlignLeft)}
	if n.Retry {
		content = append(content, look.Gap(), v.retry(c))
	}
	return gui.Row(gui.ContainerCfg{
		ID: v.id("banner"), Sizing: gui.FillFit, Color: c.Surface, Padding: gui.NewPadding(5, 10, 5, 10), Spacing: gui.SpacingPx(8), VAlign: gui.VAlignMiddle,
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: n.Text}, Content: content,
	})
}

func (v *View) toolbar(w *gui.Window, c *look.Colors, n model.Notice) gui.View {
	log := v.Model.Log
	toggle := func(id, label string, on bool, set func(bool)) gui.View {
		style := gui.CurrentTheme().TextStyleBody
		style.Size, style.Color = 12, c.Muted
		return gui.Row(gui.ContainerCfg{
			Sizing: gui.FitFit, Padding: gui.NewPadding(0, 8, 0, 0), SizeBorder: gui.NoBorder,
			Content: []gui.View{gui.Toggle(gui.ToggleCfg{
				ID: v.id(id), Label: label, Selected: on, TextStyleLabel: style, Size: gui.SomeF(14), Radius: gui.RadiusPx(3),
				OnClick: func(ctx gui.EventCtx) {
					set(!on)
					ctx.Consume()
					ctx.Window.InvalidateLayout()
				},
			})},
		})
	}
	says := v.start()
	if v.HasText() && n.Tone == model.Quiet && n.Text != "" && says == "" {
		says = n.Text
	}
	older, _ := v.Model.Older()
	first := []gui.View{
		v.containers(w, c),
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
		look.Button{ID: v.id("find"), Label: "Find", Says: "Search the log", Disabled: !v.HasText(), Do: v.log.OpenFind}.View(c),
	}
	toggles := []gui.View{
		toggle("previous", "Before the last restart", v.Model.Previous(), v.Model.SetPrevious),
		toggle("times", "Timestamps", log.Timestamps(), v.setTimestamps),
		toggle("wrap", "Word wrap", log.Wrap(), v.setWrap),
		toggle("levels", "Colour levels", log.Levels(), func(on bool) {
			v.opt.Shown.PlainLevels = !on
			log.SetLevels(on)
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
	case !v.HasText() || log.Follow() || !log.AtStart():
		return ""
	case there:
		return "Scroll up for older lines"
	case log.S.Full() || v.Model.Missing():
		return "Klados keeps no more than " + list.Count(log.S.Len()) + " lines here: older ones are not shown"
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
	id := v.id("containers")
	menu := gui.ContextMenu(w, gui.ContextMenuCfg{
		ID: id, Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, FloatZIndex: 50, Items: items,
		Content: []gui.View{look.Button{
			ID: v.id("container"), Label: look.Cut(w, label, 12, false, 200) + "  ▾", Says: "Container: " + label, Disabled: len(all) < 2, Do: func(w *gui.Window) {
				w.QueueCommand(v.openContainers)
			},
		}.View(c)},
		Action: func(name string, ctx gui.EventCtx) {
			if name == allContainers {
				v.Model.ShowAll()
			} else {
				v.Model.Show(name)
			}
			v.Focus(ctx.Window)
			ctx.Consume()
		},
	})
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{menu},
		AmendLayout: func(ctx gui.EventCtx) {
			s := ctx.Layout.Shape
			v.menuX, v.menuY = s.X+4, s.Y+s.Height-4
		},
	})
}

// openContainers is a press of the right button where the menu listens.
func (v *View) openContainers(w *gui.Window) {
	press := gui.Event{Type: gui.EventMouseDown, MouseButton: gui.MouseRight, MouseX: v.menuX, MouseY: v.menuY}
	release := press
	release.Type = gui.EventMouseUp
	w.EventFn(&press)
	w.EventFn(&release)
}
