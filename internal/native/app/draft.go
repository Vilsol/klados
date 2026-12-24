package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/desktop/portal"
	"github.com/Vilsol/klados/internal/native/look"
	text "github.com/Vilsol/klados/internal/native/widgets/editor"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

const (
	draftID     = "draft:"
	draftText   = draftID + "text"
	draftItems  = draftID + "items"
	draftRow    = 24
	draftWidth  = 960
	draftHeight = 720
	// mostOfAFile is the largest manifest that is opened.
	mostOfAFile = 16 << 20
)

// draft is the dialog in which a manifest is applied, or an object created. It
// is about the cluster that it was opened for, whatever becomes of that.
type draft struct {
	a       *App
	m       *manifest.Draft
	id      cluster.ContextID
	cluster string
	end     context.CancelFunc

	text  *text.Editor
	stage manifest.Stage
	// at is the item whose changes are shown, and diff shows those of, nil for none.
	at   int
	of   *yamledit.Line
	diff *text.Editor
	// seen is what had the keyboard in its parts (kept).
	seen [2]string
	// forms are those that plugins have for the kind, and maker is the one that
	// was chosen.
	forms []createForm
	maker *maker
	// aside: the toolkit shows files in its place.
	aside bool
	// leaves is what the user left it for, while they are asked whether to lose
	// what they wrote.
	leaves func()
	// loses is what comes instead, when only the text goes and not the dialog.
	loses func(*gui.Window)
}

// namespaceNow is that of an object that says none.
func (a *App) namespaceNow() string {
	if selected := a.sh.Snapshot().Selected; len(selected) == 1 {
		return selected[0]
	}
	return "default"
}

// kindsKnown: it was found out what the cluster on screen serves.
func (a *App) kindsKnown() bool { return a.sh.Snapshot().KindsKnown }

func (a *App) openApply(w *gui.Window) { a.openDraft(w, false, backend.Kind{}) }

// openCreate asks for the kind of the new object, that of the list first.
func (a *App) openCreate(w *gui.Window) {
	var kinds []shell.Command
	here := a.sh.Place().GVR
	for _, k := range a.sh.Snapshot().Kinds {
		choice := shell.Command{Title: k.Kind, Detail: apiOf(k.GVR), Kind: "Kind", Do: func() { a.openDraft(w, true, k) }}
		if k.GVR == here {
			kinds = slices.Insert(kinds, 0, choice)
		} else {
			kinds = append(kinds, choice)
		}
	}
	p := a.sh.OpenChoice(kinds)
	p.Says = "Create an object of the kind"
	a.openOverlay(w, overlay{kind: overPalette, palette: p})
}

// createHere creates an object of the kind of the list.
func (a *App) createHere(w *gui.Window) {
	gvr := a.sh.Place().GVR
	for _, k := range a.sh.Snapshot().Kinds {
		if k.GVR == gvr {
			a.openDraft(w, true, k)
			return
		}
	}
}

func (a *App) openDraft(w *gui.Window, create bool, kind backend.Kind) {
	snap := a.sh.Snapshot()
	id := snap.Active
	kc, _ := snap.Context(id)
	ctx, end := context.WithCancel(a.ctx)
	f := &draft{a: a, id: id, cluster: kc.DisplayName, end: end}
	if create {
		f.forms = a.createForms(kind.GVR)
	}
	f.m = manifest.Open(ctx, manifest.Options{
		Backend: a.b, Post: func(fn func()) { w.QueueCommand(func(*gui.Window) { fn() }) }, Window: a.ctx, Context: id,
		Namespace: a.namespaceNow(), Create: create, Kind: kind, Locked: func() string { return a.lockedFor(id) },
		Changed: func() { f.changed(w) }, Recheck: func() {
			if f.text != nil {
				f.text.Recheck(w)
			}
		},
		Made: func(items []*manifest.Item) { f.made(w, items) },
	})
	f.text = text.New(f.m.Session, text.Options{ID: draftText, Label: f.title(), Help: f.m.Help(), OnEdit: w.InvalidateLayout, Open: a.openLink, Say: func(what string) {
		f.m.Trouble = what
		w.InvalidateLayout()
	}})
	f.text.SetEditable(w, true)
	a.draft = f
	f.show(w, draftText)
}

