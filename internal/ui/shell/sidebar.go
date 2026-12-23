package shell

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/state"
)

// SideRow is a row of the sidebar: a kind to list if it has a GVR, or
// something to open and close.
type SideRow struct {
	// Key is unique in the sidebar and stays with the row.
	Key   string
	Label string
	Depth int
	// Title: one of the groups, not a part of an API group's name.
	Title     bool
	Open      bool
	GVR       string
	Available bool
	// Plugin is whose the row is, "" for klados' own, and Page what it leads to
	// if not to a kind.
	Plugin string
	Page   PluginPage
}

// Leaf says whether the row leads somewhere, and is not to be opened and closed.
func (r SideRow) Leaf() bool { return r.GVR != "" || r.Page != (PluginPage{}) }

const customKey = "group:Custom Resources"

// eventStream is the page of the events, which is in no group.
var eventStream = state.SidebarKind{GVR: events.GVR, Label: "Event Stream", Available: true}

// Sidebar is what is open in the sidebar, for this run, what it is filtered
// for, and where its cursor is.
type Sidebar struct {
	Hidden bool
	Filter string
	// Cursor is the Key of a row.
	Cursor string
	// Plugins are the rows of plugins, each group with what is in it, below
	// klados' own.
	Plugins []SideGroup

	// open has what the user opened or closed; at first the workloads are open.
	open map[string]bool
}

// SideGroup is one of plugins. No name makes it one of klados'.
type SideGroup struct {
	Name    string
	Entries []SideRow
}

// IsOpen says whether the group of that key shows what is in it.
func (b *Sidebar) IsOpen(key string) bool { return b.isOpen(key) || b.Filter != "" }

func (b *Sidebar) isOpen(key string) bool {
	if open, ok := b.open[key]; ok {
		return open
	}
	return key == "group:Workloads"
}

// Toggle opens or closes a row.
func (b *Sidebar) Toggle(key string) { b.set(key, !b.isOpen(key)) }

func (b *Sidebar) set(key string, open bool) {
	if b.open == nil {
		b.open = map[string]bool{}
	}
	b.open[key] = open
}

// Rows are what to show of snap. A filter shows every kind that has its words
// in its name or API group, with what it lies in.
func (b *Sidebar) Rows(snap *state.Snapshot) []SideRow {
	var out []SideRow
	words := strings.Fields(strings.ToLower(b.Filter))
	matches := func(k state.SidebarKind) bool {
		return !slices.ContainsFunc(words, func(w string) bool {
			return !strings.Contains(strings.ToLower(k.Label), w) && !strings.Contains(k.GVR, w)
		})
	}
	kinds := func(list []state.SidebarKind, depth int) (rows []SideRow) {
		for _, k := range list {
			if !matches(k) {
				continue
			}
			rows = append(rows, SideRow{Key: "kind:" + k.GVR, Label: k.Label, Depth: depth, GVR: k.GVR, Available: k.Available})
		}
		return rows
	}
	// add adds a row, and what is in it if it is open.
	add := func(r SideRow, in func() []SideRow) []SideRow {
		if len(words) > 0 {
			rows := in()
			if len(rows) == 0 {
				return nil
			}
			r.Open = true
			return append([]SideRow{r}, rows...)
		}
		if r.Open = b.isOpen(r.Key); r.Open {
			return append([]SideRow{r}, in()...)
		}
		return []SideRow{r}
	}
	for _, g := range snap.Groups {
		out = append(out, add(SideRow{Key: "group:" + g.Name, Label: g.Name, Title: true}, func() []SideRow { return kinds(g.Kinds, 1) })...)
	}
	stream := kinds([]state.SidebarKind{eventStream}, 0)
	for _, g := range b.Plugins {
		stream = append(stream, add(SideRow{Key: "plugins:" + g.Name, Label: g.Name, Title: true, Plugin: g.Entries[0].Plugin}, func() []SideRow {
			return slices.DeleteFunc(slices.Clone(g.Entries), func(r SideRow) bool { return !matches(state.SidebarKind{GVR: r.GVR, Label: r.Label}) })
		})...)
	}
	if len(snap.Custom) == 0 {
		return append(out, stream...)
	}
	var nodes func([]state.Node, int) []SideRow
	nodes = func(list []state.Node, depth int) (rows []SideRow) {
		for _, n := range list {
			rows = append(rows, add(SideRow{Key: "node:" + n.Suffix, Label: n.Label, Depth: depth}, func() []SideRow {
				return append(nodes(n.Children, depth+1), kinds(n.Kinds, depth+1)...)
			})...)
		}
		return rows
	}
	out = append(out, add(SideRow{Key: customKey, Label: "Custom Resources", Title: true}, func() []SideRow { return nodes(snap.Custom, 1) })...)
	return append(out, stream...)
}

// groupOf is the API group of a GVR, "" for the core one.
func groupOf(gvr string) string {
	parts := strings.Split(gvr, ".")
	if len(parts) < 3 || parts[0] == "core" {
		return ""
	}
	return strings.Join(parts[:len(parts)-2], ".")
}

// Reveal opens what a kind lies in, and puts the cursor on it.
func (b *Sidebar) Reveal(snap *state.Snapshot, gvr string) {
	if gvr == eventStream.GVR {
		b.Cursor = "kind:" + gvr
		return
	}
	has := func(kinds []state.SidebarKind) bool {
		return slices.ContainsFunc(kinds, func(k state.SidebarKind) bool { return k.GVR == gvr })
	}
	for _, g := range snap.Groups {
		if has(g.Kinds) {
			b.set("group:"+g.Name, true)
			b.Cursor = "kind:" + gvr
			return
		}
	}
	var in func([]state.Node) bool
	in = func(nodes []state.Node) bool {
		for _, n := range nodes {
			if has(n.Kinds) || in(n.Children) {
				b.set("node:"+n.Suffix, true)
				return true
			}
		}
		return false
	}
	if in(snap.Custom) {
		b.set(customKey, true)
		b.Cursor = "kind:" + gvr
	}
}

// At is the row the cursor is on; the first one if it is on none.
func (b *Sidebar) At(rows []SideRow) int {
	return max(slices.IndexFunc(rows, func(r SideRow) bool { return r.Key == b.Cursor }), 0)
}

// Move moves the cursor by a number of rows.
func (b *Sidebar) Move(rows []SideRow, by int) {
	if len(rows) > 0 {
		b.Cursor = rows[min(max(b.At(rows)+by, 0), len(rows)-1)].Key
	}
}

// Out closes the row under the cursor, or goes to the one it lies in; In opens
// it, or goes to the first one in it.
func (b *Sidebar) Out(rows []SideRow) {
	if len(rows) == 0 {
		return
	}
	i := b.At(rows)
	r := rows[i]
	if b.Cursor = r.Key; !r.Leaf() && r.Open && b.Filter == "" {
		b.set(r.Key, false)
		return
	}
	for i--; i >= 0; i-- {
		if rows[i].Depth < r.Depth {
			b.Cursor = rows[i].Key
			return
		}
	}
}

func (b *Sidebar) In(rows []SideRow) {
	if len(rows) == 0 {
		return
	}
	i := b.At(rows)
	r := rows[i]
	switch b.Cursor = r.Key; {
	case r.Leaf():
	case !r.Open:
		b.set(r.Key, true)
	default:
		b.Move(rows, 1)
	}
}

// First is the first kind that can be listed: what Enter in the filter opens.
func First(rows []SideRow) (gvr string, ok bool) {
	for _, r := range rows {
		if r.GVR != "" && r.Available {
			return r.GVR, true
		}
	}
	return "", false
}
