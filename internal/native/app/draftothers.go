package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/visible"
)

const (
	takeOver = "Take over fields that others manage?"
	notSet   = "not set"
	differ   = "They differ. "
	unshown  = "The values are not shown."
	unnamed  = "Only another version of the kind has this field, so it can be taken over, and not left out. To leave it as it is, cancel, and remove what stands for it from the text."
)

// answers are what the user can say of fields that others manage. The words are
// those of ApplyConflicts.svelte and FieldConflicts.svelte: change both.
var answers = []struct {
	is              manifest.Choice
	id, label, then string
}{
	{manifest.LeaveObject, "object", "Leave the object out", "Nothing of the object is sent."},
	{manifest.LeaveFields, "leave", "Leave those fields out", "Left out, these fields stay as they are and the rest is applied."},
	{manifest.TakeFields, "take", "Take them over", "Taken over, they are klados' own, and who managed them may still change them back."},
}

// others says that fields of others would change, and takes an answer for all of
// the objects at once if there are several.
func (f *draft) others(c *look.Colors) []gui.View {
	asked := f.m.Asked()
	var out []gui.View
	says := ""
	if n := f.m.AskedAgain(); n > 0 {
		says = objects(n) + " not sent yet, as something changed since you were asked. "
	}
	if len(asked) > 0 {
		fields := 0
		for _, i := range asked {
			fields += i.Count()
		}
		says += "Applying this to " + f.cluster + " would change " + counted(fields, "field") + " of " + objects(len(asked)) + " that others manage, such as an autoscaler or another tool."
	}
	if says != "" {
		out = append(out, live(draftID+"others", strings.TrimSpace(says), c.Tones[list.Warn].Text))
	}
	if len(asked) > 1 {
		all := fmt.Sprintf("All %d objects", len(asked))
		out = append(out, f.strip(append([]gui.View{look.Small(all+":", c.Muted)}, f.choose(c, "all-", all, asked)...)...))
	}
	return out
}

func (f *draft) choose(c *look.Colors, id, of string, items []*manifest.Item) (out []gui.View) {
	for _, a := range answers {
		on, off := true, ""
		for _, i := range items {
			if on = on && i.Choice == a.is; a.is == manifest.LeaveFields && i.Unnamed() {
				off = unnamed
			}
		}
		label := a.label
		if a.is == manifest.LeaveObject && len(items) > 1 {
			label = "Leave the objects out"
		}
		out = append(out, look.Button{ID: draftID + id + a.id, Label: label, Says: of + ": " + label, Hint: a.then, On: on, Off: off, Do: func(*gui.Window) { f.m.Choose(a.is, items...) }}.View(c))
	}
	return out
}

// asks has the fields of an object that others manage, and what the user can say
// of them.
func (f *draft) asks(w *gui.Window, c *look.Colors, i *manifest.Item, width, height float32) []gui.View {
	return []gui.View{f.kept(0, gui.FillFit, 0,
		gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Color: c.Surface, Padding: gui.NewPadding(8, 10, 8, 10), Spacing: gui.SpacingPx(6), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Content: []gui.View{
			f.strip(f.choose(c, "one-", i.Title(), []*manifest.Item{i})...),
			wrapped(answers[i.Choice].then, c.Muted, 12),
		}}),
		fieldTable(w, c, i, width, height),
		look.Rule(c),
	)}
}

// kept is a part of what is said of an object: a low window scrolls to the one
// with the keyboard.
func (f *draft) kept(part int, sizing gui.Sizing, least float32, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing: sizing, MinHeight: least, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Content: content,
		AmendLayout: func(ctx gui.EventCtx) { look.RevealFocus(ctx.Window, ctx.Layout, &f.seen[part]) },
	})
}

// fieldTable has the values as they are and as they would be.
func fieldTable(w *gui.Window, c *look.Colors, i *manifest.Item, width, height float32) gui.View {
	column := width / 4
	text := func(text string, ink tmpl.Ink, columns float32) gui.View {
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: column * columns, Padding: gui.NewPadding(4, 6, 4, 10), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGridCell,
			Content: []gui.View{tmpl.Place{Window: w, Colors: c, Width: column*columns - 16}.Text(text, ink)},
		})
	}
	row := func(id, says string, cells ...gui.View) gui.View {
		return gui.Row(gui.ContainerCfg{ID: id, Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: cells})
	}
	muted, mono := tmpl.Ink{Color: c.Muted}, tmpl.Ink{Mono: true}
	of := func(value string) (string, gui.View) {
		if value == "" {
			return notSet, text(notSet, muted, 1)
		}
		value = visible.Name(value)
		return value, text(value, mono, 1)
	}
	line := func(n int, conflict services.FieldConflict) gui.View {
		field, manager := visible.Name(conflict.Field), visible.Name(conflict.Manager)
		cells, says := []gui.View{text(field, mono, 1), text(manager, tmpl.Ink{}, 1)}, field+", managed by "+manager
		if conflict.Hidden {
			why := differ + unshown
			if conflict.Unnamed {
				why = differ + unnamed
			}
			cells, says = append(cells, text(why, muted, 2)), says+". "+why
		} else {
			now, is := of(conflict.From)
			then, becomes := of(conflict.To)
			cells, says = append(cells, is, becomes), says+", now "+now+", would become "+then
		}
		return row(draftID+"field-"+strconv.Itoa(n), says, cells...)
	}
	fields := i.Fields()
	return gui.Column(gui.ContainerCfg{
		ID: draftID + "table", Sizing: gui.FillFit, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
		A11YRole: gui.AccessRoleGrid, A11YCfg: gui.A11YCfg{A11YLabel: "Fields of " + i.Title() + " that others manage"},
		Content: []gui.View{
			row(draftID+"heads", "Titles", text("Field", muted, 1), text("Managed by", muted, 1), text("Now", muted, 1), text("Would become", muted, 1)),
			look.Rule(c),
			gui.VirtualList(gui.VirtualListCfg{
				ID: draftID + "fields-" + strconv.Itoa(i.Line), Sizing: gui.FillFit, MaxHeight: height, ItemCount: len(fields), Colors: gui.ColorSet{Base: c.Bg, Border: c.Bg, BorderFocus: c.Accent}, Padding: gui.PaddingNone, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(0),
				A11YCfg:  gui.A11YCfg{A11YLabel: "Fields"},
				ItemKey:  func(n int) string { return fmt.Sprint(i.Title(), n, fields[n]) },
				ItemView: func(n int, _ float32) gui.View { return line(n, fields[n]) },
			}),
		},
	})
}
