package tmpl

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("form", func(at Place, b *panelview.Block) gui.View { return at.form(b, b.V.(*model.BlockForm)) })
}

// Sources are what inputs offer of the cluster and the machine. Without one the
// input says so.
type Sources struct {
	// Namespaces are those of the cluster, false while they are not known or
	// when the user may not list them.
	Namespaces func() ([]string, bool)
	// Objects are those of a view of the model, until Close.
	Objects func(view map[string]any, changed func()) panelview.Choices
	// File asks the user for a file and gives done, on the UI goroutine, no more
	// than most+1 bytes of it; no name if they chose none.
	File func(w *gui.Window, accept []string, most int, done func(name string, data []byte, err error))
}

// formView is a form on the screen, or the inputs of a dialog.
type formView struct {
	p    *Panel
	id   string // the start of the IDs in it
	form *panelview.Form
	of   *model.BlockForm // that it has now
	// enter is what Enter in a line and Ctrl+Enter anywhere do, nil for a form
	// without a submit.
	enter func(*gui.Window)
	busy  bool
	sent  int // the edits that the last submit had
	// said is what a screen reader hears of a submit that did not work.
	said  string
	frame uint64
	gone  bool

	at    string   // the field with the keyboard
	was   []string // the fields drawn last
	first map[string]string
	// revealed are the sensitive fields that show their text, until then.
	revealed map[string]time.Time
	codes    map[string]*codeBox
	files    map[string]string // why the last file was refused
	picker   *picker
	focus    func(*gui.Window) // where the keyboard goes once this frame is laid out
}

func (p *Panel) newFormView(id string) *formView {
	return &formView{p: p, id: id, first: map[string]string{}, revealed: map[string]time.Time{}, codes: map[string]*codeBox{}, files: map[string]string{}}
}

// formHost is the way of a form's values to klados.
func (p *Panel) formHost(id string) panelview.FormHost {
	h := panelview.FormHost{After: p.after}
	if p.opt.Input != nil {
		h.Send = func(rev int, values map[string]any) {
			p.opt.Input(realtime.PanelInput{Form: id, Rev: uint32(min(max(rev, 0), math.MaxUint32)), Values: values})
		}
	}
	return h
}

// Reopened: the host of the panel is a new one, which does not know what was
// typed.
func (p *Panel) Reopened() {
	for _, v := range p.forms {
		v.form.Resend()
	}
	if p.dialog != nil {
		p.dialog.Form.Resend()
	}
}

func (p *Panel) closeForm(k string) {
	v := p.forms[k]
	delete(p.forms, k)
	v.close()
	v.form.Close()
}

func (v *formView) close() {
	v.gone = true
	if v.picker != nil {
		v.picker.from.Close()
		v.picker = nil
	}
	clear(v.codes)
}

func formModel(d *model.BlockForm) panelview.FormModel {
	return panelview.FormModel{Inputs: panelview.Pointers(d.Inputs), Rev: d.InputRev, Errors: d.Errors, ReadOnly: d.ReadOnly}
}

