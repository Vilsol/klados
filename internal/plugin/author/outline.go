// Package author is what klados has for somebody who writes a plugin: test cases
// beside the plugin (cases.go, functions.go), what a panel says as text
// (outline.go), a preview in the browser (preview.go), a plugin to begin with
// (scaffold.go) and the reference of the template vocabulary (reference.go). The
// commands of `klados plugin` are thin over it.
package author

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Outline is a model (schemas/ui-model.v1.json) in the order and the words that a
// user is told it in: a line for each thing with a role, below what holds it.
func Outline(model []byte) (string, error) { return outlineWith(model, nil) }

// outlineWith has the rows of view tables besides, which a model does not have.
func outlineWith(model []byte, rows func(view node, columns []node) []string) (string, error) {
	var m node
	if err := json.Unmarshal(model, &m); err != nil {
		return "", err
	}
	o := &outline{rows: rows}
	o.model(m)
	return o.b.String(), nil
}

type node = map[string]any

type outline struct {
	b     strings.Builder
	depth int
	rows  func(view node, columns []node) []string
}

// line writes a role, its name and what is said besides, without the empty parts.
func (o *outline) line(role, name string, more ...string) {
	o.b.WriteString(strings.Repeat("  ", o.depth))
	o.b.WriteString(role)
	if name != "" {
		fmt.Fprintf(&o.b, " %q", name)
	}
	if more = slices.DeleteFunc(more, func(s string) bool { return s == "" }); len(more) > 0 {
		o.b.WriteString(": " + strings.Join(more, ", "))
	}
	o.b.WriteByte('\n')
}

func (o *outline) in(fn func()) {
	o.depth++
	fn()
	o.depth--
}

func (o *outline) model(m node) {
	o.line(str(m, "slot"), str(m, "label"))
	o.in(func() {
		if ro := obj(m, "readOnly"); ro != nil {
			o.line("read-only", "", str(ro, "reason"))
		}
		if v := obj(m, "value"); v != nil {
			o.line("value", "", o.value(v))
			o.values(v)
		}
		if e := obj(m, "entry"); e != nil {
			to := obj(e, "to")
			badge := ""
			if v := obj(e, "badge"); v != nil {
				badge = o.value(v)
			}
			o.line("entry", str(e, "label"), "in "+str(e, "category"), badge, "opens "+str(to, "gvr")+str(to, "page"))
		}
		if a := obj(m, "onClick"); a != nil {
			o.action(a)
		}
		o.actions(m)
		if d := obj(m, "dialog"); d != nil {
			o.dialog(d)
		}
		o.blocks(m)
		for _, n := range list(m, "notices") {
			o.line("note", "", fmt.Sprint(n))
		}
	})
}

func (o *outline) blocks(n node) {
	for _, b := range nodes(n, "blocks") {
		o.block(b)
	}
}

func (o *outline) actions(n node) {
	if a := obj(n, "action"); a != nil {
		o.action(a)
	}
	for _, a := range nodes(n, "actions") {
		o.action(a)
	}
}

// state is what stands in the place of something that is not there.
func state(n node) string {
	switch s := str(n, "state"); s {
	case "", "ready", "ok", "empty", "stale":
		return ""
	case "pending":
		return "loading"
	default:
		return strings.TrimSuffix(s+": "+str(n, "error"), ": ")
	}
}

