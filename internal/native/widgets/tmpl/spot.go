package tmpl

import (
	"strconv"

	"github.com/go-gui-org/go-gui/gui"
)

// spot is where a part of the panel was laid out last.
type spot struct {
	frame            uint64
	y, width, height float32
	focused          bool // the keyboard is in it
	near             bool // as it was drawn
	pane             pane
}

// pane is what a spot scrolls in, as it was laid out last.
type pane struct {
	id                  string
	offset, top, height float32
}

func (p *Panel) spot(id string) *spot {
	s := p.spots[id]
	if s == nil {
		s = &spot{}
		p.spots[id] = s
	}
	s.frame, s.near = p.frame, p.near(s)
	return s
}

// near says whether a spot is on the screen or less than a screen away from it.
func (p *Panel) near(s *spot) bool {
	y, in := s.y, s.pane
	if in.id != "" {
		y += p.w.ScrollVerticalOffset(in.id) - in.offset
	}
	return s.height > 0 && y+s.height > in.top-in.height && y < in.top+2*in.height
}

// placed is the AmendLayout of the part that stands there.
func (p *Panel) placed(s *spot) func(gui.EventCtx) {
	return func(ctx gui.EventCtx) {
		l, focus := ctx.Layout, ctx.Window.FocusID()
		if up := scroller(l.Parent); up != nil {
			s.pane = pane{up.Shape.ID, ctx.Window.ScrollVerticalOffset(up.Shape.ID), up.Shape.Y, up.Shape.Height}
		} else {
			_, height := ctx.Window.WindowSize()
			s.pane = pane{height: float32(height)}
		}
		s.y, s.width, s.height = l.Shape.Y, l.Shape.Width, l.Shape.Height
		s.focused = false
		if focus != "" {
			_, s.focused = l.FindByID(focus)
		}
		if p.near(s) != s.near {
			ctx.Window.QueueCommand(func(w *gui.Window) { w.InvalidateLayout() })
		}
	}
}

// scroller is what l scrolls up and down in, l itself or something around it.
func scroller(l *gui.Layout) *gui.Layout {
	for ; l != nil; l = l.Parent {
		if s := l.Shape; s.Scrollable && s.ScrollMode != gui.ScrollHorizontalOnly {
			return l
		}
	}
	return nil
}

// revealFocus scrolls to what got the keyboard, if that is out of sight: the toolkit
// does not. What scrolls by itself inside the panel sees to its own parts.
func (p *Panel) revealFocus(w *gui.Window, panel *gui.Layout) {
	focus := w.FocusID()
	if focus == p.focus {
		return
	}
	p.focus = focus
	around := scroller(panel.Parent)
	to, in := panel.FindByID(focus)
	if !in || around == nil {
		return
	}
	for up := scroller(to.Parent); up != nil && up != around; up = scroller(up.Parent) {
		to = up
	}
	const room = 4 // for the line around it
	s, v := to.Shape, around.Shape
	above, below := v.Y+v.Padding.Top+room-s.Y, s.Y+s.Height+room-(v.Y+v.Height-v.Padding.Bottom)
	if by := min(below, -above); below > 0 && by > 0 {
		w.QueueCommand(func(w *gui.Window) { w.ScrollVerticalBy(v.ID, -by) })
	} else if by := min(above, -below); above > 0 && by > 0 {
		w.QueueCommand(func(w *gui.Window) { w.ScrollVerticalBy(v.ID, by) })
	}
}

// partSize is how many entries of a long list are drawn or left out together.
const partSize = 20

// parts draws n entries. Of many, those that are more than a screen away are
// room as high as they were: they would cost each frame what they do in sight.
// stop is an entry that the keyboard goes to, -1 for none that is known.
func (at Place) parts(id string, n, stop int, gap float32, draw func(i int) []gui.View) (out []gui.View) {
	entries := func(from, to int) (out []gui.View) {
		for i := from; i < to; i++ {
			out = append(out, draw(i)...)
		}
		return out
	}
	if n <= 2*partSize {
		return entries(0, n)
	}
	for from := 0; from < n; from += partSize {
		part := id + ":part-" + strconv.Itoa(from/partSize)
		s := at.Panel.spot(part)
		cfg := bare(gui.ContainerCfg{ID: part, Spacing: gui.SpacingPx(gap), AmendLayout: at.Panel.placed(s)})
		if s.near || s.focused || s.height == 0 || stop >= from && stop < from+partSize || s.width != at.Width {
			cfg.Content = entries(from, min(from+partSize, n))
		} else {
			cfg.Sizing, cfg.Height = gui.FillFixed, s.height
		}
		out = append(out, gui.Column(cfg))
	}
	return out
}