// form is one with its submit. While klados works on all of it, or could not, it
// stays as it was.
func (at Place) form(b *panelview.Block, d *model.BlockForm) gui.View {
	p, c := at.Panel, at.Colors
	id := at.ID(b.Key)
	v := p.forms[b.Key]
	switch {
	case v == nil:
		v = p.newFormView(id)
		v.form = panelview.NewForm(formModel(d), p.formHost(panelview.Or(d.Id, "")))
		p.forms[b.Key] = v
	case v.of != d && b.State == "":
		v.form.Apply(formModel(d))
	}
	if v.frame = p.frame; b.State == "" {
		v.of = d
	}
	if v.of != nil {
		d = v.of
	}
	submit := d.Submit
	if panelview.Or(d.Live, false) {
		submit = nil
	}
	var out []gui.View
	if submit != nil && v.form.ReadOnly != "" {
		out = append(out, at.readOnly(v.form.ReadOnly))
	}
	if b.State == panelview.Failed || b.State == panelview.Unavailable {
		out = append(out, at.Text(or(panelview.Plain(b.Error), "This form could not be loaded."), Ink{Size: medium(), Color: c.Bad}))
	}
	v.enter = nil
	if submit != nil && !p.opt.Bare {
		v.enter = func(w *gui.Window) { v.submit(w, submit) }
	}
	out = append(out, v.fields(at, v.form.Fields, panelview.Or(d.Layout, "") == model.BlockFormLayoutGrid))
	out = append(out, v.errors(at, v.form.Errors())...)
	if submit != nil && !p.opt.Bare && p.actions.Can(submit) {
		label := title(&submit.Label)
		if v.busy {
			label = "Working…"
		}
		out = append(out, v.buttons(at, v.off(submit), at.formButton(id+":submit", label, v.off(submit), panelview.Or(submit.Intent, "") == model.ActionIntentDanger, true, v.busy, panelview.Or(submit.Icon, ""), v.enter)))
	}
	return at.group(gui.ContainerCfg{Spacing: look.FormGap.Gap()}, out...)
}

// off is why the form cannot be submitted, "" if it can.
func (v *formView) off(submit *model.Action) string {
	return cmp.Or(v.p.actions.Off(submit), v.form.ReadOnly)
}

// AtForm is the form that has the keyboard, by what submits it: Ctrl+Enter does
// from wherever that is, and the toolkit asks the control first. Nil for none.
func (p *Panel) AtForm(w *gui.Window) func(*gui.Window) {
	views := slices.Collect(maps.Values(p.forms))
	if p.dialog != nil {
		views = append(views, p.dialog.form)
	}
	for _, v := range views {
		if strings.HasPrefix(w.FocusID(), v.id+":") {
			return v.enter
		}
	}
	return nil
}

// Typed says whether something was typed into a form of the panel that could be
// submitted and was not.
func (p *Panel) Typed() bool {
	for _, v := range p.forms {
		if v.unsent() {
			return true
		}
	}
	return p.Unsaved() != nil
}

func (v *formView) unsent() bool {
	return (v.enter != nil || v.p.opt.Bare) && v.form.ReadOnly == "" && v.form.Dirty() && v.form.Edits != v.sent
}

// Entered is that as a text to copy, "" for nothing.
func (p *Panel) Entered() string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(p.forms)) {
		if v := p.forms[id]; v.unsent() {
			out = append(out, v.form.Text())
		}
	}
	if d := p.dialog; d != nil && d.Dirty() {
		out = append(out, d.Form.Text())
	}
	return strings.Join(out, "\n\n")
}

// Draft is the object that a createForm comes to, nil for none.
func (p *Panel) Draft() *model.Draft {
	if p.model == nil {
		return nil
	}
	return p.model.Draft
}

// Ready does then once the form of the panel is in order, as klados judges its
// newest values, or shows what is wrong with it.
func (p *Panel) Ready(w *gui.Window, then func()) {
	for _, v := range p.forms {
		complain := func() { v.complain(w, v.form.Fields, v.form.Errors()) }
		if !v.form.Attempt() {
			complain()
			return
		}
		v.form.Answer(func(bool) {
			wrong := len(v.form.Errors()) > 0 || slices.ContainsFunc(v.form.Fields, func(f *panelview.Field) bool {
				why, _ := f.Shown()
				return why != ""
			})
			w.QueueCommand(func(*gui.Window) {
				if wrong || !v.form.Settled {
					complain()
				} else {
					then()
				}
			})
		})
		return
	}
}

