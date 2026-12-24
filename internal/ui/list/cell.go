package list

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/tone"
	"github.com/Vilsol/klados/internal/visible"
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
	// Chips are the texts of Parts, next to each other.
	Chips
	// Spark is Text behind a line of what it was before.
	Spark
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

// ToneOf is the tone of a word such as "Running"; NoTone for one that says
// nothing about health.
func ToneOf(s string) Tone { return ToneNamed(tone.Of(s)) }

// ToneNamed is the tone that the vocabulary of panels calls name, NoTone for "".
func ToneNamed(name string) Tone {
	switch name {
	case "neutral":
		return Neutral
	case tone.OK:
		return OK
	case tone.Info:
		return Info
	case tone.Warn:
		return Warn
	case tone.Error:
		return Bad
	}
	return NoTone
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
	// Line of a Spark: x and y in turn, 0 to 1 and upwards. Do not change it.
	Line []float32
	// Parts of a Chips; Text has all of them.
	Parts []string
	// Tip says more than what follows from the Kind.
	Tip string
	// Mono is a Text in the font of code, Link one that leads somewhere, Dot a
	// Badge that is a dot before its text.
	Mono, Link, Dot bool
	// Containers of a Containers cell, faded when the pod is Terminating.
	Containers  []Container
	Terminating bool

	at    time.Time // of an Age, or of what turn is about
	until time.Time // when Text of an Age is no longer right
	turn  func(c *Cell, now time.Time) (until time.Time)

	turned bool // turn was asked: a zero until is never

	fitted   string
	fitWidth float32
	fitText  string
}

// Reader makes the cells of a column that is more than one cell of a Record.
type Reader interface {
	Cell(rec *realtime.Record) Cell
}

// Turning is c with what turn makes of it as time goes by. at is what that
// is about: two cells of one column that have the same show the same.
func Turning(c Cell, at time.Time, turn func(c *Cell, now time.Time) (until time.Time)) Cell {
	c.at, c.turn = at, turn
	return c
}

func (c *Cell) turns() bool { return c.Kind == Age || c.turn != nil }

// formatter makes cells of Records.
type formatter struct {
	// details says how the rows' missing details fare.
	details realtime.Details
	// What JSON says, by its text: the containers of most pods say the same,
	// and decoding is most of the work of a row.
	containers map[string]Cell
	health     map[string]health
}

type health struct {
	level  Health
	reason string
}

// remember is how many different texts a formatter keeps.
const remember = 2000

func decoded[T any](known *map[string]T, raw string, decode func([]byte) T) T {
	if v, ok := (*known)[raw]; ok {
		return v
	}
	if *known == nil || len(*known) >= remember {
		*known = map[string]T{}
	}
	v := decode([]byte(raw))
	(*known)[raw] = v
	return v
}

// cell formats the cell of rec for col.
func (f *formatter) cell(rec *realtime.Record, col Column) Cell {
	if col.From != nil {
		c := col.From.Cell(rec)
		if c.Kind == Pending {
			return f.pending(rec)
		}
		return c
	}
	c, ok := rec.Cell(col.ID)
	if !ok {
		return Cell{Kind: Unavailable, Text: "—"}
	}
	switch c.Kind() {
	case realtime.CellPending:
		return f.pending(rec)
	case realtime.CellUnavailable:
		return Cell{Kind: Unavailable, Text: "—"}
	case realtime.CellError:
		return Cell{Kind: Failed, Text: "!", Tone: Bad}
	}

	if c.Kind() == realtime.CellJSON {
		switch col.Type {
		case resource.RenderContainers:
			return decoded(&f.containers, c.Str(), containers)
		case resource.RenderControlledBy:
			var owner struct{ Kind string }
			_ = json.Unmarshal(c.JSON(), &owner) // no owner: an empty cell
			return Cell{Text: owner.Kind}
		}
	}
	text := CellText(c)
	switch col.Type {
	case resource.RenderBadge:
		if text != "" {
			return Cell{Kind: Badge, Text: text, Tone: ToneOf(text)}
		}
	case resource.RenderAge:
		if at, ok := CellTime(c); ok {
			return Cell{Kind: Age, at: at}
		}
	case resource.RenderProgress:
		if f, ok := fraction(text); ok {
			return Cell{Kind: Progress, Text: text, Fraction: f}
		}
	}
	return Cell{Text: text}
}

func (f *formatter) pending(rec *realtime.Record) Cell {
	switch {
	case !rec.MetadataOnly:
		return Cell{Kind: Pending, Text: "…"}
	case f.details.OnDemand:
		return Cell{Kind: NotLoaded, Text: "–"}
	}
	return Cell{Kind: Loading}
}

