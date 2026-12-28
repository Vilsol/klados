package tmpl

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

const (
	// maxChange is the room of a value in a preview.
	maxChange = 300
)

// ask puts the question of klados on the screen, or takes an answered one away.
// While the window has another dialog it waits; the one that the panel is in
// makes room for it, and comes back.
func (p *Panel) ask() {
	settled := func() bool { return p.actions.Asking() == p.asking && (p.asking != nil || !p.aside) }
	if p.w == nil || settled() {
		return
	}
	p.w.QueueCommand(func(w *gui.Window) {
		if settled() {
			return
		}
		q := p.actions.Asking()
		if p.asking != nil {
			p.asking = nil
			w.DialogDismiss()
			w.InvalidateLayout()
		}
		if q == nil {
			if p.aside {
				p.aside = false
				p.opt.Frame.Back(w)
			}
			return
		}
		if p.opt.Frame != nil && !p.aside {
			p.aside = true
			p.opt.Frame.Aside(w)
		}
		if w.DialogIsVisible() {
			return
		}
		p.asking = q
		p.actions.Opened(q)
		p.after(look.ReadTime, func() {
			q.Read = true
			w.InvalidateLayout()
		})
		// What cannot be undone never has the keyboard first.
		focus := p.questionID("yes")
		if q.PluginTexts.TypeToConfirm != "" {
			focus = p.questionID("typed")
		} else if q.Danger {
			focus = p.questionID("no")
		}
		escaped := func(*gui.Window) {
			p.asking = nil // the dialog is gone already
			p.answer(q, false)
		}
		cfg := questionFrame(w)
		cfg.DialogType, cfg.A11YCfg, cfg.FocusID, cfg.CustomView, cfg.OnCancelNo = gui.DialogCustom, gui.A11YCfg{A11YLabel: q.Title()}, focus, p.question, escaped
		w.Dialog(cfg)
	})
}

func questionFrame(w *gui.Window) gui.DialogCfg {
	c := look.Current()
	width, _ := w.WindowSize()
	return gui.DialogCfg{
		Width: min(look.DialogWidth.Px(), float32(width)-look.SpaceXXL.Px()), Padding: look.PadAll(look.DialogPad), Color: c.Surface, ColorBorder: c.Border, SizeBorder: look.DialogBorder.Border(), Radius: look.DialogRadius.Radius(),
	}
}

// Asked is the dialog of a question as part of a page, to be looked at: nobody asks it, so
// its buttons do nothing. The panel is for that alone.
func (p *Panel) Asked(w *gui.Window, q *panelview.Question) gui.View {
	p.w, p.asking, p.now = w, q, p.opt.Now()
	clear(p.used)
	cfg := questionFrame(w)
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: cfg.Width, Padding: cfg.Padding, Color: cfg.Color, ColorBorder: cfg.ColorBorder, SizeBorder: cfg.SizeBorder, Radius: cfg.Radius, Content: []gui.View{gui.ViewFunc(p.question)},
	})
}

func (p *Panel) questionID(part string) string { return p.opt.ID + ":question:" + part }

func (p *Panel) answer(q *panelview.Question, yes bool) {
	if q != p.actions.Asking() {
		return
	}
	p.actions.Answer(q, yes)
	p.ask()
}