func (o *outline) block(b node) {
	t, title := str(b, "t"), str(b, "title")
	if s := state(b); s != "" {
		o.line(t, title, s)
		return
	}
	switch t {
	case "group", "grid":
		o.blocks(b)
	case "text":
		o.line("text", "", str(b, "text"))
	case "markdown":
		o.line("text", "", rich(obj(b, "doc")))
	case "callout":
		body := str(b, "body")
		if r := obj(b, "bodyRich"); r != nil {
			body = rich(r)
		}
		o.line("callout", title, str(b, "tone"), body)
		o.in(func() { o.actions(b) })
	case "emptyState":
		o.line("empty", title, str(b, "body"))
		o.in(func() { o.actions(b) })
	case "fields", "stats":
		for _, f := range nodes(b, "items") {
			v := obj(f, "value")
			o.line("field", str(f, "label"), o.value(v), str(f, "sub"), tone(f), str(f, "help"))
			o.in(func() {
				o.values(v)
				if a := obj(f, "onClick"); a != nil {
					o.action(a)
				}
			})
		}
	case "overview":
		o.line(t, title, "of "+ref(obj(b, "for")))
		o.in(func() {
			if owner := obj(b, "owner"); owner != nil {
				o.line("button", join(" ", str(owner, "kind"), str(owner, "name")), "open")
			}
			o.block(node{"t": "fields", "items": b["items"]})
		})
	case "code":
		o.line("code", title, str(b, "language"))
		o.in(func() { o.text(str(b, "text")) })
	case "diff":
		o.line("diff", "", join(" → ", str(b, "leftLabel"), str(b, "rightLabel")))
		o.in(func() {
			o.line("before", "")
			o.in(func() { o.text(str(b, "left")) })
			o.line("after", "")
			o.in(func() { o.text(str(b, "right")) })
		})
	case "section", "card":
		badge := ""
		if v := obj(b, "badge"); v != nil {
			badge = o.value(v)
		}
		o.line(t, title, str(b, "subtitle"), str(b, "description"), badge, flagged(b, "collapsed"))
		o.in(func() {
			if a := obj(b, "onClick"); a != nil {
				o.action(a)
			}
			o.actions(b)
			o.blocks(b)
		})
	case "tabs":
		for _, tab := range nodes(b, "tabs") {
			badge := ""
			if v := obj(tab, "badge"); v != nil {
				badge = o.value(v)
			}
			// One that is not open is not evaluated.
			shown := state(tab)
			if shown == "loading" {
				shown = ""
			}
			if tab["blocks"] != nil {
				shown = "open"
			}
			o.line("tab", str(tab, "label"), badge, shown)
			o.in(func() { o.blocks(tab) })
		}
	case "columns":
		for _, c := range nodes(b, "columns") {
			o.blocks(c)
		}
	case "repeat":
		for _, i := range nodes(b, "items") {
			o.blocks(i)
		}
		o.rest(b)
	case "table":
		o.table(b)
	case "list":
		for _, i := range nodes(b, "items") {
			o.line("item", str(i, "title"), str(i, "subtitle"), o.each(i, "accessories"))
			o.in(func() {
				if a := obj(i, "onClick"); a != nil {
					o.action(a)
				}
				o.actions(i)
			})
		}
		o.rest(b)
	case "tree":
		o.tree(nodes(b, "nodes"))
		o.rest(b)
	case "graph":
		g := obj(b, "graph")
		items := nodes(g, "nodes")
		for i, n := range items {
			badge := ""
			if v := obj(n, "badge"); v != nil {
				badge = o.value(v)
			}
			o.line("node", strings.Join(strings.Fields(str(n, "group")+" "+str(n, "label")+" "+badge), " "), "", str(n, "detail"), tone(n))
			o.in(func() {
				for _, e := range nodes(g, "edges") {
					if from, _ := e["from"].(float64); int(from) == i {
						to, _ := e["to"].(float64)
						o.line("line to", str(items[int(to)], "label"), str(e, "label"))
					}
				}
			})
		}
		o.rest(b)
	case "picture":
		p := obj(b, "picture")
		o.line(t, str(p, "alt"), str(p, "size"))
		o.in(func() {
			for _, r := range nodes(p, "regions") {
				o.line("region", str(r, "label"))
				o.in(func() { o.actions(r) })
			}
		})
	case "conditions":
		for _, c := range nodes(b, "rows") {
			o.line("condition", str(c, "type"), str(c, "status"), str(c, "reason"), str(c, "message"), str(c, "lastTransitionTime"))
		}
	case "timeline":
		for _, i := range nodes(b, "items") {
			o.line("entry", str(i, "title"), str(i, "time"), str(i, "body"), tone(i))
		}
		o.rest(b)
	case "steps":
		for _, s := range nodes(b, "steps") {
			o.line("step", str(s, "label"), str(s, "state"), str(s, "detail"))
		}
	case "chart":
		o.line("chart", title, str(b, "kind"), str(b, "unit"), str(b, "range"))
		o.in(func() {
			for _, s := range nodes(b, "series") {
				o.line("series", str(s, "label"), str(s, "usage"), count(len(list(s, "points")), "point"), state(s))
			}
		})
	case "form":
		o.line("form", str(b, "id"))
		o.in(func() {
			o.inputs(b)
			if a := obj(b, "submit"); a != nil {
				o.action(a)
			}
		})
	case "actions":
		o.actions(b)
	default:
		// The blocks that klados fills in: events, logs, terminal, related, …
		of := obj(b, "for")
		if of == nil {
			of = obj(b, "pod")
		}
		about := ref(of)
		if of == nil {
			about = str(b, "about")
		}
		o.line(t, title, "of "+about, str(b, "container"))
	}
}

