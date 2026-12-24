package ui

import (
	"strconv"
	"strings"
)

// View table columns. The realtime engine computes a view table's cells, so
// the model holds no values, only how to draw them: the value type, its
// constant fields and which cell holds each computed one (docs/PLUGIN_UI.md,
// section 4.6.1, "What a view table's column carries").

// cellPrefix makes the view column id of an expression (the realtime
// engine's CELCellID).
const cellPrefix = "cel:"

// mainParts are the parts that can be a column's value, by its type: what a
// renderer without the type draws as text, and whose null and state are the
// value's. An icon, an image and a sparkline have none.
var mainParts = map[string][]string{
	"text": {"text"}, "badge": {"badge"}, "time": {"time"}, "duration": {"duration", "since", "until"}, "number": {"number"}, "quantity": {"quantity"},
	"bool": {"bool"}, "progress": {"progress", "value", "timeRange.end"}, "meter": {"meter.value"}, "ref": {"ref"}, "link": {"link"},
	"chips": {"chips"}, "labels": {"labels"}, "secret": {"secret.key"},
}

// ordered are the types whose main part orders a column that has no sortBy
// and no sort cell of the loader's (derivedCells).
var ordered = map[string]bool{"text": true, "badge": true, "time": true, "duration": true, "number": true, "bool": true, "progress": true, "link": true}

// columnCell describes a column's value; ids collects the cells it reads.
func (ev *ev) columnCell(f *field, gvr string, ids *cellIDs) *ColumnCell {
	if f == nil {
		return nil
	}
	n := f.node
	if n == nil {
		// The shorthand: a bare string is {text: <it as CEL>}.
		if f.expr == nil {
			return nil
		}
		n = &pnode{f: map[string]*field{"text": f}}
	}
	c := &ColumnCell{T: valueType(n), Parts: map[string]string{}}
	add := func(part string, f *field) {
		if f != nil && f.expr != nil {
			c.Parts[part] = ids.add(ev.ident(f.expr.Source))
		}
	}
	for _, k := range sortedKeys(n.f) {
		switch k {
		case "meter", "timeRange", "secret":
			for _, sub := range sortedKeys(n.f[k].node.f) {
				add(k+"."+sub, n.f[k].node.f[sub])
			}
		case "markers":
			for i, m := range n.f[k].list {
				add("markers."+strconv.Itoa(i)+".at", m.get("at"))
			}
		case "sparkline", "item", "onClick":
		default:
			add(k, n.f[k])
		}
	}
	if e := ev.t.Exprs[n.ptr+"/tone"]; !n.has("tone") && e != nil {
		// The loader's derivedCells.
		c.Parts["tone"] = ids.add(ev.ident(e.Source))
	}
	for _, p := range mainParts[c.T] {
		if c.Main == "" && c.Parts[p] != "" {
			c.Main = p
		}
	}
	if ev.missing[c.T] {
		// The renderer lacks the type: it draws the main cell as text.
		c.T = "text"
	}
	c.Options = ev.columnOptions(n, c.T, gvr)
	return c
}

