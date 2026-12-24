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
	offerHeight = 28
	offerRows   = 9
	// explainWidth is the least room for why something is wrong.
	explainWidth = 260
	// recount is how often the counts of values follow the rows.
	recount = 250 * time.Millisecond
)

// filterBox is the box with its finished words and, below, what is wrong with
// them and what could come next.
func (l *List) filterBox(w *gui.Window) gui.View {
	b := &l.box
	if text, columns := l.T.Filter(), l.T.FilterColumns(); text != l.filled || !slices.Equal(columns, b.Columns) {
		b.Columns = columns
		b.Set(text)
		l.filled = text
	}
	b.Settle()
	if on := w.IsFocus(l.id("filter")); on != l.typing {
		if l.typing = on; on {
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
	width := l.boxWidth()
	var words []gui.View
	for i, word := range b.Words {
		words = append(words, l.word(w, i, word, min(width-70, 260)))
	}
	placeholder, faint, bg := "", l.body, l.c.Bg
	faint.Color = l.c.Muted
	if len(words) == 0 {
		placeholder = look.Cut(w, "Filter: name, ns:…, label:…, column:…   ( / )", fontSize, false, width-24)
	}
	offered := ""
	if b.At >= 0 && b.At < len(b.Offers) {
		offered = l.id("offer-" + strconv.Itoa(b.At))
	}
	// The box has the focus ring; that of the input is cut off.
	words = append(words, gui.Row(gui.ContainerCfg{
		Sizing: gui.FillFit, MinWidth: 90, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), Clip: true,
		Content: []gui.View{gui.Input(gui.InputCfg{
			ID: l.id("filter"), Text: b.Text, Placeholder: placeholder, A11YCfg: gui.A11YCfg{A11YLabel: "Filter " + l.opt.Label}, A11YActive: offered,
			Sizing: gui.FillFit, Padding: gui.NewPadding(2, 2, 2, 2), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0), TextStyle: l.body, PlaceholderStyle: faint,
			Colors:        gui.ColorSet{Base: bg, Hover: bg, Focus: bg, Border: bg, BorderFocus: bg},
			OnTextChanged: l.onFilter, OnEnter: l.onFilterEnter, OnKeyDown: l.onFilterKey,
		})},
	}))
	content := []gui.View{gui.Wrap(gui.ContainerCfg{
		Sizing: gui.FillFit, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(4), SizeBorder: gui.NoBorder, VAlign: gui.VAlignMiddle, Content: words,
	})}
	if b.Query() != "" {
		content = append(content, cross(l.id("clear"), "Clear", l.c.Muted, l.c.Hover, false, l.clear))
	}
	column := []gui.View{gui.Row(gui.ContainerCfg{
		ID: l.id("box"), Sizing: gui.FillFit, Color: l.c.Bg, ColorBorder: border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4),
		Padding: gui.NewPadding(3, 4, 3, 6), Spacing: gui.SpacingPx(4), VAlign: gui.VAlignMiddle, Content: content,
		OnClick: func(ctx gui.EventCtx) {
			l.FocusFilter(ctx.Window)
			ctx.Consume()
		},
	})}
	if why := l.T.Refused(); why != "" {
		style := l.small
		style.Color = l.c.Bad
		column = append(column, gui.Column(gui.ContainerCfg{
			ID: l.id("refused"), Sizing: gui.FillFit, Padding: gui.NewPadding(0, 2, 0, 2), SizeBorder: gui.NoBorder,
			A11YRole: gui.AccessRoleGroup, A11YState: gui.AccessStateLive, A11YCfg: gui.A11YCfg{A11YLabel: why},
			Content: []gui.View{gui.Text(gui.TextCfg{Text: why, TextStyle: style, Mode: gui.TextModeWrap, Sizing: gui.FillFit})},
		}))
	}
	if len(b.Offers) > 0 {
		column = append(column, l.offers(w, min(max(width, 240), 460)))
	}
	return gui.Column(gui.ContainerCfg{
		Sizing: gui.FixedFit, Width: width, Padding: gui.PaddingNone, Spacing: gui.SpacingPx(4), SizeBorder: gui.NoBorder, Content: column,
	})
}

