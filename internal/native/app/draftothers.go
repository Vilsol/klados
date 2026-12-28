package app

import (
	"fmt"
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/tmpl"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/visible"
)

const notSet = "not set"

// others says that fields of others would change, and takes an answer for all of
// the objects at once if there are several.
func (f *draft) others(c *look.Colors, says string) (out []gui.View) {
	if says != "" {
		out = append(out, live(draftID+"others", says, c.Tones[list.Warn].Text))
	}
	if asked := f.m.Asked(); f.m.Stage == manifest.Asking && len(asked) > 1 {
		all := fmt.Sprintf("All %d objects", len(asked))
		out = append(out, f.strip(append([]gui.View{look.Small(all+":", c.Muted)}, f.choose(c, "all-", all, asked)...)...))
	}
	return out
}

func (f *draft) choose(c *look.Colors, id, of string, items []*manifest.Item) (out []gui.View) {
	ids := map[manifest.Choice]string{manifest.LeaveObject: "object", manifest.LeaveFields: "leave", manifest.TakeFields: "take"}
	for _, a := range manifest.Answers(items) {
		out = append(out, look.Button{ID: draftID + id + ids[a.Choice], Label: a.Label, Says: of + ": " + a.Label, Hint: a.Then, On: a.Chosen, Off: a.Off, Do: func(*gui.Window) { f.m.Choose(a.Choice, items...) }}.View(c))
	}
	return out
}

// asks has the fields of an object that others manage, and what the user can say
// of them.
func (f *draft) asks(w *gui.Window, c *look.Colors, i *manifest.Item, fields []services.FieldConflict, width, height float32) []gui.View {
	return []gui.View{f.kept(0, gui.FillFit, 0,
		gui.Column(gui.ContainerCfg{Sizing: gui.FillFit, Color: c.Surface, Padding: look.Pad(look.SpaceM, look.TablePadX), Spacing: look.SpaceS.Gap(), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: []gui.View{
			f.strip(f.choose(c, "one-", i.Title(), []*manifest.Item{i})...),
			wrapped(manifest.Answers([]*manifest.Item{i})[i.Choice].Then, c.Muted, look.TextSmall.Set()),
		}}),
		fieldTable(w, c, i, fields, width, height),
		look.Rule(c),
	)}
}

// kept is a part of what is said of an object: a low window scrolls to the one
// with the keyboard.
func (f *draft) kept(part int, sizing gui.Sizing, least float32, content ...gui.View) gui.View {
	return gui.Column(gui.ContainerCfg{
		Sizing: sizing, MinHeight: least, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Content: content,
		AmendLayout: func(ctx gui.EventCtx) { look.RevealFocus(ctx.Window, ctx.Layout, &f.seen[part]) },
	})
}

// fieldTable has the values as they are and as they would be.
func fieldTable(w *gui.Window, c *look.Colors, i *manifest.Item, fields []services.FieldConflict, width, height float32) gui.View {
	column := width / 4
	text := func(text string, ink tmpl.Ink, columns float32) gui.View {
		return gui.Column(gui.ContainerCfg{
			Sizing: gui.FixedFit, Width: column * columns, Padding: look.Pad(look.TablePadY, look.TablePadX), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGridCell,
			Content: []gui.View{tmpl.Place{Window: w, Colors: c, Width: column*columns - 2*look.TablePadX.Px()}.Text(text, ink)},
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
		if why := manifest.Unshown(conflict); why != "" {
			cells, says = append(cells, text(why, muted, 2)), says+". "+why
		} else {
			now, is := of(conflict.From)
			then, becomes := of(conflict.To)
			cells, says = append(cells, is, becomes), says+", now "+now+", would become "+then
		}
		return row(draftID+"field-"+strconv.Itoa(n), says, cells...)
	}
	return gui.Column(gui.ContainerCfg{
		ID: draftID + "table", Sizing: gui.FillFit, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
		A11YRole: gui.AccessRoleGrid, A11YCfg: gui.A11YCfg{A11YLabel: "Fields of " + i.Title() + " that others manage"},
		Content: []gui.View{
			row(draftID+"heads", "Titles", text("Field", muted, 1), text("Managed by", muted, 1), text("Now", muted, 1), text("Would become", muted, 1)),
			look.Rule(c),
			gui.VirtualList(gui.VirtualListCfg{
				ID: draftID + "fields-" + strconv.Itoa(i.Line), Sizing: gui.FillFit, MaxHeight: height, ItemCount: len(fields), Colors: gui.ColorSet{Base: c.Bg, Border: c.Bg, BorderFocus: c.Accent}, Padding: gui.PaddingNone, SizeBorder: gui.BorderPx(1), Radius: gui.NoRadius,
				A11YCfg:  gui.A11YCfg{A11YLabel: "Fields"},
				ItemKey:  func(n int) string { return fmt.Sprint(i.Title(), n, fields[n]) },
				ItemView: func(n int, _ float32) gui.View { return line(n, fields[n]) },
			}),
		},
	})
}