// columnOptions are the constant fields of a column's value, with the
// defaults of section 4.3 filled in, so two renderers draw alike.
func (ev *ev) columnOptions(n *pnode, t, gvr string) *ColumnOptions {
	o := &ColumnOptions{Empty: "—"}
	str := func(key string) string {
		if f := n.get(key); f != nil && f.expr == nil && f.text == nil {
			return ev.out(n.litString(key))
		}
		return ""
	}
	if n.has("empty") {
		o.Empty = str("empty")
	}
	o.Tone = str("tone")
	o.Copy = n.litBool("copy", false)
	intOption := func(key string, def int) *int {
		v := n.litInt(key, def)
		return &v
	}
	unit := func() string { return orText(str("unit"), "auto") }
	switch t {
	case "text":
		o.Mono = n.litBool("mono", false)
		o.MaxLines = intOption("maxLines", 1)
	case "badge":
		o.Variant = orText(str("variant"), "pill")
	case "time":
		if !cellField(n, "format") {
			o.Format = orText(str("format"), "relative")
		}
	case "duration":
		o.Precision = intOption("precision", 2)
	case "number":
		// Without a format an int is drawn as integer and any other number
		// as decimal; the default precision goes with the format.
		o.Format, o.Unit = str("format"), str("unit")
		if n.has("precision") {
			o.Precision = intOption("precision", 0)
		}
	case "quantity":
		if o.Base = str("base"); !cellField(n, "unit") {
			o.Unit = unit()
		}
	case "bool":
		o.Labels = []string{"Yes", "No"}
		if f := n.get("labels"); f != nil && len(f.scalars) == 2 {
			for i, l := range f.scalars {
				s, _ := l.lit.(string)
				o.Labels[i] = ev.out(s)
			}
		}
	case "progress":
		o.Label = str("label")
	case "meter":
		if o.Label = str("label"); !cellField(n, "unit") {
			o.Unit = unit()
		}
		o.Thresholds = thresholds(n)
		for _, m := range n.list("markers") {
			o.Markers = append(o.Markers, ColumnMarker{Label: ev.out(m.litString("label"))})
		}
	case "ref":
		o.ShowKind = n.litBool("showKind", false)
	case "link":
		o.Text = str("text")
	case "chips":
		o.Max = intOption("max", 20)
		o.Variant = orText(str("variant"), "chip")
	case "labels":
		o.Max = intOption("max", 20)
		link := n.litBool("filterLink", true)
		o.FilterLink = &link
		if link {
			o.GVR = gvr
		}
	case "icon":
		o.Icon, o.Label = str("icon"), str("label")
	case "image":
		o.Src, o.Alt, o.Size = ev.imageSrc(n), str("alt"), orText(str("size"), "m")
	case "secret":
		o.Decode = orText(str("decode"), "auto")
	case "sparkline":
		o.Usage, o.Unit = n.child("sparkline").litString("usage"), unit()
	}
	return o
}

func cellField(n *pnode, key string) bool {
	f := n.get(key)
	return f != nil && f.expr != nil
}

func (ev *ev) imageSrc(n *pnode) string {
	return ev.out("/plugins/" + ev.in.Host.Plugin + "/" + strings.TrimPrefix(n.litString("image"), "/"))
}

// thresholds are a meter's, or the default ones.
func thresholds(n *pnode) []Threshold {
	if !n.has("thresholds") {
		return []Threshold{{0.7, "warn"}, {0.9, "error"}}
	}
	tl := n.list("thresholds")
	out := make([]Threshold, 0, len(tl))
	for _, t := range tl {
		at, _ := t.litFloat("at")
		out = append(out, Threshold{At: at, Tone: t.litString("tone")})
	}
	return out
}

// sortCell is the id of the cell a column sorts by, or "".
func (ev *ev) sortCell(c *pnode, cell *ColumnCell, ids *cellIDs) string {
	if f := c.get("sortBy"); f != nil && f.expr != nil {
		return ids.add(ev.ident(f.expr.Source))
	}
	if v := c.child("value"); v != nil && ev.t.Exprs[v.ptr+"/sort"] != nil {
		return ids.add(ev.ident(ev.t.Exprs[v.ptr+"/sort"].Source))
	}
	// The type the template gives, not text in the place of one the renderer
	// lacks: the order is the engine's.
	if v := c.child("value"); cell != nil && (v == nil || ordered[valueType(v)]) {
		return cell.Parts[cell.Main]
	}
	return ""
}

// cellIDs is an ordered set of view column ids.
type cellIDs struct {
	list []string
	seen map[string]bool
}

func (s *cellIDs) add(expr string) string {
	id := cellPrefix + expr
	if !s.seen[id] {
		if s.seen == nil {
			s.seen = map[string]bool{}
		}
		s.seen[id] = true
		s.list = append(s.list, id)
	}
	return id
}