func (o *outline) table(b node) {
	columns := nodes(b, "columns")
	labels := make([]string, len(columns))
	for i, c := range columns {
		labels[i] = str(c, "label")
	}
	o.line("table", str(b, "title"), strings.Join(labels, " | "), str(b, "footer"))
	o.in(func() {
		if v := obj(b, "view"); v != nil {
			o.line("rows", "", "of "+str(obj(v, "query"), "gvr"))
			if o.rows != nil {
				for _, r := range o.rows(v, columns) {
					o.line("row", "", r)
				}
			}
		}
		if w := obj(b, "window"); number(w, "count") < number(w, "found") {
			from := number(w, "offset")
			o.line("page", "", fmt.Sprintf("rows %d to %d of %d", from+1, from+number(w, "count"), number(w, "found")))
		}
		for _, r := range nodes(b, "rows") {
			cells := nodes(r, "cells")
			texts := make([]string, len(cells))
			for i, c := range cells {
				texts[i] = o.value(c)
			}
			o.line("row", "", strings.Join(texts, " | "))
			o.in(func() {
				for _, c := range cells {
					o.values(c)
				}
				if a := obj(r, "onClick"); a != nil {
					o.action(a)
				}
				o.actions(r)
				for _, b := range nodes(r, "expanded") {
					o.block(b)
				}
			})
		}
		for _, key := range []string{"rowActions", "bulkActions"} {
			for _, a := range nodes(b, key) {
				o.action(a)
			}
		}
		if a := obj(b, "onRowClick"); a != nil {
			o.action(a)
		}
	})
	o.rest(b)
}

// rest is what a list says of what it does not show, or of having nothing.
func (o *outline) rest(b node) {
	if n := number(b, "more"); n > 0 {
		o.line("more", "", fmt.Sprint(n))
	}
	if len(list(b, "rows"))+len(list(b, "items"))+len(list(b, "nodes"))+len(list(obj(b, "graph"), "nodes")) > 0 {
		return
	}
	switch e := b["empty"].(type) {
	case string:
		role := "empty"
		if b["view"] != nil {
			role = "when empty"
		}
		o.line(role, "", e)
	case node:
		o.block(e)
	}
}

func (o *outline) tree(items []node) {
	for _, n := range items {
		value := ""
		if v := obj(n, "value"); v != nil {
			value = o.value(v)
		}
		o.line("node", str(n, "label"), value, o.each(n, "accessories"), str(n, "detail"), tone(n))
		o.in(func() { o.tree(nodes(n, "children")) })
	}
}

func (o *outline) dialog(d node) {
	o.line("dialog", str(d, "title"), state(d))
	o.in(func() {
		o.inputs(d)
		o.blocks(d)
		for _, s := range nodes(d, "steps") {
			o.line("step", str(s, "title"))
			o.in(func() {
				o.inputs(s)
				o.blocks(s)
			})
		}
		if a := obj(d, "submit"); a != nil {
			o.action(a)
		}
	})
}

func (o *outline) inputs(n node) {
	for _, i := range nodes(n, "inputs") {
		value := ""
		if v, ok := i["value"]; ok && v != nil && i["sensitive"] != true {
			value = compact(v)
		}
		why := ""
		if i["disabled"] == true {
			why = strings.TrimSpace("disabled " + str(i, "disabledReason"))
		}
		o.line("input", str(i, "label"), str(i, "type"), value, flagged(i, "required"), why, str(i, "error"), str(i, "help"))
	}
	for _, e := range list(n, "errors") {
		o.line("error", "", fmt.Sprint(e))
	}
}

func (o *outline) action(a node) {
	why, confirm := "", ""
	if a["disabled"] == true {
		why = strings.TrimSpace("disabled " + str(a, "disabledReason"))
	}
	if c := obj(a, "confirm"); c != nil {
		confirm = "asks " + str(c, "title")
	}
	then := ""
	for next := obj(a, "then"); next != nil; next = obj(next, "then") {
		then = join(", ", then, "then "+str(next, "kind")+" "+str(next, "label"))
	}
	o.line("button", str(a, "label"), str(a, "kind"), then, why, confirm, state(a))
}

// health is the dot before a reference.
func health(ref node) string {
	h := obj(ref, "health")
	if h == nil {
		return ""
	}
	return "{" + join(": ", str(h, "level"), str(h, "reason")) + "}"
}

