package app

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/ui/panelview"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	actID   = "object:act-"
	actMore = actID + ":more"
	// failedFor is how long a toast says what went wrong.
	failedFor = 15 * time.Second
)

// toolbar has the actions of an object. Those that there is no room for are in
// a menu at its end, but for the last, which deletes.
func (a *App) toolbar(w *gui.Window, c *look.Colors, p *page, width float32) []gui.View {
	all := a.sh.Actions(p.o)
	theirs := map[string]offered{}
	for _, slot := range a.pluginActs(p.o) {
		for _, o := range slot.offers() {
			act := shell.Action{Name: strings.ReplaceAll(slot.id, ":", "-"), Label: o.label, Off: o.off}
			theirs[act.Name] = o
			at := slices.IndexFunc(all, func(a shell.Action) bool { return a.Deletes })
			if at < 0 {
				at = len(all)
			}
			all = slices.Insert(all, at, act)
		}
	}
	if len(all) == 0 {
		return nil
	}
	why, says := a.sh.Off(p.o), ""
	if why != "" {
		says = "Not possible: " + why
	}
	if ch := a.doingTo(p.o); ch != nil {
		says = ch.Doing() + "…"
		why = says
		for i := range all {
			all[i].Off = why
		}
	}

	do := func(w *gui.Window, act shell.Action) {
		if o, ok := theirs[act.Name]; !ok {
			a.act(w, p, act)
		} else if o.act != nil {
			o.p.p.Run(w, o.act)
		}
	}
	gap := look.StripGap.Px()
	room := width - 2*look.TitleBarPadX.Px()
	for _, act := range all {
		room -= buttonWidth(w, act.Label) + gap
		if _, ok := theirs[act.Name]; ok {
			room -= buttonMark()
		}
	}
	var rest []shell.Action
	if room < 0 {
		room -= buttonWidth(w, "More…") + gap
	}
	for room < 0 && len(all) > 1 {
		i := len(all) - 2
		if n := slices.IndexFunc(all, func(a shell.Action) bool { return a.Deletes }); n > 0 {
			i = n - 1
		}
		room += buttonWidth(w, all[i].Label) + gap
		if o, ok := theirs[all[i].Name]; ok {
			room += buttonMark()
			all[i].Label += "   (plugin " + o.p.e.Plugin + ")"
		}
		rest = slices.Insert(rest, 0, all[i])
		all = slices.Delete(all, i, i+1)
	}

	told := look.Cut(w, says, look.TextSmall.Set(), false, max(room-2*gap, 0))
	if room < look.Px(60) {
		told = ""
	}
	p.bar = nil
	var plain, deletes []gui.View
	for _, act := range all {
		id := actID + act.Name
		p.bar = append(p.bar, id)
		b := look.Button{ID: id, Label: act.Label, Off: act.Off, Danger: act.Deletes, Outlined: act.Name != "delete", Do: func(w *gui.Window) { do(w, act) }}
		tip := act.Off
		if o, ok := theirs[act.Name]; ok {
			b.Icon, b.Hint, tip = gui.IconPlug, o.says(), o.says()
			if b.Off != "" {
				b.Off = o.says()
			}
		}
		view := b.View(c)
		if why == "" || told != says {
			view = look.Tip(w, id, tip, view)
		}
		if act.Deletes {
			deletes = append(deletes, view)
		} else {
			plain = append(plain, view)
		}
	}
	if len(rest) > 0 {
		p.bar = slices.Insert(p.bar, len(plain), actMore)
		plain = append(plain, a.more.View(w, c, look.Button{ID: actMore, Label: "More…", Says: "What else can be done"}, menuOf(rest, why), func(w *gui.Window, id string) {
			if i := slices.IndexFunc(rest, func(act shell.Action) bool { return act.Name == id }); i >= 0 {
				do(w, rest[i])
			}
		}))
	}
	if told != "" {
		plain = append(plain, gui.Row(gui.ContainerCfg{
			ID: actID + ":says", Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive,
			A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Small(told, c.Muted)},
		}))
	}
	return []gui.View{gui.Row(gui.ContainerCfg{
		ID: "object:toolbar", Sizing: gui.FixedFixed, Width: width, Height: buttonHeight(w) + 2*look.SpaceM.Px(), Padding: gui.PadVH(0, look.TitleBarPadX.Px()), Spacing: look.StripGap.Gap(), SizeBorder: gui.NoBorder,
		VAlign: gui.VAlignMiddle, A11YRole: gui.AccessRoleToolbar, A11YCfg: gui.A11YCfg{A11YLabel: "Actions"}, Content: slices.Concat(plain, []gui.View{look.Gap()}, deletes),
	})}
}

// buttonWidth is that of a look.Button.
func buttonWidth(w *gui.Window, label string) float32 { return look.Button{Label: label}.Width(w) }

// buttonMark is what the mark of a plugin adds to it.
func buttonMark() float32 { return look.Size(look.ButtonIcon.Set()+2) + look.ButtonGap.Px() }

