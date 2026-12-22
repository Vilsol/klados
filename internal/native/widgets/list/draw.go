package list

import (
	"math"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/resource"
	core "github.com/Vilsol/klados/internal/ui/list"
)

const (
	padX     = 8
	square   = 10 // a container
	squareAt = 18 // from one to the next
	groupGap = 12
	dot      = 9 // health
	badgeH   = 20
	badgePad = 7
)

// snap moves a coordinate to a whole pixel of the screen, where text and
// lines are sharp.
func snap(dc *gui.DrawContext, v float32) float32 {
	return float32(math.Round(float64(v*dc.Scale))) / dc.Scale
}

// left is where column 0 of a half is drawn.
func (l *List) origin(pinned bool) float32 {
	if pinned {
		return 0
	}
	return -l.T.Left()
}

func (l *List) drawHead(dc *gui.DrawContext, pinned bool) {
	l.Draws++
	dc.FilledRect(0, dc.Height-1, dc.Width, 1, l.c.Border)
	sort := l.T.Sort()
	x0 := snap(dc, l.origin(pinned))
	y := snap(dc, (dc.Height-l.headH)/2)
	for i, c := range l.T.Columns() {
		s := l.T.Spans()[i]
		x := x0 + s.X
		if c.Pinned != pinned || x+s.W < 0 || x > dc.Width {
			continue
		}
		sorted := c.ID == sort.ColumnID
		style := l.head
		if sorted || (i == l.headOver && !l.edgeOver) {
			style.Color = l.c.Fg
		}
		room := s.W - 2*padX
		if sorted {
			room -= 14
		}
		measure := func(t string) float32 { return dc.TextWidth(t, style) }
		title := core.Cut(c.Title, room, measure)
		width := measure(title)
		tx := x + padX
		if c.Align == resource.AlignRight {
			tx = x + s.W - padX - width
		}
		dc.Text(snap(dc, tx), y, title, style)
		if sorted {
			ax, ay := tx+width+6, dc.Height/2
			if c.Align == resource.AlignRight {
				ax = tx - 14
			}
			color := l.c.Accent
			if l.T.Provisional() {
				color = l.c.Muted // not in this order yet
			}
			d := float32(2.5)
			if sort.Descending {
				d = -d
			}
			dc.FilledPolygon([]float32{ax, ay + d, ax + 4, ay - d, ax + 8, ay + d}, color)
		}
		line, w := l.c.Border, float32(1)
		if i == l.drag || (i == l.headOver && l.edgeOver) {
			line, w = l.c.Accent, 2
		}
		dc.FilledRect(snap(dc, x+s.W-w), 6, w, dc.Height-12, line)
	}
}

func (l *List) drawCorner(dc *gui.DrawContext) {
	dc.FilledRect(0, dc.Height-1, dc.Width, 1, l.c.Border)
}

func (l *List) drawBody(dc *gui.DrawContext, pinned bool) {
	l.Draws++
	if l.T.Body() == core.BodyLoading {
		for i := range min(int(dc.Height/l.T.RowHeight()), 12) {
			l.drawPlaceholders(dc, pinned, i, float32(i)*l.T.RowHeight())
		}
		return
	}
	if l.T.Body() != core.BodyRows {
		return
	}
	h := l.T.RowHeight()
	x0 := snap(dc, l.origin(pinned))
	selected, _ := l.T.Selected()
	hovered := l.T.Hovered()
	l.T.Rows(func(i int, y float32, r *core.Row) {
		y = snap(dc, y)
		if r == nil {
			l.drawPlaceholders(dc, pinned, i, y)
			return
		}
		switch {
		case r.Key.UID == selected.UID && l.focused:
			dc.FilledRect(0, y, dc.Width, h, l.c.Selected)
		case r.Key.UID == selected.UID:
			dc.FilledRect(0, y, dc.Width, h, l.c.SelectedIdle)
		case i == hovered:
			dc.FilledRect(0, y, dc.Width, h, l.c.Hover)
		}
		if pinned == l.firstPinned() && r.Key.UID == l.T.Opened() {
			dc.FilledRect(0, y, 3, h, l.c.Accent)
		}
	})
	for i, c := range l.T.Columns() {
		s := l.T.Spans()[i]
		x := x0 + s.X
		if c.Pinned != pinned || x+s.W < 0 || x > dc.Width {
			continue
		}
		dc.FilledRect(snap(dc, x+s.W-1), 0, 1, dc.Height, l.c.Line)
		l.T.Rows(func(_ int, y float32, r *core.Row) {
			if r != nil {
				l.drawCell(dc, r, c, &r.Cells[i], x, snap(dc, y), s.W, h)
			}
		})
	}
}

