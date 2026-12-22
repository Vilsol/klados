package list

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// Kind is how a cell is drawn.
type Kind uint8

const (
	Text Kind = iota
	Badge
	Age
	// Progress is Text with a bar for Fraction.
	Progress
	// Containers is a square per container.
	Containers
	// Pending: the value is being computed.
	Pending
	// Loading: the value comes with the details of the row, on their way.
	Loading
	// NotLoaded: as Loading, but nothing asked for the details yet.
	NotLoaded
	Unavailable
	Failed
)

// Tone is what a value means for its reader, and so its colour.
type Tone uint8

const (
	NoTone Tone = iota
	Neutral
	OK
	Info
	Warn
	Bad
)

// tones is internal/celenv's toneWords, the table that is to replace the web
// list's own.
var tones = func() map[string]Tone {
	out := map[string]Tone{}
	for tone, words := range map[Tone]string{
		OK:   "running ready true bound active available succeeded completed healthy synced normal established",
		Info: "pending progressing reconciling issuing containercreating podinitializing updating scaling inprogress",
		Warn: "warning degraded suspended paused terminating unknown partiallyfailed outofsync",
		Bad:  "false failed error crashloopbackoff oomkilled imagepullbackoff errimagepull stalled evicted missing notready",
	} {
		for _, w := range strings.Fields(words) {
			out[w] = tone
		}
	}
	return out
}()

// ToneOf is the tone of a word such as "Running"; NoTone for one that says
// nothing about health.
func ToneOf(s string) Tone {
	return tones[strings.TrimPrefix(strings.ToLower(s), "init:")]
}

// Container is one square of a Containers cell.
type Container struct {
	Name, Group, State, Message string
	Restarts                    int
}

// Cell is one cell of a Row, ready to draw.
type Cell struct {
	Kind Kind
	Text string
	Tone Tone
	// Fraction of a Progress, 0 to 1.
	Fraction float32
	// Containers of a Containers cell, faded when the pod is Terminating.
	Containers  []Container
	Terminating bool

	at    time.Time // of an Age
	until time.Time // when Text of an Age is no longer right

	fitted   string
	fitWidth float32
	fitText  string
}

// makeCell formats the cell of rec for col. details says how the rows' missing
// details fare.
func makeCell(rec *realtime.Record, col Column, details realtime.Details) Cell {
	c, ok := rec.Cell(col.ID)
	if !ok {
		return Cell{Kind: Unavailable, Text: "—"}
	}
	switch c.Kind() {
	case realtime.CellPending:
		switch {
		case !rec.MetadataOnly:
			return Cell{Kind: Pending, Text: "…"}
		case details.OnDemand:
			return Cell{Kind: NotLoaded, Text: "–"}
		}
		return Cell{Kind: Loading}
	case realtime.CellUnavailable:
		return Cell{Kind: Unavailable, Text: "—"}
	case realtime.CellError:
		return Cell{Kind: Failed, Text: "!", Tone: Bad}
	}

	text := cellText(c)
	switch col.Type {
	case resource.RenderBadge:
		if text != "" {
			return Cell{Kind: Badge, Text: text, Tone: ToneOf(text)}
		}
	case resource.RenderAge:
		if at, ok := cellTime(c); ok {
			return Cell{Kind: Age, at: at}
		}
	case resource.RenderProgress:
		if f, ok := fraction(text); ok {
			return Cell{Kind: Progress, Text: text, Fraction: f}
		}
	case resource.RenderContainers:
		return containers(c, text)
	case resource.RenderControlledBy:
		var owner struct{ Kind, Name string }
		if c.Kind() != realtime.CellJSON || json.Unmarshal(c.JSON(), &owner) != nil {
			return Cell{}
		}
		return Cell{Text: owner.Kind}
	}
	return Cell{Text: text}
}

func cellText(c realtime.Cell) string {
	switch c.Kind() {
	case realtime.CellString:
		return c.Str()
	case realtime.CellInt:
		return strconv.FormatInt(c.Int(), 10)
	case realtime.CellDouble:
		if d := c.Double(); !math.IsNaN(d) && !math.IsInf(d, 0) {
			return strconv.FormatFloat(d, 'f', -1, 64)
		}
	case realtime.CellBool:
		return strconv.FormatBool(c.Bool())
	case realtime.CellTime:
		return c.Time().Format(time.RFC3339)
	case realtime.CellJSON:
		raw := c.JSON()
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s // "" for null
		}
		return string(raw)
	}
	return ""
}

func cellTime(c realtime.Cell) (time.Time, bool) {
	switch c.Kind() {
	case realtime.CellTime:
		return c.Time(), true
	case realtime.CellString:
		at, err := time.Parse(time.RFC3339, c.Str())
		return at, err == nil
	}
	return time.Time{}, false
}

// fraction reads "3/5" and "60%".
func fraction(s string) (float32, bool) {
	var part, whole float64
	var err, err2 error
	if p, ok := strings.CutSuffix(s, "%"); ok {
		part, err = strconv.ParseFloat(strings.TrimSpace(p), 64)
		whole = 100
	} else if a, b, ok := strings.Cut(s, "/"); ok {
		part, err = strconv.ParseFloat(strings.TrimSpace(a), 64)
		whole, err2 = strconv.ParseFloat(strings.TrimSpace(b), 64)
	}
	if err != nil || err2 != nil || !(whole > 0) || !(part >= 0) {
		return 0, false
	}
	return float32(min(part/whole, 1)), true
}

