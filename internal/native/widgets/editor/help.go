package editor

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/editor"
)

const (
	offers     = 8 // that show at a time
	helpWidth  = 420
	helpLength = 600
	// hintAfter is how long the pointer has to stay on a word.
	hintAfter = 500 * time.Millisecond
	mostLinks = 3
)

func offerRow() float32 { return look.Px(26) }
func linkRow() float32  { return look.Px(22) }

// hint is what is known of the word under the pointer.
type hint struct {
	text  string
	x, y  float32 // in the text canvas, below the row
	timer *time.Timer
	shown bool
}

// offer opens the completions for what stands before the caret, or for nothing
// yet if they were asked for.
func (e *Editor) offer(asked bool) {
	if e.popup = nil; e.opt.Help == nil || !e.editable {
		return
	}
	head := e.S.Doc.Primary().Head
	// What was typed is in the text already: it stays, without help.
	list, _ := caught.Do(context.Background(), "completing a text", func() (core.CompletionList, error) { return e.opt.Help.Complete(e.S, head), nil })
	if len(list.Items) > 0 && (asked || head > list.From) {
		e.popup = core.NewPopup(e.S, list)
	}
}

// follow has the completions be those for what was typed since.
func (e *Editor) follow() {
	if e.popup != nil && !e.popup.Refilter(e.S) {
		e.popup = nil
	}
}

// offerKey handles the keys of the completions.
func (e *Editor) offerKey(ev *gui.Event) bool {
	ctrl, shift, alt := pressed(ev)
	if ev.KeyCode == gui.KeySpace && ctrl && !shift && !alt {
		e.offer(true)
		return true
	}
	if e.popup == nil || ctrl || alt || shift {
		return false
	}
	switch ev.KeyCode {
	case gui.KeyUp:
		e.popup.Move(-1, offers)
	case gui.KeyDown:
		e.popup.Move(1, offers)
	case gui.KeyPageUp:
		e.popup.Move(-offers, offers)
	case gui.KeyPageDown:
		e.popup.Move(offers, offers)
	case gui.KeyEnter, gui.KeyKPEnter, gui.KeyTab:
		e.accept()
	case gui.KeyEscape:
		e.popup = nil
	default:
		return false
	}
	return true
}

// Offers is how many completions there are now.
func (e *Editor) Offers() int {
	if e.popup == nil {
		return 0
	}
	return len(e.popup.Filtered)
}

func (e *Editor) accept() {
	p := e.popup
	e.popup = nil
	p.Accept(e.S)
}

// float is a box over the text at a place of the text canvas, whose line is
// above it, or below it where there is no room.
func (e *Editor) float(w *gui.Window, cfg gui.ContainerCfg, x, y, height float32) gui.View {
	c := e.c
	_, window := w.WindowSize()
	if below := e.y + y + height; below > float32(window)-4 && e.y+y-e.S.View.LineHeight-height > 0 {
		y -= e.S.View.LineHeight + height + 4
	}
	width := min(look.Px(helpWidth), e.width+e.gutterWidth())
	cfg.Float, cfg.FloatZIndex, cfg.Sizing, cfg.Width = true, 40, gui.FixedFit, width
	cfg.FloatOffsetX, cfg.FloatOffsetY = e.x-e.ownX+max(min(x, e.width-width), -e.gutterWidth()), e.y-e.ownY+y+2
	cfg.Color, cfg.ColorBorder, cfg.SizeBorder, cfg.Radius = c.Surface, c.Border, look.TipBorder.Border(), look.TipRadius.Radius()
	cfg.Shadow = &gui.BoxShadow{Color: gui.RGBA(0, 0, 0, 80), OffsetY: 3, BlurRadius: 10}
	return gui.Column(cfg)
}

func (e *Editor) prose(s string, color gui.Color) gui.View {
	if r := []rune(s); len(r) > helpLength {
		s = string(r[:helpLength]) + "…"
	}
	return gui.Text(gui.TextCfg{Text: s, TextStyle: look.PlainStyle(color, look.TipText.Set()), Mode: gui.TextModeWrap, Sizing: gui.FillFit})
}

// help is what floats over the text.
func (e *Editor) help(w *gui.Window) []gui.View {
	switch {
	case e.popup != nil && e.focused:
		return []gui.View{e.offered(w)}
	case e.hint.shown:
		lines := float32(strings.Count(e.hint.text, "\n") + 1 + len(e.hint.text)/60)
		content := []gui.View{e.prose(e.hint.text, e.c.Fg)}
		for i, url := range e.links() {
			content = append(content, e.link(w, i, url))
		}
		return []gui.View{e.float(w, gui.ContainerCfg{
			ID: e.id("hint"), Padding: look.Pad(look.TipPadY, look.TipPadX), Spacing: look.SpaceXXS.Gap(), A11YRole: gui.AccessRoleGroup, A11YCfg: gui.A11YCfg{A11YLabel: e.hint.text}, Content: content,
			OnMouseMove: func(ctx gui.EventCtx) { // it stays, so that its links can be reached
				ctx.Window.SetMouseCursorArrow()
				ctx.Consume()
			},
		}, e.hint.x, e.hint.y, 2*look.TipPadY.Px()+look.Px(15)*lines+linkRow()*float32(len(content)-1))}
	}
	return nil
}

var link = regexp.MustCompile(`https?://[^\s"'<>()]*[^\s"'<>().,;:]`)

// links are those of the hint.
func (e *Editor) links() []string {
	if e.opt.Open == nil {
		return nil
	}
	all := link.FindAllString(e.hint.text, -1)
	slices.Sort(all)
	all = slices.Compact(all)
	return all[:min(len(all), mostLinks)]
}

