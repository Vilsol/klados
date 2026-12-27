package app

import (
	"slices"
	"strconv"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/native/widgets/timeline"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/shell"
)

const (
	eventsID   = "events:"
	eventsTime = eventsID + "time"
	eventsText = listFilter
)

// eventsPage is what the page of the events has besides its list.
type eventsPage struct {
	time *timeline.View
	seen *events.Answer
}

// picksValues chooses the kinds or the reasons to filter by.
type picksValues struct {
	shell.Cursor
	*events.Picker
	title, all string
	known      func(*events.Answer) []events.Choice
	of         func(*events.Filter) *[]string
}

func (a *App) choiceOf(title, all string, known func(*events.Answer) []events.Choice, of func(*events.Filter) *[]string) func(*gui.Window) {
	return func(w *gui.Window) {
		f := a.stream().Filter()
		a.openOverlay(w, overlay{kind: overValues, values: &picksValues{Picker: events.OpenPicker(*of(&f)), title: title, all: all, known: known, of: of}})
	}
}

func (a *App) pickKinds(w *gui.Window) {
	a.choiceOf("Choose the kinds of objects", "All kinds", func(o *events.Answer) []events.Choice { return o.Kinds }, func(f *events.Filter) *[]string { return &f.Kinds })(w)
}

func (a *App) pickReasons(w *gui.Window) {
	a.choiceOf("Choose the reasons", "All reasons", func(o *events.Answer) []events.Choice { return o.Reasons }, func(f *events.Filter) *[]string { return &f.Reasons })(w)
}

// stream is that of the page of the events, nil on any other page.
func (a *App) stream() *events.Stream {
	if l := a.sh.List(); l != nil && l.Table != nil {
		return l.Events
	}
	return nil
}

// filterEvents changes the filter of the page.
func (a *App) filterEvents(change func(*events.Filter)) {
	f := a.stream().Filter()
	change(&f)
	a.sh.List().FilterEvents(f)
	a.w.InvalidateLayout()
}

// eventsNews has the page drawn when more than its rows changed.
func (a *App) eventsNews(w *gui.Window) {
	if s := a.stream(); s != nil && s.Answer() != a.events.seen {
		a.events.seen = s.Answer()
		w.InvalidateLayout()
	}
}

// eventsPaused says whether the page shows other than the newest events, though
// it is in their order.
func (a *App) eventsPaused() bool {
	return a.stream() != nil && a.listShown() && a.list.T.Sort() == events.Newest && a.list.T.Top() > 0
}

// followEvents goes to the newest event, and follows what comes.
func (a *App) followEvents(w *gui.Window) {
	a.list.T.ClearSelection()
	a.list.T.ScrollTo(0)
	a.list.Focus(w)
	w.InvalidateLayout()
}

// clearRange shows the events of all times, if there is a range.
func (a *App) clearRange() bool {
	if s := a.stream(); s == nil || s.Filter().Range.IsZero() {
		return false
	}
	a.filterEvents(func(f *events.Filter) { f.Range = events.Range{} })
	return true
}