func containers(c realtime.Cell, text string) Cell {
	var v struct {
		Terminating bool
		Containers  []struct {
			Name, Group, State, Message string
			Restarts                    any
		}
	}
	if c.Kind() != realtime.CellJSON || json.Unmarshal(c.JSON(), &v) != nil {
		return Cell{Text: text}
	}
	out := Cell{Kind: Containers, Terminating: v.Terminating, Containers: make([]Container, len(v.Containers))}
	states := make([]string, len(v.Containers))
	for i, sq := range v.Containers {
		n, _ := sq.Restarts.(float64)
		out.Containers[i] = Container{Name: sq.Name, Group: sq.Group, State: sq.State, Message: sq.Message, Restarts: int(n)}
		states[i] = sq.Name + " " + sq.State
	}
	out.Text = strings.Join(states, ", ")
	return out
}

// Fit is Text, cut to width with an ellipsis. measure is the width of a
// string; it is asked again only when the text or the width changed.
func (c *Cell) Fit(width float32, measure func(string) float32) string {
	if c.fitWidth != width || c.fitText != c.Text {
		c.fitWidth, c.fitText, c.fitted = width, c.Text, Cut(c.Text, width, measure)
	}
	return c.fitted
}

// Cut is s, or as much of its start as fits width with an ellipsis.
func Cut(s string, width float32, measure func(string) float32) string {
	if s == "" || measure(s) <= width {
		return s
	}
	var ends []int // the byte offsets s can be cut at
	for i := range s {
		ends = append(ends, i)
	}
	lo, hi := 0, len(ends)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if measure(s[:ends[mid]]+"…") <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return strings.TrimRight(s[:ends[lo]], " ") + "…"
}

// tick brings the text of an Age up to now.
func (c *Cell) tick(now time.Time) {
	if c.Kind == Age && !now.Before(c.until) {
		c.Text, c.until = age(c.at, now)
	}
}

const day = 24 * time.Hour

// age is how long ago at was, as kubectl says it but coarser, and when that
// stops being right. A time less than a minute ahead is the skew between two
// clocks; one further ahead reads "in 30d".
func age(at, now time.Time) (text string, until time.Time) {
	d := now.Sub(at)
	ahead := -d
	if whole := (ahead + time.Second - 1).Truncate(time.Second); whole >= time.Minute {
		n, unit, size := span(whole)
		return "in " + strconv.Itoa(n) + unit, now.Add(ahead - time.Duration(n)*size + time.Second)
	}
	if d < 0 {
		return "0s", at.Add(time.Second)
	}
	n, unit, size := span(d)
	return strconv.Itoa(n) + unit, at.Add(time.Duration(n+1) * size)
}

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

// Health is the dot before a name.
type Health uint8

const (
	NoHealth Health = iota
	Healthy
	Progressing
	Unhealthy
)

func healthOf(rec *realtime.Record) (Health, string) {
	c, ok := rec.Cell(NameID + ":health")
	var v struct{ Level, Reason string }
	if !ok || c.Kind() != realtime.CellJSON || json.Unmarshal(c.JSON(), &v) != nil {
		return NoHealth, ""
	}
	return map[string]Health{"healthy": Healthy, "progressing": Progressing, "unhealthy": Unhealthy}[v.Level], v.Reason
}

// Row is an object of the list, formatted. It is the same Row for as long as
// nothing it shows changes.
type Row struct {
	Key          realtime.ObjectKey
	Cells        []Cell // one per column
	Health       Health
	HealthReason string
	// Label says the row in words, without ages: for a screen reader.
	Label string

	rec *realtime.Record
}

func makeRow(rec *realtime.Record, cols []Column, details realtime.Details) *Row {
	r := &Row{
		Key:   realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name},
		Cells: make([]Cell, len(cols)),
		rec:   rec,
	}
	r.Health, r.HealthReason = healthOf(rec)
	label := []string{rec.Name}
	for i, col := range cols {
		c := makeCell(rec, col, details)
		r.Cells[i] = c
		if col.ID != NameID && c.Text != "" && c.Kind != Age && c.Kind < Pending {
			label = append(label, col.Title+" "+c.Text)
		}
	}
	r.Label = strings.Join(label, ", ")
	return r
}

// looksLike reports whether o shows the same as r.
func (r *Row) looksLike(o *Row) bool {
	if r.Key != o.Key || r.Health != o.Health || r.HealthReason != o.HealthReason || len(r.Cells) != len(o.Cells) || r.Label != o.Label {
		return false
	}
	for i := range r.Cells {
		a, b := &r.Cells[i], &o.Cells[i]
		if a.Kind != b.Kind || !a.at.Equal(b.at) || a.Terminating != b.Terminating || (a.Kind != Age && a.Text != b.Text) || len(a.Containers) != len(b.Containers) {
			return false
		}
		for j := range a.Containers {
			if a.Containers[j] != b.Containers[j] {
				return false
			}
		}
	}
	return true
}