// firstPinned: the first column on the left is a pinned one.
func (l *List) firstPinned() bool { return l.T.PinnedWidth() > 0 }

// ink is the colour of a shape: fainter while the rows may not be right any
// more. Text is muted then, not faint: it has to be read all the same.
func (l *List) ink(c gui.Color) gui.Color {
	if l.T.Status().Stale {
		return c.WithOpacity(0.5)
	}
	return c
}

func (l *List) drawCell(dc *gui.DrawContext, r *core.Row, col core.Column, c *core.Cell, x, y, w, h float32) {
	left, room := x+padX, w-2*padX
	if room <= 0 {
		return
	}
	switch c.Kind {
	case core.Badge:
		l.drawBadge(dc, c, col, left, y, room, h)
		return
	case core.Containers:
		l.drawContainers(dc, c, left, y, x+w-2, h)
		return
	case core.Loading:
		dc.FilledRoundedRect(left, y+h/2-5, min(64, room), 10, 4, l.c.Placeholder)
		return
	case core.Progress:
		bar := min(56, room*0.4)
		by := y + h/2 - 3
		dc.FilledRoundedRect(left, by, bar, 6, 3, l.c.Placeholder)
		if c.Fraction > 0 {
			dc.FilledRoundedRect(left, by, max(bar*c.Fraction, 6), 6, 3, l.ink(l.c.Accent))
		}
		left, room = left+bar+8, room-bar-8
	}
	if col.ID == core.NameID && r.Health != core.NoHealth {
		color := l.c.Healthy
		switch r.Health {
		case core.Unhealthy:
			color = l.c.Bad
		case core.Progressing:
			color = l.c.Creating
		}
		dc.FilledCircle(left+dot/2, y+h/2, dot/2, l.ink(color))
		left, room = left+dot+7, room-dot-7
	}
	if room <= 0 || c.Text == "" {
		return
	}
	style := l.body
	switch c.Kind {
	case core.Age, core.Pending, core.NotLoaded, core.Unavailable:
		style.Color = l.c.Muted
	case core.Failed:
		style.Color = l.c.Tones[core.Bad].Text
	}
	if l.T.Status().Stale {
		style.Color = l.c.Muted
	}
	text := c.Fit(room, l.measure)
	switch col.Align {
	case resource.AlignRight:
		left += max(room-l.measure(text), 0)
	case resource.AlignCenter:
		left += max(room-l.measure(text), 0) / 2
	}
	dc.Text(snap(dc, left), snap(dc, y+(h-l.bodyH)/2), text, style)
}

func (l *List) drawBadge(dc *gui.DrawContext, c *core.Cell, col core.Column, left, y, room, h float32) {
	text := c.Fit(room-2*badgePad, l.measureSmall)
	w := l.measureSmall(text) + 2*badgePad
	if col.Align == resource.AlignRight {
		left += max(room-w, 0)
	}
	tone := l.c.Tones[c.Tone]
	left, top := snap(dc, left), snap(dc, y+(h-badgeH)/2)
	dc.FilledRoundedRect(left, top, w, badgeH, 4, l.ink(tone.Fill))
	dc.RoundedRect(left+0.5, top+0.5, w-1, badgeH-1, 4, l.ink(tone.Line), 1)
	style := l.small
	style.Color = tone.Text
	dc.Text(snap(dc, left+badgePad), snap(dc, top+(badgeH-l.smallH)/2), text, style)
}

