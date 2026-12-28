package tmpl

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/editor"
	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func (k control) text(at Place, rows int) gui.View {
	return k.box(at, textBox{id: k.id, name: k.name, more: k.more, text: k.f.Draft.Text, hint: k.hint(), rows: rows, change: k.typed(setText)})
}

// number is a text: what does not read as a number stays there to be seen. The
// arrows count.
func (k control) number(at Place) gui.View {
	c, in := at.Colors, k.f.Input
	step := panelview.Or(in.Step, 1)
	bump := func(w *gui.Window, steps float64) {
		from, err := strconv.ParseFloat(strings.TrimSpace(k.f.Draft.Text), 64)
		low, bounded := in.Min.(float64)
		to := from + steps*step
		if err != nil {
			if to = steps * step; bounded && steps > 0 {
				to = low
			}
		}
		if bounded {
			to = max(to, low)
		}
		if high, ok := in.Max.(float64); ok {
			to = min(to, high)
		}
		digits := max(decimals(step), decimals(from))
		k.typed(setText)(strconv.FormatFloat(to, 'f', digits, 64))
		w.InvalidateLayout()
	}
	keys := func(ctx gui.EventCtx) {
		if by, ok := map[gui.KeyCode]float64{gui.KeyUp: 1, gui.KeyDown: -1, gui.KeyPageUp: 10, gui.KeyPageDown: -10}[ctx.Event.KeyCode]; ok {
			ctx.Consume()
			bump(ctx.Window, by)
		}
	}
	box := func(at Place) gui.View {
		return k.box(at, textBox{id: k.id, name: k.name, more: k.more, text: k.f.Draft.Text, hint: k.hint(), change: k.typed(setText), keys: keys})
	}
	if k.f.Disabled() {
		return box(at)
	}
	// The arrow keys do the same, so these are for the pointer only.
	button := func(icon string, by float64) gui.View {
		return gui.Row(bare(gui.ContainerCfg{ID: k.id + ":" + icon, Sizing: gui.FixedFixed, Width: smallSide(), Height: smallSide(), Radius: look.ButtonRadius.Radius(), HAlign: gui.HAlignCenter, VAlign: gui.VAlignMiddle, Hover: gui.HoverStyle{Color: c.Hover, Cursor: gui.CursorPointingHand},
			Content: []gui.View{at.Icon(icon, "", look.IconMedium, c.Muted)}, OnClick: func(ctx gui.EventCtx) {
				ctx.Consume()
				bump(ctx.Window, by)
			}}))
	}
	return at.fit(look.SpaceXXS, box(at.In(at.Width-2*(smallSide()+look.SpaceXXS.Px()))), button("minus", -1), button("plus", 1))
}

func decimals(f float64) int {
	_, after, _ := strings.Cut(strconv.FormatFloat(f, 'f', -1, 64), ".")
	return min(len(after), 12)
}

var unitNames = map[string]string{
	"m": "m (thousandths)", "u": "u (millionths)", "n": "n (billionths)", "k": "k (1000)", "M": "M (1000²)", "G": "G (1000³)", "T": "T (1000⁴)", "P": "P (1000⁵)", "E": "E (1000⁶)",
	"Ki": "Ki (1024)", "Mi": "Mi (1024²)", "Gi": "Gi (1024³)", "Ti": "Ti (1024⁴)", "Pi": "Pi (1024⁵)", "Ei": "Ei (1024⁶)",
}

// quantity is a number and its unit, which can be typed with it.
func (k control) quantity(at Place) gui.View {
	kind := panelview.Or(k.f.Input.Unit, "")
	name := func(unit string) string {
		if unit != "" {
			return or(unitNames[unit], unit)
		}
		switch kind {
		case "cpu":
			return "cores"
		case "bytes":
			return "bytes"
		}
		return "no unit"
	}
	units := panelview.Units(kind)
	items := make([]choice, len(units))
	for i, u := range units {
		items[i] = choice{name: "u" + u, label: name(u), do: func(*gui.Window) {
			d := k.f.Draft
			d.Part = u
			k.f.Edit(d, false)
		}}
	}
	wide := min(at.Width*0.55, look.Px(170))
	c, off := at.Colors, k.f.Disabled()
	unit := Press{ID: k.id + "-unit", Role: gui.AccessRoleCombobox, Says: "Unit of " + k.name, Tells: strings.TrimSpace(name(k.f.Draft.Part) + " " + k.more), Off: off, Border: k.border(c), Color: c.Bg, Hot: c.Bg, Radius: look.FieldRadius.Px(), Edge: look.FieldBorder, Sizing: gui.FixedFit, Width: wide, Padding: gui.NewPadding(look.FieldPadY.Px(), look.SpaceM.Px(), look.FieldPadY.Px(), look.FieldPadX.Px()), Left: true}
	if off {
		unit.Color = c.Surface
	}
	in := at.In(wide - look.FieldPadX.Px() - look.SpaceM.Px() - 2*look.FieldBorder.Set() - look.IconLarge.Px() - look.SpaceS.Px())
	return at.row(look.SpaceM,
		k.box(at.In(at.Width-wide-look.SpaceM.Px()), textBox{id: k.id, name: k.name, more: k.more, text: k.f.Draft.Text, hint: k.hint(), change: k.typed(setText)}),
		at.menu(unit, items, in.sized(in.Width, in.Silent(name(k.f.Draft.Part), Ink{Size: medium()}, false)), at.Icon("chevron-down", "", look.IconLarge, c.Muted)))
}