func (v *formView) submit(w *gui.Window, a *model.Action) {
	if v.busy || v.off(a) != "" || !v.p.actions.Can(a) {
		return
	}
	w.InvalidateLayout()
	if !v.form.Attempt() {
		v.complain(w, v.form.Fields, v.form.Errors())
		return
	}
	v.busy, v.said = true, ""
	edits := v.form.Edits
	v.p.actions.Submit(a, v.form.ShownValues(), func(end panelview.SubmitEnd) {
		if v.busy = false; end.Done != nil {
			v.sent = edits
		}
		if end.Refused == nil {
			v.form.Attempted = false
			return
		}
		v.form.Refuse(*end.Refused)
		if v.gone {
			v.p.tellWrong(a, v.form.Errors(), v.form.Fields)
			return
		}
		v.complain(w, v.form.Fields, v.form.Errors())
	})
}

// tellWrong tells of a submit that was refused after its form was closed.
func (p *Panel) tellWrong(a *model.Action, errors []string, fields []*panelview.Field) {
	p.window().Tell(panelview.Toast{Tone: "warn", Text: panelview.Plain(a.Label) + ": " + panelview.Wrong(errors, fields), For: 10 * time.Second})
}

// complain takes the keyboard to the first field that is wrong, and has a screen
// reader say all that is.
func (v *formView) complain(w *gui.Window, fields []*panelview.Field, errors []string) {
	v.said = panelview.Wrong(errors, fields)
	v.p.sighted = "" // the field with the keyboard may have grown
	for _, f := range fields {
		if p, row := f.Shown(); p != "" {
			v.focusField(f, row)
			break
		}
	}
	w.InvalidateLayout()
}

// focusField gives a field the keyboard in the next frame, or a row of it.
func (v *formView) focusField(f *panelview.Field, row int) {
	p := f.Problem()
	v.focus = func(w *gui.Window) {
		id := v.first[f.ID]
		if row != 0 {
			id = v.rowID(f, row, "value")
			if f.Input.Type == model.InputTypeKeyValue && !strings.HasPrefix(p, "Value") {
				id = v.rowID(f, row, "key")
			}
		}
		w.SetFocus(or(id, v.place(f.ID)))
		w.InvalidateLayout()
	}
}

func (at Place) readOnly(why string) gui.View {
	return at.box(list.Warn, gui.ContainerCfg{A11YRole: gui.AccessRoleGroup}, at.Icon("lock", "", look.IconLarge, at.Colors.Warn), at.In(at.Width-inset(look.CalloutPadX, look.CalloutBorder)-look.IconLarge.Px()-look.CalloutGap.Px()).Text(why, Ink{Size: medium(), Color: at.Colors.Tones[list.Warn].Text}))
}

// errors are those that belong to no field, no more of them than somebody reads.
func (v *formView) errors(at Place, errors []string) []gui.View {
	const most = 20
	if len(errors) == 0 {
		return nil
	}
	if more := len(errors) - most; more > 0 {
		errors = append(errors[:most:most], fmt.Sprintf("%d more", more))
	}
	in := at.In(at.Width - inset(look.CalloutPadX, look.CalloutBorder))
	lines := make([]gui.View, len(errors))
	for i, e := range errors {
		lines[i] = in.group(gui.ContainerCfg{A11YRole: gui.AccessRoleListItem}, in.Text(panelview.Head(e, 2000), Ink{Size: medium(), Color: at.Colors.Tones[list.Bad].Text}))
	}
	return []gui.View{at.box(list.Bad, gui.ContainerCfg{}, in.group(gui.ContainerCfg{A11YRole: gui.AccessRoleList, Spacing: look.SpaceXS.Gap()}, lines...))}
}

// told is what a screen reader hears, without a place on the screen.
func (v *formView) told() gui.View {
	if v.said == "" {
		return gui.Row(bare(gui.ContainerCfg{Sizing: gui.FixedFixed}))
	}
	return gui.Row(bare(gui.ContainerCfg{ID: v.id + ":said", Sizing: gui.FixedFixed, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: v.said}}))
}

