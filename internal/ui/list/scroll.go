package list

import (
	"math"
	"time"
)

// easeTau is the time constant of a wheel's scroll, go-gui's own: the way left
// shrinks to a third every 56 ms.
const easeTau = 0.0556

// MaxTop is how far the list scrolls.
func (t *Table) MaxTop() float64 {
	return max(0, float64(t.total)*t.rowH-float64(t.viewH))
}

// Top is how far it is scrolled, in pixels.
func (t *Table) Top() float64 { return t.top }

// ScrollBy scrolls by dy pixels: at once, or, for the notches of a wheel, over
// the next frames.
func (t *Table) ScrollBy(dy float64, eased bool) {
	if !eased {
		t.scrollTo(t.top + dy)
		return
	}
	from := t.top
	if t.easing {
		from = t.target
	}
	t.target = min(max(from+dy, 0), t.MaxTop())
	if t.target == t.top {
		t.easing = false
	} else if !t.easing {
		t.easing, t.easeStep = true, time.Time{}
	}
	t.keyboard = false
	t.version++
}

// ScrollTo scrolls to top at once.
func (t *Table) ScrollTo(top float64) { t.scrollTo(top) }

func (t *Table) scrollTo(top float64) {
	t.easing = false
	t.top = top
	t.clamp()
	t.version++
}

func (t *Table) clamp() {
	t.top = min(max(t.top, 0), t.MaxTop())
	t.target = min(max(t.target, 0), t.MaxTop())
}

// ease moves an eased scroll on by the time since the last frame.
func (t *Table) ease() {
	if !t.easing {
		return
	}
	dt := 0.016
	if !t.easeStep.IsZero() {
		dt = min(t.now.Sub(t.easeStep).Seconds(), 0.05)
		if dt < 0.001 {
			return
		}
	}
	t.easeStep = t.now
	if left := t.target - t.top; math.Abs(left) < 0.5 {
		t.top, t.easing = t.target, false
	} else {
		t.top += left * (1 - math.Exp(-dt/easeTau))
	}
	t.version++
}

// Thumb is a scrollbar's thumb on a track of the given length for a view of
// size out of content, scrolled by pos. ok is false when all is in view.
func Thumb(track, size, content, pos float64) (at, length float64, ok bool) {
	if content <= size || track <= 0 {
		return 0, 0, false
	}
	length = min(max(track*size/content, 32), track)
	return (track - length) * pos / (content - size), length, true
}

// Dragged is the scroll position that puts the thumb at.
func Dragged(track, size, content, at float64) float64 {
	_, length, ok := Thumb(track, size, content, 0)
	if !ok || track <= length {
		return 0
	}
	return at * (content - size) / (track - length)
}
