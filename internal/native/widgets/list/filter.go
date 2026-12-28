package list

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	core "github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/search"
)

const (
	offerRows = 9
	// leastBox and mostBox are how narrow and how wide the box is.
	leastBox, mostBox = 110, 680
	// leastInput is what of the least box is left to type in, with text of any size.
	leastInput = 60
	// explainWidth is the least room for why something is wrong.
	explainWidth = 260
	// recount is how often the counts of values follow the rows.
	recount = 250 * time.Millisecond
)

// FilterInPage is the box to filter in alone. What could come next is below it whether it
// has the keyboard or not, and lies over nothing.
func (l *List) FilterInPage(w *gui.Window, width float32) gui.View {
	l.prepare(w)
	if !l.suggests {
		l.filterBox(w, width) // which takes the filter in
		l.suggests = true
		l.suggest(w)
	}
	return l.filterBox(w, width)
}

// filterBox is the box with its finished words and, below, what is wrong with
// them and what could come next.
func (l *List) filterBox(w *gui.Window, width float32) gui.View {
	b := &l.box
	if text, columns := l.T.Filter(), l.T.FilterColumns(); text != l.filled || !slices.Equal(columns, b.Columns) {
		b.Columns = columns
		b.Set(text)
		l.filled = text
	}
	b.Settle()
	if on := w.IsFocus(l.id("filter")); on != l.typing {
		if l.typing = on; on || l.suggests {
			l.suggest(w)
		} else {
			b.Shut()
		}
	}

	border := l.c.Border
	switch {
	case l.T.Refused() != "":
		border = l.c.Failed
	case l.typing:
		border = l.c.Accent
	}
	var words []gui.View
	for i, word := range b.Words {
		words = append(words, l.word(w, i, word, min(width-look.Px(70), look.Px(260))))
	}
	placeholder, faint, bg := "", l.body, l.c.Bg
	faint.Color = l.c.Muted
	if b.Query() == "" {
		placeholder = look.Cut(w, "Filter: name, ns:…, label:…, column:…   ( / )", look.ListText.Set(), false, width-2*(look.FilterPadX.Px()+look.Px(inBox)+look.FilterBorder.Set()))
	}
	offered := ""
	if b.At >= 0 && b.At < len(b.Offers) {
		offered = l.id("offer-" + strconv.Itoa(b.At))
	}
	// The box has the focus ring; that of the input is cut off.
	words = append(words, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, MinWidth: leastInput, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius, Clip: true,
		Content: []gui.View{gui.Input(gui.InputCfg{
			ID: l.id("filter"), Text: b.Text, Placeholder: placeholder, A11YCfg: gui.A11YCfg{A11YLabel: "Filter " + l.opt.Label}, A11YActive: offered,
			Sizing: gui.FillFit, NoMinWidthFloor: true, Padding: gui.PadAll(look.Px(inBox)), SizeBorder: gui.NoBorder, Radius: gui.NoRadius, TextStyle: l.body, PlaceholderStyle: faint,
			Colors:        gui.ColorSet{Base: bg, Hover: bg, Focus: bg, Border: bg, BorderFocus: bg},
			OnTextChanged: l.onFilter, OnEnter: l.onFilterEnter, OnKeyDown: l.onFilterKey,
		})},
	}))
	// Said, and not left to the toolkit, which gives a text that is typed all its room.
	room := width - 2*(look.FilterPadX.Px()+look.FilterBorder.Set())
	if b.Query() != "" {
		room -= look.Size(crossSize()) + 3*look.SpaceXS.Px()
	}
	content := []gui.View{gui.Wrap(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: room, Clip: true, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: words,
	})}
	if b.Query() != "" {
		content = append(content, cross(l.id("clear"), "Clear", l.c.Muted, l.c.Hover, false, l.clear))
	}
	column := []gui.View{gui.Row(gui.ContainerCfg{
		ID: l.id("box"), Sizing: gui.FillFit, Color: l.c.Bg, ColorBorder: border, SizeBorder: look.FilterBorder.Border(), Radius: look.FilterRadius.Radius(),
		Padding: look.Pad(look.FilterPadY, look.FilterPadX), Spacing: look.SpaceXS.Gap(), VAlign: gui.VAlignMiddle, Content: content,
		OnClick: func(ctx gui.EventCtx) {
			l.FocusFilter(ctx.Window)
			ctx.Consume()
		},
	})}
	if why := l.T.Refused(); why != "" {
		style := l.small
		style.Color = l.c.Bad
		column = append(column, gui.Column(gui.ContainerCfg{
			ID: l.id("refused"), Sizing: gui.FillFit, Padding: gui.PadVH(0, look.SpaceXXS.Px()), SizeBorder: gui.NoBorder,
			A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: why},
			Content: []gui.View{gui.Text(gui.TextCfg{Text: why, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
		}))
	}
	if len(b.Offers) > 0 {
		offers := l.offers(w, min(max(width, look.Px(240)), look.Px(460)))
		if l.suggests {
			offers = look.InPage(offers)
		}
		column = append(column, offers)
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: width, Padding: gui.PaddingNone, Spacing: look.SpaceXS.Gap(), SizeBorder: gui.NoBorder, Content: column,
	})
}

