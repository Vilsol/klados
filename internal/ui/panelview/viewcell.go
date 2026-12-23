package panelview

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
)

// Said is a cell of a view table, and what can be done with it.
type Said struct {
	list.Cell
	// Ref and URL are where it leads, nil and "" for nowhere.
	Ref *model.Ref
	URL string
	// Copy is what is to be copied of it, "" for nothing.
	Copy string
}

// ViewCell makes the cells of a column of a view table: what the host would have
// sent had it computed the row (PLUGIN_UI.md 4.6.1, "What a view table's
// column carries"; column-cell.ts).
type ViewCell struct {
	T, Main string
	// Parts are the ids of the cells that hold each field that is computed.
	Parts   map[string]string
	Options struct {
		Empty, Tone, Variant, Format, Unit, Base, Label, Icon, Alt, Text string

		Labels         []string
		Precision, Max *int
		Copy, Mono     bool
		ShowKind       bool
		Thresholds     []model.ValueMeterThresholdsElem
	}
}

// chipsShown is how many of a list are drawn if the template says nothing.
const chipsShown = 20

// newViewCell reads the cell of a column, of a model or of a ui.Slot.
func newViewCell(spec any) *ViewCell {
	c := &ViewCell{}
	if data, err := json.Marshal(spec); err == nil {
		_ = json.Unmarshal(data, c) // a field that is something else is left out
	}
	if c.Options.Empty == "" {
		c.Options.Empty = "—"
	}
	return c
}

// raw is a cell as a template's expression made it, nil for null and for one
// that has no value.
func raw(c realtime.Cell) any {
	switch c.Kind() {
	case realtime.CellString:
		return c.Str()
	case realtime.CellInt:
		return c.Int()
	case realtime.CellDouble:
		return c.Double()
	case realtime.CellBool:
		return c.Bool()
	case realtime.CellTime:
		return c.Time()
	case realtime.CellJSON:
		var v any
		_ = json.Unmarshal(c.JSON(), &v)
		return v
	}
	return nil
}

// Cell is a list.Reader.
func (c *ViewCell) Cell(rec *realtime.Record) list.Cell { return c.Read(rec).Cell }