func (a *App) lockedFor(id cluster.ContextID) string {
	if a.sh.Place().Context != id {
		return "the cluster went away"
	}
	return a.sh.ReadOnly()
}

func (f *draft) title() string {
	if f.m.Create() {
		return "New " + f.m.Kind().Kind + " in " + f.cluster
	}
	return "Apply a manifest to " + f.cluster
}

func (f *draft) size(w *gui.Window) (width, height float32) {
	ww, wh := w.WindowSize()
	return min(draftWidth, float32(ww)-24), min(draftHeight, float32(wh)-24)
}

func (f *draft) show(w *gui.Window, focus string) {
	c := look.Current()
	width, _ := f.size(w)
	w.Dialog(gui.DialogCfg{
		DialogType: gui.DialogCustom, A11YCfg: gui.A11YCfg{A11YLabel: f.title()}, FocusID: focus, CustomView: f.view, EscapeDisabled: true,
		Width: width, Padding: gui.PaddingNone, Color: c.Surface, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(8),
	})
	w.InvalidateLayout()
}

// close ends it, with all that was written. What is on its way is the last that
// was sent.
func (f *draft) close(w *gui.Window) {
	f.unmake()
	f.m.Stop()
	f.end()
	f.a.draft = nil
	w.DialogDismiss()
	w.InvalidateLayout()
}

// leaveDraft closes the dialog, and does then what the user left it for, after a
// question if something would be lost.
func (a *App) leaveDraft(w *gui.Window, then func()) {
	f := a.draft
	switch {
	case f.aside:
	case f.leaves != nil: // Escape, once more
		f.stay(w)
	case f.written(), f.maker != nil && f.maker.p.Typed():
		f.leaves = then
		w.SetFocus(draftID + "keep")
		w.InvalidateLayout()
	default:
		f.close(w)
		then()
	}
}

func (f *draft) leave(w *gui.Window) {
	if then := f.loses; then != nil {
		f.leaves, f.loses = nil, nil
		then(w)
		return
	}
	then := f.leaves
	f.close(w)
	then()
}

func (f *draft) stay(w *gui.Window) {
	f.leaves, f.loses = nil, nil
	f.focus(w)
	w.InvalidateLayout()
}

// escape stops what is being sent, or closes the dialog.
func (f *draft) escape(w *gui.Window) {
	if f.leaves == nil && f.m.Stage == manifest.Sending {
		f.m.Stop()
		return
	}
	f.a.leaveDraft(w, func() {})
}

func (f *draft) changed(w *gui.Window) {
	if f.text == nil || f.a.draft != f {
		return
	}
	if f.leaves != nil && !f.written() && f.maker == nil { // nothing would be lost any more
		f.leave(w)
		return
	}
	f.text.Changed(w)
	if f.led() {
		f.maker.write() // the template of the kind came after it
	}
	if f.m.Stage != f.stage {
		if f.stage = f.m.Stage; f.stage != manifest.Sending {
			f.at = 0
			if asked := f.m.Asked(); f.stage == manifest.Asking && len(asked) > 0 {
				f.at = slices.Index(f.m.Items, asked[0])
				reveal(w, draftID+"rows", f.at)
			}
		}
		f.text.SetEditable(w, f.stage == manifest.Writing && !f.led())
		if f.leaves == nil {
			f.focus(w)
		}
	}
	w.InvalidateLayout()
}

// focus gives the keyboard to what there is to do now.
func (f *draft) focus(w *gui.Window) {
	w.SetFocus(map[manifest.Stage]string{
		manifest.Writing: draftText, manifest.Trying: draftID + "back", manifest.Asking: draftItems, manifest.Sending: draftID + "stop", manifest.Done: draftItems,
	}[f.m.Stage])
}

// made opens the object that was created.
func (f *draft) made(w *gui.Window, items []*manifest.Item) {
	if !f.m.Create() || len(items) != 1 || f.leaves != nil {
		return
	}
	i := items[0]
	f.close(w)
	f.a.sh.OpenObject(shell.ObjectID{GVR: i.GVR, Namespace: i.Namespace, Name: i.Name})
	f.a.sh.Say("Created " + i.Title())
}

