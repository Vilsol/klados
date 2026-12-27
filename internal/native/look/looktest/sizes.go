package looktest

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	"github.com/go-gui-org/go-gui/gui"
)

// Drawn is a copy of what a window drew, which stays when it draws the next frame.
type Drawn struct {
	id, text   string
	textSize   float32
	x, y, w, h float32
	pad        gui.Padding
	radius     float32
	spacing    float32
	border     float32
	lined      bool // it has a line or a fill that is seen
	filled     bool
	scrolls    bool
	clips      bool
	floats     bool
	children   []Drawn
}

// Take copies l.
func Take(l *gui.Layout) Drawn {
	s := l.Shape
	d := Drawn{
		id: s.ID, x: s.X, y: s.Y, w: s.Width, h: s.Height, pad: s.Padding, radius: s.Radius, spacing: s.Spacing, border: s.SizeBorder,
		lined: s.SizeBorder > 0 && s.ColorBorder.A > 0, filled: s.Color.A > 0, scrolls: s.Scrollable, clips: s.Clip, floats: s.Float,
	}
	if s.TC != nil {
		d.text = cmp.Or(s.TC.Text, "rich text")
		if s.TC.TextStyle != nil {
			d.textSize = s.TC.TextStyle.Size
		}
	}
	for i := range l.Children {
		if l.Children[i].Shape != nil {
			d.children = append(d.children, Take(&l.Children[i]))
		}
	}
	return d
}

// Grown says what of large is not k times as large as in small. The window has to be, too:
// then all is in the same place, but for whole pixels and for lines, which do not grow.
// flips are the parts that are laid out otherwise, which is a width that does not grow, or
// a pixel where there was just room enough: then it is not so in a window of another width.
func Grown(small, large Drawn, k float32) (wrong, flips []string) {
	seen := map[string]bool{}
	var walk func(a, b Drawn, path string)
	walk = func(a, b Drawn, path string) {
		if a.id != "" {
			path = a.id
		}
		say := func(what string, was, is float32) {
			if s := fmt.Sprintf("%s: %s is %.4g and was %.4g", path, what, is, was); !seen[s] {
				seen[s] = true
				wrong = append(wrong, s)
			}
		}
		near := func(what string, was, is, slack float32) {
			if float32(math.Abs(float64(is-was*k))) > slack {
				say(what, was, is)
			}
		}
		if len(a.children) != len(b.children) {
			flips = append(flips, path+" is laid out otherwise")
			return
		}
		near("the text "+a.text, a.textSize, b.textSize, 0.1)
		for side, of := range map[string][2]float32{"above": {a.pad.Top, b.pad.Top}, "right": {a.pad.Right, b.pad.Right}, "below": {a.pad.Bottom, b.pad.Bottom}, "left": {a.pad.Left, b.pad.Left}} {
			near("the space "+side, of[0], of[1], 1.01+k) // two sizes may be added in it, or 1 px for a line
		}
		if len(a.children) > 1 {
			near("the space between its parts", a.spacing, b.spacing, 1.01)
		}
		if a.lined || a.filled {
			near("the radius", a.radius, b.radius, 1.01)
		}
		// What has nothing in it is as large as somebody said: a dot, a line, a canvas.
		// One that is not seen may be the room of lines of text, whose height is rounded.
		if len(a.children) == 0 && a.text == "" {
			least, part := float32(8), float32(0.15)
			if a.lined || a.filled {
				least, part = 3, 0.06
			}
			if a.w > 2 {
				near("the width", a.w, b.w, max(least, a.w*k*part))
			}
			if a.h > 2 {
				near("the height", a.h, b.h, max(least, a.h*k*part))
			}
		}
		for i := range a.children {
			walk(a.children[i], b.children[i], fmt.Sprint(path, "/", i))
		}
	}
	walk(small, large, "")
	return wrong, flips
}

// Cramped says which texts are cut by what is around them, and which are nearer than
// least to a line or to the edge of a fill around them, as wide as text is large.
func Cramped(root Drawn, least float32) (wrong []string) {
	var walk func(d Drawn, around []Drawn)
	walk = func(d Drawn, around []Drawn) {
		if d.floats {
			around = nil
		}
		if strings.TrimSpace(d.text) != "" && d.w > 1 && d.h > 1 {
			for i := len(around) - 1; i >= 0; i-- {
				b := around[i]
				if b.scrolls {
					break
				}
				what := ""
				if b.lined && b.w > 4 && b.h > 4 {
					what = "the line of"
				} else if b.filled && b.radius > 0 {
					what = "the edge of"
				} else if !b.clips {
					continue
				}
				side, room := "left", d.x-b.x
				for name, r := range map[string]float32{"right": b.x + b.w - d.x - d.w, "top": d.y - b.y, "bottom": b.y + b.h - d.y - d.h} {
					if r < room {
						side, room = name, r
					}
				}
				if want := float32(-1); what != "" && room < least || room < want {
					wrong = append(wrong, fmt.Sprintf("%.40q is %.1f px from the %s of %s %s (%.0fx%.0f)", d.text, room, side, what, b.id, b.w, b.h))
				}
				if what != "" {
					break
				}
			}
		}
		if around = append(around[:len(around):len(around)], d); d.scrolls {
			around = nil
		}
		for _, c := range d.children {
			walk(c, around)
		}
	}
	walk(root, nil)
	return wrong
}
