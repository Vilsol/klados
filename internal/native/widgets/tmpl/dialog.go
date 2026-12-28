package tmpl

import (
	"cmp"
	"fmt"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// Frame is the window that the dialog of a panel is in (app/dialog.go).
type Frame struct {
	// Blocked is why nothing can be sent now, "" if it can.
	Blocked func() string
	// Leave closes it, once nothing would be lost; Done at once.
	Leave, Done func()
	// Aside takes it off the screen while something else has the place of a
	// dialog, and Back brings it back.
	Aside, Back func(*gui.Window)
	// Hidden: the user closed it while its submit ran, so the end is told in a
	// toast.
	Hidden func() bool
}

// dialogView is the open dialog on the screen.
type dialogView struct {
	*panelview.Dialog
	form *formView
	of   *model.Dialog
	step string // the one drawn last
	came bool   // it was drawn
	// leaving is asked: what was typed would be lost.
	leaving func()
}

func (d *dialogView) close() {
	d.form.close()
	d.Dialog.Close()
}

// Dialog is the state of the dialog of the panel, nil before its first model.
func (p *Panel) Dialog() *panelview.Dialog {
	if p.dialog == nil {
		return nil
	}
	return p.dialog.Dialog
}

// AskToLeave asks whether what was typed into the dialog may go, and runs then
// if it may.
func (p *Panel) AskToLeave(w *gui.Window, then func()) {
	d := p.dialog
	if d.leaving = then; then != nil {
		d.form.focus = func(w *gui.Window) { w.SetFocus(d.form.id + ":keep") }
	}
	w.InvalidateLayout()
}

// Leaving: the user is asked that now. Stay is a no.
func (p *Panel) Leaving() bool { return p.dialog != nil && p.dialog.leaving != nil }

func (p *Panel) Stay(w *gui.Window) {
	p.dialog.leaving = nil
	p.dialog.focusStep(w)
}

var dialogWidths = map[model.DialogSize]float32{model.DialogSizeS: 416, model.DialogSizeM: 576, model.DialogSizeL: 960}

// DialogTitle and DialogWidth are what the dialog of the model wants.
func (p *Panel) DialogTitle() string {
	if p.model == nil || p.model.Dialog == nil {
		return ""
	}
	return panelview.Plain(title(&p.model.Dialog.Title))
}

func (p *Panel) DialogWidth() float32 {
	size := model.DialogSizeM
	if p.model != nil && p.model.Dialog != nil {
		size = panelview.Or(p.model.Dialog.Size, size)
	}
	return look.Px(cmp.Or(dialogWidths[size], dialogWidths[model.DialogSizeM]))
}

const (
	dialogID = "dialog"
	// ringRoom is around what scrolls, for the line around what has the keyboard.
	ringRoom = 3
)

// dialog is that of a template: its blocks, its form or the steps of its flow,
// and its buttons.
func (at Place) dialog(m *model.Dialog) gui.View {
	p, c := at.Panel, at.Colors
	d := p.dialog
	if d == nil {
		d = &dialogView{form: p.newFormView(p.opt.ID + ":" + dialogID)}
		d.Dialog = panelview.NewDialog(p.formHost(""))
		d.form.form = d.Form
		p.dialog = d
	}
	if d.of != m {
		d.of = m
		d.Apply(m)
	}
	m = d.Model
	v, frame := d.form, p.opt.Frame
	step := d.Step()
	now := d.stepID()
	if d.step != now || !d.came {
		d.step, d.came = now, true
		if frame != nil && v.focus == nil && !p.Leaving() {
			v.focus = func(w *gui.Window) { d.focusStep(w) }
		}
	}
	blocked := ""
	if frame != nil {
		blocked = frame.Blocked()
		at = at.In(at.Width - 2*ringRoom)
	}
	if blocked != "" && d.Checking {
		d.Stop()
	}
	v.enter = func(w *gui.Window) { d.forward(p, w) }

	name := panelview.Clean(title(&m.Title))
	out := []gui.View{at.heading(name, at.Silent(name, Ink{Size: look.TextTitle.Set(), Bold: true}, true))}
	flow := len(m.Steps) > 1
	if flow {
		out = append(out, at.stepsOf(m, d.Index()))
	}
	var body []gui.View
	if d.Form.ReadOnly != "" && m.Submit != nil {
		body = append(body, at.readOnly(d.Form.ReadOnly))
	}
	body = append(body, at.Blocks(m.Blocks)...)
	place := gui.ContainerCfg{ID: v.id + ":step", Focusable: true, FocusSkip: true, Spacing: look.DialogGap.Gap()}
	if flow {
		place.A11YRole, place.A11YLabel = gui.AccessRoleGroup, fmt.Sprintf("Step %d of %d: %s", d.Index()+1, len(m.Steps), panelview.Plain(title(&step.Title)))
	}
	var inside []gui.View
	if step != nil {
		inside = append(inside, at.Blocks(step.Blocks)...)
	}
	if fields := d.Fields(); len(fields) > 0 {
		inside = append(inside, v.fields(at, fields, panelview.Or(m.Layout, "") == model.DialogLayoutGrid))
	} else {
		v.follow(at.Window, nil)
	}
	if len(inside) > 0 || flow {
		body = append(body, at.group(place, inside...))
	}
	body = append(body, v.errors(at, d.Errors())...)
	if d.Uncertain != "" {
		body = append(body, at.box(list.Warn, gui.ContainerCfg{A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive}, at.In(at.Width-inset(look.CalloutPadX, look.CalloutBorder)).Text("This may have taken effect. Look before you send it again. "+d.Uncertain, Ink{Size: medium(), Color: c.Tones[list.Warn].Text})))
	}
	result := d.Result()
	if result != nil && result.Stay {
		body = append(body, at.box(list.OK, gui.ContainerCfg{A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive}, at.In(at.Width-inset(look.CalloutPadX, look.CalloutBorder)).Text(or(panelview.Plain(result.Toast), "Done"), Ink{Size: medium(), Color: c.Tones[list.OK].Text})))
	}
	v.settleFocus(at.Window)
	if frame == nil {
		out = append(append(out, body...), at.dialogButtons(d, blocked, result != nil))
		return at.group(gui.ContainerCfg{Spacing: look.DialogGap.Gap(), A11YRole: gui.AccessRoleDialog, A11YCfg: gui.A11YCfg{A11YLabel: name}}, out...)
	}
	_, height := at.Window.WindowSize()
	body = []gui.View{at.group(gui.ContainerCfg{ID: v.id + ":body", Spacing: look.DialogGap.Gap(), Padding: gui.PadAll(ringRoom), MaxHeight: max(float32(height)*0.85-look.Px(190), look.Px(90)), Scrollable: true, ScrollMode: gui.ScrollVerticalOnly}, body...)}
	below := at.dialogButtons(d, blocked, result != nil)
	if d.leaving != nil {
		below = at.leaveQuestion(d)
	}
	sides := gui.ContainerCfg{Spacing: look.DialogGap.Gap(), Padding: gui.NewPadding(0, ringRoom, 0, ringRoom)}
	return gui.Column(bare(gui.ContainerCfg{Spacing: look.DialogGap.Gap(), Content: []gui.View{at.group(sides, out...), body[0], at.group(sides, below)}}))
}

// focusStep has the keyboard in the first field of the step, or on what goes on
// from it.
func (d *dialogView) focusStep(w *gui.Window) {
	switch fields := d.Fields(); {
	case len(fields) > 0:
		w.SetFocus(or(d.form.first[fields[0].ID], d.form.place(fields[0].ID)))
	case d.Last() && d.Model.Submit == nil:
		w.SetFocus(d.form.id + ":cancel")
	default:
		w.SetFocus(d.form.id + ":forward")
	}
	w.ScrollVerticalTo(d.form.id+":body", 0)
	w.InvalidateLayout()
}

// stepsOf is where a flow stands. Back and Next move, not this.
func (at Place) stepsOf(m *model.Dialog, now int) gui.View {
	c := at.Colors
	parts := make([]gui.View, len(m.Steps))
	columns := columnsFor(at.Width, look.Px(130), look.SpaceL.Px(), len(parts))
	for i := range m.Steps {
		text := panelview.Plain(title(&m.Steps[i].Title))
		ink, state, line := Ink{Color: c.Muted}, gui.AccessStateNone, c.Border
		if i == now {
			ink, state, line = Ink{Color: c.Fg, Bold: true}, gui.AccessStateSelected, c.Accent
		}
		sign := at.Silent(fmt.Sprint(i+1), Ink{Color: ink.Color}, false)
		if i < now {
			sign = at.Icon("check", "", look.IconSmall, c.Muted)
		}
		width := (at.Width-float32(columns-1)*look.SpaceL.Px())/float32(columns) - look.Px(20) - look.SpaceM.Px()
		in := at.In(min(width, at.width(text, at.style(ink))+2))
		parts[i] = gui.Row(bare(gui.ContainerCfg{Sizing: gui.FitFit, Spacing: look.SpaceS.Gap(), VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleListItem, A11YState: state, Content: []gui.View{
			gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed, Width: look.Px(20), Height: look.Px(20), Radius: gui.RadiusPx(look.Px(20) / 2), SizeBorder: gui.BorderPx(1), ColorBorder: line, HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Content: []gui.View{sign}})),
			in.sized(in.Width, in.Line(text, ink, "")),
		}}))
	}
	var lines []gui.View
	for i := 0; i < len(parts); i += columns {
		lines = append(lines, at.fit(look.SpaceL, parts[i:min(i+columns, len(parts))]...))
	}
	return at.group(gui.ContainerCfg{A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YLabel: "Steps"}, Spacing: look.SpaceS.Gap()}, lines...)
}