// submit is what Ctrl+Enter does, nil for nothing. It never sends anything.
func (f *draft) submit() func(*gui.Window) {
	if f.leaves != nil || f.m.Stage != manifest.Writing || f.unready() != "" {
		return nil
	}
	return f.check
}

func (f *draft) unready() string {
	if f.led() {
		return f.maker.trouble()
	}
	return f.m.Unready()
}

// check asks the cluster about the text, or about what the form comes to once
// that is in order.
func (f *draft) check(w *gui.Window) {
	if !f.led() {
		f.m.Check()
		return
	}
	m := f.maker
	m.p.Ready(w, func() {
		if f.a.draft == f && f.maker == m && m.leads && m.trouble() == "" {
			m.write()
			f.m.Check()
		}
	})
}

// put replaces the text, which Ctrl+Z brings back.
func (f *draft) put(w *gui.Window, all string) {
	f.m.Put(all)
	f.replaced(w)
}

func (f *draft) replaced(w *gui.Window) {
	f.text.Changed(w)
	f.text.Recheck(w)
	f.text.Focus(w)
}

func (f *draft) paste(w *gui.Window) {
	if all := w.GetClipboard(); strings.TrimSpace(all) != "" {
		f.m.Session.Doc.SelectAll()
		f.m.Session.Doc.Paste(strings.ReplaceAll(all, "\r\n", "\n"))
		f.replaced(w)
	}
}

// open has the user choose a file, with the portal of the desktop, or where there
// is none as the toolkit does it, in a dialog of its own.
func (f *draft) open(w *gui.Window) {
	take := func(path string) {
		if path == "" {
			return
		}
		go func() {
			data, err := readFile(path, mostOfAFile)
			if err == nil && len(data) > mostOfAFile {
				err = errors.New("it is too large for a manifest")
			}
			w.QueueCommand(func(w *gui.Window) {
				switch {
				case f.a.draft != f || f.m.Stage != manifest.Writing:
				case err != nil:
					f.m.Trouble = "The file was not read: " + err.Error()
					w.InvalidateLayout()
				default:
					f.put(w, string(data))
				}
			})
		}()
	}
	go func() {
		path, err := portal.OpenFile(f.a.ctx, "Open a manifest", portal.Filter{Name: "Manifests", Patterns: []string{"*.yaml", "*.yml", "*.json"}})
		w.QueueCommand(func(w *gui.Window) {
			switch {
			case f.a.draft != f:
			case errors.Is(err, portal.ErrUnavailable):
				f.aside = true
				w.DialogDismiss()
				w.NativeOpenDialog(gui.NativeOpenDialogCfg{Title: "Open a manifest", Filters: []gui.NativeFileFilter{{Name: "Manifests", Extensions: []string{"yaml", "yml", "json"}}}, OnDone: func(r gui.NativeDialogResult, w *gui.Window) {
					f.aside = false
					f.show(w, draftText)
					if r.Status == gui.DialogOK && len(r.Paths) > 0 {
						take(r.Paths[0].Path)
					}
				}})
			case err != nil:
				f.m.Trouble = "No file was chosen: " + err.Error()
				w.InvalidateLayout()
			default:
				take(path)
			}
		})
	}()
}

func (f *draft) view(w *gui.Window) gui.View {
	c := look.Current()
	if f.a.draft != f {
		return box(gui.FitFit, c.Surface)
	}
	width, height := f.size(w)
	var content []gui.View
	switch {
	case f.leaves != nil:
		content, height = f.question(c), 0
	case f.m.Stage == manifest.Writing:
		content = f.writing(w, c, width)
	default:
		content = f.items(w, c, width, height)
	}
	cfg := gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PadAll(14), Spacing: gui.SpacingPx(10), SizeBorder: gui.NoBorder, Content: content}
	if height > 0 {
		cfg.Sizing, cfg.Height = gui.FillFixed, height-2
	}
	return gui.Column(cfg)
}

func (f *draft) strip(content ...gui.View) gui.View {
	return gui.Wrap(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: content})
}

