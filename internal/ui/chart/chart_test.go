package chart

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/list"
)

func all(int) bool { return false }

func labels(ticks []Tick) string {
	var out []string
	for _, t := range ticks {
		out = append(out, t.Label)
	}
	return strings.Join(out, " | ")
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		unit Unit
		v    float64
		want string
	}{
		{Cores, 0, "0m"}, {Cores, 0.00035, "0.35m"}, {Cores, 0.25, "250m"}, {Cores, 0.12345, "123.45m"}, {Cores, 1.5, "1.5"}, {Cores, 1234.5, "1,234.5"},
		{Bytes, 0, "0 B"}, {Bytes, 512, "512 B"}, {Bytes, 1536, "1.5 KiB"}, {Bytes, 64 << 20, "64 MiB"}, {Bytes, 1.25 * (1 << 30), "1.25 GiB"},
		{Ratio, 0.125, "12.5%"}, {Ratio, 1, "100%"}, {Count, 3, "3"}, {Count, 1234567, "1,234,567"}, {Count, -4200.25, "-4,200.25"}, {Count, 0.0012, "0.0012"},
		{"requests/s", 2.5, "2.5"}, {Count, math.NaN(), "—"},
	} {
		testza.AssertEqual(t, c.want, c.unit.Format(c.v), string(c.unit), c.v)
	}
}

func TestTicks(t *testing.T) {
	const gi = 1 << 30
	for _, c := range []struct {
		unit Unit
		r    Range
		n    int
		want string
	}{
		{Cores, Range{0, 0.525}, 5, "0 | 200m | 400m"},
		{Cores, Range{0, 2.1}, 5, "0 | 0.5 | 1 | 1.5 | 2"},
		{Cores, Range{1.001, 1.009}, 5, "1,002m | 1,004m | 1,006m | 1,008m"},
		{Bytes, Range{0, 1.05 * gi}, 5, "0 | 0.25 GiB | 0.5 GiB | 0.75 GiB | 1 GiB"},
		{Bytes, Range{0, 300 << 20}, 5, "0 | 64 MiB | 128 MiB | 192 MiB | 256 MiB"},
		{Bytes, Range{gi, gi + 40<<20}, 5, "1,024 MiB | 1,032 MiB | 1,040 MiB | 1,048 MiB | 1,056 MiB | 1,064 MiB"},
		{Ratio, Range{0, 1.05}, 5, "0 | 50% | 100%"},
		{Ratio, Range{0, 0.0105}, 6, "0 | 0.2% | 0.4% | 0.6% | 0.8% | 1%"},
		{Count, Range{0, 4200}, 5, "0 | 1,000 | 2,000 | 3,000 | 4,000"},
		{Count, Range{-3, 3}, 4, "-2 | 0 | 2"},
		{Count, Range{1, 1}, 4, ""},
	} {
		testza.AssertEqual(t, c.want, labels(c.unit.Ticks(c.r, c.n)), string(c.unit), c.r)
	}
}

// Round values, evenly apart, in the range, and about as many as there is
// room for.
func TestTicks_Properties(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		unit := []Unit{Count, Cores, Bytes, Ratio}[rnd.IntN(4)]
		from := (rnd.Float64() - 0.2) * math.Pow(10, float64(rnd.IntN(10)))
		width, n := max(math.Pow(10, rnd.Float64()*12-2), math.Abs(from)*1e-6), 2+rnd.IntN(8)
		if unit == Bytes {
			width = max(width, 8)
		}
		r := Range{from, from + width}
		ticks := unit.Ticks(r, n)
		says := fmt.Sprint(unit, r, n, labels(ticks))
		testza.AssertTrue(t, len(ticks) <= n+1, says)
		testza.AssertTrue(t, len(ticks) >= (n-1)/3, says)
		for i, tick := range ticks {
			testza.AssertTrue(t, tick.At >= r.From-width*1e-6 && tick.At <= r.To+width*1e-6, says)
			if i > 0 {
				testza.AssertTrue(t, math.Abs((tick.At-ticks[i-1].At)-(ticks[1].At-ticks[0].At)) < width*1e-6, says)
			}
			if i > 0 && width > math.Abs(from)/1000 {
				testza.AssertNotEqual(t, ticks[i-1].Label, tick.Label, says)
			}
		}
	}
}

