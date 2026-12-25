package events

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
)

// The columns of the descriptor of events that are read here.
const (
	kindOf    = "Type"
	reason    = "Reason"
	object    = "Object"
	message   = "Message"
	count     = "Count"
	firstSeen = "First seen"
	lastSeen  = "Last seen"
)

const warning = "Warning"

// row is an event, or the last one of a group.
type row struct {
	rec *realtime.Record
	of  *group
}

// group is the events of one reason about one object.
type group struct {
	key         string
	count       int64
	first, last int64
	warning     bool
	at          int // its row
}

func (r row) uid() string {
	if r.of != nil {
		return r.of.key
	}
	return r.rec.UID
}

// record is the Record to show: that of a group has its sums.
func (r row) record() *realtime.Record {
	if r.of == nil {
		return r.rec
	}
	rec := *r.rec
	rec.UID, rec.Cells = r.of.key, slices.Clone(rec.Cells)
	set := func(id string, c realtime.Cell) {
		if i, ok := rec.Columns.Index(id); ok && i < len(rec.Cells) {
			rec.Cells[i] = c
		}
	}
	set(count, realtime.IntCell(r.of.count))
	set(firstSeen, realtime.TimeCell(time.Unix(0, r.of.first)))
	if r.of.warning {
		set(kindOf, realtime.StringCell(warning))
	}
	return &rec
}

// question is all that an Answer depends on.
type question struct {
	win    realtime.WindowResult
	status realtime.Status
	sort   realtime.Sort // of win
	filter Filter
	asked  int
	now    time.Time
	// before is the last Timeline, and scratch room to work in.
	before  *Timeline
	scratch []int64
}

// cells are where the columns are in the Records of one set.
type cells struct {
	set                                         *realtime.ColumnSet
	kind, reason, object, message, count, first int
	last                                        int
}

func cellsOf(set *realtime.ColumnSet) cells {
	at := func(id string) int {
		if i, ok := set.Index(id); ok {
			return i
		}
		return -1
	}
	return cells{set: set, kind: at(kindOf), reason: at(reason), object: at(object), message: at(message), count: at(count), first: at(firstSeen), last: at(lastSeen)}
}

func get(rec *realtime.Record, i int) realtime.Cell {
	if i < 0 || i >= len(rec.Cells) {
		return realtime.Cell{}
	}
	return rec.Cells[i]
}

func nanos(c realtime.Cell) int64 {
	if at, ok := list.CellTime(c); ok {
		return at.UnixNano()
	}
	return 0
}

func (q question) answer() (*Answer, []int64) {
	out := &Answer{win: q.win, status: q.status, asked: q.asked, All: len(q.win.Records)}
	out.win.Records = nil
	var at cells
	columns := func(rec *realtime.Record) {
		if at.set != rec.Columns {
			at = cellsOf(rec.Columns)
		}
	}
	times := q.scratch[:0]
	for _, rec := range q.win.Records {
		columns(rec)
		times = append(times, nanos(get(rec, at.last)))
	}
	tl := newTimeline(times, q.now)

	kinds, reasons := map[string]int{}, map[string]int{}
	needle := find(strings.TrimSpace(q.filter.Text))
	groups := map[string]*group{}
	out.rows = make([]row, 0, len(q.win.Records))
	for i, rec := range q.win.Records {
		columns(rec)
		warns, why, about := get(rec, at.kind).Str() == warning, get(rec, at.reason).Str(), get(rec, at.object).Str()
		kind, _, _ := strings.Cut(about, "/")
		kinds[kind]++
		reasons[why]++
		bin := tl.at(times[i])
		if bin < 0 {
			tl.Earlier++
		} else {
			tl.Bins[bin].All++
		}
		f := &q.filter
		if (warns && f.HideWarnings) || (!warns && f.HideNormal) ||
			(len(f.Kinds) > 0 && !slices.Contains(f.Kinds, kind)) || (len(f.Reasons) > 0 && !slices.Contains(f.Reasons, why)) ||
			!(needle.in(why) || needle.in(about) || needle.in(get(rec, at.message).Str())) {
			continue
		}
		if bin >= 0 && warns {
			tl.Bins[bin].Warnings++
		} else if bin >= 0 {
			tl.Bins[bin].Normal++
		}
		if !f.Range.in(times[i], tl) {
			continue
		}
		out.Total++
		if warns {
			out.Warnings++
		}
		if !f.Grouped {
			out.rows = append(out.rows, row{rec: rec})
			continue
		}
		n, first := max(get(rec, at.count).Int(), 1), cmp.Or(nanos(get(rec, at.first)), times[i])
		key := why + "\x00" + rec.Namespace + "\x00" + about
		g := groups[key]
		if g == nil {
			g = &group{key: key, count: n, first: first, last: times[i], warning: warns, at: len(out.rows)}
			groups[key] = g
			out.rows = append(out.rows, row{rec: rec, of: g})
			continue
		}
		g.count, g.first, g.warning = g.count+n, min(g.first, first), g.warning || warns
		if times[i] > g.last {
			g.last = times[i]
			out.rows[g.at].rec = rec
		}
	}
	if q.filter.Grouped && !q.win.Provisional {
		sortGroups(out.rows, q.sort)
	}
	for _, b := range tl.Bins {
		tl.Most = max(tl.Most, b.All)
	}
	if out.Timeline = tl; tl.same(q.before) {
		out.Timeline = q.before
	}
	out.Kinds, out.Reasons = choices(kinds, q.filter.Kinds), choices(reasons, q.filter.Reasons)
	return out, times
}