// Read is the cell of an object.
func (c *ViewCell) Read(rec *realtime.Record) Said {
	read := func(name string) any {
		cell, _ := rec.Cell(c.Parts[name])
		return raw(cell)
	}
	say := func(cell list.Cell) Said { return Said{Cell: cell} }
	muted := func(text string) Said { return say(list.Cell{Kind: list.Unavailable, Text: Clean(text)}) }
	wrong := say(list.Cell{Kind: list.Failed, Text: "!", Tone: list.Bad})

	if c.Parts["when"] != "" && read("when") == false {
		return Said{}
	}
	bare := c.T == "icon" || c.T == "image" || c.T == "sparkline"
	main, ok := rec.Cell(c.Parts[c.Main])
	switch {
	case bare:
	case !ok, main.Kind() == realtime.CellUnavailable:
		return muted("—")
	case main.Kind() == realtime.CellPending:
		return say(list.Cell{Kind: list.Pending, Text: "…"})
	case main.Kind() == realtime.CellError:
		return wrong
	}
	v := raw(main)
	if !bare && ui.CellEmpty(v) {
		return muted(c.Options.Empty)
	}

	out := list.Cell{Tone: list.ToneNamed(c.Options.Tone), Mono: c.Options.Mono}
	if tone, _ := read("tone").(string); list.ToneNamed(tone) != list.NoTone {
		out.Tone = list.ToneNamed(tone)
	}
	said := func(text string) Said {
		s := Said{}
		if c.Options.Copy {
			s.Copy = text
		}
		out.Text = Clean(text)
		s.Cell = out
		return s
	}
	word := func(name, constant string) string { // a field that is a cell or a constant
		if c.Parts[name] != "" {
			return cellText(read(name))
		}
		return constant
	}

	switch c.T {
	case "badge":
		if out.Kind, out.Dot = list.Badge, c.Options.Variant == string(model.ValueBadgeVariantDot); out.Tone == list.NoTone {
			out.Tone = list.Neutral
		}
		return said(cellText(v))
	case "bool":
		labels := c.Options.Labels
		if len(labels) != 2 {
			labels = []string{"Yes", "No"}
		}
		if v == true {
			return said(labels[0])
		}
		return said(labels[1])
	case "time":
		at, err := ui.CellTime(v)
		if err != nil {
			return wrong
		}
		s := Said{}
		if c.Options.Copy {
			s.Copy = at.Format(time.RFC3339)
		}
		switch format := word("format", c.Options.Format); format {
		case string(model.ValueTimeFormatAbsolute):
			out.Text = Absolute(at)
		case string(model.ValueTimeFormatDate):
			out.Text = Date(at)
		default:
			out.Kind = list.Age
			out = list.Turning(out, at, func(c *list.Cell, now time.Time) (until time.Time) {
				c.Text, until = Relative(at, now, true)
				return until
			})
		}
		s.Cell = out
		return s
	case "duration":
		precision := min(max(Or(c.Options.Precision, 2), 1), 4)
		if c.Main == "duration" {
			d, err := ui.CellDuration(v)
			if err != nil {
				return wrong
			}
			return said(Duration(d.Seconds(), precision))
		}
		at, err := ui.CellTime(v)
		if err != nil {
			return wrong
		}
		since := c.Main == "since"
		return say(list.Turning(out, at, func(c *list.Cell, now time.Time) (until time.Time) {
			c.Text, until = Live(at, now, since, precision)
			return until
		}))
	case "number":
		text := ""
		switch v.(type) {
		case int64, float64:
			text = ui.CellNumber(v, word("format", c.Options.Format), Or(c.Options.Precision, -1))
		default:
			return wrong
		}
		if unit := word("unit", c.Options.Unit); unit != "" {
			text += " " + unit
		}
		return said(text)
	case "quantity":
		text, _, err := ui.CellQuantity(v, word("unit", c.Options.Unit), word("base", c.Options.Base))
		if err != nil {
			return wrong
		}
		return said(text)
	case "progress":
		return c.progress(v, out, read, word("label", c.Options.Label), wrong)
	case "meter":
		return c.meter(v, out, read, word("label", c.Options.Label), word("unit", c.Options.Unit), wrong)
	case "ref":
		ref := refOf(v)
		if ref == nil {
			return wrong
		}
		text := Or(ref.Text, ref.Name)
		if kind := Or(ref.Kind, ""); c.Options.ShowKind && kind != "" && !strings.HasPrefix(text, kind+"/") {
			text = kind + " " + text
		}
		s := said(text)
		if Or(ref.Gvr, "") != "" && Or(ref.Served, true) {
			s.Ref, s.Link = ref, true
		}
		return s
	case "link":
		url, _ := v.(string)
		s := said(url)
		if text := word("text", c.Options.Text); text != "" {
			s.Text = Clean(text)
		}
		if WebURL(url) {
			s.URL, s.Link = url, true
		}
		return s
	case "chips", "labels":
		var texts []string
		switch v := v.(type) {
		case map[string]any:
			if c.T == "chips" {
				texts = append(texts, chipOf(v))
				break
			}
			for _, key := range sorted(v) {
				texts = append(texts, key+"="+cellText(v[key]))
			}
		case []any:
			for _, item := range v {
				texts = append(texts, chipOf(item))
			}
		default:
			texts = append(texts, cellText(v))
		}
		s := said(strings.Join(texts, ", "))
		if most := max(Or(c.Options.Max, chipsShown), 1); len(texts) > most {
			texts = append(texts[:most:most], "+"+strconv.Itoa(len(texts)-most))
		}
		for i := range texts {
			texts[i] = Clean(texts[i])
		}
		s.Kind, s.Parts = list.Chips, texts
		return s
	case "secret":
		out.Text = "••••••"
		return say(out)
	case "icon":
		return said(or(word("label", c.Options.Label), c.Options.Icon))
	case "image":
		return said(or(word("alt", c.Options.Alt), c.Options.Empty))
	case "sparkline":
		return muted("—")
	}
	return said(cellText(v))
}