// question is the content of the dialog: what klados knows, in its own words
// and first; then, in a box that says so, the words of the plugin.
func (p *Panel) question(w *gui.Window) gui.View {
	q, c := p.asking, look.Current()
	if q == nil {
		return gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit}))
	}
	width, height := w.WindowSize()
	at := Place{Window: w, Colors: c, Width: min(look.DialogWidth.Px(), float32(width)-look.SpaceXXL.Px()) - inset(look.DialogPad, look.DialogBorder), Raised: true, Panel: p}
	edge := c.Accent
	if q.Danger {
		edge = c.Tones[list.Bad].Text
	}
	in := at.In(at.Width - look.Px(4) - 2*look.CalloutPadX.Px())
	facts := []gui.View{in.heading("What klados will do", in.Silent("What klados will do", Ink{Bold: true}, true))}
	names := look.Px(64)
	for _, f := range q.Facts() {
		facts = append(facts, gui.Row(bare(gui.ContainerCfg{Content: []gui.View{
			in.sized(names, in.In(names).Line(f.Name, Ink{Color: c.Muted}, "")), in.sized(in.Width-names, in.In(in.Width-names).Text(f.Text, Ink{})),
		}})))
	}
	middle := []gui.View{at.edged(edge, "What klados will do", facts...)}
	middle = append(middle, at.changes(p, q)...)
	texts := []gui.View{in.heading("The plugin says", in.Silent("The plugin says", Ink{Color: c.Muted}, true))}
	for _, t := range []struct {
		text string
		ink  Ink
	}{{q.PluginTexts.Title, Ink{Size: medium(), Bold: true}}, {q.PluginTexts.Body, Ink{Size: medium()}}} {
		if t.text != "" {
			texts = append(texts, in.Text(unturned(panelview.Head(t.text, maxText)), t.ink))
		}
	}
	if label := or(q.PluginTexts.ConfirmLabel, q.PluginTexts.Label); label != "" {
		texts = append(texts, in.Text("It calls this “"+panelview.Plain(label)+"”.", Ink{Color: c.Muted}))
	}
	if !q.Own() {
		middle = append(middle, at.edged(c.Border, "The plugin says", texts...))
	}
	// What the keyboard is in stays in sight.
	var below []gui.View
	if want := q.PluginTexts.TypeToConfirm; want != "" {
		says := "Type " + panelview.Plain(want) + " to confirm"
		below = append(below, at.column(look.SpaceXS, at.Text(panelview.Head(says, 200), Ink{}), at.typed(p.questionID("typed"), says, q, func() { p.answer(q, true) })))
	}
	if q.Problem != "" {
		below = append(below, at.live(p.questionID("problem"), panelview.Head(q.Problem, 500), c.Tones[list.Bad].Text))
	}
	button := func(id, label string, primary, stop bool, off string, do func()) gui.View {
		press := Press{ID: p.questionID(id), Role: gui.AccessRoleButton, Says: label, Border: c.Border, Hot: c.Hover, Off: off != "" || stop, Tells: off, Keys: look.NoRepeat, Do: func(*gui.Window) { do() }}.Large()
		ink := Ink{Size: look.LargeButtonText.Set()}
		switch {
		case off != "":
			ink.Color, press.Hot = c.Muted, gui.Color{}
		case primary && q.Danger:
			ink.Color, press.Color, press.Border, press.Hot = look.White, look.Danger, look.Danger, look.DangerHot
		case primary:
			ink.Color, press.Color, press.Border, press.Hot = look.White, c.Fill, c.Fill, c.FillHot
		}
		return press.View(at, at.Silent(label, ink, false))
	}
	off := ""
	if !q.Ready() {
		off = "What is asked for has to be typed first"
	}
	below = append(below, gui.Row(bare(gui.ContainerCfg{Spacing: look.SpaceM.Gap(), HAlign: gui.HAlignRight, Content: []gui.View{
		button("no", "Cancel", false, false, "", func() { p.answer(q, false) }), button("yes", q.Verb(), true, !q.Read, off, func() { p.answer(q, true) }),
	}})))
	title := panelview.Head(q.Title(), 300)
	return at.column(look.DialogGap, append([]gui.View{
		at.heading(title, at.Silent(title, Ink{Size: look.TextTitle.Set(), Bold: true}, true)),
		at.group(gui.ContainerCfg{ID: p.questionID("body"), Spacing: look.DialogGap.Gap(), MaxHeight: max(float32(height)-look.Px(140)-look.Px(60)*float32(len(below)), look.Px(90)), Scrollable: true}, middle...),
	}, below...)...)
}

// unturned is a text whose lines all read in the direction they have by
// themselves.
func unturned(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = panelview.Plain(lines[i])
	}
	return strings.Join(lines, "\n")
}

// edged is a box with a thick line before it.
func (at Place) edged(edge gui.Color, says string, content ...gui.View) gui.View {
	return gui.Row(bare(gui.ContainerCfg{
		Color: at.Colors.Bg, Radius: look.CalloutRadius.Radius(), Clip: true, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{
			gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFill, Width: look.Px(4), Color: edge})),
			gui.Column(bare(gui.ContainerCfg{Sizing: gui.FixedFit, Width: at.Width - look.Px(4), Padding: look.Pad(look.CalloutPadY, look.CalloutPadX), Spacing: look.SpaceXS.Gap(), Content: content})),
		},
	}))
}

// live is a text that a screen reader says when it comes or changes.
func (at Place) live(id, text string, color gui.Color) gui.View {
	return at.group(gui.ContainerCfg{ID: id, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: text}}, at.Silent(text, Ink{Color: color}, true))
}