// eventsView is the page.
func (a *App) eventsView(w *gui.Window, c *look.Colors, l *shell.List) gui.View {
	s, t := l.Events, l.Table
	out, f := s.Answer(), s.Filter()
	if a.events.time == nil {
		a.events.time = timeline.New(timeline.Options{
			ID: eventsTime, Now: a.now, OnEnter: func(w *gui.Window) { a.list.Focus(w) },
			OnRange: func(_ *gui.Window, r events.Range) { a.filterEvents(func(f *events.Filter) { f.Range = r }) },
		})
	}
	st := t.Status()
	head := []gui.View{look.Strong(a.sh.Label(l.GVR), c.Fg, look.TextBody.Set())}
	if t.Body() == list.BodyRows || t.Body() == list.BodyEmpty {
		head = append(head, a.eventsSay("count", eventsCount(out, f), list.NoTone, c)) // it is known
	}
	head = append(head, look.Tip(w, eventsID+"status", st.Message, a.eventsSay("status", st.Label, st.Tone, c)))
	if st.Message != "" && t.Body() != list.BodyStatus {
		used := look.TextWidth(w, a.sh.Label(l.GVR), look.TextBody.Set(), true) + look.Width(w, eventsCount(out, f)) + badgeWidth(w, st.Label) + 4*look.SpaceM.Px() + 2*look.ListBarPadX.Px()
		if left := a.room - a.covered() - used; left > look.Px(60) {
			head = append(head, look.Small(look.Cut(w, st.Message, look.TextSmall.Set(), false, left), c.Muted))
		}
	}
	if head = append(head, look.Gap()); a.eventsPaused() {
		above := list.Count(int(t.Top() / float64(t.RowHeight())))
		head = append(head, a.eventsSay("paused", "Paused, "+above+" above", list.Info, c),
			look.Button{ID: eventsID + "follow", Label: "Jump to latest", Says: "Jump to the latest events", Do: a.followEvents}.View(c))
	}
	content := []gui.View{titleBar(look.ListBarPadX, head...)}
	if t.Body() != list.BodyStatus {
		a.events.time.Set(out.Timeline, f.Range, out.Since(a.now()))
		content = append(content, a.events.time.View(w))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FillFill, Color: c.Bg, Padding: gui.PaddingNone, Spacing: gui.NoSpacing, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Content: append(content, a.eventsBar(c, f), gui.Stack(gui.ContainerCfg{
			Sizing: gui.FillFill, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Clip: true, Content: []gui.View{a.list.Rows(w), a.noEvents(c, t, f)},
		})),
	})
}

// titleBar is the title of a page of rows, with what is beside it.
func titleBar(pad *look.Length, content ...gui.View) gui.View {
	return gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFixed, Height: look.Px(50), Padding: gui.PadVH(0, pad.Px()), Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder,
		VAlign: gui.VAlignMiddle, Clip: true, Content: content,
	})
}

// badgeWidth is that of a look.Badge.
func badgeWidth(w *gui.Window, s string) float32 {
	return look.TextWidth(w, s, look.BadgeText.Set(), false) + 2*look.BadgePadX.Px() + 2*look.BadgeBorder.Set()
}

// eventsCount is how many events there are, and how many of them are shown.
func eventsCount(o *events.Answer, f events.Filter) string {
	out := counted(o.Total, "event")
	if o.Total != o.All || f.Narrow() {
		out = list.Count(o.Total) + " of " + counted(o.All, "event")
	}
	return out + ", " + counted(o.Warnings, "warning")
}

// eventsSay is something the page says of itself.
func (a *App) eventsSay(id, text string, tone list.Tone, c *look.Colors) gui.View {
	view, state := look.Badge(text, c.Tones[tone]), gui.AccessStateLive
	if tone == list.NoTone {
		view, state = look.Small(text, c.Muted), gui.AccessStateNone
	}
	return gui.Row(gui.ContainerCfg{
		ID: eventsID + id, Sizing: gui.FitFit, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup, A11YState: state,
		A11YCfg: gui.A11YCfg{A11YLabel: text}, Content: []gui.View{view},
	})
}

