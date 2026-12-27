package list

import (
	"math"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/resource"
	core "github.com/Vilsol/klados/internal/ui/list"
)

// sparkText is the room of the value beside its line, which is not drawn if there is
// little left for it.
const sparkText = 92

// sizes are those of what is drawn with every row, for the text size of the theme.
type sizes struct {
	pad, gutter                              float32
	badgePad, badgeH, badgeRadius, badgeLine float32
	dot, dotGap                              float32
	square, squareRadius                     float32
	squareStep, groupGap                     float32 // from one square to the next, and more
	tick, tickRadius, tickLine               float32
	bar, barWidth                            float32
	arrow, arrowGap                          float32
	gap                                      float32 // between chips, and to small signs
	more                                     float32 // the room of a …
	mark                                     float32 // of a plugin's column
	placeholder, spark, sparkLeast, opened   float32
	head, scroll                             float32 // the titles, and the bar to scroll with
}

func sizesNow(smallH float32) sizes {
	line := look.BadgeBorder.Set()
	return sizes{
		pad: look.ListPadX.Px(), gutter: look.ListCheckRoom.Px(),
		badgePad: look.BadgePadX.Px() + line, badgeH: 2*(look.BadgePadY.Px()+line) + smallH, badgeRadius: look.BadgeRadius.Px(), badgeLine: line,
		dot: look.DotSize.Px(), dotGap: look.DotGap.Px(),
		square: look.SquareSize.Px(), squareRadius: look.SquareRadius.Px(),
		squareStep: look.SquareSize.Px() + look.SquareGap.Px(), groupGap: look.SquareGroupGap.Px(),
		tick: look.CheckSize.Px(), tickRadius: look.CheckRadius.Px(), tickLine: look.CheckBorder.Set(),
		bar: look.GaugeHeight.Px(), barWidth: look.Px(56),
		arrow: look.Px(8), arrowGap: look.SpaceS.Px(),
		gap: look.SpaceXS.Px(), more: look.Px(18), mark: look.Px(14),
		placeholder: look.Px(10), spark: look.Px(sparkText), sparkLeast: look.Px(20), opened: look.Px(3),
		head: look.ListHead.Px(), scroll: look.BarSize.Px(),
	}
}

// origin is where column 0 of a half is drawn.
func (l *List) origin(pinned bool) float32 {
	if pinned {
		return 0
	}
	return -l.T.Left()
}

func (l *List) drawHead(dc *gui.DrawContext, pinned bool) {
	l.Draws++
	dc.FilledRect(0, dc.Height-1, dc.Width, 1, l.c.Border)
	if pinned && l.ticks() {
		l.drawTick(dc, 0, dc.Height-1, l.pickedMark())
	}
	sort := l.T.Sort()
	x0 := look.Snap(dc, l.origin(pinned))
	y := look.Snap(dc, (dc.Height-l.headH)/2)
	for i, c := range l.T.Columns() {
		s := l.T.Spans()[i]
		x := x0 + s.X
		if s.Held != pinned || x+s.W < 0 || x > dc.Width {
			continue
		}
		sorted := c.ID == sort.ColumnID
		style := l.head
		if sorted || (i == l.headOver && !l.edgeOver && !c.Unsorted) {
			style.Color = l.c.Fg
		}
		if c.ID == l.focusedCol {
			dc.RoundedRect(x+2, 3, s.W-5, dc.Height-7, 4, l.c.Accent, 1.5)
		}
		if l.moving != nil && c.ID == l.moving.id {
			dc.FilledRect(x, 0, s.W-1, dc.Height-1, l.c.Selected)
		}
		room := s.W - 2*l.px.pad
		if sorted {
			room -= l.px.arrow + l.px.arrowGap
		}
		if c.Plugin != "" {
			room -= l.px.mark
		}
		measure := func(t string) float32 { return dc.TextWidth(t, style) }
		title := core.Cut(c.Title, room, measure)
		width := measure(title)
		tx := x + l.px.pad
		if c.Align == resource.AlignRight {
			tx = x + s.W - l.px.pad - width
		}
		dc.Text(look.Snap(dc, tx), y, title, style)
		if c.Plugin != "" {
			mx := tx + width + l.px.gap
			if c.Align == resource.AlignRight {
				mx = tx - l.px.mark
			} else {
				width += l.px.mark
			}
			dc.Text(look.Snap(dc, mx), y+1, gui.IconPlug, l.icon)
		}
		if sorted {
			ax, ay := tx+width+l.px.arrowGap, dc.Height/2
			if c.Align == resource.AlignRight {
				ax = tx - l.px.arrow - l.px.arrowGap
			}
			color := l.c.Accent
			if says, _ := l.T.Order(); says != "" {
				color = l.c.Muted // not in this order yet
			}
			d := l.px.arrow * 0.3125
			if sort.Descending {
				d = -d
			}
			dc.FilledPolygon([]float32{ax, ay + d, ax + l.px.arrow/2, ay - d, ax + l.px.arrow, ay + d}, color)
		}
		line, w := l.c.Border, float32(1)
		if i == l.drag || (i == l.headOver && l.edgeOver) {
			line, w = l.c.Accent, 2
		}
		dc.FilledRect(look.Snap(dc, x+s.W-w), 6, w, dc.Height-12, line)
	}
	l.drawEdge(dc, pinned)
}