func (at Place) dialogButtons(d *dialogView, blocked string, saved bool) gui.View {
	p, m, v := at.Panel, d.Model, d.form
	label := "Cancel"
	if m.Submit == nil {
		label = "Close"
	}
	if label = or(title(m.CancelLabel), label); saved {
		label = "Close"
	}
	half := at.In((at.Width - look.FormGap.Px()) / 2)
	buttons := []gui.View{half.formButton(v.id+":cancel", label, "", false, false, false, "", func(*gui.Window) {
		if f := p.opt.Frame; f != nil {
			f.Leave()
		}
	})}
	if d.Index() > 0 {
		off := ""
		if d.Running {
			off = "It is being sent"
		}
		buttons = append(buttons, half.formButton(v.id+":back", "Back", off, false, false, false, "", func(w *gui.Window) {
			d.Back()
			w.InvalidateLayout()
		}))
	}
	forward := func(w *gui.Window) { d.forward(p, w) }
	why := ""
	switch {
	case !d.Last():
		label = "Next"
		if d.Checking {
			label = "Checking…"
		}
		buttons = append(buttons, half.formButton(v.id+":forward", label, blocked, false, true, d.Checking, "", forward))
	case m.Submit != nil:
		if label = or(title(m.SubmitLabel), title(&m.Submit.Label)); d.Running {
			label = "Working…"
		}
		if why = d.off(p); why == blocked {
			why = "" // which stands above all of it
		}
		buttons = append(buttons, half.formButton(v.id+":forward", label, or(blocked, d.off(p)), panelview.Or(m.Submit.Intent, "") == model.ActionIntentDanger, true, d.Running, panelview.Or(m.Submit.Icon, ""), forward))
	}
	return v.buttons(at, why, buttons...)
}