func (e *Editor) link(w *gui.Window, n int, url string) gui.View {
	clear := e.c.Surface.WithOpacity(0)
	return gui.Button(gui.ButtonCfg{
		ID: e.id("link-" + strconv.Itoa(n)), Sizing: gui.FitFixed, Height: linkRow() - 2, Padding: gui.PadVH(0, look.SpaceXS.Px()), SizeBorder: gui.NoBorder, Radius: look.ButtonRadius.Radius(),
		Colors:   gui.ColorSet{Base: clear, Hover: e.c.Hover, Click: e.c.Hover, Focus: clear, Border: clear, BorderFocus: e.c.Accent},
		A11YRole: gui.AccessRoleLink, A11YCfg: gui.A11YCfg{A11YLabel: url}, Content: []gui.View{look.Small(look.CutMiddle(w, url, look.TextSmall.Set(), false, look.Px(helpWidth-30)), e.c.Link)},
		OnClick: func(ctx gui.EventCtx) {
			e.opt.Open(ctx.Window, url)
			e.noHint(ctx.Window)
			ctx.Consume()
		},
	})
}

func (e *Editor) offered(w *gui.Window) gui.View {
	c, p := e.c, e.popup
	last := min(p.Scroll+offers, len(p.Filtered))
	var content []gui.View
	for i := p.Scroll; i < last; i++ {
		item := p.Filtered[i]
		color, state, detail := c.Surface, gui.AccessStateNone, item.Detail
		if item.Required {
			detail = strings.TrimSpace(detail + ", required")
		}
		says := detail
		if i == p.Selected {
			color, state = c.Selected, gui.AccessStateSelected
			if item.Doc != "" {
				says = strings.TrimPrefix(detail+". "+item.Doc, ". ")
			}
		}
		code := e.style
		code.Color = c.Fg
		content = append(content, gui.Row(gui.ContainerCfg{
			ID: e.id("offer-" + item.Label), Sizing: gui.FillFixed, Height: offerRow(), Color: color, Padding: gui.PadVH(0, look.SpaceM.Px()), Spacing: look.SpaceM.Gap(), SizeBorder: gui.NoBorder, Radius: look.MenuItemRadius.Radius(),
			VAlign: gui.VAlignMiddle, Clip: true, A11YRole: gui.AccessRoleListItem, A11YState: state, A11YCfg: gui.A11YCfg{A11YLabel: item.Label, A11YDescription: says},
			Content: []gui.View{gui.Text(gui.TextCfg{Text: item.Label, TextStyle: code}), look.Gap(), look.Small(detail, c.Muted)},
			OnClick: func(ctx gui.EventCtx) {
				p.Selected = i
				e.change(ctx.Window, func() bool {
					e.accept()
					return true
				})
				e.Focus(ctx.Window)
				ctx.Consume()
			},
		}))
	}
	height := float32(len(content))*offerRow() + 2*look.MenuPad.Px()
	if doc := p.Filtered[p.Selected].Doc; doc != "" {
		content = append(content, look.Rule(c), gui.Row(gui.ContainerCfg{
			ID: e.id("offer"), Sizing: gui.FillFit, Padding: look.PadAll(look.SpaceS), SizeBorder: gui.NoBorder, A11YRole: gui.AccessRoleGroup,
			A11YCfg: gui.A11YCfg{A11YLabel: p.Filtered[p.Selected].Label + ": " + doc}, Content: []gui.View{e.prose(doc, c.Muted)},
		}))
		height += 2*look.SpaceS.Px() + look.Px(15)*float32(min(len(doc), helpLength)/60+1)
	}
	row, x := e.S.Caret(p.List.From)
	return e.float(w, gui.ContainerCfg{
		ID: e.id("offers"), Padding: look.PadAll(look.MenuPad), Spacing: gui.NoSpacing, A11YRole: gui.AccessRoleList, A11YCfg: gui.A11YCfg{A11YLabel: "Completions"}, Content: content,
	}, x, e.S.View.LineY(row)+e.S.View.LineHeight, height)
}

// pointAt has the hint follow the pointer.
func (e *Editor) pointAt(w *gui.Window, x, y float32) {
	if past := y - e.hint.y; e.hint.shown && (past >= 0 && past < 4 || past < -e.S.View.LineHeight && past > -e.S.View.LineHeight-4) {
		return // on its way to the hint
	}
	row := e.S.View.LineAt(y, e.S.Rows.Count())
	text := ""
	if e.popup == nil && e.S.Rows.Count() > 0 && y < e.S.View.LineY(e.S.Rows.Count()) {
		text = e.about(e.offsetAt(x, y))
	}
	if text == e.hint.text {
		return
	}
	e.noHint(w)
	if text == "" {
		return
	}
	e.hint = hint{text: text, x: x, y: e.S.View.LineY(row) + e.S.View.LineHeight}
	e.hint.timer = time.AfterFunc(hintAfter, func() {
		w.QueueCommand(func(w *gui.Window) {
			if e.hint.text == text {
				e.hint.shown = true
				w.InvalidateLayout()
			}
		})
	})
}

func (e *Editor) noHint(w *gui.Window) {
	if e.hint.timer != nil {
		e.hint.timer.Stop()
	}
	if e.hint.shown {
		w.InvalidateLayout()
	}
	e.hint = hint{}
}

// about says what is wrong at a place of the text, or what the field is.
func (e *Editor) about(off int) string {
	for _, p := range e.S.Problems() {
		if p.From <= off && off <= p.To {
			return p.Message
		}
	}
	if e.opt.Help == nil {
		return ""
	}
	says, _ := caught.Do(context.Background(), "explaining a field", func() (string, error) { return e.opt.Help.Hover(e.S, off), nil })
	return says
}
