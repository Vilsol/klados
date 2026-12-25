package shell

import (
	"reflect"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/helm"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/events"
	"github.com/Vilsol/klados/internal/ui/list"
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
	// To is a page of klados' own to go to. Forward is a port-forward, whose State
	// has this Tone.
	To, Forward string
	Tone        list.Tone
	State       string
	// Holds are the kinds and pages in a row that is closed.
	Holds []SideRow
}

// Leaf says whether the row leads somewhere, and is not to be opened and closed.
func (r SideRow) Leaf() bool { return r.GVR != "" || r.To != "" || r.Page != (PluginPage{}) }

func (r SideRow) leads() bool { return r.Leaf() && (r.GVR == "" || r.Available) }

const (
	customKey    = "group:Custom Resources"
	favoritesKey = "group:Favourites"
)

// eventStream is the page of the events, which is in no group.
var eventStream = state.SidebarKind{GVR: events.GVR, Label: "Event Stream", Available: true}

// helmReleases are in no group either: klados makes them of Secrets, so
// discovery does not know them.
var helmReleases = state.SidebarKind{GVR: helm.VirtualGVR, Label: "Helm Releases", Available: true}

// Sidebar is what is open in the sidebar, what it is filtered for, and where its
// cursor is.
type Sidebar struct {
	Hidden bool
	Filter string
	// Cursor is the Key of a row.
	Cursor string
	// Open has what the user opened or closed; at first the workloads and the
	// favourites are open. Favorites are GVRs, in the order they are shown.
	Open      map[string]bool
	Favorites []string
	// Kept runs after a change of Open or Favorites, if not nil.
	Kept func()

	// plugins are the rows of plugins, each group with what is in it, below klados'
	// own.
	plugins []SideGroup
	// rows are for snap and filter, nil once something else changed.
	rows   []SideRow
	snap   *state.Snapshot
	filter string
	// forwards are those of the cluster on screen.
	forwards func() []backend.Forward
}

// SideGroup is one of plugins. No name makes it one of klados'.
type SideGroup struct {
	Name    string
	Entries []SideRow
}

// SetPlugins has these rows of plugins from now on.
func (b *Sidebar) SetPlugins(groups []SideGroup) {
	if !reflect.DeepEqual(groups, b.plugins) {
		b.plugins, b.rows = groups, nil
	}
}

// IsOpen says whether the group of that key shows what is in it.
func (b *Sidebar) IsOpen(key string) bool { return b.isOpen(key) || b.Filter != "" }

func (b *Sidebar) isOpen(key string) bool {
	if open, ok := b.Open[key]; ok {
		return open
	}
	return key == "group:Workloads" || key == favoritesKey
}

// Toggle opens or closes a row.
func (b *Sidebar) Toggle(key string) { b.set(key, !b.isOpen(key)) }

func (b *Sidebar) set(key string, open bool) {
	if b.isOpen(key) == open {
		return
	}
	if b.Open == nil {
		b.Open = map[string]bool{}
	}
	b.Open[key] = open
	b.changed()
}

func (b *Sidebar) changed() {
	if b.rows = nil; b.Kept != nil {
		b.Kept()
	}
}

// IsFavorite says whether a kind is among the favourites.
func (b *Sidebar) IsFavorite(gvr string) bool { return slices.Contains(b.Favorites, gvr) }

// ToggleFavorite puts a kind among the favourites, or takes it out.
func (b *Sidebar) ToggleFavorite(gvr string) {
	if i := slices.Index(b.Favorites, gvr); i >= 0 {
		b.Favorites = slices.Delete(slices.Clone(b.Favorites), i, i+1)
		if b.Cursor == "favorite:"+gvr {
			b.Cursor = "kind:" + gvr
		}
	} else {
		b.Favorites = append(slices.Clone(b.Favorites), gvr)
	}
	b.changed()
}

// Kind is the GVR of the row that the cursor is on, "" for none.
func (b *Sidebar) Kind(snap *state.Snapshot) string {
	if rows := b.Rows(snap); len(rows) > 0 {
		return rows[b.At(rows)].GVR
	}
	return ""
}

// Type filters for one more letter from the tree itself, "" for one less, and
// has the cursor on the first thing that is found.
func (b *Sidebar) Type(snap *state.Snapshot, letter string) {
	if r := []rune(b.Filter); letter != "" {
		b.Filter += letter
	} else if len(r) > 0 {
		b.Filter = string(r[:len(r)-1])
	}
	if r, ok := First(b.Rows(snap)); ok {
		b.Cursor = r.Key
	}
}

