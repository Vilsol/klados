package app

import (
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/shell"
)

func (a *App) openFilters(w *gui.Window) { a.pickFilter(w, a.sh.OpenFilters()) }

func (a *App) pickFilter(w *gui.Window, p *shell.FilterPicker) {
	a.openOverlay(w, overlay{kind: overFilters, filters: p})
}

func (a *App) hasFilter() bool {
	return a.listShown() && a.sh.OpenFilters().Query != ""
}

func (a *App) nameFilter(w *gui.Window) {
	p := a.sh.OpenFilters()
	p.Name()
	a.pickFilter(w, p)
}

// applyFilter leaves the box ready for another word.
func (a *App) applyFilter(w *gui.Window, f shell.Filter) {
	a.sh.List().Table.SetFilter(f.Query + " ")
	a.list.Changed(w)
	w.InvalidateLayout()
}

// ownFilter is the one of the user's own that the keys are at in the picker.
func (a *App) ownFilter() (shell.Filter, bool) {
	p := a.overlay.filters
	if a.overlay.kind != overFilters || p.Renamed != nil || p.Naming {
		return shell.Filter{}, false
	}
	rows := p.Rows(a.sh.Filters())
	if p.At >= len(rows) || rows[p.At].Save || !rows[p.At].Own {
		return shell.Filter{}, false
	}
	return rows[p.At].Filter, true
}

func (a *App) onOwnFilter() bool {
	_, ok := a.ownFilter()
	return ok
}

func (a *App) renameFilter(*gui.Window) {
	f, _ := a.ownFilter()
	a.overlay.filters.Rename(f)
}

func (a *App) deleteFilter(*gui.Window) {
	f, _ := a.ownFilter()
	a.sh.DeleteFilter(f)
}

// offerFilters are the commands of the palette for the saved filters.
func (a *App) offerFilters(w *gui.Window) []shell.Command {
	if !a.listShown() || a.stream() != nil {
		return nil
	}
	var out, own []shell.Command
	for _, f := range a.sh.Filters() {
		out = append(out, shell.Command{Title: f.Name, Detail: f.Query + "  ·  " + f.Kept(), Kind: "Filter", Do: func() { a.applyFilter(w, f) }})
		if f.Own {
			own = append(own,
				shell.Command{Title: "Rename the filter " + f.Name, Detail: f.Kept(), Kind: "Command", Do: func() {
					p := a.sh.OpenFilters()
					p.Rename(f)
					a.pickFilter(w, p)
				}},
				shell.Command{Title: "Delete the filter " + f.Name, Detail: f.Kept(), Kind: "Command", Do: func() { a.sh.DeleteFilter(f) }})
		}
	}
	return append(out, own...)
}

func (a *App) filters(w *gui.Window, c *look.Colors) gui.View {
	p := a.overlay.filters
	if !a.listShown() {
		return overBox("over:filters", "Saved filters", 460, c, look.Small("There is no list", c.Muted))
	}
	all := a.sh.Filters()
	found := p.Rows(all)
	p.Move(0, len(found))
	width, height := overSize(w, len(found))
	take := func(i int, w *gui.Window) {
		if p.Renamed != nil {
			if a.sh.RenameFilter(*p.Renamed, strings.TrimSpace(p.Text())) {
				p.Return()
			}
			return
		}
		if i >= len(found) {
			return
		}
		switch f := found[i]; {
		case !f.Save:
			a.closeOverlay(w)
			a.applyFilter(w, f.Filter)
		case !p.Naming:
			p.Name()
		case f.Name != "":
			a.sh.SaveFilter(f.Name, f.Query, f.Everywhere)
			a.closeOverlay(w)
		}
	}
	keys := a.pickerKeys(&p.Cursor, len(found), height)
	says, hint := "Find a saved filter", "Enter: use it  ·  "+a.hint([2]string{"rename-filter", "rename"}, [2]string{"delete-filter", "delete"})
	switch {
	case p.Renamed != nil:
		says, hint = "Another name for "+p.Renamed.Name, "Enter: rename  ·  Escape: leave it as it is"
		if name := strings.TrimSpace(p.Text()); a.sh.FilterTaken(*p.Renamed, name) {
			hint = "There is a filter " + name + " already"
		}
	case p.Naming:
		says, hint = "A name for the filter", "Saves  "+p.Query+"  in this client. Enter: save"
	case len(all) == 0 && p.Query == "":
		hint = "Nothing is saved for this kind. Type a filter above the list first, then save it here."
	}
	content := []gui.View{a.input(inputID, says, p.Text(), func(t string) {
		p.SetText(t)
		reveal(w, overList, 0)
	}, func(w *gui.Window) { take(p.At, w) }, func(k gui.KeyCode, w *gui.Window) bool {
		if k == gui.KeyEscape && p.Return() {
			return true
		}
		return keys(k, w)
	})}
	if len(found) > 0 {
		content = append(content, overRowsView(len(found), height, c, func(i int) string {
			return "f:" + found[i].Name + found[i].Kept() + strconv.FormatBool(found[i].Save)
		}, func(i int) gui.View {
			f := found[i]
			at := i == p.At
			line, label := a.filterLine(w, f, p.Naming, at, width, c)
			return overLine("over:row-"+strconv.Itoa(i), label, at, false, c, func(w *gui.Window) { take(i, w) }, line...)
		}))
	} else if p.Renamed == nil && len(all) > 0 {
		content = append(content, gui.Row(gui.ContainerCfg{Padding: gui.PadAll(10), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("No filter has that in it", c.Muted)}}))
	}
	return overBox("over:filters", "Saved filters", width, c, append(content, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.NewPadding(2, 10, 2, 10), SizeBorder: gui.NoBorder, Content: []gui.View{wrapped(hint, c.Muted, 11)},
	}))...)
}

// filterLine is what a row of the picker shows, and what it is called.
func (a *App) filterLine(w *gui.Window, f shell.FilterRow, naming, at bool, width float32, c *look.Colors) ([]gui.View, string) {
	switch {
	case f.Save && !naming:
		label := "Save the filter " + f.Query + " …"
		return []gui.View{look.Icon(gui.IconBookmark, c.Link, 13), look.Text(look.Cut(w, label, 13, false, width-70), c.Link, 13)}, label
	case f.Save:
		label, note := "Save for "+f.Kept(), ""
		if f.Replaces {
			note = "replaces the one of that name"
		}
		return []gui.View{look.Text(label, c.Fg, 13), look.Gap(), look.Text(note, c.Muted, 11)}, strings.TrimSuffix(label+", "+note, ", ")
	}
	kept := f.Kept()
	room := width - 60 - float32(len(kept))*6
	if at && f.Own {
		room -= 60
	}
	name := look.Cut(w, f.Name, 13, false, room*0.5)
	line := []gui.View{look.Text(name, c.Fg, 13), look.Text(look.Cut(w, f.Query, 11, false, room*0.5), c.Muted, 11), look.Gap(), look.Text(kept, c.Muted, 11)}
	if at && f.Own {
		line = append(line,
			look.Button{ID: "over:rename", Icon: gui.IconPencil, Says: "Rename " + f.Name, Bare: true, Do: a.renameFilter}.View(c),
			look.Button{ID: "over:delete", Icon: gui.IconTrash, Says: "Delete " + f.Name, Bare: true, Do: a.deleteFilter}.View(c))
	}
	return line, f.Name + ", " + f.Query + ", " + kept
}