// buttons are those below a form, under why the last is off, unless the form
// says so above it.
func (v *formView) buttons(at Place, why string, buttons ...gui.View) gui.View {
	row := gui.Row(bare(gui.ContainerCfg{HAlign: gui.HAlignRight, Content: []gui.View{at.fit(look.SpaceM, buttons...), v.told()}}))
	if why == "" || why == v.form.ReadOnly {
		return row
	}
	return at.column(look.SpaceS, at.wrapped(why, Ink{Color: at.Colors.Muted}, gui.TextAlignRight, ""), row)
}

// formButton is one below a form.
func (at Place) formButton(id, label, off string, danger, primary, busy bool, icon string, do func(*gui.Window)) gui.View {
	c := at.Colors
	press := Press{ID: id, Role: gui.AccessRoleButton, Says: panelview.Clean(label), Tells: off, Off: off != "" || busy, Border: c.Border, Hot: c.Hover, Do: do}.Large()
	ink := Ink{Size: look.LargeButtonText.Set(), Color: c.Fg}
	switch {
	case off != "":
		ink.Color, press.Hot = c.Muted, gui.Color{}
	case primary && danger:
		ink.Color, press.Color, press.Border, press.Hot = look.White, look.Danger, look.Danger, look.DangerHot
	case primary:
		ink.Color, press.Color, press.Border, press.Hot = look.White, c.Fill, c.Fill, c.FillHot
	}
	room := at.Width - inset(look.LargeButtonPadX, look.LargeButtonBorder)
	var content []gui.View
	if busy {
		press.State = gui.AccessStateBusy
		content = append(content, at.spinner(look.IconMedium, ink.Color))
		room -= look.IconMedium.Px() + look.LargeButtonGap.Px()
	} else if icon != "" {
		content = append(content, at.Icon(icon, "", look.IconMedium, ink.Color))
		room -= look.IconMedium.Px() + look.LargeButtonGap.Px()
	}
	in := at.In(min(at.width(label, at.style(ink))+1, room))
	return press.View(at, append(content, in.sized(in.Width, in.Silent(label, ink, true)))...)
}

// place is the ID of what is around a field, and the start of those in it.
func (v *formView) place(field string) string {
	return v.id + ":" + strings.ReplaceAll(panelview.Head(panelview.Plain(field), maxID), ":", ".")
}

// wide are the inputs that take a whole line of a grid.
var wide = []model.InputType{model.InputTypeTextarea, model.InputTypeCode, model.InputTypeKeyValue, model.InputTypeStringList}

// maxFields is more than klados lets a form have.
const maxFields = 60

func (v *formView) fields(at Place, fields []*panelview.Field, grid bool) gui.View {
	all := len(fields)
	fields = fields[:min(all, maxFields)]
	v.follow(at.Window, fields)
	columns := 1
	if grid {
		columns = columnsFor(at.Width, look.Px(256), look.FormGap.Px(), 4)
	}
	var lines []gui.View
	for i := 0; i < len(fields); {
		n := i
		for n < len(fields) && !slices.Contains(wide, fields[n].Input.Type) {
			n++
		}
		if n == i {
			lines = append(lines, v.field(at, fields[i]))
			i++
			continue
		}
		some := fields[i:n]
		lines = append(lines, at.cells(columns, look.FormGap, look.FormGap, func(i int, at Place) []gui.View { return []gui.View{v.field(at, some[i])} }, len(some)))
		i = n
	}
	if all > maxFields {
		lines = append(lines, at.Text(list.Count(all-maxFields)+" more inputs are not shown", Ink{Color: at.Colors.Muted}))
	}
	v.settleFocus(at.Window)
	return at.column(look.FormGap, lines...)
}

// settleFocus has the keyboard where it is wanted, once that is laid out.
func (v *formView) settleFocus(w *gui.Window) {
	if v.focus != nil && !v.p.aside {
		w.QueueCommand(v.focus)
		v.focus = nil
	}
}