// buttonHeight is how high a look.Button is.
func buttonHeight(w *gui.Window) float32 {
	line := look.Size(look.ButtonText.Set()) * 1.25
	if tm := w.TextMeasurer(); tm != nil {
		line = tm.FontHeight(look.PlainStyle(gui.Color{}, look.ButtonText.Set()))
	}
	return line + 2*(look.ButtonPadY.Px()+look.ButtonBorder.Set())
}

// menuOf are actions as the lines of a menu, why being the reason of them all.
func menuOf(acts []shell.Action, why string) (out []gui.MenuItemCfg) {
	if why != "" {
		out = append(out, gui.MenuSubtitle(why))
	}
	for _, act := range acts {
		switch {
		case act.Off == "":
			out = append(out, gui.MenuItemText(act.Name, act.Label))
		case why == "":
			out = append(out, gui.MenuSubtitle(act.Label+": "+act.Off))
		default:
			out = append(out, gui.MenuSubtitle(act.Label))
		}
	}
	return out
}

// onToolKey handles the arrows on the toolbar.
func (a *App) onToolKey(e *gui.Event, w *gui.Window) bool {
	if a.page == nil || e.Modifiers != 0 {
		return false
	}
	bar := a.page.bar
	at := slices.Index(bar, w.FocusID())
	if at < 0 {
		return false
	}
	switch e.KeyCode {
	case gui.KeyLeft:
		at = max(at-1, 0)
	case gui.KeyRight:
		at = min(at+1, len(bar)-1)
	case gui.KeyHome:
		at = 0
	case gui.KeyEnd:
		at = len(bar) - 1
	default:
		return false
	}
	w.SetFocus(bar[at])
	return true
}

// act does an action of the object of a page, or asks first.
func (a *App) act(w *gui.Window, p *page, act shell.Action) {
	if p != a.page || a.doingTo(p.o) != nil {
		return
	}
	if act.Name == shell.Browse && act.Off == "" {
		a.browse(w, p.o.Ref)
		return
	}
	if act.Name == shell.Forward && act.Off == "" {
		a.forward(w, p.o.Ref, 0)
		return
	}
	c, why := a.sh.Act(p.o, act)
	switch {
	case c == nil:
		a.sh.Say("Nothing was changed: " + why)
	case c.AtOnce():
		c.Run()
		a.doing = append(a.doing, c)
		a.sh.Say(c.Doing() + "…")
	default:
		a.openChange(w, c)
	}
}

// doingTo is what is being done to an object without a dialog, nil for nothing.
func (a *App) doingTo(o *shell.Object) *shell.Change {
	i := slices.IndexFunc(a.doing, func(c *shell.Change) bool { return c.Of(o) })
	if i < 0 {
		return nil
	}
	return a.doing[i]
}

// ended says what went wrong with what was done without a dialog, wherever the
// user is now. The status bar has what went well.
func (a *App) ended(w *gui.Window) {
	a.doing = slices.DeleteFunc(a.doing, func(c *shell.Change) bool {
		if c.Finished && !c.Clean() {
			toast := panelview.Toast{Tone: "error", Text: c.Outcome(), For: failedFor}
			if problems := c.Problems(); len(problems) > 0 {
				toast.Details = problems[0].Text
			}
			if len(c.Objects) > 1 {
				toast.Button, toast.Do = "Show what happened", func() { a.showChange(w, c) }
			}
			a.toasts.Tell(w, toast)
		}
		return c.Finished
	})
}

// offerActs are the actions of the open object in the palette.
func (a *App) offerActs(w *gui.Window) []shell.Command {
	p := a.page
	if p == nil {
		return nil
	}
	var out []shell.Command
	for _, act := range a.sh.Actions(p.o) {
		c := shell.Command{Title: act.Label + ": " + p.o.Kind + " " + p.o.ID.Name, Kind: "Command", Do: func() { a.act(w, p, act) }}
		if act.Off != "" {
			c.Detail = "not possible: " + act.Off
		}
		out = append(out, c)
	}
	return out
}

// revisions is the choice of one to roll back to.
func (a *App) revisions(w *gui.Window, c *look.Colors, ch *shell.Change) []gui.View {
	if len(ch.Revisions) == 0 {
		return nil
	}
	out := []gui.View{wrapped("Roll back to", c.Fg, look.TextSmall.Set())}
	style := look.PlainStyle(c.Fg, look.TextBody.Set())
	for i, r := range ch.Revisions {
		n := strconv.FormatInt(r.Revision, 10)
		label := strings.Join(slices.Concat([]string{"Revision " + n, r.Created.Local().Format("2 Jan 2006 15:04")}, r.Images), "  ·  ")
		if i == 0 {
			label = "Revision " + n + ", which is there now"
		}
		out = append(out, gui.Radio(gui.RadioCfg{
			ID: changeID + "revision-" + n, Label: look.Cut(w, label, look.TextBody.Set(), false, look.Px(470)), TextStyleLabel: style, Selected: ch.Revision == r.Revision, Disabled: i == 0,
			A11YCfg: gui.A11YCfg{A11YLabel: label},
			OnClick: func(ctx gui.EventCtx) {
				ch.Revision = r.Revision
				ctx.Consume()
				ctx.Window.InvalidateLayout()
			},
		}))
	}
	return out
}