// values are the parts of a value that a user can act on.
func (o *outline) values(v node) {
	if a := obj(v, "onClick"); a != nil {
		o.action(a)
	}
}

func (o *outline) each(n node, key string) string {
	var out []string
	for _, v := range nodes(n, key) {
		out = append(out, o.value(v))
	}
	return strings.Join(out, ", ")
}

func (o *outline) value(v node) string {
	if v == nil {
		return ""
	}
	if s := state(v); s != "" {
		return "(" + s + ")"
	}
	text := str(v, "text")
	switch t := str(v, "t"); t {
	case "time":
		text = str(v, "at")
	case "duration":
		if text == "" {
			text = str(v, "since")
		}
	case "progress", "meter":
		if f, ok := v["fraction"].(float64); ok {
			text = fmt.Sprintf("%.0f%%", 100*f)
		}
		if r := obj(v, "timeRange"); r != nil {
			text = str(r, "start") + " to " + str(r, "end")
		}
		text = join(" ", text, str(v, "label"))
	case "ref":
		if r := obj(v, "ref"); text == "" {
			text = ref(r)
		} else if kind := str(r, "kind"); v["showKind"] == true && !strings.HasPrefix(text, kind+"/") {
			text = join(" ", kind, text)
		}
		text = join(" ", health(obj(v, "ref")), text)
	case "link":
		if v["safe"] != false {
			text = join(" ", text, "<"+str(v, "url")+">")
		}
	case "chips":
		text = ""
		for _, c := range nodes(v, "items") {
			text = join(" ", text, "["+join(" ", health(obj(c, "ref")), str(c, "text"))+"]")
		}
	case "labels":
		text = ""
		for _, c := range nodes(v, "items") {
			text = join(" ", text, str(c, "key")+"="+str(c, "value"))
		}
	case "icon":
		text = str(v, "label")
	case "image":
		text = "image " + str(v, "alt")
	case "secret":
		text = "•••"
	case "sparkline":
		text = join(" ", "sparkline of", str(v, "usage"))
	}
	if text == "" {
		return orElse(str(v, "empty"), "—")
	}
	if n := number(v, "more"); n > 0 {
		text += fmt.Sprintf(" and %d more", n)
	}
	if s := tone(v); s != "" {
		text += " (" + s + ")"
	}
	if str(v, "state") == "stale" {
		text += " (out of date)"
	}
	if tip := str(v, "tooltip"); tip != "" {
		text += " {" + tip + "}"
	}
	return text
}

// text writes the lines of a longer text.
func (o *outline) text(s string) {
	for line := range strings.Lines(s) {
		o.b.WriteString(strings.Repeat("  ", o.depth) + "| " + strings.TrimRight(line, "\n") + "\n")
	}
}

// rich is the text of a RichText, without its structure.
func rich(v any) string {
	switch v := v.(type) {
	case node:
		out := str(v, "text")
		for _, key := range []string{"blocks", "inlines", "header", "rows", "items"} {
			sep := " "
			if key == "inlines" {
				sep = ""
			}
			if s := richList(v[key], sep); s != "" {
				out = join(sep, out, s)
			}
		}
		return out
	case []any:
		return richList(v, " ")
	}
	return ""
}

func richList(v any, sep string) string {
	items, _ := v.([]any)
	parts := make([]string, 0, len(items))
	for _, i := range items {
		if s := rich(i); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, sep)
}

func ref(r node) string {
	kind := str(r, "kind")
	if kind == "" {
		kind = str(r, "gvr")
	}
	return join(" ", kind, join("/", str(r, "namespace"), str(r, "name")))
}

func tone(n node) string {
	if t := str(n, "tone"); t != "neutral" {
		return t
	}
	return ""
}

func flagged(n node, key string) string {
	if n[key] == true {
		return key
	}
	return ""
}

func join(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

func count(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

func compact(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	js, _ := json.Marshal(v)
	return string(js)
}

func str(n node, key string) string {
	s, _ := n[key].(string)
	return s
}

func number(n node, key string) int {
	f, _ := n[key].(float64)
	return int(f)
}

func obj(n node, key string) node {
	o, _ := n[key].(node)
	return o
}

func list(n node, key string) []any {
	l, _ := n[key].([]any)
	return l
}

func nodes(n node, key string) []node {
	var out []node
	for _, v := range list(n, key) {
		if m, ok := v.(node); ok {
			out = append(out, m)
		}
	}
	return out
}
