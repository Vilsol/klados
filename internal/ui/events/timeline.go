package events

import (
	"slices"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
)

// Bin is the events that were last seen in one step of a Timeline.
type Bin struct {
	// Warnings and Normal are those that the filter leaves, whatever range is
	// chosen; All those there are.
	Warnings, Normal, All int
}

// Timeline is when the events were last seen, in equal steps.
type Timeline struct {
	// From is where the first step begins, and To where the one that is now
	// ends.
	From, To time.Time
	Step     time.Duration
	Bins     []Bin
	// Most is the highest All.
	Most int
	// Oldest is when the oldest event was seen, zero without any: the cluster
	// has forgotten what was before. Earlier is how many are from before From.
	Oldest  time.Time
	Earlier int
}

const (
	fewest, most = 60, 100 // steps
	// ahead is how far the clock of a cluster may be ahead of this one's.
	ahead = 5 * time.Minute
)

var steps = []time.Duration{
	30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour,
}

// newTimeline is one that times fit in: back to the oldest, or, if that would
// press nearly all of them into the last steps, so far back that at most one in
// a hundred is from before.
func newTimeline(times []int64, now time.Time) *Timeline {
	end, oldest := now.UnixNano(), int64(0)
	for _, at := range times {
		if at > end && at <= now.Add(ahead).UnixNano() {
			end = at
		}
		if at != 0 && (oldest == 0 || at < oldest) {
			oldest = at
		}
	}
	var within [16]int // of times, by the first step that is wide enough
	for _, at := range times {
		i := 0
		for i < len(steps)-1 && end-at > int64(steps[i])*(most-1) {
			i++
		}
		within[i]++
	}
	t, seen := &Timeline{Step: steps[0]}, 0
	for i, n := range within[:len(steps)] {
		t.Step = steps[i]
		if seen += n; seen*100 >= len(times)*99 {
			break
		}
	}
	t.To = time.Unix(0, end).Truncate(t.Step).Add(t.Step)
	count := fewest
	if oldest != 0 {
		t.Oldest = time.Unix(0, oldest)
		count = min(max(int((t.To.UnixNano()-oldest+int64(t.Step)-1)/int64(t.Step)), fewest), most)
	}
	t.From = t.To.Add(-time.Duration(count) * t.Step)
	t.Bins = make([]Bin, count)
	return t
}

// at is the step of a time: the last one for a clock that is ahead, -1 for one
// before all of them.
func (t *Timeline) at(ns int64) int {
	from := t.From.UnixNano()
	if ns < from {
		return -1
	}
	return min(int((ns-from)/int64(t.Step)), len(t.Bins)-1)
}

func (t *Timeline) same(o *Timeline) bool {
	return o != nil && t.From.Equal(o.From) && t.To.Equal(o.To) && t.Oldest.Equal(o.Oldest) && t.Earlier == o.Earlier && slices.Equal(t.Bins, o.Bins)
}

// TimelineOf is when n events were. It is before while nothing is another.
func TimelineOf(n int, event func(i int) (last time.Time, warning bool), now time.Time, before *Timeline) *Timeline {
	times := make([]int64, 0, n)
	for i := range n {
		if last, _ := event(i); !last.IsZero() {
			times = append(times, last.UnixNano())
		}
	}
	t := newTimeline(times, now)
	for i := range n {
		last, warning := event(i)
		if last.IsZero() {
			continue
		}
		at := t.at(last.UnixNano())
		if at < 0 {
			t.Earlier++
			continue
		}
		bin := &t.Bins[at]
		if bin.All++; warning {
			bin.Warnings++
		} else {
			bin.Normal++
		}
		t.Most = max(t.Most, bin.All)
	}
	if t.same(before) {
		return before
	}
	return t
}

// Has says whether the range has a time of t.
func (r Range) Has(at time.Time, t *Timeline) bool { return r.in(at.UnixNano(), t) }

// Range is a part of the time, from From to just before To. The zero Range is
// all of it.
type Range struct{ From, To time.Time }

func (r Range) IsZero() bool { return r.From.IsZero() && r.To.IsZero() }

// in is whether the range has a time, and those after its end if it goes to the
// end of the Timeline: a clock is ahead.
func (r Range) in(ns int64, t *Timeline) bool {
	return r.IsZero() || (ns >= r.From.UnixNano() && (ns < r.To.UnixNano() || !r.To.Before(t.To)))
}

// Words are how a user reads the range, by the clock and calendar of now.
func (r Range) Words(now time.Time) string {
	from := Moment(r.From, now)
	if to := r.To.In(now.Location()); sameDay(r.From.In(now.Location()), to) {
		return from + " to " + clock(to)
	}
	return from + " to " + Moment(r.To, now)
}

// Moment is a time as a user reads it, with its day if that is not now's.
func Moment(at, now time.Time) string {
	at = at.In(now.Location())
	switch {
	case sameDay(at, now):
		return clock(at)
	case at.Year() == now.Year():
		return at.Format("2 Jan ") + clock(at)
	}
	return at.Format("2 Jan 2006 ") + clock(at)
}