// eventsBar is what to filter by.
func (a *App) eventsBar(c *look.Colors, f events.Filter) gui.View {
	typ := func(word string, tone list.Tone, hide func(*events.Filter) *bool) gui.View {
		on := !*hide(&f)
		return roundSwitch(c, eventsID+word, word, c.Tones[tone], on, func() { a.filterEvents(func(f *events.Filter) { *hide(f) = on }) })
	}
	some := func(id, all, many string, chosen []string, do func(*gui.Window)) gui.View {
		label := all
		if len(chosen) == 1 {
			label = chosen[0]
		} else if len(chosen) > 1 {
			label = list.Count(len(chosen)) + " " + many
		}
		return look.Button{ID: eventsID + id, Label: label + "  ▾", Says: "Show " + label, Do: do}.View(c)
	}
	text := gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: look.Px(240), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: []gui.View{
		a.input(eventsText, "Search message, reason, object", f.Text, func(t string) {
			a.filterEvents(func(f *events.Filter) { f.Text = t })
		}, func(w *gui.Window) { a.list.Focus(w) }, func(k gui.KeyCode, w *gui.Window) bool {
			switch {
			case k == gui.KeyEscape && f.Text != "":
				a.filterEvents(func(f *events.Filter) { f.Text = "" })
			case k == gui.KeyEscape, k == gui.KeyDown:
				a.list.Focus(w)
			default:
				return false
			}
			return true
		}),
	}})
	content := []gui.View{
		typ("Warning", list.Bad, func(f *events.Filter) *bool { return &f.HideWarnings }),
		typ("Normal", list.Info, func(f *events.Filter) *bool { return &f.HideNormal }),
		some("kinds", "All kinds", "kinds", f.Kinds, a.pickKinds),
		some("reasons", "All reasons", "reasons", f.Reasons, a.pickReasons),
		text,
		look.Button{ID: eventsID + "group", Label: "Group", Says: "One row for the events of a reason about an object", On: f.Grouped, Do: func(*gui.Window) {
			a.filterEvents(func(f *events.Filter) { f.Grouped = !f.Grouped })
		}}.View(c),
	}
	if !f.Range.IsZero() {
		words := f.Range.Words(a.now())
		content = append(content, look.Button{ID: eventsID + "range", Label: words, Icon: gui.IconClose, Says: "From " + words + ". Show the events of all times", Do: func(w *gui.Window) {
			a.clearRange()
			a.list.Focus(w)
		}}.View(c))
	}
	content = append(content, look.Button{ID: eventsID + "columns", Label: "Columns", Says: "Choose columns", Do: a.openColumns}.View(c))
	return gui.Wrap(gui.ContainerCfg{
		ID: eventsID + "bar", Sizing: gui.FillFit, Padding: look.Pad(look.ListBarPadY, look.ListBarPadX), Spacing: look.ListBarGap.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle,
		A11YRole: gui.AccessRoleToolbar, A11YCfg: gui.A11YCfg{A11YLabel: "Filter the events"}, Content: content,
	})
}

// roundSwitch is a word that is on, in the colours of its tone, or off.
func roundSwitch(c *look.Colors, id, word string, t look.Tone, on bool, do func()) gui.View {
	colors, ink, state := gui.ColorSet{Base: c.Bg, Hover: c.Hover, Click: c.Hover, Focus: c.Bg, Border: c.Border, BorderFocus: c.Accent}, c.Muted, gui.AccessStateNone
	if on {
		fill := look.Over(t.Fill, c.Bg)
		colors.Base, colors.Focus, colors.Border, ink, state = fill, fill, t.Line, t.Text, gui.AccessStateChecked
	}
	return gui.Button(gui.ButtonCfg{
		ID: id, Colors: colors, SizeBorder: look.PillBorder.Border(), Radius: look.PillRadius.Radius(), Padding: look.Pad(look.PillPadY, look.PillPadX),
		A11YRole: gui.AccessRoleSwitchToggle, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: word}, Content: []gui.View{look.Text(word, ink, look.PillText.Set())},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			do()
		},
	})
}

// noEvents is what stands in place of rows when there are none.
func (a *App) noEvents(c *look.Colors, t *list.Table, f events.Filter) gui.View {
	if t.Body() != list.BodyEmpty {
		return gui.Row(gui.ContainerCfg{Sizing: gui.FixedFixed, Padding: gui.PaddingNone})
	}
	title, text := "No events", "A cluster forgets an event some time after it was last seen."
	if len(a.sh.Snapshot().Selected) > 0 {
		title = "No events in " + a.sh.Selection()
	}
	more := look.Small(text, c.Muted)
	if f.Narrow() {
		title, text = "No events match what you filter by", ""
		more = look.Button{ID: eventsID + "all", Label: "Show all events", Do: a.allEvents}.View(c)
	}
	side := look.SpaceXXL.Px()
	return gui.Column(gui.ContainerCfg{
		ID: eventsID + "none", Sizing: gui.FillFill, Padding: gui.NewPadding(look.Px(80), side, side, side), Spacing: look.SpaceL.Gap(), SizeBorder: gui.NoBorder, HAlign: gui.HAlignCenter,
		A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: title + ". " + text}, Content: []gui.View{look.Strong(title, c.Fg, look.TextBody.Set()), more},
	})
}

func (a *App) allEvents(w *gui.Window) {
	a.filterEvents(func(f *events.Filter) { *f = events.Filter{Grouped: f.Grouped} })
	a.list.Focus(w)
}