// drawEdge is the edge between the pinned columns and the others, which is
// over them while they are scrolled, and the line where a moved one would go.
func (l *List) drawEdge(dc *gui.DrawContext, pinned bool) {
	if pinned {
		if dc.Width < l.width {
			dc.FilledRect(dc.Width-1, 0, 1, dc.Height, l.c.Thumb)
		}
		return
	}
	if _, _, at := l.T.Across(); at > 0 {
		for i := range 8 {
			dc.FilledRect(float32(i), 0, 1, dc.Height, l.c.Scrim.WithOpacity(0.3*float32(8-i)/8))
		}
	}
	if l.moving != nil {
		if _, line := l.dropAt(); line >= 0 {
			dc.FilledRect(look.Snap(dc, max(line-l.T.Left()-1, 0)), 0, 2, dc.Height, l.c.Accent)
		}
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
	x0 := look.Snap(dc, l.origin(pinned))
	selected, _ := l.T.Selected()
	hovered := l.T.Hovered()
	l.T.Rows(func(i int, y float32, r *core.Row) {
		y = look.Snap(dc, y)
		if r == nil {
			l.drawPlaceholders(dc, pinned, i, y)
			return
		}
		switch {
		case r.Key.UID == selected.UID && l.focused:
			dc.FilledRect(0, y, dc.Width, h, l.c.Selected)
		case r.Key.UID == selected.UID:
			dc.FilledRect(0, y, dc.Width, h, l.c.SelectedIdle)
		case l.T.IsPicked(r.Key.UID):
			dc.FilledRect(0, y, dc.Width, h, l.c.SelectedIdle)
		case i == hovered:
			dc.FilledRect(0, y, dc.Width, h, l.c.Hover)
		}
		if pinned {
			m := unmarked
			if l.T.IsPicked(r.Key.UID) {
				m = marked
			}
			if l.ticks() {
				l.drawTick(dc, y, h, m)
			}
			if r.Key.UID == l.T.Opened() {
				dc.FilledRect(0, y, l.px.opened, h, l.c.Accent)
			}
		}
	})
	for i, c := range l.T.Columns() {
		s := l.T.Spans()[i]
		x := x0 + s.X
		if s.Held != pinned || x+s.W < 0 || x > dc.Width {
			continue
		}
		dc.FilledRect(look.Snap(dc, x+s.W-1), 0, 1, dc.Height, l.c.Line)
		w := s.W
		if pinned {
			w = min(w, dc.Width-x) // there may be no room for all of it
		}
		if c.Type == resource.RenderUsage {
			l.drawLines(dc, i, x, w, h)
		}
		l.T.Rows(func(_ int, y float32, r *core.Row) {
			if r != nil {
				l.drawCell(dc, r, c, &r.Cells[i], x, look.Snap(dc, y), w, h)
			}
		})
	}
	l.drawEdge(dc, pinned)
}

// ink is the colour of a shape: fainter while the rows may not be right any
// more. Text is muted then, not faint: it has to be read all the same.
func (l *List) ink(c gui.Color) gui.Color {
	if l.T.Status().Stale {
		return c.WithOpacity(0.5)
	}
	return c
}

// Solid is the colour of a bar, a dot or a square of a tone.
func Solid(c *look.Colors, t core.Tone) gui.Color {
	switch t {
	case core.Neutral:
		return c.Muted
	case core.OK:
		return c.Healthy
	case core.Warn:
		return c.Creating
	case core.Bad:
		return c.Failed
	}
	return c.Accent
}

func (l *List) drawCell(dc *gui.DrawContext, r *core.Row, col core.Column, c *core.Cell, x, y, w, h float32) {
	left, room := x+l.px.pad, w-2*l.px.pad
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
	case core.Chips:
		l.drawChips(dc, c, left, y, room, h)
		return
	case core.Loading:
		dc.FilledRoundedRect(left, y+(h-l.px.placeholder)/2, min(6*l.px.placeholder, room), l.px.placeholder, l.px.badgeRadius, l.c.Placeholder)
		return
	case core.Progress:
		bar, high := min(l.px.barWidth, room*0.4), l.px.bar
		by := y + (h-high)/2
		dc.FilledRoundedRect(left, by, bar, high, high/2, l.c.Placeholder)
		if c.Fraction > 0 {
			dc.FilledRoundedRect(left, by, max(bar*c.Fraction, high), high, high/2, l.ink(Solid(l.c, c.Tone)))
		}
		left, room = left+bar+l.px.pad, room-bar-l.px.pad
	case core.Spark:
		if line := l.lineRoom(room); line > 0 {
			left, room = left+line+l.px.dotGap, room-line-l.px.dotGap
		}
	}
	if col.ID == core.NameID && r.Health != core.NoHealth {
		color := l.c.Healthy
		switch r.Health {
		case core.Unhealthy:
			color = l.c.Failed
		case core.Progressing:
			color = l.c.Creating
		}
		dot := l.px.dot
		dc.FilledCircle(left+dot/2, y+h/2, dot/2, l.ink(color))
		left, room = left+dot+l.px.dotGap, room-dot-l.px.dotGap
	}
	if room <= 0 || c.Text == "" {
		return
	}
	style, measure := l.body, l.measure
	if c.Mono {
		style, measure = l.mono, l.measureMono
	}
	switch {
	case c.Link:
		style.Color = l.c.Link
	case c.Tone != core.NoTone && c.Kind != core.Progress:
		style.Color = l.c.Tones[c.Tone].Text
	case c.Kind == core.Age, c.Kind == core.Pending, c.Kind == core.NotLoaded, c.Kind == core.Unavailable:
		style.Color = l.c.Muted
	}
	if l.T.Status().Stale {
		style.Color = l.c.Muted
	}
	text := c.Fit(room, measure)
	switch col.Align {
	case resource.AlignRight:
		left += max(room-measure(text), 0)
	case resource.AlignCenter:
		left += max(room-measure(text), 0) / 2
	}
	dc.Text(look.Snap(dc, left), look.Snap(dc, y+(h-l.bodyH)/2), text, style)
}

