package tmpl

import (
	"fmt"
	"slices"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

func init() {
	Register("actions", func(at Place, b *panelview.Block) gui.View {
		d := b.V.(*model.BlockActions)
		return at.actions(actionBar{
			id: at.ID(b.Key), actions: d.Actions, inline: 3, end: panelview.Or(d.Align, "") == model.BlockActionsAlignEnd, more: "More actions",
		})
	})
}

// actionBar is actions in a row: the first few as buttons, a primary one before
// the others, the rest in a menu.
type actionBar struct {
	id      string
	actions []model.Action
	inline  int
	// small is for the rows of a table or a list, on one line.
	small bool
	end   bool
	more  string // the name of the menu
	// blocked is why none of them can run.
	blocked string
	// row of a view table that they are for, and menu what opens its menu, which
	// has all of them: these buttons are no stops of the Tab key, and leave the
	// keyboard to home.
	row *services.ActionRow
	// rows are those that a bulk action is for.
	rows func() []services.ActionRow
	menu func(*gui.Window)
	home string
}

// shown are the actions that something here runs, in their order.
func (at Place) shown(actions []model.Action) []*model.Action {
	var first, rest []*model.Action
	for i := range actions {
		a := &actions[i]
		switch {
		case !at.Panel.actions.Can(a):
		case panelview.Or(a.Intent, "") == model.ActionIntentPrimary:
			first = append(first, a)
		default:
			rest = append(rest, a)
		}
	}
	return append(first, rest...)
}

func (b actionBar) run(run *panelview.Actions, a *model.Action) {
	if b.rows != nil {
		if rows := b.rows(); len(rows) > 0 {
			run.RunRows(a, rows)
		}
		return
	}
	run.RunRow(a, b.row)
}

// off is why an action cannot be run, "" if it can.
func (b actionBar) off(at Place, a *model.Action) string {
	if why := at.Panel.actions.Off(a); why != "" {
		return why
	}
	return b.blocked
}

func (b actionBar) ink() Ink {
	if b.small {
		return Ink{Size: small}
	}
	return Ink{Size: medium}
}

// width is that of a button.
func (b actionBar) width(at Place, a *model.Action) float32 {
	w := at.width(title(&a.Label), at.style(b.ink())) + 1 + 26
	if b.small {
		w -= 8
	}
	if panelview.Or(a.Icon, "") != "" || at.Panel.actions.RunningRow(a, b.row) {
		w += 20
	}
	return min(w, at.Width)
}

const moreWidthSmall = 26

// room is what the bar takes on one line.
func (b actionBar) room(at Place) float32 {
	shown := at.shown(b.actions)
	all := float32(0)
	for _, a := range shown[:min(len(shown), b.inline)] {
		all += b.width(at, a) + 8
	}
	if len(shown) > b.inline {
		all += moreWidthSmall + 8
	}
	return max(all-8, 0)
}

func (at Place) actions(b actionBar) gui.View {
	c, run := at.Colors, at.Panel.actions
	shown := at.shown(b.actions)
	if len(shown) == 0 {
		return at.fit(0)
	}
	names := panelview.Names(len(shown), func(i int) string { return string(shown[i].K) })
	stops := []string{}
	var lines [][]gui.View
	used := at.Width + 1
	put := func(view gui.View, width float32) {
		if used+8+width > at.Width && !(b.small && len(lines) > 0) {
			lines, used = append(lines, nil), -8
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], view)
		used += 8 + width
	}
	for i, a := range shown[:min(len(shown), b.inline)] {
		id := b.id + ":" + names[i]
		stops = append(stops, id)
		put(b.button(at, id, a), b.width(at, a))
	}
	if len(shown) > b.inline && b.menu != nil {
		put(Press{
			ID: b.id + ":more", Role: gui.AccessRoleButton, Says: panelview.Head(panelview.Plain(b.more), 200), Border: c.Border, Hot: c.Hover, Radius: 4, Sizing: gui.FixedFixed, Width: moreWidthSmall, Height: 24, Skip: true, Do: b.menu,
		}.View(at, at.svg(ellipsisIcon, "", 14, c.Fg)), moreWidthSmall)
	} else if len(shown) > b.inline {
		rest := shown[b.inline:]
		items := make([]choice, len(rest))
		busy := false
		for i, a := range rest {
			busy = busy || run.Running(a)
			items[i] = choice{
				name: names[b.inline+i], label: title(&a.Label), icon: panelview.Or(a.Icon, ""), off: b.off(at, a), hint: panelview.ChangesAtOnce(a), busy: run.Running(a),
				danger: panelview.Or(a.Intent, "") == model.ActionIntentDanger, do: func(*gui.Window) { b.run(run, a) },
			}
		}
		press := Press{ID: b.id + ":more", Role: gui.AccessRoleButton, Says: panelview.Head(panelview.Plain(b.more), 200), Border: c.Border, Hot: c.Hover, Radius: 4, Padding: gui.NewPadding(6, 12, 6, 12)}
		sign := at.svg(ellipsisIcon, "", 14, c.Fg)
		if busy {
			press.State, sign = gui.AccessStateBusy, at.spinner(14, c.Fg)
		}
		content, width := []gui.View{sign}, float32(moreWidthSmall)
		if b.small {
			press.Sizing, press.Width, press.Height, press.Padding = gui.FixedFixed, moreWidthSmall, 24, gui.PaddingNone
		} else {
			content, width = append(content, at.Silent("More", b.ink(), false)), at.width("More", at.style(b.ink()))+45
		}
		stops = append(stops, press.ID)
		put(at.menu(press, items, content...), width)
	}
	if b.menu == nil {
		at.keep(b.id, stops)
	}
	align, sizing := gui.HAlignLeft, gui.FitFit
	if b.end {
		align, sizing = gui.HAlignRight, gui.FillFit
	}
	rows := make([]gui.View, len(lines))
	for i, line := range lines {
		rows[i] = gui.Row(bare(gui.ContainerCfg{Sizing: sizing, Spacing: gui.SpacingPx(8), HAlign: align, VAlign: gui.VAlignMiddle, Content: line}))
	}
	return gui.Column(bare(gui.ContainerCfg{Sizing: sizing, Spacing: gui.SpacingPx(8), Content: rows}))
}