// follow notices which field the keyboard left, and hands it on when its field
// went away: to what is around the next one, which takes no keys, so Tab goes on
// from there and typing goes nowhere.
func (v *formView) follow(w *gui.Window, fields []*panelview.Field) {
	now, id := make([]string, len(fields)), w.FocusID()
	for i, f := range fields {
		now[i] = f.ID
	}
	in := func(field string) bool { return id == v.place(field) || strings.HasPrefix(id, v.place(field)+":") }
	if v.at != "" && !in(v.at) {
		if f := v.form.Field(v.at); f != nil {
			f.Left()
		}
		v.at = ""
	}
	if f := v.form.Field(v.at); f != nil && id != v.first[v.at] {
		f.SettleUnit()
	}
	if i := slices.IndexFunc(v.was, in); i >= 0 {
		if v.at = v.was[i]; !slices.Contains(now, v.at) {
			v.at = ""
			rest := slices.Concat(v.was[i+1:], reversed(v.was[:i]))
			if n := slices.IndexFunc(rest, func(field string) bool { return slices.Contains(now, field) }); n >= 0 {
				w.SetFocus(v.place(rest[n]))
			}
		}
	}
	v.was = now
}

func reversed(s []string) []string {
	s = slices.Clone(s)
	slices.Reverse(s)
	return s
}

// control is what a control knows of its field.
type control struct {
	v    *formView
	f    *panelview.Field
	id   string // of the first part that takes the keyboard
	name string
	more string // its description: what is wrong, why it is off, its help
	bad  bool
	mask bool
}

// maskable are the inputs with a text to hide. A choice is seen in its options,
// and a file only by its name.
var maskable = []model.InputType{
	model.InputTypeText, model.InputTypeTextarea, model.InputTypeDuration, model.InputTypeNumber, model.InputTypeQuantity, model.InputTypeKeyValue, model.InputTypeStringList, model.InputTypeCode,
}

// revealFor is how long a sensitive text shows.
const revealFor = time.Minute

// field is an input with its label, what is wrong with it and its help.
func (v *formView) field(at Place, f *panelview.Field) gui.View {
	c, in := at.Colors, f.Input
	id := v.place(f.ID)
	name := panelview.Plain(panelview.Head(in.Label, maxTitle))
	problem, _ := f.Shown()
	k := control{v: v, f: f, id: id + ":input", name: name, bad: problem != ""}
	v.first[f.ID] = k.id
	texts := []string{problem, f.Broken, f.Reason(), panelview.Head(panelview.Clean(panelview.Or(in.Help, "")), maxText)}
	k.more = strings.Join(slices.DeleteFunc(slices.Clone(texts), func(s string) bool { return s == "" }), " ")

	// A toggle has its own, but for one that is not there yet.
	star := panelview.Or(in.Required, false) && in.Type != model.InputTypeToggle
	room := at.Width
	if star {
		room -= look.Px(14)
	}
	text, ink := at.In(room), Ink{Size: medium(), Bold: true}
	label := []gui.View{text.sized(min(at.width(name, at.style(ink))+2, room), text.Text(name, ink))}
	if star {
		label = append(label, at.Silent("*", Ink{Size: medium(), Color: c.Muted}, false))
	}
	if f.Pending && f.Resolved() {
		label = append(label, at.Silent("Updating…", Ink{Color: c.Muted}, false))
	}
	content := []gui.View{at.fit(look.SpaceXS, label...)}
	switch {
	case !slices.Contains(known, in.Type):
		content = append(content, at.group(gui.ContainerCfg{SizeBorder: look.FieldBorder.Border(), ColorBorder: c.Border, Radius: look.FieldRadius.Radius(), Padding: look.Pad(look.FieldPadY, look.FieldPadX)},
			at.In(at.Width-inset(look.FieldPadX, look.FieldBorder)).Text("This klados window cannot show this input ("+panelview.Head(panelview.Plain(string(in.Type)), 40)+"). Its value is left as it is.", Ink{Color: c.Muted})))
	case !f.Resolved():
		if f.Pending {
			content = append(content, at.skeleton("input", id))
		}
	case in.Type == model.InputTypeToggle:
		content = []gui.View{k.toggle(at)}
	case !panelview.Or(in.Sensitive, false) || !slices.Contains(maskable, in.Type):
		content = append(content, k.draw(at))
	default:
		until := v.revealed[f.ID]
		k.mask = !at.Now().Before(until)
		if !k.mask {
			at.Until(until)
		}
		content = append(content, gui.Row(bare(gui.ContainerCfg{Spacing: look.SpaceXS.Gap(), Content: []gui.View{
			at.sized(at.Width-smallSide()-look.SpaceXS.Px(), k.draw(at.In(at.Width-smallSide()-look.SpaceXS.Px()))), v.eye(at, k),
		}})))
	}
	if problem != "" {
		content = append(content, at.Text(problem, Ink{Color: c.Bad}))
	}
	for i, text := range texts[1:] {
		if text != "" {
			content = append(content, at.Text(text, Ink{Color: []gui.Color{c.Bad, c.Muted, c.Muted}[i]}))
		}
	}
	return at.group(gui.ContainerCfg{
		ID: id, Focusable: true, FocusSkip: true, Spacing: look.FormLabelGap.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: name},
		AmendLayout: func(ctx gui.EventCtx) {
			if at.outline(id)(ctx); v.at == f.ID {
				v.p.sight(ctx)
			}
		},
		// The label is where one clicks to get into the field.
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			ctx.Window.SetFocus(v.first[f.ID])
			ctx.Window.InvalidateLayout()
		},
	}, content...)
}

