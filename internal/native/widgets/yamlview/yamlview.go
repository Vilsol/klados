// Package yamlview is the YAML tab of one object: the editor widget over what
// internal/ui/yamlview reads and saves, with a line that says how good the text
// is, and while it is edited what to do about a newer version.
//
//	v := yamlview.Open(ctx, w, backend, ref, yamlview.Options{ID: "yaml", Kind: "Pod"})
//	…
//	v.View(w)             // in the view function
//	v.Focus(w)            // the keyboard to the text
//	v.Shortcut(event, w)  // for the keys that nothing else took: true if it was one
//
// It reads and watches from Open until ctx ends; there is nothing to close.
package yamlview

import (
	"context"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/editor"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	core "github.com/Vilsol/klados/internal/ui/yamlview"
)

// copiedFor is how long the button says that the text was copied.
const copiedFor = 2 * time.Second

// twoLines is the width from which the bar has everything in one.
const twoLines = 760

// Options of a View.
type Options struct {
	// ID is unique in the window, and the start of the IDs in it.
	ID string
	// Kind of the object, "Pod": for messages, screen readers and its schema.
	Kind string
	// The next three are for editing, without which the object is only read.
	// Window, Locked and Late are those of core.Options. Discard asks the user
	// whether to give up what they typed, and runs then if so.
	Window  context.Context
	Locked  func() string
	Late    func(error)
	Discard func(w *gui.Window, then func())
	// Export saves the text in a file.
	Export func(w *gui.Window, text string)
	// Open opens a link of what the schema says.
	Open func(w *gui.Window, url string)
	// Say tells the user why the text was not formatted.
	Say func(string)
	// Redraw draws the windows that may show it, nil for the one it was opened in
	// alone.
	Redraw func()
}

// View is the widget. It belongs to the UI goroutine.
type View struct {
	Model *core.View
	// Width is the room there will be, 0 for enough: the bar takes two lines
	// where one is too short.
	Width float32
	opt   Options

	text  *editor.Editor // nil until the object was read
	focus bool           // it is to have the keyboard once it is there
	copy  copied

	changes changes // shown in place of the text
}

// Open shows the object in w, until ctx ends. The backend's functions run on
// w's goroutine, as those of a backend.Post over w.QueueCommand do.
func Open(ctx context.Context, w *gui.Window, b backend.Backend, ref realtime.ObjectRef, opt Options) *View {
	if opt.Redraw == nil {
		opt.Redraw = w.InvalidateLayout
	}
	v := &View{opt: opt, copy: copied{ctx: ctx}}
	v.Model = core.Open(ctx, b, ref, core.Options{Changed: func() { v.changed(w) }, Recheck: func() { v.text.Recheck(w) }, Kind: opt.Kind, Locked: opt.Locked, Window: opt.Window, Late: opt.Late})
	return v
}

func (v *View) id(part string) string { return v.opt.ID + ":" + part }

func (v *View) name() string { return v.opt.Kind + " " + v.Model.Ref().Name }

func (v *View) changed(w *gui.Window) {
	switch {
	case v.text != nil:
		v.text.Changed(w)
	case v.Model.Session != nil:
		v.text = editor.New(v.Model.Session, editor.Options{ID: v.id("text"), Label: "YAML of " + v.name(), OnEdit: v.opt.Redraw, Help: v.Model.Help(), Open: v.opt.Open, Say: v.opt.Say})
		if v.focus {
			w.QueueCommand(v.text.Focus)
		}
	}
	if on := v.Model.Editing(); v.text != nil && v.text.Editable() != on {
		v.text.SetEditable(w, on)
	}
	v.compare(w, v.changes.of)
	v.opt.Redraw()
}

// HasText says whether there is something to give the keyboard to.
func (v *View) HasText() bool { return v.text != nil }

// Anew makes the widget from the start. What was typed stays.
func (v *View) Anew(w *gui.Window) {
	v.Model.Anew()
	v.text, v.changes, v.copy = nil, changes{}, copied{ctx: v.copy.ctx}
	v.changed(w)
}

// Focus gives the text the keyboard, now or as soon as it is there.
func (v *View) Focus(w *gui.Window) {
	if v.focus = true; v.text != nil {
		w.SetFocus(v.FocusID())
	}
}

// FocusID is what has the keyboard then: the text, or the changes in it.
func (v *View) FocusID() string {
	if v.changes.of != noChanges {
		return v.id("changes")
	}
	return v.id("text")
}

// Edited is the text while it can be changed and is on the screen, else nil.
func (v *View) Edited() *editor.Editor {
	if v.text == nil || !v.text.Editable() || v.changes.of != noChanges {
		return nil
	}
	return v.text
}