// word is a finished word, in the colour of what it is about.
func (l *List) word(w *gui.Window, i int, word search.Word, width float32) gui.View {
	tone := l.c.Tones[core.Neutral]
	not := false
	switch {
	case word.Refused != "":
		tone = l.c.Tones[core.Bad]
	case len(word.Terms) > 0:
		not = word.Terms[0].Negated
		switch word.Terms[0].Type {
		case search.Label:
			tone = l.c.Tones[core.Info]
		case search.Annotation:
			tone = l.c.Violet
		case search.Namespace:
			tone = l.c.Tones[core.OK]
		case search.Name:
			tone = l.c.Tones[core.Warn]
		case search.ByColumn:
			tone = l.c.Teal
		}
	}
	style := l.small
	style.Color, style.Strikethrough = tone.Text, not
	label := line(word.Label())
	return gui.Row(gui.ContainerCfg{
		ID: l.id("word-" + strconv.Itoa(i)), Sizing: gui.FitFit, Color: tone.Fill, ColorBorder: tone.Line, SizeBorder: look.BadgeBorder.Border(), Radius: look.BadgeRadius.Radius(),
		Padding: gui.NewPadding(look.Px(1), look.Px(1), look.Px(1), look.BadgePadX.Px()), Spacing: look.SpaceXXS.Gap(), VAlign: gui.VAlignMiddle,
		Content: []gui.View{
			gui.Text(gui.TextCfg{Text: look.Cut(w, label, look.BadgeText.Set(), false, width), TextStyle: style}),
			cross(l.id("drop-"+strconv.Itoa(i)), "Remove "+label, tone.Text, tone.Line, true, func(w *gui.Window) { l.drop(w, i) }),
		},
	})
}

func crossSize() float32 { return look.BadgeText.Set() - 2 }

// cross is a small button that takes something away. One that Backspace does
// the work of is no stop for Tab.
func cross(id, says string, ink, hover gui.Color, skip bool, do func(*gui.Window)) gui.View {
	return gui.Button(gui.ButtonCfg{
		ID: id, FocusDisabled: skip, Padding: look.Pad(look.SpaceXXS, look.SpaceXS), SizeBorder: gui.NoBorder, Radius: look.BadgeRadius.Radius(),
		Colors:  gui.ColorSet{Base: hover.WithOpacity(0), Hover: hover, Click: hover, Focus: hover},
		A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Icon(gui.IconClose, ink, crossSize())},
		OnClick: func(ctx gui.EventCtx) {
			do(ctx.Window)
			ctx.Consume()
		},
	})
}