// known are the types of this vocabulary.
var known = append([]model.InputType{
	model.InputTypeToggle, model.InputTypeSelect, model.InputTypeMultiSelect, model.InputTypeNamespacePicker, model.InputTypeResourcePicker, model.InputTypeDatetime, model.InputTypeFile,
}, maskable...)

// draw is the control of a type, but for a toggle.
func (k control) draw(at Place) gui.View {
	switch k.f.Input.Type {
	case model.InputTypeText:
		return k.text(at, 0)
	case model.InputTypeDuration:
		return k.text(at.In(min(at.Width, look.Px(200))), 0)
	case model.InputTypeTextarea:
		return k.text(at, min(max(panelview.Or(k.f.Input.Rows, 4), 2), 30))
	case model.InputTypeNumber:
		return k.number(at.In(min(at.Width, look.Px(160))))
	case model.InputTypeQuantity:
		return k.quantity(at.In(min(at.Width, look.Px(320))))
	case model.InputTypeDatetime:
		return k.datetime(at)
	case model.InputTypeSelect, model.InputTypeMultiSelect:
		return k.choose(at)
	case model.InputTypeNamespacePicker:
		return k.namespaces(at)
	case model.InputTypeResourcePicker:
		return k.objects(at)
	case model.InputTypeKeyValue, model.InputTypeStringList:
		return k.entries(at)
	case model.InputTypeCode:
		return k.code(at)
	}
	return k.file(at)
}

// eye shows a sensitive text for a while, or hides it.
func (v *formView) eye(at Place, k control) gui.View {
	icon, tip, state := "eye", "Show", gui.AccessStateNone
	if !k.mask {
		icon, tip, state = "eye-off", "Hide", gui.AccessStateChecked
	}
	return Press{ID: v.place(k.f.ID) + ":eye", Role: gui.AccessRoleButton, Says: "Show " + k.name, State: state, Tells: tip, Sizing: gui.FixedFixed, Width: smallSide(), Height: smallSide(), Radius: look.ButtonRadius.Px(), Hot: at.Colors.Hover, Do: func(w *gui.Window) {
		if v.revealed[k.f.ID] = at.Now().Add(revealFor); !k.mask {
			delete(v.revealed, k.f.ID)
		}
		w.InvalidateLayout()
	}}.View(at, at.Icon(icon, "", look.IconLarge, at.Colors.Muted))
}