func at(text string, loc *time.Location) float64 {
	v, err := time.ParseInLocation("2006-01-02 15:04:05", text, loc)
	if err != nil {
		panic(err)
	}
	return float64(v.Unix())
}

func TestTimeTicks(t *testing.T) {
	riga, err := time.LoadLocation("Europe/Riga")
	testza.AssertNoError(t, err)
	for _, c := range []struct {
		from, to string
		n        int
		want     string
	}{
		{"2026-12-20 14:03:20", "2026-12-20 14:18:20", 6, "14:05 | 14:10 | 14:15"},
		{"2026-12-20 14:03:20", "2026-12-20 14:18:20", 8, "14:04 | 14:06 | 14:08 | 14:10 | 14:12 | 14:14 | 14:16 | 14:18"},
		{"2026-12-20 14:03:20", "2026-12-20 14:04:20", 4, "14:03:30 | 14:03:45 | 14:04:00 | 14:04:15"},
		{"2026-12-20 14:10:00", "2026-12-20 15:10:00", 6, "14:10 | 14:20 | 14:30 | 14:40 | 14:50 | 15:00 | 15:10"},
		{"2026-12-19 15:00:00", "2026-12-20 15:00:00", 8, "15:00 | 18:00 | 21:00 | 20 Dec | 03:00 | 06:00 | 09:00 | 12:00 | 15:00"},
		{"2026-12-13 15:00:00", "2026-12-20 15:00:00", 8, "14 Dec | 15 Dec | 16 Dec | 17 Dec | 18 Dec | 19 Dec | 20 Dec"},
		{"2026-12-13 15:00:00", "2026-12-20 15:00:00", 4, "15 Dec | 17 Dec | 19 Dec"},
		// The clocks go forward at 3, and back at 4.
		{"2026-03-29 00:30:00", "2026-03-29 08:30:00", 8, "01:00 | 02:00 | 04:00 | 05:00 | 06:00 | 07:00 | 08:00"},
		{"2026-10-25 00:30:00", "2026-10-25 08:30:00", 5, "02:00 | 04:00 | 06:00 | 08:00"},
	} {
		testza.AssertEqual(t, c.want, labels(TimeTicks(Range{at(c.from, riga), at(c.to, riga)}, c.n, riga)), c.from, c.n)
	}
	testza.AssertLen(t, TimeTicks(Range{}, 5, riga), 0)
}

func line(name string, from, step float64, values ...float64) Series {
	s := Series{Name: name}
	for i, v := range values {
		if finite(v) {
			s.Points = append(s.Points, Point{from + float64(i)*step, v})
		}
	}
	return s
}

var none = math.NaN()

func TestGaps(t *testing.T) {
	runs := func(c *Chart) (out []int) {
		for _, s := range c.Shapes(Range{0, 1e6}, 100, all) {
			for _, r := range s.Runs {
				out = append(out, len(r))
			}
		}
		return out
	}
	testza.AssertEqual(t, []int{2, 1, 3, 7}, runs(New(Data{Series: []Series{line("a", 0, 15, 1, 2, none, 3, none, 4, 5, 6), line("b", 0, 15, 1, 1, 1, 1, 1, 1, 1)}})), "a sample is missing on a grid")
	loose := Series{Name: "live", Points: []Point{{0, 1}, {14, 1}, {31, 1}, {44, 1}, {61, 1}, {400, 1}, {415, 1}}}
	testza.AssertEqual(t, []int{5, 2}, runs(New(Data{Series: []Series{loose}})), "nothing came for minutes")
	testza.AssertEqual(t, []int{1}, runs(New(Data{Series: []Series{{Points: []Point{{5, 1}}}}})))

	c := New(Data{Series: []Series{{Points: []Point{{30, 3}, {0, 1}, {15, none}, {30, 4}, {15, 2}, {45, math.Inf(1)}}}}})
	testza.AssertEqual(t, []Point{{0, 1}, {15, 2}, {30, 4}}, c.Series[0].Points, "in order, the later of two, no infinities")
	c = New(Data{Series: []Series{{Name: "web"}, {Name: "web"}, {Name: "web"}}})
	testza.AssertEqual(t, []string{"web", "web (2)", "web (3)"}, []string{c.Series[0].Name, c.Series[1].Name, c.Series[2].Name})
}