// Rows are what to show of snap: the same ones until something changes. A
// filter shows every kind that has its words in its name or API group, with what
// it lies in.
func (b *Sidebar) Rows(snap *state.Snapshot) []SideRow {
	if b.rows == nil || b.snap != snap || b.filter != b.Filter {
		b.rows, b.snap, b.filter = b.list(snap), snap, b.Filter
	}
	return b.rows
}

// forwardRows are the page of the port-forwards, and those that run.
func (b *Sidebar) forwardRows() []SideRow {
	const label = "Port Forwards"
	matches := func(text string) bool {
		for w := range strings.FieldsSeq(strings.ToLower(b.Filter)) {
			if !strings.Contains(strings.ToLower(text), w) {
				return false
			}
		}
		return true
	}
	if !matches(label) {
		return nil
	}
	out := []SideRow{{Key: "page:" + Forwards, Label: label, To: Forwards, Open: true, Available: true}}
	if b.forwards == nil {
		return out
	}
	for _, f := range b.forwards() {
		if f.Own && f.Enabled {
			state, tone := ForwardState(f)
			out = append(out, SideRow{Key: "forward:" + f.ID, Label: ForwardPort(f) + "  →  " + ForwardName(f), Depth: 1, To: Forwards, Open: true, Forward: f.ID, Tone: tone, State: state, Available: true})
		}
	}
	return out
}

func (b *Sidebar) list(snap *state.Snapshot) []SideRow {
	out := []SideRow{}
	words := strings.Fields(strings.ToLower(b.Filter))
	matches := func(k state.SidebarKind) bool {
		return !slices.ContainsFunc(words, func(w string) bool {
			return !strings.Contains(strings.ToLower(k.Label), w) && !strings.Contains(k.GVR, w)
		})
	}
	kinds := func(of []state.SidebarKind, depth int) (rows []SideRow) {
		for _, k := range of {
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
		rows := in()
		if r.Open = b.isOpen(r.Key); r.Open {
			return append([]SideRow{r}, rows...)
		}
		for _, row := range rows {
			if row.Leaf() {
				r.Holds = append(r.Holds, row)
			}
			r.Holds = append(r.Holds, row.Holds...)
		}
		return []SideRow{r}
	}
	if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains("overview", w) }) {
		out = append(out, SideRow{Key: "page:overview", Label: "Overview", Page: ClusterOverview, Available: true})
	}
	if favorites := kinds(b.favorites(snap), 1); len(favorites) > 0 && len(words) == 0 {
		for i := range favorites {
			favorites[i].Key = "favorite:" + favorites[i].GVR
		}
		out = append(out, add(SideRow{Key: favoritesKey, Label: "Favourites", Title: true}, func() []SideRow { return favorites })...)
	}
	for _, g := range snap.Groups {
		out = append(out, add(SideRow{Key: "group:" + g.Name, Label: g.Name, Title: true}, func() []SideRow { return kinds(g.Kinds, 1) })...)
	}
	stream := append(kinds([]state.SidebarKind{helmReleases, eventStream}, 0), b.forwardRows()...)
	for _, g := range b.plugins {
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

// favorites are those that the cluster has, or may have.
func (b *Sidebar) favorites(snap *state.Snapshot) []state.SidebarKind {
	if len(b.Favorites) == 0 {
		return nil
	}
	known := map[string]state.SidebarKind{eventStream.GVR: eventStream, helmReleases.GVR: helmReleases}
	for _, g := range snap.Groups {
		for _, k := range g.Kinds {
			known[k.GVR] = k
		}
	}
	var in func([]state.Node)
	in = func(nodes []state.Node) {
		for _, n := range nodes {
			in(n.Children)
			for _, k := range n.Kinds {
				known[k.GVR] = k
			}
		}
	}
	in(snap.Custom)
	var out []state.SidebarKind
	for _, gvr := range b.Favorites {
		if k, ok := known[gvr]; ok {
			out = append(out, k)
		}
	}
	return out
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
	if gvr == eventStream.GVR || gvr == helmReleases.GVR {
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

// First is the first row that leads somewhere: what Enter in the filter opens.
func First(rows []SideRow) (SideRow, bool) {
	i := slices.IndexFunc(rows, SideRow.leads)
	if i < 0 {
		return SideRow{}, false
	}
	return rows[i], true
}