// drawContainers draws a square per container: init containers, then the main
// ones, then the ephemeral ones, with a gap between the groups.
func (l *List) drawContainers(dc *gui.DrawContext, c *core.Cell, x, y, end, h float32) {
	fade := func(color gui.Color) gui.Color {
		if c.Terminating {
			color = color.WithOpacity(0.6)
		}
		return l.ink(color)
	}
	x, top := x+2, snap(dc, y+(h-square)/2)
	for i, sq := range c.Containers {
		if i > 0 && c.Containers[i-1].Group != sq.Group {
			dc.FilledRect(snap(dc, x-3), top+square/2, 7, 1, fade(l.c.Muted))
			x += groupGap
		}
		room := end - x
		if i < len(c.Containers)-1 {
			room -= 22 // the next one, or a …
		}
		if room < square {
			style := l.small
			style.Color = l.c.Muted
			dc.Text(x-2, snap(dc, y+(h-l.smallH)/2), "…", style)
			return
		}
		left := snap(dc, x)
		outline := func(color gui.Color) {
			dc.RoundedRect(left+0.75, top+0.75, square-1.5, square-1.5, 2.5, fade(color), 1.5)
		}
		switch sq.State {
		case "creating":
			dc.FilledRoundedRect(left, top, square, square, 3, fade(l.c.Creating))
		case "starting":
			dc.FilledRoundedRect(left, top, square, square, 3, fade(l.c.Starting))
		case "healthy":
			dc.FilledRoundedRect(left, top, square, square, 3, fade(l.c.Healthy))
		case "crashloop":
			dc.FilledRoundedRect(left, top, square, square, 3, fade(l.c.Bad))
		case "failed":
			outline(l.c.Bad)
		case "completed":
			outline(l.c.Healthy)
		case "blocked":
			dc.FilledRect(left, top+square/2-1, square, 2, fade(l.c.Bad))
		default:
			outline(l.c.Thumb)
		}
		if sq.Restarts > 0 {
			dc.RoundedRect(left-2.75, top-2.75, square+5.5, square+5.5, 5, fade(l.c.Creating), 1.5)
		}
		x += squareAt
	}
}

func (l *List) drawPlaceholders(dc *gui.DrawContext, pinned bool, row int, y float32) {
	x0 := l.origin(pinned)
	for i, c := range l.T.Columns() {
		if s := l.T.Spans()[i]; c.Pinned == pinned && s.W > 3*padX {
			w := (s.W - 2*padX) * (0.4 + float32((row+i)%4)*0.1)
			dc.FilledRoundedRect(x0+s.X+padX, y+l.T.RowHeight()/2-5, min(w, 240), 10, 4, l.c.Placeholder)
		}
	}
}

func (l *List) drawVBar(dc *gui.DrawContext) {
	if at, length, ok := l.vThumb(); ok {
		dc.FilledRoundedRect(3, float32(at)+2, dc.Width-5, float32(length)-4, 3, l.thumb())
	}
}

func (l *List) drawHBar(dc *gui.DrawContext) {
	if at, length, ok := l.hThumb(); ok {
		dc.FilledRoundedRect(float32(at)+2, 3, float32(length)-4, dc.Height-5, 3, l.thumb())
	}
}

func (l *List) thumb() gui.Color {
	if l.barOver {
		return l.c.ThumbHot
	}
	return l.c.Thumb
}

// natural is the width that shows what a column has on screen in full.
func (l *List) natural(col int) float32 {
	c := l.T.Columns()[col]
	w := l.measureSmall(c.Title)*1.1 + 22
	l.T.Rows(func(_ int, _ float32, r *core.Row) {
		if r == nil {
			return
		}
		cell := &r.Cells[col]
		var need float32
		switch cell.Kind {
		case core.Badge:
			need = l.measureSmall(cell.Text) + 2*badgePad
		case core.Containers:
			need = float32(len(cell.Containers))*squareAt + 2*groupGap
		case core.Progress:
			need = l.measure(cell.Text)*1.7 + 8
		default:
			need = l.measure(cell.Text)
		}
		if c.ID == core.NameID && r.Health != core.NoHealth {
			need += dot + 7
		}
		w = max(w, need)
	})
	return float32(math.Ceil(float64(w))) + 2*padX + 1
}