// datetime is a date and a time of the user's clock, in two lines of text. The
// arrows go a day or a minute on.
func (k control) datetime(at Place) gui.View {
	bump := func(layout string, step time.Duration, text string, set func(*panelview.Draft, string)) func(gui.EventCtx) {
		return func(ctx gui.EventCtx) {
			by, ok := map[gui.KeyCode]time.Duration{gui.KeyUp: 1, gui.KeyDown: -1, gui.KeyPageUp: 30, gui.KeyPageDown: -30}[ctx.Event.KeyCode]
			if !ok || k.f.Disabled() {
				return
			}
			ctx.Consume()
			from, err := time.Parse(layout, strings.TrimSpace(text))
			if err != nil {
				from, by = at.Now().Local(), 0
			}
			k.typed(set)(from.Add(by * step).Format(layout))
			ctx.Window.InvalidateLayout()
		}
	}
	d := k.f.Draft
	date := textBox{id: k.id, name: k.name, more: k.more, text: d.Text, hint: "YYYY-MM-DD", mono: true, change: k.typed(setText), keys: bump(time.DateOnly, 24*time.Hour, d.Text, setText)}
	width := min(at.Width, look.Px(130))
	if panelview.Or(k.f.Input.DateOnly, false) {
		return k.box(at.In(width), date)
	}
	date.name += ": date"
	clock := textBox{id: k.id + "-time", name: k.name + ": time", more: k.more, text: d.Part, hint: "HH:MM", mono: true, change: k.typed(setPart), keys: bump("15:04", time.Minute, d.Part, setPart)}
	day, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(d.Text), time.Local)
	if err != nil {
		day = at.Now().Local()
	}
	zone := day.Format("MST, UTC-07:00")
	if name, offset, _ := strings.Cut(zone, ", "); strings.ContainsAny(name, "+-0123456789") {
		zone = offset
	}
	return gui.Column(bare(gui.ContainerCfg{Spacing: look.SpaceXS.Gap(), Content: []gui.View{
		at.fit(look.SpaceM, k.box(at.In(width), date), k.box(at.In(look.Px(90)), clock)), at.Text(zone, Ink{Color: at.Colors.Muted}),
	}}))
}

// codeBox is the editor of a code input, over the text that it shows.
type codeBox struct {
	*editor.Editor
	text string
}

// An editor is as high as its text, between these.
const minEditorRows, maxEditorRows = 6, 20

// code is klados' editor for YAML and JSON. Another text, and one to hide, is
// typed into a plain field.
func (k control) code(at Place) gui.View {
	f, v := k.f, k.v
	if lang := panelview.Or(f.Input.Language, ""); lang == "text" || panelview.Or(f.Input.Sensitive, false) {
		return k.box(at, textBox{id: k.id, name: k.name, more: k.more, text: f.Draft.Text, hint: k.hint(), mono: true, rows: 10, change: k.typed(setText)})
	}
	b := v.codes[f.ID]
	if b == nil || b.text != f.Draft.Text {
		b = &codeBox{text: f.Draft.Text}
		b.Editor = editor.New(core.NewSession(f.Draft.Text), editor.Options{ID: k.id, Label: k.name, OnEdit: func() {
			b.text = b.S.Doc.Text().String()
			k.f.Edit(panelview.Draft{Text: b.text}, true)
			at.Window.InvalidateLayout()
		}})
		v.codes[f.ID] = b
	}
	if on := !f.Disabled(); on != b.Editable() {
		b.SetEditable(at.Window, on)
	}
	rows := min(max(b.S.Doc.Text().Lines()+1, minEditorRows), maxEditorRows)
	border := k.border(at.Colors)
	if at.Window.IsFocus(k.id) {
		border = at.Colors.Accent
	}
	return gui.Column(bare(gui.ContainerCfg{
		Sizing: gui.FixedFixed, Width: at.Width, Height: float32(rows)*look.Px(lineHeight) + look.CodeFoot.Px() + look.BarSize.Px(), SizeBorder: look.FieldBorder.Border(), ColorBorder: border, Radius: look.FieldRadius.Radius(), Clip: true, Padding: gui.PadAll(1),
		Content: []gui.View{stated{b.View(at.Window), k.states()}},
	}))
}