// A line goes on to the edge of what is shown, and not beyond.
func TestCut(t *testing.T) {
	c := New(Data{Series: []Series{line("a", 0, 10, 0, 10, 20, none, 40)}})
	testza.AssertEqual(t, [][]Point{{{5, 5}, {10, 10}, {12, 12}}}, c.Shapes(Range{5, 12}, 100, all)[0].Runs)
	testza.AssertEqual(t, [][]Point{{{2, 2}, {8, 8}}}, c.Shapes(Range{2, 8}, 100, all)[0].Runs, "between two samples")
	testza.AssertEqual(t, [][]Point{{{40, 40}}}, c.Shapes(Range{25, 45}, 100, all)[0].Runs)
	testza.AssertLen(t, c.Shapes(Range{25, 35}, 100, all)[0].Runs, 0)
	c.Kind = Bar
	testza.AssertEqual(t, [][]Point{{{10, 10}}}, c.Shapes(Range{5, 12}, 100, all)[0].Runs)
}

func TestValues(t *testing.T) {
	d := Data{Unit: Cores, FromZero: true, Series: []Series{line("a", 0, 15, 0.1, 0.2, 0.4)}, Limits: []Limit{{Label: "Limit", Points: []Point{{0, 0.5}}}}}
	r := Range{0, 30}
	testza.AssertEqual(t, Range{0, 0.5 * 1.05}, New(d).Values(r, all), "room for the limit")
	d.FromZero = false
	got := New(d).Values(r, all)
	testza.AssertTrue(t, got.From > 0.08 && got.To < 0.42, "as narrow as the values")
	testza.AssertTrue(t, New(d).Values(Range{0, 15}, all).To < 0.21, "of what is shown")
	d.Kind = Stacked
	d.Series = append(d.Series, line("b", 0, 15, 1, 1, 1))
	testza.AssertInRange(t, New(d).Values(r, all).To, 1.4, 1.5)
	testza.AssertInRange(t, New(d).Values(r, func(i int) bool { return i == 0 }).To, 1, 1.1)
	testza.AssertEqual(t, Range{0, 1}, New(Data{}).Values(r, all))
	testza.AssertEqual(t, Range{0, 0.01}, New(Data{Unit: Cores, FromZero: true, Series: []Series{line("a", 0, 15, 0, 0)}}).Values(r, all))
	testza.AssertInRange(t, New(Data{Unit: Bytes, Series: []Series{line("a", 0, 15, 0, 0)}}).Values(r, all).Width(), 1024, 4096)
}

func TestStacked(t *testing.T) {
	// b has its samples between those of a, and a gap.
	c := New(Data{Kind: Stacked, Series: []Series{line("a", 0, 10, 1, 1, 1, 1, 1, 1, 1), {Name: "b", Points: []Point{{5, 2}, {15, 4}, {60, 1}}}}})
	shapes := c.Shapes(Range{0, 60}, 100, all)
	testza.AssertEqual(t, []Point{{0, 1}, {5, 1}, {10, 1}, {15, 1}, {20, 1}, {30, 1}, {40, 1}, {50, 1}, {60, 1}}, shapes[0].Runs[0])
	testza.AssertEqual(t, [][]Point{{{5, 3}, {10, 4}, {15, 5}}, {{60, 2}}}, shapes[1].Runs)
	testza.AssertEqual(t, [][]float64{{1, 1, 1}, {1}}, shapes[1].Base)
}