// CellText is what a cell says, as it is, "" for nothing.
func CellText(c realtime.Cell) string {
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

// CellTime is the moment that a cell names.
func CellTime(c realtime.Cell) (time.Time, bool) {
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

func containers(raw []byte) Cell {
	var v struct {
		Terminating bool
		Containers  []struct {
			Name, Group, State, Message string
			Restarts                    any
		}
	}
	if json.Unmarshal(raw, &v) != nil {
		return Cell{Text: string(raw)}
	}
	out := Cell{Kind: Containers, Terminating: v.Terminating, Containers: make([]Container, len(v.Containers))}
	says := make([]string, len(v.Containers))
	for i, sq := range v.Containers {
		n, _ := sq.Restarts.(float64)
		out.Containers[i] = Container{Name: sq.Name, Group: sq.Group, State: sq.State, Message: sq.Message, Restarts: int(n)}
		says[i] = sq.Name + " " + sq.State
		if sq.State != "healthy" || n > 0 {
			says[i] = sq.Name + " " + out.Containers[i].says()
		}
	}
	out.Text = strings.Join(says, ", ")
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

// Cut is s on one line, or as much of its start as fits width with an ellipsis.
func Cut(s string, width float32, measure func(string) float32) string {
	s = visible.Line(s)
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

// tick brings what turns up to now, and says whether it changed.
func (c *Cell) tick(now time.Time) bool {
	if !c.turns() || now.Before(c.until) || c.turn != nil && c.until.IsZero() && c.turned {
		return false
	}
	text, fraction := c.Text, c.Fraction
	if c.turn != nil {
		c.until, c.turned = c.turn(c, now), true
	} else {
		c.Text, c.until = age(c.at, now)
	}
	return c.Text != text || c.Fraction != fraction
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

func healthOf(raw []byte) health {
	var v struct{ Level, Reason string }
	_ = json.Unmarshal(raw, &v) // what is not health has none
	h := health{reason: v.Reason}
	switch v.Level {
	case "healthy":
		h.level = Healthy
	case "progressing":
		h.level = Progressing
	case "unhealthy":
		h.level = Unhealthy
	}
	return h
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

	rec  *realtime.Record
	cols *realtime.ColumnSet // the newest one, which rec's cells depend on
}

// Record is the version of the object that r shows.
func (r *Row) Record() *realtime.Record { return r.rec }

func (f *formatter) row(rec *realtime.Record, cols []Column) *Row {
	r := &Row{
		Key:   realtime.ObjectKey{UID: rec.UID, Namespace: rec.Namespace, Name: rec.Name},
		Cells: make([]Cell, len(cols)),
		rec:   rec,
		cols:  rec.Columns.Latest(), // before the cells: a later set formats them again
	}
	if c, ok := rec.Cell(NameID + ":health"); ok && c.Kind() == realtime.CellJSON {
		h := decoded(&f.health, c.Str(), healthOf)
		r.Health, r.HealthReason = h.level, h.reason
	}
	var label strings.Builder
	label.WriteString(rec.Name)
	for i, col := range cols {
		c := f.cell(rec, col)
		r.Cells[i] = c
		says := c.Text
		if c.Kind == Failed {
			says = "evaluation failed"
		} else if (c.Kind >= Pending && c.Kind < Chips) || c.turns() || (col.From != nil && says == rec.Name) {
			says = ""
		}
		if col.ID != NameID && says != "" {
			for _, s := range [...]string{", ", col.Title, " ", says} {
				label.WriteString(s)
			}
		}
	}
	if rec.MetadataOnly {
		if slices.ContainsFunc(r.Cells, func(c Cell) bool { return c.Kind == Loading }) {
			label.WriteString(", details on their way")
		} else if slices.ContainsFunc(r.Cells, func(c Cell) bool { return c.Kind == NotLoaded }) {
			label.WriteString(", details not loaded")
		}
	}
	r.Label = label.String()
	return r
}

// looksLike reports whether o shows the same as r.
func (r *Row) looksLike(o *Row) bool {
	if r.Key != o.Key || r.Health != o.Health || r.HealthReason != o.HealthReason || len(r.Cells) != len(o.Cells) || r.Label != o.Label {
		return false
	}
	for i := range r.Cells {
		a, b := &r.Cells[i], &o.Cells[i]
		if a.Kind != b.Kind || !a.at.Equal(b.at) || a.Terminating != b.Terminating || (!a.turns() && (a.Text != b.Text || a.Fraction != b.Fraction)) || len(a.Containers) != len(b.Containers) ||
			a.Tone != b.Tone || a.Link != b.Link || !slices.Equal(a.Parts, b.Parts) || !slices.Equal(a.Line, b.Line) {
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