// lineRoom is what a Spark's value leaves to its line, 0 if that is too little.
func (l *List) lineRoom(room float32) float32 {
	if line := room - l.px.spark; line >= l.px.sparkLeast {
		return line
	}
	return 0
}

// drawLines draws the lines of column i, whose cells are Sparks: first what is
// under all of them, then all of them, as one shape each.
func (l *List) drawLines(dc *gui.DrawContext, i int, x, w, h float32) {
	x, w = x+l.px.pad, l.lineRoom(w-2*l.px.pad)
	if w == 0 {
		return
	}
	color := l.ink(l.c.Accent)
	each := func(draw func(at []float32, bottom float32)) {
		l.T.Rows(func(_ int, y float32, r *core.Row) {
			if r == nil || len(r.Cells[i].Line) == 0 {
				return
			}
			y, h := look.Snap(dc, y)+5, h-10
			l.points = l.points[:0]
			for j, v := range r.Cells[i].Line {
				if j%2 == 0 {
					l.points = append(l.points, x+v*w)
				} else {
					l.points = append(l.points, y+(1-v)*h)
				}
			}
			draw(l.points, y+h)
		})
	}
	under := color.WithOpacity(0.2)
	each(func(at []float32, bottom float32) {
		for j := 2; j < len(at); j += 2 {
			dc.FilledPolygon([]float32{at[j-2], at[j-1], at[j], at[j+1], at[j], bottom, at[j-2], bottom}, under)
		}
	})
	each(func(at []float32, _ float32) { dc.Polyline(at, color, 1) })
}