// line is s on one line: an annotation may have many.
func line(s string) string { return strings.Join(strings.Fields(s), " ") }

// offers are the suggestions, over the rows.
func (l *List) offers(w *gui.Window, width float32) gui.View {
	b := &l.box
	return gui.Column(gui.ContainerCfg{
		ID: l.id("over"), Float: true, FloatAutoFlip: true, FloatAnchor: gui.FloatBottomLeft, FloatTieOff: gui.FloatTopLeft, FloatOffsetY: look.SpaceXS.Px(), FloatZIndex: 50,
		Sizing: gui.FixedFit, Width: width, Color: l.c.Surface, ColorBorder: l.c.Border, SizeBorder: look.MenuBorder.Border(), Radius: look.MenuRadius.Radius(), Padding: look.PadAll(look.MenuPad),
		Shadow:   &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 80), OffsetY: 4, BlurRadius: 14},
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Suggestions"},
		Content: []gui.View{gui.VirtualList(gui.VirtualListCfg{
			ID: l.id("offers"), ItemCount: len(b.Offers), FocusDisabled: true, Sizing: gui.FillFixed, Height: float32(min(len(b.Offers), offerRows)) * look.FilterOffer.Px(),
			Color: l.c.Surface, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.NoRadius,
			A11YCfg:    gui.A11YCfg{A11YLabel: "Suggestions"},
			ItemHeight: func(int, float32) float32 { return look.FilterOffer.Px() },
			ItemKey:    func(i int) string { return b.Offers[i].Value },
			ItemView:   func(i int, _ float32) gui.View { return l.offer(w, i, width-look.Px(60)) },
		})},
	})
}

func (l *List) offer(w *gui.Window, i int, width float32) gui.View {
	o := l.box.Offers[i]
	bg, state, says := l.c.Surface, gui.AccessStateNone, o.About
	if i == l.box.At {
		bg, state = l.c.Selected, gui.AccessStateSelected
	}
	if o.Note {
		return gui.Row(gui.ContainerCfg{
			ID: l.id("offer-" + strconv.Itoa(i)), Sizing: gui.FillFixed, Height: look.FilterOffer.Px(), SizeBorder: gui.NoBorder, Padding: gui.NewPadding(0, look.BarSize.Px()+2, 0, look.SpaceM.Px()), VAlign: gui.VAlignMiddle, Clip: true,
			A11YRole: gui.AccessRoleListItem, A11YState: gui.AccessStateDisabled, A11YCfg: gui.A11YCfg{A11YLabel: o.Value}, Content: []gui.View{l.text(o.Value, l.small, l.c.Muted)},
		})
	}
	more := o.About
	if o.Count > 0 {
		more = core.Count(o.Count)
		says = more + " objects"
	}
	value := line(o.Value)
	name := value
	if name == "" {
		value, name = "(empty)", "empty"
	}
	return gui.Row(gui.ContainerCfg{
		ID: l.id("offer-" + strconv.Itoa(i)), Sizing: gui.FillFixed, Height: look.FilterOffer.Px(), Color: bg, Radius: look.MenuItemRadius.Radius(), SizeBorder: gui.NoBorder,
		Padding: gui.NewPadding(0, look.BarSize.Px()+2, 0, look.SpaceM.Px()), Spacing: look.SpaceL.Gap(), VAlign: gui.VAlignMiddle, Clip: true,
		Hover:    gui.HoverStyle{Color: l.c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: name, A11YDescription: says},
		Content: []gui.View{
			look.Text(look.Cut(w, value, look.ListText.Set(), false, width-look.Width(w, more)), l.c.Fg, look.ListText.Set()), look.Gap(), l.text(more, l.small, l.c.Muted),
		},
		OnClick: func(ctx gui.EventCtx) {
			ctx.Consume()
			l.choose(ctx.Window, i)
		},
	})
}