// buttons are the row at the bottom, with why the last one is off.
func (f *draft) buttons(c *look.Colors, why string, buttons ...look.Button) gui.View {
	content := []gui.View{gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(why, c.Muted, 12)}})}
	for _, b := range buttons {
		content = append(content, b.View(c))
	}
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: content})
}

func (f *draft) framed(c *look.Colors, view gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{Sizing: gui.FillFill, Padding: gui.PaddingNone, ColorBorder: c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(0), Clip: true, Content: []gui.View{view}})
}

func (f *draft) writing(w *gui.Window, c *look.Colors, width float32) []gui.View {
	m := f.m
	content := []gui.View{wrappedStrong(f.title(), c.Fg, 15)}
	about := "Objects without a namespace go to " + f.a.namespaceNow() + "."
	var tools []gui.View
	if m.Create() {
		about = ""
		for i, t := range m.Templates {
			if len(m.Templates) > 1 || len(f.forms) > 0 {
				tools = append(tools, look.Button{ID: draftID + "template-" + strconv.Itoa(i), Label: t.Name, Says: "Template " + t.Name, On: i == m.Template && f.maker == nil, Do: func(w *gui.Window) {
					f.unmake()
					f.text.SetEditable(w, true)
					m.Use(i)
					f.replaced(w)
				}}.View(c))
			}
			if i == m.Template {
				about = t.Description
			}
		}
		about, tools = f.formTools(about, tools)
	} else {
		tools = append(tools, look.Button{ID: draftID + "open", Label: "Open a file…", Do: f.open}.View(c), look.Button{ID: draftID + "paste", Label: "Paste", Says: "Paste in place of the text", Do: f.paste}.View(c))
	}
	if about != "" {
		tools = append(tools, look.Small(look.Cut(w, about, 12, false, width-40), c.Muted))
	}
	if len(tools) > 0 {
		content = append(content, f.strip(tools...))
	}
	if f.led() {
		content = append(content, f.beside(w, c, width))
	} else {
		content = append(content, f.framed(c, f.text.View(w)))
	}
	if m.Trouble != "" {
		content = append(content, note(draftID+"trouble", m.Trouble, list.Bad, c))
	}
	why := ""
	if locked := m.Locked(); locked != "" {
		why = "It can be checked, but not sent: " + locked + "."
	}
	return append(content, f.buttons(c, why,
		look.Button{ID: draftID + "cancel", Label: "Cancel", Do: f.escape},
		look.Button{ID: draftID + "check", Label: "Check", Says: "Check, and see what would change", On: true, Off: f.unready(), Do: f.check},
	))
}

func (f *draft) verb() (verb, done string) {
	if f.m.Create() {
		return "Create", "Created"
	}
	return "Apply", "Applied"
}

func objects(n int) string {
	if n == 1 {
		return "1 object"
	}
	return fmt.Sprint(n, " objects")
}