// Types reports whether keys without Ctrl go into the text.
func (v *View) Types(w *gui.Window) bool {
	return v.text != nil && v.text.Editable() && w.IsFocus(v.id("text"))
}

// Shortcut handles the keys that work wherever the focus is on the screen: F5
// and Ctrl+R read the object again, Ctrl+E begins to edit it and ends that,
// Ctrl+S saves, and those of the text (editor.Editor).
func (v *View) Shortcut(ev *gui.Event, w *gui.Window) bool {
	if ev.Type != gui.EventKeyDown {
		return false
	}
	switch ctrl := ev.Modifiers == gui.ModCtrl; {
	case ev.KeyCode == gui.KeyF5, ctrl && ev.KeyCode == gui.KeyR:
		v.Model.Refresh()
	case ctrl && ev.KeyCode == gui.KeyE:
		v.Edit(w)
	case ctrl && ev.KeyCode == gui.KeyS:
		v.Model.Save()
	case v.changes.of != noChanges:
		return v.changes.text.Shortcut(ev, w)
	default:
		return v.text != nil && v.text.Shortcut(ev, w)
	}
	return true
}

// Escape goes back to the text while it is edited, and is true if it did.
func (v *View) Escape(w *gui.Window) bool {
	if !v.Model.Editing() {
		return false
	}
	v.compare(w, noChanges)
	v.Focus(w)
	return true
}

// Edit begins an edit, or ends it, after asking if something would be lost.
func (v *View) Edit(w *gui.Window) {
	switch {
	case !v.Model.Editing():
		v.Model.Edit()
		v.Focus(w)
	case v.Model.Unsaved():
		v.opt.Discard(w, v.Model.Cancel)
	default:
		v.Model.Cancel()
	}
}

// View is the widget, as large as there is room.
func (v *View) View(w *gui.Window) gui.View {
	c := look.Current()
	var content []gui.View
	switch v.Model.Body() {
	case core.Loading:
		content = append(content, message(v.opt.ID, c, "", "Reading "+v.Model.Ref().Name+" from the cluster…"))
	case core.Failed:
		p := v.Model.Problem()
		content = append(content, message(v.opt.ID, c, p.Title, p.Text, look.Button{ID: v.id("retry"), Label: "Try again", Do: func(*gui.Window) { v.Model.Refresh() }}.View(c)))
	case core.Text:
		content = append(content, v.toolbar(c))
		if n := v.Model.Notice(); v.Model.Editing() && n.Tone != core.Quiet {
			content = append(content, look.Rule(c), v.banner(c, n))
		}
		content = append(content, look.Rule(c))
		if v.changes.of != noChanges {
			content = append(content, v.changesBar(c), look.Rule(c), v.changes.text.View(w))
		} else {
			content = append(content, v.text.View(w))
		}
	}
	return page(v.opt.ID, content...)
}

func page(id string, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFill, Color: look.Current().Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing,
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true, Content: content,
	})
}

// message stands in for a text that is not there. It can have the keyboard.
func message(id string, c *look.Colors, title, text string, do ...gui.View) gui.View {
	var content []gui.View
	if title != "" {
		content = append(content, look.Text(title, c.Fg, 16))
	}
	content = append(content, gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, MaxWidth: 560, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Text(gui.TextCfg{Text: text, TextStyle: centered(c.Muted), Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
	}))
	return gui.Column(gui.ContainerCfg{
		ID: id + ":message", Focusable: true, FocusSkip: true, Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PadAll(24), Spacing: gui.SpacingPx(10),
		SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: strings.TrimPrefix(title+". "+text, ". ")}, Content: append(content, do...),
	})
}

// narrow says whether a bar takes two lines.
func (v *View) narrow() bool { return v.Width > 0 && v.Width < twoLines }

func toneColor(c *look.Colors, t core.Tone) gui.Color {
	return [...]gui.Color{core.Quiet: c.Muted, core.Info: c.Info, core.Warn: c.Warn, core.Bad: c.Bad}[t]
}