// offerEvents are the commands of the page in the palette.
func (a *App) offerEvents() (out []shell.Command) {
	s := a.stream()
	if s == nil || !a.listShown() {
		return nil
	}
	add := func(title string, do func(*gui.Window)) {
		out = append(out, shell.Command{Title: title, Kind: "Command", Do: func() { do(a.w) }})
	}
	change := func(change func(*events.Filter)) func(*gui.Window) {
		return func(*gui.Window) { a.filterEvents(change) }
	}
	f := s.Filter()
	if f.Narrow() {
		add("Show all events", a.allEvents)
	}
	if !f.HideNormal {
		add("Show only warnings", change(func(f *events.Filter) { f.HideNormal, f.HideWarnings = true, false }))
	}
	add("Choose the kinds of objects of the events", a.pickKinds)
	add("Choose the reasons of the events", a.pickReasons)
	add("Choose a time of the events", func(w *gui.Window) { w.SetFocus(eventsTime) })
	if f.Grouped {
		add("Show every event by itself", change(func(f *events.Filter) { f.Grouped = false }))
	} else {
		add("Group the events by reason and object", change(func(f *events.Filter) { f.Grouped = true }))
	}
	return out
}

// values is the picker of kinds and reasons.
func (a *App) values(w *gui.Window, c *look.Colors) gui.View {
	p, s := a.overlay.values, a.stream()
	if s == nil {
		return overBox("over:values", p.title, look.Px(460), c, look.Small("There are no events", c.Muted))
	}
	f := s.Filter()
	chosen := *p.of(&f)
	found := p.Rows(p.known(s.Answer()), chosen)
	p.Move(0, len(found))
	width, height := overSize(w, len(found))
	width = min(width, look.Px(460))
	set := func(values []string) { a.filterEvents(func(f *events.Filter) { *p.of(f) = values }) }
	toggle := func(i int) {
		if i < len(found) {
			set(events.Toggle(chosen, found[i].Value))
		}
	}
	keys := a.pickerKeys(&p.Cursor, len(found), height)
	content := []gui.View{a.input(inputID, "Find one", p.Filter, func(t string) {
		p.Filter, p.At = t, 0
		reveal(w, overList, 0)
	}, func(w *gui.Window) {
		if p.At < len(found) {
			set(events.Toggle(nil, found[p.At].Value))
			a.closeOverlay(w)
		}
	}, func(k gui.KeyCode, w *gui.Window) bool {
		if k == gui.KeySpace {
			toggle(p.At)
			return true
		}
		return keys(k, w)
	})}
	if len(found) == 0 {
		content = append(content, gui.Row(gui.ContainerCfg{Padding: look.PadAll(look.SpaceL), SizeBorder: gui.NoBorder, Content: []gui.View{look.Small("Nothing matches", c.Muted)}}))
	} else {
		content = append(content, overRowsView(len(found), height, c, func(i int) string { return "v:" + found[i].Value }, func(i int) gui.View {
			v := found[i]
			label, count, size := v.Value, counted(v.Count, "event"), look.TextBody.Set()
			if v.Value == "" {
				label, count = p.all, counted(s.Answer().All, "event")
			}
			var mark []gui.View
			if v.Chosen {
				mark = append(mark, look.Icon(gui.IconCheck, c.Link, look.IconSmall.Set()))
			}
			return overLine("over:row-"+strconv.Itoa(i), label+", "+count, i == p.At, v.Chosen, c, func(*gui.Window) { toggle(i) },
				gui.Row(gui.ContainerCfg{Sizing: gui.FixedFit, Width: look.Px(16), Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Content: mark}),
				look.Text(look.Cut(w, label, size, false, width-look.Px(170)), c.Fg, size), look.Gap(), look.Small(count, c.Muted))
		}))
	}
	return overBox("over:values", p.title, width, c, slices.Concat(content, []gui.View{gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: look.Pad(look.SpaceXS, look.SpaceL), SizeBorder: gui.NoBorder, Content: []gui.View{wrapped("Enter: only this one  ·  Space or a click: one more, or one less", c.Muted, look.TextSmall.Set())},
	})})...)
}