// boxRoom is what the count, the status and the buttons leave to the filter
// box, and to why something is wrong with the rows.
func (l *List) boxRoom() float32 { return l.width - look.Room(320) - 40*float32(len(l.tools())) }

func (l *List) boxWidth() float32 {
	room := l.boxRoom()
	if l.explains() {
		room -= explainWidth
	}
	return max(min(680, room), 180)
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
		ID: l.id("word-" + strconv.Itoa(i)), Sizing: gui.FitFit, Color: tone.Fill, ColorBorder: tone.Line, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(4),
		Padding: gui.NewPadding(1, 1, 1, 6), Spacing: gui.SpacingPx(2), VAlign: gui.VAlignMiddle,
		Content: []gui.View{
			gui.Text(gui.TextCfg{Text: look.Cut(w, label, smallSize, false, width), TextStyle: style}),
			cross(l.id("drop-"+strconv.Itoa(i)), "Remove "+label, tone.Text, tone.Line, true, func(w *gui.Window) { l.drop(w, i) }),
		},
	})
}

// cross is a small button that takes something away. One that Backspace does
// the work of is no stop for Tab.
func cross(id, says string, ink, hover gui.Color, skip bool, do func(*gui.Window)) gui.View {
	return gui.Button(gui.ButtonCfg{
		ID: id, FocusDisabled: skip, Padding: gui.NewPadding(2, 4, 2, 4), SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(3),
		Colors:  gui.ColorSet{Base: hover.WithOpacity(0), Hover: hover, Click: hover, Focus: hover},
		A11YCfg: gui.A11YCfg{A11YLabel: says}, Content: []gui.View{look.Icon(gui.IconClose, ink, smallSize-2)},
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
		ID: l.id("over"), Float: true, FloatAutoFlip: true, FloatAnchor: gui.FloatBottomLeft, FloatTieOff: gui.FloatTopLeft, FloatOffsetY: 4, FloatZIndex: 50,
		Sizing: gui.FixedFit, Width: width, Color: l.c.Surface, ColorBorder: l.c.Border, SizeBorder: gui.BorderPx(1), Radius: gui.RadiusPx(6), Padding: gui.PadAll(4),
		Shadow:   &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 80), OffsetY: 4, BlurRadius: 14},
		A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: "Suggestions"},
		Content: []gui.View{gui.VirtualList(gui.VirtualListCfg{
			ID: l.id("offers"), ItemCount: len(b.Offers), FocusDisabled: true, Sizing: gui.FillFixed, Height: float32(min(len(b.Offers), offerRows)) * look.Room(offerHeight),
			Color: l.c.Surface, Padding: gui.PaddingNone, SizeBorder: gui.NoBorder, Radius: gui.RadiusPx(0),
			A11YCfg:    gui.A11YCfg{A11YLabel: "Suggestions"},
			ItemHeight: func(int, float32) float32 { return look.Room(offerHeight) },
			ItemKey:    func(i int) string { return b.Offers[i].Value },
			ItemView:   func(i int, _ float32) gui.View { return l.offer(w, i, width-60) },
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
			ID: l.id("offer-" + strconv.Itoa(i)), Sizing: gui.FillFixed, Height: look.Room(offerHeight), SizeBorder: gui.NoBorder, Padding: gui.NewPadding(0, 14, 0, 8), VAlign: gui.VAlignMiddle, Clip: true,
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
		ID: l.id("offer-" + strconv.Itoa(i)), Sizing: gui.FillFixed, Height: look.Room(offerHeight), Color: bg, Radius: gui.RadiusPx(4), SizeBorder: gui.NoBorder,
		Padding: gui.NewPadding(0, 14, 0, 8), Spacing: gui.SpacingPx(12), VAlign: gui.VAlignMiddle, Clip: true,
		Hover:    gui.HoverStyle{Color: l.c.Hover, Cursor: gui.CursorPointingHand},
		A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: name, A11YDescription: says},
		Content: []gui.View{
			look.Text(look.Cut(w, value, 13, false, width-float32(len(more))*7), l.c.Fg, 13), look.Gap(), l.text(more, l.small, l.c.Muted),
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