func (at Place) typed(id, says string, q *panelview.Question, enter func()) gui.View {
	c := at.Colors
	return gui.Input(look.Typed(c, false, gui.InputCfg{
		ID: id, Text: q.Typed, Sizing: gui.FillFit, A11YCfg: gui.A11YCfg{A11YLabel: says}, TextStyle: at.style(Ink{Size: look.FieldText.Set(), Mono: true}),
		OnTextChanged: func(text string, ctx gui.EventCtx) {
			q.Typed = text
			ctx.Window.InvalidateLayout()
		},
		OnEnter: func(ctx gui.EventCtx) {
			ctx.Consume()
			if q.Ready() && q.Read && !ctx.Event.KeyRepeat {
				enter()
			}
		},
	}))
}

// changes is the preview: what the cluster says that would change.
func (at Place) changes(p *Panel, q *panelview.Question) []gui.View {
	c := at.Colors
	id := p.questionID("changes")
	again := func(label string) gui.View {
		return at.fit(none, Press{ID: p.questionID("preview"), Role: gui.AccessRoleButton, Says: label, Border: c.Border, Hot: c.Hover, Do: func(*gui.Window) { p.actions.Preview(q) }}.InRow().
			View(at, at.Silent(label, Ink{}, false)))
	}
	first := q.Changes
	switch {
	case q.ActionConfirmation.Preview == "":
		return nil
	case q.Asking:
		return []gui.View{at.live(id, "Asking the cluster what would change…", c.Muted)}
	case first == nil && q.NoPreview != "":
		return []gui.View{at.live(id, "No preview: "+q.NoPreview, c.Muted), again("Ask again")}
	case first == nil:
		return []gui.View{again("Show what would change")}
	}
	out := at.change(id, first)
	for i, v := range first.Then {
		out = append(out, at.change(id+":"+strconv.Itoa(i+1), v)...)
	}
	return out
}

// change is the preview of one action.
func (at Place) change(id string, v *services.ActionPreview) []gui.View {
	c := at.Colors
	says, ink := "The cluster checked this. What changes:", c.Muted
	switch none := len(v.Changes) == 0 && v.Object == ""; {
	case v.Outcome == services.PreviewRefused:
		says, ink = "The cluster would refuse this: "+panelview.Plain(v.Why), c.Tones[list.Bad].Text
	case v.Outcome != services.PreviewChecked && none:
		says = "The cluster did not check this (" + panelview.Plain(v.Why) + "); klados finds nothing that changes."
	case v.Outcome != services.PreviewChecked:
		says = "The cluster did not check this (" + panelview.Plain(v.Why) + "). What klados works out that changes:"
	case none:
		says = "The cluster checked this: it changes nothing."
	case v.Object != "":
		says = "The cluster checked this. The new object:"
	}
	var out []gui.View
	if v.Of != "" { // one of several
		out = append(out, at.Text(panelview.Plain(v.Of), Ink{Bold: true}))
	}
	out = append(out, at.live(id, says, ink))
	if v.Object != "" {
		in := at.In(at.Width - inset(look.SpaceM, look.TableBorder))
		text := v.Object
		if v.Cut {
			text += "\n…"
		}
		out = append(out, gui.Column(gui.ContainerCfg{ID: id + ":object", Sizing: gui.FillFit, MaxHeight: look.Px(240), Scrollable: true, Focusable: true, Color: c.Bg, ColorBorder: c.Border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Padding: look.PadAll(look.SpaceM),
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "The new object"}, Content: []gui.View{in.Text(text, Ink{Mono: true})}}))
	}
	if len(v.Changes) > 0 {
		in := at.In(at.Width - inset(look.SpaceM, look.TableBorder))
		lines := make([]gui.View, 0, 2*len(v.Changes)+1)
		for _, ch := range v.Changes {
			value := func(sign, json string) gui.View {
				if ch.Hidden {
					json = "(hidden)"
				}
				return in.Text(sign+" "+panelview.Head(panelview.Plain(json), maxChange), Ink{Mono: true})
			}
			lines = append(lines, in.Text(panelview.Plain(ch.Path), Ink{Color: c.Muted, Mono: true}))
			if ch.Op != "add" {
				lines = append(lines, value("−", ch.Before))
			}
			if ch.Op != "remove" {
				lines = append(lines, value("+", ch.After))
			}
		}
		if v.More > 0 {
			lines = append(lines, in.Text(fmt.Sprintf("%s more changes", list.Count(v.More)), Ink{Color: c.Muted}))
		}
		out = append(out, gui.Column(gui.ContainerCfg{ID: id + ":list", Sizing: gui.FillFit, MaxHeight: look.Px(240), Scrollable: true, Focusable: true, Color: c.Bg, ColorBorder: c.Border, SizeBorder: look.TableBorder.Border(), Radius: look.TableRadius.Radius(), Padding: look.PadAll(look.SpaceM), Spacing: look.SpaceXXS.Gap(),
			A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Changes"}, Content: lines}))
	}
	return out
}