// Whatever the series, each pixel keeps its extremes, and the line enters and
// leaves it where it did.
func TestThin(t *testing.T) {
	rnd := rand.New(rand.NewPCG(3, 4))
	for range 300 {
		n, px := 1+rnd.IntN(5000), 1+rnd.IntN(400)
		points, at := make([]Point, n), 0.0
		for i := range points {
			at += rnd.Float64()
			points[i] = Point{at, rnd.NormFloat64()}
		}
		r := Range{points[0].T + rnd.Float64()*at/4, at * (0.75 + rnd.Float64()/4)}
		cut := within(points, r)
		thin := Thin(cut, r, px)
		testza.AssertTrue(t, len(thin) <= max(4*(px+2), 2*px+1), n, px, len(thin))
		type column struct{ first, last, lo, hi float64 }
		columns := func(points []Point) map[int]column {
			out := map[int]column{}
			for _, p := range points {
				i := int(math.Floor(r.Pos(p.T, float64(px))))
				c, ok := out[i]
				if !ok {
					c = column{p.V, p.V, p.V, p.V}
				}
				c.last, c.lo, c.hi = p.V, min(c.lo, p.V), max(c.hi, p.V)
				out[i] = c
			}
			return out
		}
		testza.AssertEqual(t, columns(cut), columns(thin))
		testza.AssertTrue(t, slices.IsSortedFunc(thin, func(a, b Point) int { return int(math.Copysign(1, a.T-b.T)) }) && !slices.ContainsFunc(thin, func(p Point) bool { return !slices.Contains(cut, p) }))
	}
}

func TestAt(t *testing.T) {
	c := New(Data{
		Unit: Cores, Series: []Series{line("web", 0, 15, 0.1, 0.2, none, 0.4), line("sidecar", 0, 15, 0.01, 0.02, 0.03, 0.04)},
		Limits: []Limit{{Label: "Limit", Points: []Point{{0, 0.5}, {30, 1}}}}, Marks: []Mark{{33, "OOMKilled", list.Bad}, {100, "Late", list.Info}},
	})
	got, ok := c.At(28, 5, all)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "30 [NaN 0.03] [1] [{33 OOMKilled 5}]", fmt.Sprint(got.T, got.Values, got.Limits, got.Marks))
	testza.AssertEqual(t, "01:00:30, web —, sidecar 30m, OOMKilled", c.Says(got, Range{0, 45}, all, time.FixedZone("", 3600)))
	got, _ = c.At(1000, 5, func(i int) bool { return i == 1 })
	testza.AssertEqual(t, 45.0, got.T)
	_, ok = c.At(1, 5, func(int) bool { return true })
	testza.AssertFalse(t, ok)

	testza.AssertEqual(t, []Point{{10, 0.5}, {30, 1}}, c.Limits[0].Steps(Range{10, 100}))
	testza.AssertLen(t, Limit{}.Steps(Range{10, 100}), 0)

	next, _ := c.Move(28, 1, all)
	testza.AssertEqual(t, 45.0, next)
	last, _ := c.Move(28, 100, all)
	testza.AssertEqual(t, 45.0, last)
	testza.AssertEqual(t, []float64{45, 30, 15}, c.Times(Range{10, 50}, all))
}

