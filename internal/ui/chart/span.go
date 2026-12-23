package chart

import (
	"math"
	"time"
)

// Range is from one value to another, of a time or of an axis.
type Range struct{ From, To float64 }

func (r Range) Width() float64 { return r.To - r.From }

// Pos is where v is on so many pixels, and Value what is there.
func (r Range) Pos(v, px float64) float64    { return (v - r.From) / r.Width() * px }
func (r Range) Value(at, px float64) float64 { return r.From + at/px*r.Width() }

// Shortest is the least time that can be zoomed to, in seconds.
const Shortest = 60

// Span is the time that the charts of a page show, all the same, and where the
// cursor is. The zero Span shows nothing yet.
type Span struct {
	all, zoom Range
	zoomed    bool
	cursor    float64
	on        bool
}

// SetAll says what there is to show. What was zoomed to stays.
func (s *Span) SetAll(r Range) {
	if short := Shortest - r.Width(); short > 0 {
		r.From -= short
	}
	s.all = r
}

func (s *Span) Shown() Range {
	if s.zoomed {
		return s.zoom
	}
	return s.all
}

func (s *Span) Zoomed() bool { return s.zoomed }

func (s *Span) Reset() { s.zoomed = false }

// Zoom shows from one time to another, in any order, as far as there is any.
func (s *Span) Zoom(a, b float64) {
	from, to := min(a, b), max(a, b)
	if short := Shortest - (to - from); short > 0 {
		from, to = from-short/2, to+short/2
	}
	if to-from >= s.all.Width()*(1-1e-9) {
		s.Reset()
		return
	}
	if from < s.all.From {
		from, to = s.all.From, to+s.all.From-from
	}
	if to > s.all.To {
		from, to = from-(to-s.all.To), s.all.To
	}
	s.zoom, s.zoomed = Range{from, to}, true
}

// ZoomBy shows so many times of what is shown, with around where it was.
func (s *Span) ZoomBy(factor, around float64) {
	r := s.Shown()
	around = min(max(around, r.From), r.To)
	s.Zoom(around-(around-r.From)*factor, around+(r.To-around)*factor)
}

// Pan goes on by a part of what is shown, back if by is less than 0.
func (s *Span) Pan(by float64) {
	if s.zoomed {
		r := s.zoom
		s.Zoom(r.From+by*r.Width(), r.To+by*r.Width())
	}
}

func (s *Span) Cursor() (t float64, on bool) { return s.cursor, s.on }
func (s *Span) Point(t float64)              { s.cursor, s.on = t, true }
func (s *Span) Leave()                       { s.on = false }

// Follow keeps the cursor in sight.
func (s *Span) Follow() {
	if r := s.Shown(); s.on && s.zoomed && (s.cursor < r.From || s.cursor > r.To) {
		s.Zoom(s.cursor-r.Width()/2, s.cursor+r.Width()/2)
	}
}

var steps = []time.Duration{
	time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour,
}

const day = 24 * time.Hour

// At is the time t, in loc.
func At(t float64, loc *time.Location) time.Time {
	whole, part := math.Modf(t)
	return time.Unix(int64(whole), int64(part*1e9)).In(loc)
}

// TimeTicks are at most n round times in r, by the clock of loc. The first one of a
// day has its date.
func TimeTicks(r Range, n int, loc *time.Location) []Tick {
	raw := time.Duration(r.Width() / float64(max(n, 1)) * float64(time.Second))
	const most = 1e15 // seconds; past that time.Date is wrong
	if raw <= 0 || !(max(math.Abs(r.From), math.Abs(r.To)) < most) {
		return nil
	}
	step := time.Duration(0)
	for _, s := range steps {
		if s >= raw {
			step = s
			break
		}
	}
	from := At(r.From, loc)
	y, m, d := from.Date()
	var out []Tick
	add := func(at time.Time, layout string) bool {
		t := float64(at.Unix())
		if t > r.To {
			return false
		}
		if t >= r.From && (len(out) == 0 || t > out[len(out)-1].At) {
			out = append(out, Tick{t, at.Format(layout)})
		}
		return true
	}
	if step == 0 {
		days := int(math.Ceil(float64(raw) / float64(day)))
		for _, nice := range []int{1, 2, 7, 14, 28} {
			if nice >= days {
				days = nice
				break
			}
		}
		for i := 0; add(time.Date(y, m, d+i, 0, 0, 0, 0, loc), "2 Jan"); i += days {
		}
		return out
	}
	layout := "15:04"
	if step < time.Minute {
		layout = "15:04:05"
	}
	// By the clock, so that the hours are round on the days it is changed, too.
	sinceMidnight := time.Duration(from.Hour()*3600+from.Minute()*60+from.Second()) * time.Second
	for i := int(sinceMidnight / step); ; i++ {
		at := time.Date(y, m, d, 0, 0, int(time.Duration(i)*step/time.Second), 0, loc)
		l := layout
		if at.Hour() == 0 && at.Minute() == 0 && at.Second() == 0 {
			l = "2 Jan"
		}
		if !add(at, l) {
			return out
		}
	}
}