// file is a button that asks for one, and the name of the one there is.
func (k control) file(at Place) gui.View {
	c, f, v := at.Colors, k.f, k.v
	choose := v.p.opt.Sources.File
	off := f.Reason()
	if choose == nil {
		off = "No file can be chosen here"
	}
	label := "Choose a file…"
	if f.Draft.File != nil {
		label = "Choose another file…"
	}
	press := Press{ID: k.id, Role: gui.AccessRoleButton, Says: label, Tells: strings.TrimSpace(off + " " + k.name + ". " + k.more), State: k.states(), Off: off != "" || f.Disabled(), Border: k.border(c), Hot: c.Hover, Radius: look.LargeButtonRadius.Px(), Edge: look.LargeButtonBorder, Padding: look.Pad(look.LargeButtonPadY, look.LargeButtonPadX), Do: func(w *gui.Window) {
		in := f.Input
		choose(w, in.Accept, panelview.MaxFile(in), func(name string, data []byte, err error) {
			if v.gone || name == "" && err == nil {
				return
			}
			file, why := (*panelview.File)(nil), ""
			if err != nil {
				why = "The file could not be read: " + panelview.Plain(err.Error())
			} else {
				file, why = panelview.ReadFile(in, name, data)
			}
			if delete(v.files, f.ID); why != "" {
				v.files[f.ID] = why // the one chosen before stays
				v.p.sighted = ""    // the field grew
			} else {
				f.Edit(panelview.Draft{File: file}, false)
			}
			w.InvalidateLayout()
		})
	}}
	line := []gui.View{press.View(at, at.Silent(label, Ink{Size: medium()}, false))}
	room := at.Width - at.width(label, at.style(Ink{Size: medium()})) - inset(look.LargeButtonPadX, look.LargeButtonBorder) - look.SpaceM.Px()
	if file := f.Draft.File; file != nil {
		in := at.In(max(room-smallSide()-look.SpaceM.Px(), look.Px(60)))
		text := panelview.Plain(file.Name) + ", " + list.Count(file.Size) + " bytes"
		line = append(line, in.sized(in.Width, in.Line(text, Ink{Size: medium()}, "")))
		if !f.Disabled() {
			line = append(line, Press{ID: k.id + "-clear", Role: gui.AccessRoleButton, Says: "Remove the file of " + k.name, Sizing: gui.FixedFixed, Width: smallSide(), Height: smallSide(), Radius: look.ButtonRadius.Px(), Hot: c.Hover, Do: func(w *gui.Window) {
				f.Edit(panelview.Draft{}, false)
				w.SetFocus(k.id)
				w.InvalidateLayout()
			}}.View(at, at.Icon("x", "", look.IconMedium, c.Muted)))
		}
	}
	out := []gui.View{at.row(look.SpaceM, line...)}
	if why := v.files[f.ID]; why != "" {
		out = append(out, at.live(k.id+"-refused", why, c.Bad))
	}
	if f.Draft.File == nil {
		hint := "At most " + size(panelview.MaxFile(f.Input))
		if len(f.Input.Accept) > 0 {
			hint = panelview.Head(panelview.Plain(strings.Join(f.Input.Accept, ", ")), 200) + ", at most " + size(panelview.MaxFile(f.Input))
		}
		out = append(out, at.Text(hint, Ink{Color: c.Muted}))
	}
	return at.column(look.SpaceXS, out...)
}

func size(bytes int) string {
	const mebi = 1 << 20
	if bytes >= mebi {
		return strconv.FormatFloat(math.Round(float64(bytes)/mebi*10)/10, 'f', -1, 64) + " MiB"
	}
	return list.Count(bytes) + " bytes"
}