func TestSummary(t *testing.T) {
	d := Data{Unit: Bytes, Series: []Series{line("web", 0, 60, 1<<20, 3<<20, 2<<20), line("idle", 1000, 60, 1)}, Limits: []Limit{{Label: "Limit web", Points: []Point{{0, 8 << 20}}}}, Marks: []Mark{{60, "OOMKilled", list.Bad}}}
	testza.AssertEqual(t, "From 00:00:00 to 00:02:00. web: 2 MiB at the end, lowest 1 MiB, highest 3 MiB. idle: no values. Limit web: 8 MiB. OOMKilled at 00:01:00.", New(d).Summary(Range{0, 120}, all, time.UTC))
	testza.AssertEqual(t, "No values.", New(Data{}).Summary(Range{}, all, time.UTC))
	testza.AssertEqual(t, "No values.", New(Data{Series: []Series{{Name: "web"}}}).Summary(Range{}, all, time.UTC))
	d.Marks = append(d.Marks, Mark{T: 90, Label: "CPU Throttled"}, Mark{T: 105, Label: "CPU Throttled"})
	testza.AssertTrue(t, strings.HasSuffix(New(d).Summary(Range{0, 120}, all, time.UTC), "OOMKilled at 00:01:00. CPU Throttled 2 times, last at 00:01:45."))
	d.Series, d.Limits = nil, nil
	for i := range 20 {
		d.Series = append(d.Series, line(fmt.Sprint("pod-", i), 0, 60, 1))
	}
	testza.AssertTrue(t, strings.Contains(New(d).Summary(Range{0, 200000}, all, time.UTC), "From 1 Jan, 00:00 to 3 Jan, 07:33. pod-0:"))
	testza.AssertTrue(t, strings.Contains(New(d).Summary(Range{0, 120}, all, time.UTC), "12 more series."))
}

func TestSum(t *testing.T) {
	testza.AssertEqual(t, line("Pod", 0, 15, 3, 4, 2), Sum("Pod", []Series{line("a", 0, 15, 1, 2), line("b", 0, 15, 2, 2, 2)}))
}

func TestSpan(t *testing.T) {
	s := &Span{}
	s.SetAll(Range{1000, 1010})
	testza.AssertEqual(t, Range{950, 1010}, s.Shown(), "never a moment")
	s.SetAll(Range{0, 3600})
	s.Zoom(1800, 900)
	testza.AssertEqual(t, Range{900, 1800}, s.Shown())
	s.SetAll(Range{15, 3615})
	testza.AssertEqual(t, Range{900, 1800}, s.Shown(), "stays when more comes")
	s.Pan(-10)
	testza.AssertEqual(t, Range{15, 915}, s.Shown())
	s.ZoomBy(0.5, 15)
	testza.AssertEqual(t, Range{15, 465}, s.Shown())
	s.Point(3000)
	s.Follow()
	testza.AssertEqual(t, Range{2775, 3225}, s.Shown())
	s.Reset()
	testza.AssertFalse(t, s.Zoomed())

	rnd := rand.New(rand.NewPCG(5, 6))
	for range 2000 {
		s.SetAll(Range{0, 60 + rnd.Float64()*1e5})
		switch rnd.IntN(4) {
		case 0:
			s.Zoom(rnd.Float64()*2e5-5e4, rnd.Float64()*2e5-5e4)
		case 1:
			around := rnd.Float64() * 1e5
			before := s.Shown()
			s.ZoomBy(rnd.Float64()*3, around)
			if now := s.Shown(); around > before.From && around < before.To && now.From > s.all.From && now.To < s.all.To && now.Width() > Shortest*1.01 {
				testza.AssertInRange(t, now.Pos(around, 1)-before.Pos(around, 1), -1e-6, 1e-6)
			}
		case 2:
			s.Pan(rnd.Float64()*4 - 2)
		}
		r := s.Shown()
		testza.AssertTrue(t, r.Width() >= Shortest-1e-6, r)
		if s.Zoomed() {
			s.Pan(0)
			r = s.Shown()
			testza.AssertTrue(t, r.From >= s.all.From-1e-6 && r.To <= s.all.To+1e-6, r, s.all)
		}
	}
}