func (l *List) drawBadge(dc *gui.DrawContext, c *core.Cell, col core.Column, left, y, room, h float32) {
	around, dot := 2*l.px.badgePad, l.px.dot
	if c.Dot {
		around = dot + l.px.dotGap
	}
	text := c.Fit(room-around, l.measureSmall)
	w := l.measureSmall(text) + around
	switch col.Align {
	case resource.AlignRight:
		left += max(room-w, 0)
	case resource.AlignCenter:
		left += max(room-w, 0) / 2
	}
	tone := l.c.Tones[c.Tone]
	if c.Dot {
		dc.FilledCircle(left+dot/2, y+h/2, dot/2, l.ink(Solid(l.c, c.Tone)))
		style := l.small
		dc.Text(look.Snap(dc, left+around), look.Snap(dc, y+(h-l.smallH)/2), text, style)
		return
	}
	l.drawBox(dc, text, left, y, w, h, tone)
}

// drawChips draws the texts of a list next to each other, as many as there is
// room for.
func (l *List) drawChips(dc *gui.DrawContext, c *core.Cell, left, y, room, h float32) {
	gap, badgePad := l.px.gap, l.px.badgePad
	for i, text := range c.Parts {
		here := room
		if i < len(c.Parts)-1 {
			here -= l.px.more
		}
		if text = core.Cut(text, here-2*badgePad, l.measureSmall); i > 0 && text != c.Parts[i] {
			style := l.small
			style.Color = l.c.Muted
			dc.Text(look.Snap(dc, left), look.Snap(dc, y+(h-l.smallH)/2), "…", style)
			return
		}
		w := l.measureSmall(text) + 2*badgePad
		l.drawBox(dc, text, left, y, w, h, l.c.Tones[core.Neutral])
		left, room = left+w+gap, room-w-gap
	}
}

