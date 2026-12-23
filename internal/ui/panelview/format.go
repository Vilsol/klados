package panelview

import (
	"encoding/base64"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The formats of frontend/src/lib/plugins/ui/values/format.ts. A text that
// changes by itself comes with the moment when it is no longer right, a zero
// one for never.

const (
	day = 24 * time.Hour
	// skew is how far a time may be ahead and still read as now: as much is
	// ordinary between two clocks.
	skew = time.Minute
)

// Relative is "3d ago" or "in 3d", and in a table "3d" for the past.
func Relative(at, now time.Time, table bool) (text string, until time.Time) {
	d := now.Sub(at)
	if ahead := up(-d); ahead >= skew {
		n, unit, size := span(ahead)
		return "in " + strconv.Itoa(n) + unit, at.Add(-time.Duration(n)*size + time.Second)
	}
	if d < 0 {
		text, until = "0s", at.Add(time.Second)
	} else {
		n, unit, size := span(d)
		text, until = strconv.Itoa(n)+unit, at.Add(time.Duration(n+1)*size)
	}
	if !table {
		text += " ago"
	}
	return text, until
}

// up rounds up to whole seconds.
func up(d time.Duration) time.Duration { return (d + time.Second - 1).Truncate(time.Second) }

func span(d time.Duration) (n int, unit string, size time.Duration) {
	switch {
	case d < time.Minute:
		unit, size = "s", time.Second
	case d < time.Hour:
		unit, size = "m", time.Minute
	case d < day:
		unit, size = "h", time.Hour
	default:
		unit, size = "d", day
	}
	return int(d / size), unit, size
}

// Words is a relative time in full, for a tooltip and a screen reader: "3 days
// ago", "in 1 minute".
func Words(at, now time.Time) string {
	d := now.Sub(at)
	n, unit, _ := span(d.Abs())
	words := strconv.Itoa(n) + " " + map[string]string{"s": "second", "m": "minute", "h": "hour", "d": "day"}[unit]
	if n != 1 {
		words += "s"
	}
	if d >= 0 {
		return words + " ago"
	}
	return "in " + words
}

// Absolute is a moment on the clock of this machine, Date its day.
func Absolute(at time.Time) string { return at.Local().Format("2 Jan 2006, 15:04:05") }
func Date(at time.Time) string     { return at.Local().Format("2 Jan 2006") }

// Elapsed is how much of a time range has passed, 0 to 1, and when the
// percentage of it changes.
func Elapsed(start, end, now time.Time) (float64, time.Time) {
	switch {
	case !end.After(start):
		if now.Before(end) {
			return 0, end
		}
		return 1, time.Time{}
	case now.Before(start):
		return 0, start
	case !now.Before(end):
		return 1, time.Time{}
	}
	all := end.Sub(start)
	f := float64(now.Sub(start)) / float64(all)
	next := min((float64(Percent(f))+0.5)/100, 1)
	return f, now.Add(max(time.Duration((next-f)*float64(all)), time.Second))
}

// Duration is "2h30m", with at most precision units.
func Duration(seconds float64, precision int) string {
	rest := int64(0)
	if seconds > 0 {
		rest = int64(min(seconds, 1e15))
	}
	var b strings.Builder
	parts := 0
	for _, u := range []struct {
		unit byte
		size int64
	}{{'d', 86400}, {'h', 3600}, {'m', 60}, {'s', 1}} {
		if parts == precision {
			break
		}
		if n := rest / u.size; n > 0 || parts > 0 && rest > 0 {
			b.WriteString(strconv.FormatInt(n, 10))
			b.WriteByte(u.unit)
			rest -= n * u.size
			parts++
		}
	}
	if parts == 0 {
		return "0s"
	}
	return b.String()
}

// Live is the time since a moment, or until one, as a duration, and when that
// reads otherwise.
func Live(at, now time.Time, since bool, precision int) (text string, until time.Time) {
	d := at.Sub(now)
	if since {
		d = -d
	}
	if since || d > 0 {
		until = now.Add(turns(d, since, precision))
	}
	return Duration(d.Seconds(), precision), until
}

// turns is how long a live duration goes on to read as it does. Its last unit
// is that of seconds until the ones before it fill the precision.
func turns(d time.Duration, up bool, precision int) time.Duration {
	units := []time.Duration{day, time.Hour, time.Minute, time.Second}
	last := time.Second
	for i, u := range units {
		if d >= u {
			last = units[min(i+precision-1, len(units)-1)]
			break
		}
	}
	rest := d % last
	if rest < 0 {
		rest += last
	}
	if up {
		return last - rest
	}
	return rest + time.Millisecond
}

// Percent of a fraction, 0 to 100.
func Percent(f float64) int {
	if math.IsNaN(f) {
		return 0
	}
	return int(math.Round(min(max(f, 0), 1) * 100))
}

// Number has at most one digit after the point, and commas.
func Number(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return ""
	}
	s := strconv.FormatFloat(math.Abs(v), 'f', 1, 64)
	whole, rest, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if rest != "0" {
		whole += "." + rest
	}
	if v < 0 && whole != "0" {
		whole = "-" + whole
	}
	return whole
}

// Unit is a number of cores or bytes as the list's usage columns read it; any
// other unit is that of a Number.
func Unit(v float64, unit string) string {
	switch unit {
	case "cpu":
		if v < 1 {
			return strconv.FormatFloat(math.Round(v*1000), 'f', -1, 64) + "m"
		}
		return Number(v) + " cores"
	case "bytes":
		units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
		i := 0
		for ; math.Abs(v) >= 1024 && i < len(units)-1; i++ {
			v /= 1024
		}
		return Number(v) + " " + units[i]
	}
	return Number(v)
}

// SecretText is a revealed value of a Secret, ready to be drawn.
type SecretText struct {
	// Text is the value, or the beginning of a long one, or of the bytes of one
	// that is no text.
	Text string
	// Note says when that is not all of it.
	Note string
	// IsText: what is copied is the text. Of another one it is the base64, which
	// alone says it exactly.
	IsText bool
}

// How much of a revealed value is drawn (SECRET_CHARS and SECRET_LINES in the web
// app's values/format.ts).
const (
	secretBytes = 64 << 10
	secretLines = 1000
)

// Secret is the value of a Secret for display, from its base64: as text when
// asked to, or when it is text, else its first bytes.
func Secret(b64, decode string) SecretText {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return SecretText{Text: "(not base64)"}
	}
	size := Number(float64(len(data))) + " bytes"
	if len(data) == 1 {
		size = "1 byte"
	}
	if decode == "text" || decode != "hex" && utf8.Valid(data) {
		text := strings.ToValidUTF8(string(data), "\uFFFD")
		start := text
		if lines := strings.SplitAfterN(text, "\n", secretLines+1); len(lines) > secretLines && lines[secretLines] != "" {
			start = text[:len(text)-len(lines[secretLines])-1]
		}
		if start = Head(start, secretBytes); len(start) < len(text) {
			return SecretText{Text: start, Note: "This is the beginning of " + size + ". Copy gives all of it", IsText: true}
		}
		return SecretText{Text: text, IsText: true}
	}
	const shown = 32
	text := fmt.Sprintf("% x", data[:min(len(data), shown)])
	if len(data) > shown {
		text += " …"
	}
	return SecretText{Text: text, Note: "Not text, " + size + ". Copy gives its base64"}
}

// SecretCopy is what goes to the clipboard of a value of a Secret.
func SecretCopy(b64, decode string) string {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || decode != "text" && (decode == "hex" || !utf8.Valid(data)) {
		return b64
	}
	return strings.ToValidUTF8(string(data), "\uFFFD")
}