func clock(at time.Time) string {
	if at.Second() != 0 {
		return at.Format("15:04:05")
	}
	return at.Format("15:04")
}

func sameDay(a, b time.Time) bool { return a.Year() == b.Year() && a.YearDay() == b.YearDay() }

// Brush is a range that is being chosen, step by step: from the one it began in
// to the one it is at, which may be before. Both are times of a Timeline's
// steps.
type Brush struct{ From, At int }

// Range is what a Brush has chosen.
func (t *Timeline) Range(b Brush) Range {
	first, last := min(b.From, b.At), max(b.From, b.At)
	return Range{From: t.start(first), To: t.start(last + 1)}
}

func (t *Timeline) start(i int) time.Time { return t.From.Add(time.Duration(i) * t.Step) }

// Brush is the one that has chosen r, begun at its start. ok is false if the
// Timeline has nothing of r.
func (t *Timeline) Brush(r Range) (b Brush, ok bool) {
	if r.IsZero() || !r.To.After(t.From) || !r.From.Before(t.To) {
		return Brush{}, false
	}
	return Brush{From: max(t.at(r.From.UnixNano()), 0), At: t.at(r.To.UnixNano() - 1)}, true
}

// Move is b with its end by steps further, in the Timeline. Unless it is to
// extend, only the step it ends in is chosen.
func (t *Timeline) Move(b Brush, by int, extend bool) Brush {
	b.At = min(max(b.At+by, 0), len(t.Bins)-1)
	if !extend {
		b.From = b.At
	}
	return b
}

// Count is what the filter leaves of r.
func (t *Timeline) Count(r Range) (warnings, normal int) {
	b, ok := t.Brush(r)
	if !ok {
		return 0, 0
	}
	for _, bin := range t.Bins[min(b.From, b.At) : max(b.From, b.At)+1] {
		warnings, normal = warnings+bin.Warnings, normal+bin.Normal
	}
	return warnings, normal
}

// Tick is a time to write below a Timeline, At steps from its start.
type Tick struct {
	At    float64
	Label string
}

var intervals = append(steps[2:len(steps):len(steps)], 48*time.Hour, 7*24*time.Hour, 14*24*time.Hour, 28*24*time.Hour)

// Ticks are round times by the clock of loc, at least so many steps apart. The
// first one of a day has its date.
func (t *Timeline) Ticks(apart float64, loc *time.Location) (out []Tick) {
	every := intervals[len(intervals)-1]
	for _, d := range intervals {
		if d >= t.Step && float64(d)/float64(t.Step) >= apart {
			every = d
			break
		}
	}
	_, zone := t.From.In(loc).Zone()
	offset := time.Duration(zone) * time.Second
	day := t.To.Add(-1).In(loc)
	for at := t.From.Add(offset).Truncate(every).Add(-offset); at.Before(t.To); at = at.Add(every) {
		if at.Before(t.From) {
			continue
		}
		local := at.In(loc)
		label := local.Format("15:04")
		if !sameDay(local, day) || every >= 24*time.Hour {
			label = local.Format("2 Jan")
			if every < 24*time.Hour && local.Hour() != 0 {
				label = local.Format("2 Jan 15:04")
			}
		}
		out = append(out, Tick{float64(at.Sub(t.From)) / float64(t.Step), label})
	}
	return out
}

// Back says how far back some of the events go, the newest.
func (t *Timeline) Back(now time.Time) string {
	if t.Oldest.IsZero() {
		return ""
	}
	return "Back to " + Moment(t.Oldest.Truncate(time.Second), now)
}

// reading is whether there are events that have not come yet.
func (a *Answer) reading() bool {
	return a.status.State == realtime.StateSyncing || a.status.State == realtime.StateUnspecified
}

// Since says how far back the events go, as far as that is known.
func (a *Answer) Since(now time.Time) string {
	t, reading := a.Timeline, a.reading()
	switch {
	case t.Oldest.IsZero() && reading:
		return "Reading the events…"
	case t.Oldest.IsZero():
		return ""
	}
	oldest := Moment(t.Oldest.Truncate(time.Second), now)
	switch {
	case reading:
		return "So far back to " + oldest + "; more events are on their way"
	case a.status.State == realtime.StatePartial:
		return "Back to " + oldest + ", the oldest event that you may see"
	case t.Earlier == 1:
		return "Since " + Moment(t.From, now) + "; one older event, of " + oldest + ", is only in the list"
	case t.Earlier > 1:
		return "Since " + Moment(t.From, now) + "; " + list.Count(t.Earlier) + " older events, back to " + oldest + ", are only in the list"
	}
	return "Back to " + oldest + ", the oldest event that there is"
}

// Said is r with what is in it.
func (t *Timeline) Said(r Range, now time.Time) string {
	warnings, normal := t.Count(r)
	word := " warnings, "
	if warnings == 1 {
		word = " warning, "
	}
	return r.Words(now) + ": " + list.Count(warnings) + word + list.Count(normal) + " normal"
}