// states are what a screen reader is told of a control.
func (k control) states() (s gui.AccessState) {
	if k.bad {
		s |= gui.AccessStateInvalid
	}
	if panelview.Or(k.f.Input.Required, false) {
		s |= gui.AccessStateRequired
	}
	if k.f.Disabled() {
		s |= gui.AccessStateDisabled
	}
	return s
}

func (k control) border(c *look.Colors) gui.Color {
	if k.bad {
		return c.Failed
	}
	return c.Thumb
}

// stated is a view of the toolkit with states that it has no way to set.
type stated struct {
	gui.View
	state gui.AccessState
}

func (s stated) GenerateLayout(w *gui.Window) gui.Layout {
	out := s.View.GenerateLayout(w)
	out.Shape.A11YState |= s.state
	return out
}

// textBox is a text to type in.
type textBox struct {
	id, name, more, text, hint string
	mono, mask, off            bool
	rows                       int       // 0: one line
	border                     gui.Color // that of a control if not set
	change                     func(string)
	paste                      func(w *gui.Window, lines []string) // several lines, into one
	keys                       func(gui.EventCtx)
	enter                      func(*gui.Window)
}

// smallSide is a side of a small square button beside an input.
func smallSide() float32 { return look.Px(28) }

const lineHeight = 18

// box is a text field of the control, as wide as the place.
func (k control) box(at Place, b textBox) gui.View {
	b.mask, b.off, b.border = k.mask, k.f.Disabled(), k.border(at.Colors)
	if b.enter == nil {
		b.enter = k.v.enter
	}
	return stated{at.textBox(b), k.states()}
}

func (at Place) textBox(b textBox) gui.View {
	c := at.Colors
	style := at.style(Ink{Size: look.FieldText.Set(), Mono: b.mono, Color: c.Fg})
	hint := style
	hint.Color = c.Muted
	ground := c.Bg
	if b.off {
		style.Color, ground = c.Muted, c.Surface
	}
	cfg := gui.InputCfg{
		ID: b.id, Text: b.text, Placeholder: b.hint, Sizing: gui.FixedFit, Width: at.Width, NoMinWidthFloor: true, IsPassword: b.mask, ReadOnly: b.off,
		TextStyle: style, PlaceholderStyle: hint,
		Colors:  gui.ColorSet{Base: ground, Hover: ground, Focus: ground, Click: ground, Border: inkOr(b.border, c.Thumb), BorderFocus: c.Accent},
		A11YCfg: gui.A11YCfg{A11YLabel: b.name, A11YDescription: b.more},
		OnTextChanged: func(text string, ctx gui.EventCtx) {
			lines := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
			switch {
			case b.rows > 0:
				b.change(text)
			case b.paste != nil && len(lines) > 1:
				b.paste(ctx.Window, lines)
			default:
				b.change(strings.Join(lines, ""))
			}
			ctx.Window.InvalidateLayout()
		},
		OnKeyDown: b.keys,
	}
	if b.rows > 0 {
		cfg.Mode, cfg.Scrollable, cfg.Sizing, cfg.Height = gui.InputMultiline, true, gui.FixedFixed, float32(b.rows)*look.Px(lineHeight)+inset(look.FieldPadY, look.FieldBorder)
	} else {
		cfg.OnEnter = func(ctx gui.EventCtx) {
			if ctx.Consume(); b.enter != nil {
				b.enter(ctx.Window)
			}
		}
	}
	return gui.Input(look.Typed(c, false, cfg))
}

func (k control) hint() string { return panelview.Clean(panelview.Or(k.f.Input.Placeholder, "")) }

// typed is a change of the text by the keyboard.
func (k control) typed(change func(d *panelview.Draft, text string)) func(string) {
	return func(text string) {
		d := k.f.Draft
		change(&d, text)
		k.f.Edit(d, true)
	}
}

func setText(d *panelview.Draft, text string) { d.Text = text }
func setPart(d *panelview.Draft, text string) { d.Part = text }
