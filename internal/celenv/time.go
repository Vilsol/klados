package celenv

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
)

// readTime reads a timestamp, an RFC 3339 string with or without fractions
// (Kubernetes' Time and MicroTime), or an int of Unix seconds. absent is
// null, "" or an empty optional.
func readTime(v ref.Val) (t time.Time, absent bool, ok bool) {
	switch v := unopt(v).(type) {
	case types.Timestamp:
		return v.Time, false, true
	case types.String:
		if v == "" {
			return time.Time{}, true, false
		}
		t, err := time.Parse(time.RFC3339, string(v))
		if err != nil {
			return time.Time{}, false, false
		}
		return t, false, inRange(t)
	case types.Int:
		t := time.Unix(int64(v), 0).UTC()
		return t, false, inRange(t)
	case types.Null:
		return time.Time{}, true, false
	}
	return time.Time{}, false, false
}

// inRange is CEL's timestamp range, years 1 to 9999.
func inRange(t time.Time) bool { return t.Year() >= 1 && t.Year() <= 9999 }

// toTime(dyn) -> optional<timestamp>: none for "", null or junk.
func toTime(v ref.Val) ref.Val {
	if t, _, ok := readTime(v); ok {
		return types.OptionalOf(types.Timestamp{Time: t})
	}
	return types.OptionalNone
}

// t(dyn) -> timestamp, an error for anything readTime cannot read.
func toTimestamp(v ref.Val) ref.Val {
	t, absent, ok := readTime(v)
	switch {
	case ok:
		return types.Timestamp{Time: t}
	case absent:
		return errorf("t: no time (null or empty)")
	}
	return errorf("t: cannot read %s as a timestamp", describe(v))
}

// fraction(start, end, at) -> double: how far at is from start to end, 0 to
// 1, clamped; 0 when end is not after start.
func fraction(start, end, at ref.Val) ref.Val {
	var ts [3]time.Time
	for i, v := range []ref.Val{start, end, at} {
		t, _, ok := readTime(v)
		if !ok {
			return errorf("fraction: cannot read %s as a timestamp", describe(v))
		}
		ts[i] = t
	}
	if !ts[1].After(ts[0]) {
		return types.Double(0)
	}
	f := float64(ts[2].Sub(ts[0])) / float64(ts[1].Sub(ts[0]))
	return types.Double(math.Max(0, math.Min(1, f)))
}

// seconds(dyn) -> double: a duration, a number of seconds, or a duration as
// text ("90m", "1h30m").
func seconds(v ref.Val) ref.Val {
	switch v := unopt(v).(type) {
	case types.Duration:
		return types.Double(v.Seconds())
	case types.Int:
		return types.Double(v)
	case types.Uint:
		return types.Double(v)
	case types.Double:
		if !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) {
			return v
		}
	case types.String:
		if d, err := time.ParseDuration(strings.TrimSpace(string(v))); err == nil {
			return types.Double(d.Seconds())
		}
	}
	return errorf("seconds: %s is no duration", describe(v))
}

var durationUnits = []struct {
	d    time.Duration
	name string
}{{24 * time.Hour, "d"}, {time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}}

// formatDuration(duration, int precision = 2) -> string: the largest
// precision units of d, days to seconds, zero units left out ("2h30m",
// "3d4h", "1h" for one hour and ten seconds). Below a second it is Go's form
// ("250ms"). A precision below 1 is 1.
func formatDuration(dv, pv ref.Val) ref.Val {
	d := dv.(types.Duration).Duration
	precision := max(int64(pv.(types.Int)), 1)
	sign := ""
	if d < 0 {
		sign = "-"
		d = -d
		if d < 0 { // math.MinInt64
			d = math.MaxInt64
		}
	}
	if d < time.Second {
		return types.String(sign + d.String())
	}
	var b strings.Builder
	b.WriteString(sign)
	started := false
	for _, u := range durationUnits {
		if precision == 0 {
			break
		}
		q := d / u.d
		d -= q * u.d
		if q == 0 && !started {
			continue
		}
		started = true
		precision--
		if q > 0 {
			b.WriteString(strconv.FormatInt(int64(q), 10))
			b.WriteString(u.name)
		}
	}
	return types.String(b.String())
}

// describe names a value in an error message, shortened.
func describe(v ref.Val) string {
	v = unopt(v)
	if s, ok := v.(types.String); ok {
		return strconv.Quote(truncateRunes(string(s), 40))
	}
	return v.Type().TypeName()
}