// off is why the dialog cannot be submitted, "" if it can.
func (d *dialogView) off(p *Panel) string {
	if m := d.Model; m.Submit != nil {
		if why := p.actions.Off(m.Submit); why != "" {
			return why
		}
	}
	return d.Form.ReadOnly
}

// forward is Next, or the submit in the last step.
func (d *dialogView) forward(p *Panel, w *gui.Window) {
	frame := p.opt.Frame
	if d.Running || d.Checking || frame != nil && frame.Blocked() != "" {
		return
	}
	v := d.form
	v.said = ""
	w.InvalidateLayout()
	complain := func() { v.complain(w, d.Fields(), d.Errors()) }
	if !d.Last() {
		d.Next(func(went bool) {
			if !went {
				complain()
			}
			w.InvalidateLayout()
		})
		return
	}
	a := d.Model.Submit
	if a == nil || d.off(p) != "" || !p.actions.Can(a) {
		return
	}
	d.Submit(func(values map[string]any, end func(panelview.SubmitEnd)) { p.actions.Submit(a, values, end) }, func(done bool) {
		switch {
		case frame != nil && frame.Hidden():
			if !done && d.Form.Attempted {
				p.tellWrong(a, d.Errors(), d.Form.Fields)
			}
			frame.Done()
		case !done:
			d.step = d.stepID() // the keyboard goes to what is wrong
			if d.Form.Attempted {
				complain()
			}
		case d.Result() != nil && d.Result().Stay:
			v.focus = func(w *gui.Window) { w.SetFocus(v.id + ":cancel") }
		case frame != nil:
			frame.Done()
		}
		w.InvalidateLayout()
	})
}

func (d *dialogView) stepID() string {
	if step := d.Step(); step != nil {
		return step.Id
	}
	return ""
}

func (at Place) leaveQuestion(d *dialogView) gui.View {
	c, id := at.Colors, d.form.id
	in := at.In(at.Width - inset(look.CalloutPadX, look.CalloutBorder))
	const says = "Discard what you entered?"
	return at.box(list.Warn, gui.ContainerCfg{ID: id + ":leave", A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: says}}, in.column(look.SpaceM,
		in.Silent(says, Ink{Size: medium(), Bold: true, Color: c.Tones[list.Warn].Text}, true),
		gui.Row(bare(gui.ContainerCfg{Spacing: look.SpaceM.Gap(), HAlign: gui.HAlignRight, Content: []gui.View{
			in.formButton(id+":keep", "Keep editing", "", false, false, false, "", at.Panel.Stay),
			Press{ID: id + ":discard", Role: gui.AccessRoleButton, Says: "Discard", Color: look.Danger, Border: look.Danger, Hot: look.DangerHot, Do: func(*gui.Window) {
				then := d.leaving
				d.leaving = nil
				then()
			}}.Large().View(in, in.Silent("Discard", Ink{Size: medium(), Color: look.White}, false)),
		}})),
	))
}