// sortGroups sorts by what a group shows where that is not what its first event had.
func sortGroups(rows []row, by realtime.Sort) {
	var of func(*group) int64
	switch by.ColumnID {
	case count:
		of = func(g *group) int64 { return g.count }
	case firstSeen:
		of = func(g *group) int64 { return g.first }
	case lastSeen:
		of = func(g *group) int64 { return g.last }
	case kindOf:
		of = func(g *group) int64 {
			if g.warning {
				return 1 // Warning, after Normal
			}
			return 0
		}
	default:
		return
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		if by.Descending {
			a, b = b, a
		}
		return cmp.Compare(of(a.of), of(b.of))
	})
}

const (
	// offered is how many kinds or reasons there are to choose from at the most, those
	// that most events have, and longest how long one may be: whoever writes events
	// makes them up.
	offered = 500
	longest = 256
)

// choices are the values by name, with those that are chosen in any case.
func choices(counts map[string]int, chosen []string) []Choice {
	var out []Choice
	for v, n := range counts {
		if v != "" && (len(v) <= longest || slices.Contains(chosen, v)) {
			out = append(out, Choice{v, n})
		}
	}
	byName := func(a, b Choice) int { return cmp.Compare(a.Value, b.Value) }
	if len(out) > offered {
		slices.SortFunc(out, func(a, b Choice) int { return cmp.Or(cmp.Compare(b.Count, a.Count), byName(a, b)) })
		rest := slices.DeleteFunc(slices.Clone(out[offered:]), func(c Choice) bool { return !slices.Contains(chosen, c.Value) })
		out = append(out[:offered], rest...)
	}
	slices.SortFunc(out, byName)
	return out
}

// finder looks for a text whatever its case, without a copy of what it looks
// in: there are 50,000 messages to look in, several times a second.
type finder struct {
	needle, buf []byte
	// other has the needle if it has more than ASCII, which needs the copies.
	other string
}

func find(text string) finder {
	if low := strings.ToLower(text); strings.ContainsFunc(low, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return finder{other: low}
	}
	return finder{needle: lower(nil, text)}
}

func (f *finder) in(s string) bool {
	if f.other != "" {
		return strings.Contains(strings.ToLower(s), f.other)
	}
	if len(f.needle) == 0 {
		return true
	}
	f.buf = lower(f.buf[:0], s)
	return bytes.Contains(f.buf, f.needle)
}

func lower(buf []byte, s string) []byte {
	for i := range len(s) {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf = append(buf, c)
	}
	return buf
}