// items are the objects with what would become of them, or did.
func (f *draft) items(w *gui.Window, c *look.Colors, width, height float32) []gui.View {
	m := f.m
	verb, done := f.verb()
	n := len(m.Sendable())
	var title string
	var buttons []look.Button
	why := ""
	back := look.Button{ID: draftID + "back", Label: "Back to the text", Do: func(*gui.Window) { m.Back() }}
	switch m.Stage {
	case manifest.Trying:
		title = "Asking " + f.cluster + " what would change"
		if len(m.Items) > 0 {
			title += fmt.Sprintf(" (%d of %d)", m.Tried(), len(m.Items))
		}
		buttons = []look.Button{back}
	case manifest.Asking:
		title = verb + " " + objects(n) + " " + map[bool]string{true: "in", false: "to"}[m.Create()] + " " + f.cluster + "?"
		label := verb
		if n > 0 {
			label += " " + objects(n)
		}
		untried := m.Untried()
		if untried > 0 {
			label += ", " + map[bool]string{true: "untried", false: fmt.Sprint(untried, " untried")}[untried == n]
		}
		do := look.Button{ID: draftID + "send", Label: label, On: true, Off: m.Locked(), Do: func(*gui.Window) { m.Send() }}
		switch waits := m.Waits(); {
		case n == 0 && len(m.Asked()) > 0:
			title, do.Off = takeOver, "say first what becomes of the fields that others manage"
		case n == 0:
			title, do.Off = "None of it can be sent to "+f.cluster, "there is nothing that can be sent"
		case waits > 0:
			do.Off = "the cluster is still asked about " + objects(waits)
		}
		if locked := m.Locked(); locked != "" {
			why = "Nothing can be sent: " + locked + "."
		}
		buttons = []look.Button{{ID: draftID + "cancel", Label: "Cancel", Do: f.escape}, back, do}
	case manifest.Sending:
		title = verb + " " + objects(len(m.Items)) + ": on the way"
		buttons = []look.Button{{ID: draftID + "stop", Label: "Stop", Says: "Stop: send no more of them", Do: f.escape}}
	case manifest.Done:
		title = done + " in " + f.cluster
		if !m.Complete() {
			title = "Not all of it was done in " + f.cluster
			buttons = append(buttons, back)
		}
		buttons = append(buttons, look.Button{ID: draftID + "close", Label: "Close", Do: f.escape})
	}
	content := []gui.View{gui.Row(gui.ContainerCfg{
		ID: draftID + "title", Sizing: gui.FillFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
		A11YCfg: gui.A11YCfg{A11YLabel: title}, Content: []gui.View{wrappedStrong(title, c.Fg, 15)},
	}), wrapped(m.Summary(), c.Muted, 12)}
	if m.Stage == manifest.Asking {
		content = append(content, f.others(c)...)
	}
	if n := m.Untried(); n > 0 && m.Stage == manifest.Asking {
		content = append(content, live(draftID+"untried", untriedNote(n), c.Tones[list.Warn].Text))
	}
	if len(m.Items) > 0 {
		f.at = min(f.at, len(m.Items)-1)
		shown := min(len(m.Items), max(int(height*0.35/look.Room(draftRow)), 2))
		content = append(content, f.list(w, c, width, float32(shown)*look.Room(draftRow)))
		content = append(content, f.framed(c, f.what(w, c, m.Items[f.at], width-30, height*0.25)))
	} else {
		content = append(content, look.Gap())
	}
	return append(content, f.buttons(c, why, buttons...))
}

func untriedNote(n int) string {
	if n == 1 {
		return "1 object was not tried, so nobody checked what it changes. It would be sent as it is shown."
	}
	return fmt.Sprint(n, " objects were not tried, so nobody checked what they change. They would be sent as they are shown.")
}

// sign tells the states apart without their colours.
func sign(i *manifest.Item) (string, list.Tone) {
	switch i.State {
	case manifest.Ready:
		switch {
		case i.LeftOut():
			return "!", list.Warn
		case i.Trial.Untried != "":
			return "?", list.Info
		case !i.Trial.Exists:
			return "+", list.OK
		case i.Trial.Lines == nil:
			return "=", list.Neutral
		}
		return "~", list.Info
	case manifest.Created:
		return "+", list.OK
	case manifest.Changed:
		return "~", list.OK
	case manifest.Same:
		return "=", list.Neutral
	case manifest.Barred, manifest.Failed:
		return "×", list.Bad
	case manifest.Unsure, manifest.Unsent:
		return "!", list.Warn
	}
	return "…", list.Neutral
}

