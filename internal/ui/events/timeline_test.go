package events

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

var noon = time.Date(2026, 11, 1, 12, 0, 10, 0, time.UTC)

func ago(ds ...time.Duration) []int64 {
	out := make([]int64, len(ds))
	for i, d := range ds {
		out[i] = noon.Add(-d).UnixNano()
	}
	return out
}

func TestTimeline_ReachesBackToTheOldestEvent(t *testing.T) {
	for _, tt := range []struct {
		name  string
		times []int64
		step  time.Duration
		bins  int
	}{
		{"nothing", nil, 30 * time.Second, 60},
		{"a new cluster", ago(5 * time.Minute), 30 * time.Second, 60},
		{"three quarters of an hour", ago(0, 45*time.Minute), 30 * time.Second, 91},
		{"an hour, as clusters keep them", ago(0, 59*time.Minute), time.Minute, 60},
		{"a little more", ago(0, 63*time.Minute), time.Minute, 64},
		{"a day", ago(0, 24*time.Hour), 15 * time.Minute, 97},
		{"years", ago(0, 9000*time.Hour), 24 * time.Hour, 100},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tl := newTimeline(tt.times, noon)
			testza.AssertEqual(t, tt.step, tl.Step)
			testza.AssertLen(t, tl.Bins, tt.bins)
			testza.AssertEqual(t, tl.To, tl.From.Add(time.Duration(tt.bins)*tt.step))
			testza.AssertTrue(t, tl.To.After(noon) && !tl.To.After(noon.Add(tt.step)))
			if tt.times != nil {
				testza.AssertTrue(t, tl.Oldest.Equal(time.Unix(0, tt.times[len(tt.times)-1])))
			}
		})
	}
}

func TestTimeline_AFewOldEventsDoNotPressTheOthersTogether(t *testing.T) {
	times := ago(30 * 24 * time.Hour)
	for i := range 240 {
		times = append(times, ago(time.Duration(i)*15*time.Second)...)
	}
	tl := newTimeline(times, noon)
	testza.AssertEqual(t, time.Minute, tl.Step)
	testza.AssertEqual(t, -1, tl.at(times[0]))
	testza.AssertTrue(t, tl.Oldest.Equal(time.Unix(0, times[0])), "and it says how old they are")
}

func TestTimeline_AClockThatIsAhead(t *testing.T) {
	tl := newTimeline(ago(time.Minute, -90*time.Second), noon)
	testza.AssertTrue(t, tl.To.After(noon.Add(90*time.Second)))

	tl = newTimeline(ago(time.Minute, -48*time.Hour), noon)
	testza.AssertFalse(t, tl.To.After(noon.Add(time.Minute)), "a wrong one moves nothing")
	testza.AssertEqual(t, len(tl.Bins)-1, tl.at(noon.Add(48*time.Hour).UnixNano()))
	last := tl.Range(Brush{From: len(tl.Bins) - 1, At: len(tl.Bins) - 1})
	testza.AssertTrue(t, last.in(noon.Add(48*time.Hour).UnixNano(), tl), "what a bar counts is what it chooses")
}

func TestBrush(t *testing.T) {
	tl := newTimeline(ago(0, 59*time.Minute), noon) // 11:01 to 12:01
	r := tl.Range(Brush{From: 10, At: 7})
	testza.AssertEqual(t, "11:08 to 11:12", r.Words(noon))
	b, ok := tl.Brush(r)
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, Brush{From: 7, At: 10}, b)

	testza.AssertEqual(t, Brush{From: 11, At: 11}, tl.Move(b, 1, false))
	testza.AssertEqual(t, Brush{From: 7, At: 5}, tl.Move(b, -5, true))
	testza.AssertEqual(t, Brush{From: 7, At: 59}, tl.Move(b, 1000, true))
	testza.AssertEqual(t, Brush{From: 0, At: 0}, tl.Move(b, -1000, false))

	_, ok = tl.Brush(Range{From: noon.Add(-5 * time.Hour), To: noon.Add(-4 * time.Hour)})
	testza.AssertFalse(t, ok)
	b, ok = tl.Brush(Range{From: noon.Add(-5 * time.Hour), To: noon.Add(-55 * time.Minute)})
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, 0, b.From)
}

func TestRange_Words(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04:05", s)
		testza.AssertNoError(t, err)
		return v
	}
	for _, tt := range [][3]string{
		{"2026-11-01 10:31:00", "2026-11-01 10:45:00", "10:31 to 10:45"},
		{"2026-11-01 10:31:30", "2026-11-01 10:32:00", "10:31:30 to 10:32"},
		{"2026-10-31 23:50:00", "2026-11-01 00:10:00", "31 Oct 23:50 to 00:10"},
		{"2026-10-30 08:00:00", "2026-10-31 09:00:00", "30 Oct 08:00 to 31 Oct 09:00"},
		{"2025-12-31 08:00:00", "2025-12-31 09:00:00", "31 Dec 2025 08:00 to 09:00"},
	} {
		testza.AssertEqual(t, tt[2], Range{From: at(tt[0]), To: at(tt[1])}.Words(noon))
	}
}

func TestTimeline_Ticks(t *testing.T) {
	labels := func(ticks []Tick) (out []string) {
		for _, tick := range ticks {
			out = append(out, tick.Label)
		}
		return out
	}
	hour := newTimeline(ago(0, 59*time.Minute), noon) // 11:01 to 12:01
	testza.AssertEqual(t, []string{"11:15", "11:30", "11:45", "12:00"}, labels(hour.Ticks(12, time.UTC)))
	testza.AssertEqual(t, 14.0, hour.Ticks(12, time.UTC)[0].At)
	testza.AssertEqual(t, []string{"12:30", "13:00"}, labels(hour.Ticks(20, time.FixedZone("CET", 3600))))
	day := newTimeline(ago(0, 24*time.Hour), noon)
	testza.AssertEqual(t, []string{"31 Oct 12:00", "31 Oct 18:00", "00:00", "06:00", "12:00"}, labels(day.Ticks(20, time.UTC)))
	testza.AssertEqual(t, []string{"31 Oct 18:00", "00:00", "06:00", "12:00"}, labels(day.Ticks(20, time.FixedZone("IST", 5*3600+1800))), "midnight is where it is there")
	years := newTimeline(ago(0, 9000*time.Hour), noon)
	testza.AssertTrue(t, len(years.Ticks(30, time.UTC)) >= 2)
}

func TestAnswer_SaysHowFarBackItKnows(t *testing.T) {
	a := &Answer{status: realtime.Status{State: realtime.StateLive}}
	a.Timeline = newTimeline(nil, noon)
	testza.AssertEqual(t, "", a.Since(noon))
	a.Timeline = newTimeline(ago(time.Minute, 50*time.Minute), noon)
	testza.AssertEqual(t, "Back to 11:10:10, the oldest event that there is", a.Since(noon))
	a.status.State = realtime.StateSyncing
	testza.AssertContains(t, a.Since(noon), "So far back to 11:10:10")
	a.status.State = realtime.StatePartial
	testza.AssertContains(t, a.Since(noon), "that you may see")
	a.status.State = realtime.StateLive
	a.Timeline.Earlier, a.Timeline.Oldest = 2, noon.Add(-72*time.Hour)
	testza.AssertEqual(t, "Since 11:01; 2 older events, back to 29 Oct 12:00:10, are only in the list", a.Since(noon))
}