func (l *List) drawBox(dc *gui.DrawContext, text string, left, y, w, h float32, tone look.Tone) {
	badgeH, radius, border := l.px.badgeH, l.px.badgeRadius, l.px.badgeLine
	left, top := look.Snap(dc, left), look.Snap(dc, y+(h-badgeH)/2)
	dc.FilledRoundedRect(left, top, w, badgeH, radius, l.ink(tone.Fill))
	if border > 0 {
		dc.RoundedRect(left+border/2, top+border/2, w-border, badgeH-border, radius, l.ink(tone.Line), border)
	}
	style := l.small
	style.Color = tone.Text
	dc.Text(look.Snap(dc, left+l.px.badgePad), look.Snap(dc, top+(badgeH-l.smallH)/2), text, style)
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
	square, radius := l.px.square, l.px.squareRadius
	x, top := x+2, look.Snap(dc, y+(h-square)/2)
	for i, sq := range c.Containers {
		if i > 0 && c.Containers[i-1].Group != sq.Group {
			// In the middle of the space, half as long as what is added to it.
			long := l.px.groupGap / 2
			dc.FilledRect(look.Snap(dc, x-(l.px.squareStep-square)+(l.px.squareStep-square+l.px.groupGap-long)/2), top+square/2, long, 1, fade(l.c.Muted))
			x += l.px.groupGap
		}
		room := end - x
		if i < len(c.Containers)-1 {
			room -= l.px.squareStep + l.px.gap // the next one, or a …
		}
		if room < square {
			style := l.small
			style.Color = l.c.Muted
			dc.Text(x-2, look.Snap(dc, y+(h-l.smallH)/2), "…", style)
			return
		}
		left := look.Snap(dc, x)
		outline := func(color gui.Color) {
			dc.RoundedRect(left+0.75, top+0.75, square-1.5, square-1.5, max(radius-0.5, 0), fade(color), 1.5)
		}
		switch sq.State {
		case "creating":
			dc.FilledRoundedRect(left, top, square, square, radius, fade(l.c.Creating))
		case "starting":
			dc.FilledRoundedRect(left, top, square, square, radius, fade(l.c.Starting))
		case "healthy":
			dc.FilledRoundedRect(left, top, square, square, radius, fade(l.c.Healthy))
		case "crashloop":
			dc.FilledRoundedRect(left, top, square, square, radius, fade(l.c.Failed))
		case "failed":
			outline(l.c.Failed)
		case "completed":
			outline(l.c.Healthy)
		case "blocked":
			dc.FilledRect(left, top+square/2-1, square, 2, fade(l.c.Failed))
		default:
			outline(l.c.Thumb)
		}
		if sq.Restarts > 0 {
			away := l.px.square * 0.275
			dc.RoundedRect(left-away, top-away, square+2*away, square+2*away, radius+2, fade(l.c.Creating), 1.5)
		}
		x += l.px.squareStep
	}
}

func (l *List) drawPlaceholders(dc *gui.DrawContext, pinned bool, row int, y float32) {
	x0 := l.origin(pinned)
	for i := range l.T.Columns() {
		if s := l.T.Spans()[i]; s.Held == pinned && s.W > 3*l.px.pad {
			w := (s.W - 2*l.px.pad) * (0.4 + float32((row+i)%4)*0.1)
			dc.FilledRoundedRect(x0+s.X+l.px.pad, y+(l.T.RowHeight()-l.px.placeholder)/2, min(w, 24*l.px.placeholder), l.px.placeholder, l.px.badgeRadius, l.c.Placeholder)
		}
	}
}

// natural is the width that shows what a column has on screen in full.
func (l *List) natural(col int) float32 {
	c := l.T.Columns()[col]
	w := l.measureSmall(c.Title)*1.1 + l.px.arrow + 2*l.px.arrowGap
	l.T.Rows(func(_ int, _ float32, r *core.Row) {
		if r == nil {
			return
		}
		cell := &r.Cells[col]
		var need float32
		switch cell.Kind {
		case core.Badge:
			need = l.measureSmall(cell.Text) + 2*l.px.badgePad
		case core.Containers:
			need = float32(len(cell.Containers))*l.px.squareStep + 2*l.px.groupGap
		case core.Progress:
			need = l.measure(cell.Text)*1.7 + l.px.pad
		case core.Spark:
			need = l.px.spark + 3*l.px.sparkLeast
		case core.Chips:
			for _, text := range cell.Parts {
				need += l.measureSmall(text) + 2*l.px.badgePad + l.px.gap
			}
		default:
			need = l.measure(cell.Text)
		}
		if c.ID == core.NameID && r.Health != core.NoHealth {
			need += l.px.dot + l.px.dotGap
		}
		w = max(w, need)
	})
	return float32(math.Ceil(float64(w))) + 2*l.px.pad + 1
}