// button is one action. Off or running it keeps its place for the keyboard: the
// reason can be read there, and the focus is not lost.
func (b actionBar) button(at Place, id string, a *model.Action) gui.View {
	c, run := at.Colors, at.Panel.actions
	off, busy := b.off(at, a), run.RunningRow(a, b.row)
	press := Press{
		ID: id, Role: gui.AccessRoleButton, Says: panelview.Clean(title(&a.Label)), More: or(off, panelview.ChangesAtOnce(a)), Off: off != "" || busy, Radius: 4, Border: c.Border, Hot: c.Hover, Gap: 6,
		Padding: gui.NewPadding(6, 12, 6, 12), Skip: b.menu != nil, Do: func(w *gui.Window) {
			if b.home != "" {
				w.SetFocus(b.home)
			}
			b.run(run, a)
		},
	}
	ink := b.ink()
	ink.Color = c.Fg
	switch intent := panelview.Or(a.Intent, ""); {
	case off != "":
		ink.Color, press.Hot = c.Muted, gui.Color{}
	case intent == model.ActionIntentPrimary:
		ink.Color, press.Color, press.Border, press.Hot = look.White, c.Fill, c.Fill, c.FillHot
	case intent == model.ActionIntentDanger:
		tone := c.Tones[list.Bad]
		ink.Color, press.Border, press.Hot = tone.Text, tone.Line, tone.Fill
	}
	size := float32(14)
	if b.small {
		size, press.Padding = 12, gui.NewPadding(4, 8, 4, 8)
	}
	var content []gui.View
	room := b.width(at, a) - press.Padding.Left - press.Padding.Right - 2
	icon := panelview.Or(a.Icon, "")
	if icon != "" || busy {
		room -= 20
	}
	if busy {
		press.State = gui.AccessStateBusy
		content = append(content, at.spinner(size, ink.Color))
	} else if icon != "" {
		content = append(content, at.Icon(icon, "", size, ink.Color))
	}
	in := at.In(room)
	return press.View(at, append(content, in.sized(in.Width, in.Silent(title(&a.Label), ink, !b.small)))...)
}

// spinner turns while something runs, and rests while the user is asked about
// something: that may take them long.
func (at Place) spinner(size float32, color gui.Color) gui.View {
	const step = 125 * time.Millisecond
	if at.Panel.actions.Asking() == nil {
		at.Until(at.Now().Truncate(step).Add(step))
	}
	turn := at.Now().UnixMilli() / step.Milliseconds() % 8 * 45
	return at.svg(fmt.Sprintf(`<g transform="rotate(%d 12 12)"><path d="M21 12a9 9 0 1 1-6.219-8.56"/></g>`, turn), "", size, color)
}

// keep holds the place of the keyboard when an update takes away the stop of a
// group that has it, as Suspend goes when Resume comes: what stands there next
// gets it.
func (at Place) keep(group string, stops []string) {
	p := at.Panel
	was, focus := p.stops[group], at.Window.FocusID()
	if i := slices.Index(was.ids, focus); i >= 0 && !slices.Contains(stops, focus) && len(stops) > 0 {
		next := stops[min(i, len(stops)-1)]
		at.Window.QueueCommand(func(w *gui.Window) {
			w.SetFocus(next)
			w.InvalidateLayout()
		})
	}
	p.stops[group] = kept{stops, p.frame}
}

type kept struct {
	ids   []string
	frame uint64
}