func (f *draft) list(w *gui.Window, c *look.Colors, width, height float32) gui.View {
	items := f.m.Items
	focused := w.IsFocus(draftItems)
	view := rows(draftID+"rows", len(items), look.Room(draftRow), gui.VirtualListCfg{
		Sizing: gui.FillFixed, Height: height, Color: c.Bg, A11YCfg: gui.A11YCfg{A11YLabel: "Objects"}, ItemKey: strconv.Itoa,
		ItemView: func(n int, _ float32) gui.View {
			item := items[n]
			mark, tone := sign(item)
			bg, state := c.Bg, gui.AccessStateNone
			if n == f.at {
				bg, state = c.SelectedIdle, gui.AccessStateSelected
				if focused {
					bg = c.Selected
				}
			}
			ink := c.Tones[tone].Text
			title := look.CutMiddle(w, item.Title(), 13, false, width*0.45)
			return gui.Row(gui.ContainerCfg{
				ID: draftID + "item-" + strconv.Itoa(n), Sizing: gui.FillFixed, Height: look.Room(draftRow), Color: bg, Padding: gui.NewPadding(0, 10, 0, 10), Spacing: gui.SpacingPx(8), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
				VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: item.Title(), A11YDescription: item.Says()},
				Content: []gui.View{
					gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: 12, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{look.Strong(mark, ink, 13)}}),
					look.Text(title, c.Fg, 13), look.Small(look.Cut(w, item.Says(), 12, false, max(width-look.Width(w, title)-90, 60)), ink),
				},
				OnClick: func(ctx gui.EventCtx) {
					f.at = n
					ctx.Window.SetFocus(draftItems)
					ctx.Window.InvalidateLayout()
					ctx.Consume()
				},
			})
		},
	})
	border := c.Border
	if focused {
		border = c.Accent
	}
	return gui.Column(gui.ContainerCfg{
		ID: draftItems, Focusable: true, Sizing: gui.FillFixed, Height: height + 2, Padding: gui.PaddingNone, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(0), Clip: true,
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Objects", A11YDescription: f.m.Summary()}, A11YActive: draftID + "item-" + strconv.Itoa(f.at), Content: []gui.View{view},
		OnKeyDown: func(ctx gui.EventCtx) {
			by, ok := map[gui.KeyCode]int{gui.KeyUp: -1, gui.KeyDown: 1, gui.KeyPageUp: -8, gui.KeyPageDown: 8, gui.KeyHome: -len(items), gui.KeyEnd: len(items)}[ctx.Event.KeyCode]
			if ok && ctx.Event.Modifiers == 0 {
				f.at = min(max(f.at+by, 0), len(items)-1)
				reveal(ctx.Window, draftID+"rows", f.at)
				ctx.Consume()
			}
		},
	})
}

// what is the change of one object, or what there is to say in its place, below
// what others manage of it.
func (f *draft) what(w *gui.Window, c *look.Colors, i *manifest.Item, width, height float32) gui.View {
	var content []gui.View
	if f.m.Stage == manifest.Asking && slices.Contains(f.m.Asked(), i) {
		content = f.asks(w, c, i, width, height)
	}
	untried := i.Trial.Untried != ""
	switch {
	case i.LeftOut() && content != nil: // which says it
	case len(i.Trial.Lines) == 0, i.Err != nil, i.State == manifest.Waiting, i.LeftOut():
		content = append(content, gui.Column(gui.ContainerCfg{ID: draftID + "says", Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PadAll(14), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Content: []gui.View{
			live(draftID+"why", i.Title()+" "+i.Says(), c.Muted),
		}}))
	default:
		if untried {
			content = append(content, note(draftID+"why", i.Title()+" "+i.Says(), list.Info, c))
		}
		if lines := &i.Trial.Lines[0]; f.of != lines {
			label := "Changes of "
			if untried {
				label = "What would be sent of "
			}
			f.of, f.diff = lines, text.NewDiff(i.Trial.Lines, text.Options{ID: draftID + "diff", Label: label + i.Title()})
		}
		content = append(content, f.kept(1, gui.FillFill, look.Room(100), f.diff.View(w)))
	}
	return gui.Column(gui.ContainerCfg{ID: draftID + "what-" + strconv.Itoa(i.Line), Scrollable: true, ScrollMode: gui.ScrollVerticalOnly, Sizing: gui.FillFill, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Content: content})
}

// question asks whether to give up what was written.
func (f *draft) question(c *look.Colors) []gui.View {
	title, text, lose := "Discard what you wrote?", "It was not sent to "+f.cluster+".", "Discard"
	if slices.ContainsFunc(f.m.Items, (*manifest.Item).Sent) {
		text = "Not all of it was sent to " + f.cluster + "."
	}
	if f.m.Stage == manifest.Sending {
		title, text, lose = "Leave now?", "Objects are on their way to "+f.cluster+". What was sent may take effect, and the rest is not sent.", "Leave"
	}
	return []gui.View{
		wrappedStrong(title, c.Fg, 15), wrapped(text, c.Muted, 13),
		f.buttons(c, "", look.Button{ID: draftID + "keep", Label: "Go on", Do: f.stay}, look.Button{ID: draftID + "lose", Label: lose, Danger: true, Do: f.leave}),
	}
}
