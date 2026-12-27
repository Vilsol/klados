package tmpl

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// maxEntries bounds the rows that are drawn, whatever the model says.
const maxEntries = 100

func (v *formView) rowID(f *panelview.Field, n int, part string) string {
	return fmt.Sprintf("%s:input-%d-%s", v.place(f.ID), n, part)
}

// entries are the rows of a keyValue or a stringList. An empty one is nothing.
func (k control) entries(at Place) gui.View {
	c, f, v := at.Colors, k.f, k.v
	pairs := f.Input.Type == model.InputTypeKeyValue
	rows, off := f.Draft.Rows, f.Disabled()
	_, wrong := f.Shown()
	what := "item"
	if pairs {
		what = "entry"
	}
	set := func(rows []panelview.Entry, typed bool) { f.Edit(panelview.Draft{Rows: rows}, typed) }
	first := func(n int) string {
		if pairs {
			return v.rowID(f, n, "key")
		}
		return v.rowID(f, n, "value")
	}
	add := func(w *gui.Window, after int) {
		row := v.form.NewEntry("", "")
		set(slices.Insert(slices.Clone(rows), after, row), true)
		w.SetFocus(first(row.N))
		w.InvalidateLayout()
	}
	button := smallSide()
	var out []gui.View
	for i, r := range rows[:min(len(rows), maxEntries)] {
		change := func(edit func(*panelview.Entry, string)) func(string) {
			return func(text string) {
				now := slices.Clone(rows)
				edit(&now[i], text)
				set(now, true)
			}
		}
		next := func(w *gui.Window) {
			switch {
			case i+1 < len(rows):
				w.SetFocus(first(rows[i+1].N))
			case r.Key != "" || r.Value != "":
				add(w, i+1)
			case v.enter != nil:
				v.enter(w)
			}
			w.InvalidateLayout()
		}
		paste := func(w *gui.Window, lines []string) {
			now := slices.Delete(slices.Clone(rows), i, i+1)
			for at, line := range lines[:min(len(lines), max(maxEntries-len(now), 0))] {
				row := v.form.NewEntry("", strings.TrimSpace(line))
				if pairs {
					row.Key, row.Value = pairOf(line)
				}
				now = slices.Insert(now, i+at, row)
				w.SetFocus(v.rowID(f, row.N, "value"))
			}
			set(now, false)
		}
		of := k
		of.bad = k.bad && (wrong == 0 || wrong == r.N)
		more := ""
		if of.bad {
			more = k.more
		}
		part := func(at Place, name, part, text string, mask bool, change func(string), enter func(*gui.Window)) gui.View {
			of := of
			of.mask = mask
			return of.box(at, textBox{id: v.rowID(f, r.N, part), name: fmt.Sprintf("%s %d", name, i+1), more: more, text: text, hint: name, change: change, paste: paste, enter: enter})
		}
		room := at.Width
		if !off {
			room -= button + look.SpaceXS.Px()
		}
		label := or(r.Key, r.Value)
		if k.mask || panelview.Or(f.Input.Sensitive, false) && !pairs {
			label = ""
		}
		var line []gui.View
		if pairs {
			half := (room - look.SpaceXS.Px()) / 2
			line = append(line, part(at.In(half), "Key", "key", r.Key, false, change(func(e *panelview.Entry, s string) { e.Key = s }), func(w *gui.Window) {
				w.SetFocus(v.rowID(f, r.N, "value"))
				w.InvalidateLayout()
			}), part(at.In(room-look.SpaceXS.Px()-half), "Value", "value", r.Value, k.mask, change(func(e *panelview.Entry, s string) { e.Value = s }), next))
		} else {
			line = append(line, part(at.In(room), "Item", "value", r.Value, k.mask, change(func(e *panelview.Entry, s string) { e.Value = s }), next))
		}
		if !off {
			line = append(line, Press{
				ID: v.rowID(f, r.N, "remove"), Role: gui.AccessRoleButton, Says: "Remove " + or(panelview.Plain(panelview.Head(label, 80)), fmt.Sprintf("%s %d", what, i+1)), Sizing: gui.FixedFixed, Width: button, Height: button, Radius: look.ButtonRadius.Px(), Hot: c.Hover,
				Do: func(w *gui.Window) {
					set(slices.Delete(slices.Clone(rows), i, i+1), false)
					to := k.id
					if len(rows) > 1 {
						to = first(rows[(i+1)%len(rows)].N)
					}
					w.SetFocus(to)
					w.InvalidateLayout()
				},
			}.View(at, at.Icon("x", "", look.IconMedium, c.Muted)))
		}
		out = append(out, at.row(look.SpaceXS, line...))
	}
	if len(rows) > maxEntries {
		out = append(out, at.Text(fmt.Sprintf("%d more are not shown", len(rows)-maxEntries), Ink{Color: c.Muted}))
	}
	if len(rows) > 0 {
		v.first[f.ID] = first(rows[0].N)
	}
	press := Press{ID: k.id, Role: gui.AccessRoleButton, Says: "Add " + what + " to " + k.name, Tells: k.more, Off: off, Border: c.Border, Hot: c.Hover, Radius: look.ButtonRadius.Px(), Edge: look.ButtonBorder, Padding: look.Pad(look.ButtonPadY, look.ButtonPadX), Do: func(w *gui.Window) { add(w, len(rows)) }}
	ink := Ink{Color: c.Fg}
	if off {
		ink.Color, press.Hot = c.Muted, gui.Color{}
	}
	out = append(out, at.fit(none, press.View(at, at.Icon("plus", "", look.IconSmall, ink.Color), at.Silent("Add "+what, ink, false))))
	return at.group(gui.ContainerCfg{Spacing: look.SpaceXS.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: k.name}}, out...)
}

// pairOf reads a line that was pasted: "key: value" or "key=value".
func pairOf(line string) (key, value string) {
	at := strings.IndexAny(line, "=:")
	if at < 0 {
		return line, ""
	}
	return strings.TrimSpace(line[:at]), strings.Trim(strings.TrimSpace(line[at+1:]), `"'`)
}