func (v *View) toolbar(c *look.Colors) gui.View {
	n, editing := v.Model.Notice(), v.Model.Editing()
	var first []gui.View
	if editing {
		save := look.Button{ID: v.id("save"), Label: "Save", On: v.Model.Session.Doc.Dirty() && !v.Model.Newer(), Disabled: v.Model.Blocked() != "", MinWidth: 62, Do: func(*gui.Window) { v.Model.Save() }}
		if v.Model.Saving() {
			save.Label, save.Disabled = "Saving…", true
		}
		first = append(first, save.View(c),
			look.Button{ID: v.id("cancel"), Label: "Cancel", Says: "Stop editing", Do: v.Edit}.View(c),
			look.Button{ID: v.id("mine"), Label: "Your changes", Do: v.toggle(mine)}.View(c),
		)
		if n.Tone != core.Quiet {
			n = core.Notice{} // the banner has it
		}
	} else {
		// As wide with either label.
		refresh := look.Button{ID: v.id("refresh"), Label: "Refresh", On: n.Tone == core.Info, MinWidth: 76, Do: func(*gui.Window) { v.Model.Refresh() }}
		if v.Model.Reading() {
			refresh.Label, refresh.On, refresh.Disabled = "Reading…", false, true
		}
		edit := look.Button{ID: v.id("edit"), Label: "Edit", MinWidth: 48, Do: v.Edit}
		if why := v.Model.Locked(); why != "" {
			edit.Disabled, edit.Says = true, "Edit: "+why
			if n.Tone == core.Quiet {
				n.Text += ". Read-only: " + why
			}
		}
		first = append(first, edit.View(c), refresh.View(c))
	}
	var toggles []gui.View
	if !editing {
		toggles = append(toggles, toggle(c, v.id("managed"), "Hide managedFields", !v.Model.ManagedFields(), func(_ *gui.Window, hide bool) { v.Model.SetManagedFields(!hide) }))
	}
	toggles = append(toggles,
		toggle(c, v.id("guides"), "Indent guides", v.text.Guides(), v.text.SetGuides),
		toggle(c, v.id("wrap"), "Word wrap", v.text.Wrap(), v.text.SetWrap),
	)
	says := line(v.id("notice"), n.Text, toneColor(c, n.Tone))
	if v.narrow() && editing {
		toggles = append(toggles, says) // there is more room beside those
		says = look.Gap()
	}
	first = append(first, says)
	last := []gui.View{v.copy.button(c, v.id("copy"), func(w *gui.Window) { v.copy.take(w, v.text.S.Doc.Text().String()) })}
	if v.opt.Export != nil {
		last = append(last, look.Button{ID: v.id("export"), Label: "Export", Says: "Save the YAML in a file", Do: func(w *gui.Window) { v.opt.Export(w, v.text.S.Doc.Text().String()) }}.View(c))
	}
	if !v.narrow() {
		return look.Strip(v.id("bar"), c, append(append(first, toggles...), last...)...)
	}
	return twoStrips(v.opt.ID, c, append(first, last...), toggles)
}

func twoStrips(id string, c *look.Colors, first, second []gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder,
		Content: []gui.View{look.Strip(id+":bar", c, first...), look.Strip(id+":bar-2", c, second...)},
	})
}

// line is what there is to say, on one line of a bar.
func line(id, text string, ink gui.Color) gui.View {
	return gui.Row(gui.ContainerCfg{
		ID: id, Sizing: gui.FillFit, Padding: gui.NewPadding(0, 4, 0, 4), SizeBorder: gui.NoBorder, Clip: true,
		A11YRole: gui.AccessRoleStaticText, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text},
		Content: []gui.View{look.Small(text, ink)},
	})
}

func toggle(c *look.Colors, id, label string, on bool, set func(w *gui.Window, on bool)) gui.View {
	style := gui.CurrentTheme().TextStyleBody
	style.Size, style.Color = look.Size(12), c.Muted
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FitFit, Padding: gui.NewPadding(0, 8, 0, 0), SizeBorder: gui.NoBorder,
		Content: []gui.View{gui.Checkbox(gui.CheckboxCfg{
			ID: id, Label: label, Selected: on, TextStyleLabel: style, Size: gui.SomeF(14), Radius: gui.RadiusPx(3),
			OnClick: func(ctx gui.EventCtx) {
				set(ctx.Window, !on)
				ctx.Consume()
			},
		})},
	})
}

// copied is a button that copies, and says so for a moment. ctx is that of what
// it is in.
type copied struct {
	ctx context.Context
	// n counts what was copied, so that only the last one's end is one.
	n  int
	is bool
}

func (b *copied) button(c *look.Colors, id string, do func(*gui.Window)) gui.View {
	label := "Copy"
	if b.is {
		label = "Copied"
	}
	return look.Button{ID: id, Label: label, MinWidth: 62, Do: do}.View(c)
}

func (b *copied) take(w *gui.Window, text string) {
	w.SetClipboard(text)
	b.n++
	b.is = true
	mine := b.n
	w.InvalidateLayout()
	time.AfterFunc(copiedFor, func() {
		w.QueueCommand(func(w *gui.Window) {
			if b.n == mine && b.ctx.Err() == nil {
				b.is = false
				w.InvalidateLayout()
			}
		})
	})
}

func centered(c gui.Color) gui.TextStyle {
	s := gui.CurrentTheme().TextStyleBody
	s.Color, s.Size, s.Align = c, look.Size(14), gui.TextAlignCenter
	return s
}