func (c *ViewCell) progress(v any, out list.Cell, read func(string) any, label string, wrong Said) Said {
	out.Kind = list.Progress
	percent := func(f float64) string { return or(Clean(label), strconv.Itoa(Percent(f))+"%") }
	if c.Main == "timeRange.end" {
		start, err := ui.CellTime(read("timeRange.start"))
		end, err2 := ui.CellTime(v)
		if err != nil || err2 != nil {
			return wrong
		}
		return Said{Cell: list.Turning(out, end, func(c *list.Cell, now time.Time) time.Time {
			f, until := Elapsed(start, end, now)
			c.Text, c.Fraction = percent(f), float32(f)
			return until
		})}
	}
	_, value, err := ui.CellQuantity(v, "", "")
	most := 1.0
	if err == nil && c.Main == "value" {
		_, most, err = ui.CellQuantity(read("max"), "", "")
	}
	if err != nil {
		return wrong
	}
	f := part(value, 0, most)
	if out.Text, out.Fraction = percent(f), float32(f); read("indeterminate") == true {
		out.Text = or(Clean(label), "In progress")
	}
	return Said{Cell: out}
}

func (c *ViewCell) meter(v any, out list.Cell, read func(string) any, label, unit string, wrong Said) Said {
	if ui.CellEmpty(read("meter.max")) {
		return Said{Cell: list.Cell{Kind: list.Unavailable, Text: Clean(c.Options.Empty)}}
	}
	have, value, err := ui.CellQuantity(v, unit, "")
	all, most, err2 := ui.CellQuantity(read("meter.max"), unit, "")
	if err != nil || err2 != nil {
		return wrong
	}
	_, least, _ := ui.CellQuantity(read("meter.min"), "", "")
	f := part(value, least, most)
	if tone := Reached(c.Options.Thresholds, f); tone != "" {
		out.Tone = list.ToneNamed(tone)
	}
	out.Kind, out.Fraction, out.Text = list.Progress, float32(f), or(Clean(label), have+" / "+all)
	return Said{Cell: out}
}

// Reached is the tone of the last threshold that a meter passed, "" for none.
// nil are the ones that a meter has of itself.
func Reached(thresholds []model.ValueMeterThresholdsElem, f float64) (tone string) {
	if thresholds == nil {
		thresholds = []model.ValueMeterThresholdsElem{{At: 0.7, Tone: "warn"}, {At: 0.9, Tone: "error"}}
	}
	at := math.Inf(-1)
	for _, t := range thresholds {
		if f >= t.At && t.At >= at {
			at, tone = t.At, string(t.Tone)
		}
	}
	return tone
}

func part(v, least, most float64) float64 {
	if !(most > least) {
		return 0
	}
	return min(max((v-least)/(most-least), 0), 1)
}

func or(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

// cellText is any value as a text (4.3.1).
func cellText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case int64, float64:
		return ui.CellNumber(v, "", -1)
	case time.Time:
		return v.Format(time.RFC3339)
	case []any:
		texts := make([]string, len(v))
		for i := range v {
			texts[i] = cellText(v[i])
		}
		return strings.Join(texts, ", ")
	}
	data, _ := json.Marshal(v)
	return string(data)
}

func chipOf(v any) string {
	if ref := refOf(v); ref != nil {
		return Or(ref.Text, ref.Name)
	}
	return cellText(v)
}

func refOf(v any) *model.Ref {
	m, _ := v.(map[string]any)
	if name, _ := m["name"].(string); name == "" {
		return nil
	}
	ref := &model.Ref{}
	data, _ := json.Marshal(m)
	if json.Unmarshal(data, ref) != nil {
		return nil
	}
	return ref
}
