package tmpl

import (
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// More of a list than there is at first (PLUGIN_UI.md 4.2.1): the window asks
// the host for a number of entries, and draws what it gets.

// wish is what the user asked for of a list.
type wish struct {
	from, next int // how many there were, and are to be
	landed     bool
}

// ask is what a button for more of the list k does.
func (at Place) ask(k string, shown, next int) func(*gui.Window) {
	p, do := at.Panel, at.Handlers().SelectTab
	return func(w *gui.Window) {
		if last := p.wishes[k]; last == nil || last.next < next {
			p.wishes[k] = &wish{from: shown, next: next}
			do(k, strconv.Itoa(next))
			w.InvalidateLayout()
		}
	}
}

// more says how many entries of the list k are not drawn besides those shown,
// and offers those that the host would give. note says what else follows from it.
func (at Place) more(k, id string, shown int, more, next *int, note string) []gui.View {
	wish, left, to := at.Panel.wishes[k], panelview.Or(more, 0), panelview.Or(next, 0)
	id += ":more"
	muted := Ink{Color: at.Colors.Muted}
	switch {
	case left > 0 && to > 0 && at.Handlers().SelectTab != nil:
		press := Press{ID: id, Role: gui.AccessRoleButton, Says: "Show " + list.Count(to-shown) + " more", Padding: gui.NewPadding(3, 0, 3, 0), Do: at.ask(k, shown, to)}
		if wish != nil && wish.next >= to {
			press.State = gui.AccessStateBusy
		}
		if to-shown < left {
			note = "of " + list.Count(left) + note
		}
		line := []gui.View{press.View(at, at.Silent(press.Says, Ink{Color: at.Colors.Link}, false))}
		if note != "" {
			line = append(line, at.fitted(note, muted))
		}
		return []gui.View{at.wrap(4, line...)}
	case left > 0:
		return []gui.View{at.Text(list.Count(left)+" more not shown"+note, muted)}
	case wish != nil:
		// The button went with the last of them: who used it goes on from here.
		all := "All " + list.Count(shown) + " are shown"
		return []gui.View{at.stop(id, at.Window.IsFocus(id), gui.ContainerCfg{A11YRole: gui.AccessRoleStaticText, A11YCfg: gui.A11YCfg{A11YLabel: all}}, at.Silent(all, muted, false))}
	}
	return nil
}

// seam is the first of the entries that came because the user asked for more, -1
// for none. The button is below them now, so the keyboard goes from there to
// that entry (began), where the reader is.
func (at Place) seam(k, id string, shown int) int {
	wish := at.Panel.wishes[k]
	if wish == nil || shown <= wish.from {
		return -1
	}
	switch at.Window.FocusID() {
	case id + ":more":
		if wish.landed {
			return -1
		}
		wish.landed = true
		at.Window.QueueCommand(func(w *gui.Window) {
			w.SetFocus(id + ":seam")
			w.InvalidateLayout()
		})
	case id + ":seam":
	default:
		return -1
	}
	return wish.from
}

// began is the entry of a seam: a stop for the keyboard for as long as it is
// there.
func (at Place) began(k, id string, shown int, sizing gui.Sizing, view gui.View) gui.View {
	from := at.Panel.wishes[k].from
	return gui.Row(bare(gui.ContainerCfg{
		ID: id + ":seam", Sizing: sizing, Focusable: true, AmendLayout: at.outline(id + ":seam"), Content: []gui.View{view},
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: list.Count(shown-from) + " more, from here on"},
	}))
}