// filterChanged passes on what is in the box now.
func (l *List) filterChanged(w *gui.Window) {
	l.filled = l.box.Query()
	l.T.SetFilter(l.filled)
	l.suggest(w)
	l.again(w)
}

// suggest finds what could come next. Values come from the source, later.
func (l *List) suggest(w *gui.Window) {
	ask := l.box.Suggest()
	w.QueueCommand(func(w *gui.Window) { w.ScrollIndexIntoView(l.id("offers"), 0) })
	if ask != nil {
		l.values(w, ask)
	}
}

func (l *List) values(w *gui.Window, ask *realtime.FacetRequest) {
	if l.opt.Facets == nil {
		l.box.Answer(ask, realtime.FacetResult{})
		return
	}
	l.opt.Facets([]realtime.FacetRequest{*ask}, func(got []realtime.FacetResult) {
		l.box.Answer(ask, got[0])
		w.InvalidateLayout()
	})
}

// count asks for the values of a column again, in a moment, while they are
// offered and the rows change.
func (l *List) count(w *gui.Window) {
	if l.counting != nil || l.closed || l.box.Again() == nil {
		return
	}
	l.counting = time.AfterFunc(recount, func() {
		w.QueueCommand(func(w *gui.Window) {
			l.counting = nil
			if ask := l.box.Again(); ask != nil && !l.closed {
				l.values(w, ask)
			}
		})
	})
}

func (l *List) choose(w *gui.Window, i int) {
	l.box.Choose(i)
	l.filterChanged(w)
	l.FocusFilter(w)
	// The caret goes behind what was not typed: by the key for that, as the
	// toolkit has no other way, once the input has the text.
	w.QueueCommand(func(w *gui.Window) {
		w.QueueCommand(func(w *gui.Window) {
			if w.IsFocus(l.id("filter")) {
				w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: gui.KeyEnd})
			}
		})
	})
}

func (l *List) drop(w *gui.Window, i int) {
	l.box.Remove(i)
	l.filterChanged(w)
	l.FocusFilter(w)
}

// WordBefore reports whether Backspace has nothing to delete but a word.
func (l *List) WordBefore() bool { return l.typing && l.box.Text == "" && len(l.box.Words) > 0 }

// DropWord takes the last finished word out of the filter.
func (l *List) DropWord(w *gui.Window) { l.drop(w, len(l.box.Words)-1) }

func (l *List) clear(w *gui.Window) {
	l.T.SetFilter("")
	l.Focus(w)
	l.again(w)
}

func (l *List) onFilter(s string, ctx gui.EventCtx) {
	l.box.Text = s
	l.filterChanged(ctx.Window)
}

func (l *List) onFilterEnter(ctx gui.EventCtx) {
	if b := &l.box; len(b.Offers) > 0 && b.At >= 0 {
		l.choose(ctx.Window, b.At)
		return
	}
	l.Focus(ctx.Window)
}

func (l *List) onFilterKey(ctx gui.EventCtx) {
	if ctx.Event.Modifiers != 0 {
		return
	}
	b, w := &l.box, ctx.Window
	open := len(b.Offers) > 0 && !b.Offers[0].Note
	switch key := ctx.Event.KeyCode; {
	case open && (key == gui.KeyDown || key == gui.KeyUp):
		if key == gui.KeyDown {
			b.Move(1)
		} else {
			b.Move(-1)
		}
		w.QueueCommand(func(w *gui.Window) { w.ScrollIndexIntoView(l.id("offers"), b.At) })
	case open && key == gui.KeyTab && b.At >= 0:
		l.choose(w, b.At)
	case b.Open() && key == gui.KeyEscape:
		b.Shut()
	case key == gui.KeyEscape && b.Query() != "":
		b.Set("")
		l.filterChanged(w)
		b.Shut()
	case key == gui.KeyEscape, key == gui.KeyDown:
		l.Focus(w)
	default:
		return
	}
	w.InvalidateLayout()
	ctx.Consume()
}
