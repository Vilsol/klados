package ui

import (
	"context"
	"strings"
)

// Slot is where a template goes and what is known of it without evaluating it
// for an object.
type Slot struct {
	Slot string `json:"slot"`
	ID   string `json:"id"`
	GVR  string `json:"gvr,omitempty"`
	// Label is empty when it depends on the object or the cluster.
	Label string `json:"label,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Order int    `json:"order"`
	Group string `json:"group,omitempty"`
	// Depends: only an open panel says whether the contribution appears, or
	// under which label.
	Depends bool `json:"depends,omitempty"`
	// Keywords are further words that the palette finds a command by.
	Keywords []string `json:"keywords,omitempty"`
	// Picker: the user picks the object of GVR that a command is about.
	Picker bool `json:"picker,omitempty"`
	// To is where a sidebarEntry leads; its category is the Group.
	To *EntryTo `json:"to,omitempty"`
	// Badge: a sidebarEntry has a value that only an open panel knows.
	Badge bool `json:"badge,omitempty"`
	// Column is how a listColumn is drawn and sorted, as in a view table.
	Column *TableColumn `json:"column,omitempty"`
}

// defaultOrder is the order of a template that gives none (3.2).
const defaultOrder = 100

func (t *Template) slot() Slot {
	ev := newEv(context.Background(), t, &Bindings{})
	root := ev.p.root
	s := Slot{Slot: t.Slot, ID: t.ID, GVR: t.GVR, Icon: root.litString("icon"), Order: root.litInt("order", defaultOrder), Group: root.litString("group"), Depends: root.has("when")}
	label := root.get("label")
	if a := root.child("action"); a != nil {
		// A menu entry and a button are the action itself.
		label = a.get("label")
		s.Icon = orText(a.litString("icon"), s.Icon)
		s.Depends = s.Depends || a.has("when")
	}
	if e := root.child("entry"); e != nil {
		label = e.get("label")
		s.Icon = orText(e.litString("icon"), s.Icon)
		s.Group, _ = constant(e.get("category"))
		s.Badge = e.has("badge")
		s.To = &EntryTo{GVR: e.child("to").litString("gvr"), Page: e.child("to").litString("page")}
	}
	switch text, ok := constant(label); {
	case ok:
		s.Label = text
	case label != nil:
		s.Depends = true
	default:
		s.Label = capitalize(t.ID)
	}
	s.Picker = root.litString("target") == "picker"
	if t.Doc != nil {
		s.Keywords = t.Doc.Keywords
	}
	if t.Slot == "listColumn" {
		s.Column = ev.listColumn(s.Label)
	}
	return s
}

// constant is a text field without expressions, but for words.
func constant(f *field) (string, bool) {
	if f == nil {
		return "", false
	}
	if f.text != nil {
		out := ""
		for _, p := range f.text.Parts {
			if p.Expr != nil {
				word := strings.Trim(p.Expr.Source, "'")
				if p.Expr.Source != "'"+word+"'" || strings.ContainsAny(word, `'\\`) {
					return "", false
				}
				out += word // what an include gave
			}
			out += p.Literal
		}
		return out, true
	}
	s, ok := f.lit.(string)
	return s, ok
}

// listColumn describes a listColumn's cells, whose ids are those that the
// registry gives the engine.
func (ev *ev) listColumn(label string) *TableColumn {
	root := ev.p.root
	c := &TableColumn{ID: ev.t.ID, Label: label, Width: orText(root.litString("width"), "auto"), Hidden: root.litBool("hidden", false), Align: root.litString("align")}
	if c.Align == "" {
		c.Align = "start"
		if endAligned[valueTypeOf(root.get("value"))] {
			c.Align = "end"
		}
	}
	var ids cellIDs
	c.Cell = ev.columnCell(root.get("value"), ev.t.GVR, &ids)
	c.Sort = ev.sortCell(root, c.Cell, &ids)
	sortable := c.Sort != ""
	c.Sortable = &sortable
	if v := root.get("value"); v.node != nil {
		c.OnClick = ev.cellClick(v.node.child("onClick"))
	}
	return c
}

// cellClick tells that a cell can be clicked. What the click does is that of the
// row's object: a panel of the template opened for it has the action.
func (ev *ev) cellClick(n *pnode) *Action {
	if n == nil {
		return nil
	}
	label, ok := constant(n.get("label"))
	id := n.litString("id")
	if id == "" {
		raw, _ := n.get("label").raw.(string)
		id = slug(raw)
	}
	if !ok {
		label = ev.t.ID
	}
	return &Action{T: "action", K: "value:" + id, ID: id, Label: label, Kind: actionKindOf(n)}
}
