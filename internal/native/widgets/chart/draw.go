package chart

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/chart"
	"github.com/Vilsol/klados/internal/ui/list"
)

func (v *View) drawLines(dc *gui.DrawContext) {
	v.Draws++
	if v.plotW() < 1 {
		return
	}
	c := v.look
	v.drawScales(dc, c)
	h := above + v.plotH()
	shapes := v.c.Shapes(v.shown, int(v.plotW()*dc.Scale), v.hidden)
	if v.c.Kind == core.Bar {
		v.drawBars(dc, c, shapes)
	} else {
		for _, s := range shapes {
			color, dash := v.style(s.Series, c)
			for i, run := range s.Runs {
				line := make([]float32, 0, 2*len(run))
				for _, p := range run {
					line = append(line, v.x(p.T), v.y(p.V))
				}
				if v.c.Kind != core.Line {
					fill := color.WithOpacity(0.18)
					base := func(int) float32 { return min(v.y(0), h) }
					if v.c.Kind == core.Stacked {
						fill = color.WithOpacity(0.4)
						base = func(j int) float32 { return v.y(s.Base[i][j]) }
					}
					for j := 1; j < len(run); j++ {
						x0, y0, x1, y1 := line[2*j-2], line[2*j-1], line[2*j], line[2*j+1]
						dc.FilledPolygon([]float32{x0, y0, x1, y1, x1, base(j), x0, base(j - 1)}, fill)
					}
				}
				switch {
				case len(run) == 1:
					dc.FilledCircle(line[0], line[1], 3, color)
				case dash[0] > 0:
					dc.DashedPolyline(line, color, stroke, dash[0], dash[1])
				default:
					dc.PolylineJoined(line, color, stroke)
				}
			}
		}
	}
	v.drawMarks(dc, c)
	v.drawLimits(dc, c)
	if len(shapes) == 0 || !hasRuns(shapes) {
		text, style := "No values", look.PlainStyle(c.Muted, 12)
		dc.Text(gutter+(v.plotW()-dc.TextWidth(text, style))/2, above+v.plotH()/2-dc.FontHeight(style)/2, text, style)
	}
}

func hasRuns(shapes []core.Shape) bool {
	for _, s := range shapes {
		if len(s.Runs) > 0 {
			return true
		}
	}
	return false
}

func (v *View) drawScales(dc *gui.DrawContext, c *look.Colors) {
	style := look.PlainStyle(c.Muted, small)
	high := dc.FontHeight(style)
	bottom := look.Snap(dc, above+v.plotH())
	for _, tick := range v.c.Unit.Ticks(v.axis, max(int(v.plotH()/30), 2)) {
		y := look.Snap(dc, v.y(tick.At))
		dc.FilledRect(gutter, y, v.plotW(), 1, c.Line)
		dc.Text(look.Snap(dc, gutter-8-dc.TextWidth(tick.Label, style)), look.Snap(dc, min(y-high/2, bottom-high/2)), tick.Label, style)
	}
	free := float32(0)
	for _, tick := range core.TimeTicks(v.shown, max(int(v.plotW()/80), 1), time.Local) {
		x := look.Snap(dc, v.x(tick.At))
		dc.FilledRect(x, above, 1, v.plotH(), c.Line)
		width := dc.TextWidth(tick.Label, style)
		if at := min(x-width/2, dc.Width-width); at >= free {
			dc.Text(look.Snap(dc, at), look.Snap(dc, bottom+4), tick.Label, style)
			free = at + width + 12
		}
	}
	dc.FilledRect(gutter, bottom, v.plotW(), 1, c.Border)
}

// drawBars has those of one time side by side.
func (v *View) drawBars(dc *gui.DrawContext, c *look.Colors, shapes []core.Shape) {
	step := float32(v.c.Step()/v.shown.Width()) * v.plotW()
	width := max(step*0.8/float32(max(len(shapes), 1)), 1/dc.Scale)
	zero := v.y(min(max(0, v.axis.From), v.axis.To))
	for n, s := range shapes {
		color, _ := v.style(s.Series, c)
		for _, run := range s.Runs {
			for _, p := range run {
				x, y := v.x(p.T)+(float32(n)-float32(len(shapes))/2)*width, v.y(p.V)
				from, to := max(x, gutter), min(x+max(width-1, 1/dc.Scale), gutter+v.plotW())
				if to > from {
					dc.FilledRect(from, min(y, zero), to-from, max(y, zero)-min(y, zero), color)
				}
			}
		}
	}
}

// drawLimits are the dashed lines with their names on them, those of one height
// together, at the beginning, where they do not hide the newest values. A name that
// would be on another is left to the legend.
func (v *View) drawLimits(dc *gui.DrawContext, c *look.Colors) {
	style := look.StrongStyle(c.Fg, 10)
	high := dc.FontHeight(style)
	type name struct {
		y     float32
		texts []string
		color gui.Color
	}
	var names []name
	right, top, bottom := gutter+v.plotW(), float32(above), above+v.plotH()
	for _, l := range v.c.Limits {
		color, last := inkOf(l.Tone, c), float32(-1)
		steps := l.Steps(v.shown)
		for i, p := range steps {
			from, to, y := v.x(p.T), right, look.Snap(dc, v.y(p.V))+0.5
			if i+1 < len(steps) {
				to = v.x(steps[i+1].T)
			}
			if y >= top && y <= bottom {
				dc.DashedLine(from, y, to, y, color, 1, 4, 3)
				last = y
			}
		}
		if last < 0 {
			continue
		}
		if i := slices.IndexFunc(names, func(n name) bool { return n.y == last && n.color == color }); i >= 0 {
			names[i].texts = append(names[i].texts, l.Label)
		} else {
			names = append(names, name{last, []string{l.Label}, color})
		}
	}
	var used []float32
	for _, n := range names {
		y := n.y - high - 1
		if y < 0 {
			y = n.y + 2
		}
		if slices.ContainsFunc(used, func(other float32) bool { return y+high >= other && y <= other+high }) {
			continue
		}
		text := strings.Join(n.texts, ", ")
		if len(n.texts) > 2 {
			text = fmt.Sprintf("%s and %d more", n.texts[0], len(n.texts)-1)
		}
		style.Color = n.color
		width := dc.TextWidth(text, style)
		dc.FilledRect(gutter+2, y, width+4, high, c.Bg.WithOpacity(0.65))
		dc.Text(look.Snap(dc, gutter+4), look.Snap(dc, y), text, style)
		used = append(used, y)
	}
}

// drawMarks are what happened: a sign at the bottom, and a line for what is
// more than news.
func (v *View) drawMarks(dc *gui.DrawContext, c *look.Colors) {
	bottom, last := above+v.plotH(), float32(-10)
	for _, m := range v.c.Marks {
		if m.T < v.shown.From || m.T > v.shown.To {
			continue
		}
		x := look.Snap(dc, v.x(m.T))
		if x-last < 2 && m.Tone != list.Bad {
			continue
		}
		last = x
		color := inkOf(m.Tone, c)
		if m.Tone == list.Bad {
			dc.FilledRect(x, above, 1, v.plotH(), color)
		} else if m.Tone == list.Warn {
			dc.FilledRect(x, above, 1, v.plotH(), color.WithOpacity(0.3))
		}
		dc.FilledPolygon([]float32{x - 4, bottom, x + 0.5, bottom - 7, x + 5, bottom}, color)
	}
}

// drawOver is what moves: the cursor with a dot on each line, what is dragged
// over, and who has the keyboard.
func (v *View) drawOver(dc *gui.DrawContext) {
	c := v.look
	top, h := float32(above), v.plotH()
	if v.plotW() < 1 {
		return
	}
	if v.drag {
		a, b := v.x(min(v.from, v.to)), v.x(max(v.from, v.to))
		dc.FilledRect(a, top, b-a, h, c.Accent.WithOpacity(0.2))
		dc.FilledRect(a, top, 1, h, c.Accent)
		dc.FilledRect(b, top, 1, h, c.Accent)
	}
	if v.on {
		x := look.Snap(dc, v.x(v.at.T))
		dc.FilledRect(x, top, 1, h, c.Muted)
		below := 0.0
		for i, value := range v.at.Values {
			if v.hidden(i) || value != value {
				continue
			}
			if v.c.Kind == core.Stacked {
				value += below
				below = value
			}
			if y := v.y(value); y >= top-1 && y <= top+h+1 && v.c.Kind != core.Bar {
				color, _ := v.style(i, c)
				dc.FilledCircle(x+0.5, y, 5, c.Bg)
				dc.FilledCircle(x+0.5, y, 3.5, color)
			}
		}
	}
	if v.focused {
		dc.RoundedRect(1, 1, dc.Width-2, dc.Height-2, 3, c.Accent, 1.5)
	}
}
