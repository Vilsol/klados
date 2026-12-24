package shell

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/state"
	"github.com/Vilsol/klados/internal/visible"
)

// Command is something the palette can do.
type Command struct {
	Title string
	// Detail tells it from others of that title.
	Detail string
	// Kind is what it is: "Kind", "Cluster", "Command".
	Kind string
	// Group is the heading it is under, by its Kind if "".
	Group string
	// Keys that do it too.
	Keys string
	// Tone of the connection of a cluster.
	Tone list.Tone
	// Keywords find it, too, and are not shown.
	Keywords string
	// Later is more to say of it that comes while it is shown, nil for nothing.
	Later func() string
	Do    func()
}

// groups are the headings of the palette: the web app's, in its order, with
// what only this client finds among them.
var groups = []string{"Navigate", customGroup, "Objects", "Places", "Filters", "Actions", PluginGroup, "Clusters"}

const (
	customGroup = "Custom Resources"
	// PluginGroup has the commands of plugins, and nothing else.
	PluginGroup = "Plugins"
)

func (c Command) group() string {
	if c.Group != "" {
		return c.Group
	}
	return map[string]string{"Kind": "Navigate", "Object": "Objects", "Place": "Places", "Filter": "Filters", "Command": "Actions", "Plugin": PluginGroup, "Cluster": "Clusters"}[c.Kind]
}

const (
	// shownCommands is how many matches the palette has, shownInGroup how many
	// of each group before anything is typed, and shownObjects how many objects.
	shownCommands = 50
	shownInGroup  = 20
	shownObjects  = 10
)

// Palette finds commands, clusters, kinds, objects, places and saved filters by
// what the user types.
type Palette struct {
	Cursor
	// ClustersOnly makes it the cluster switcher.
	ClustersOnly bool
	// Only: it has the commands it was opened with, and nothing else.
	Only bool
	// Says is what it is for, if not for any of that.
	Says string
	// Text is what there is to know before the choice, "" for nothing.
	Text string

	query    string
	commands []Command
	// found is for query over all, which is for snap.
	found []Command
	all   []entry
	snap  *state.Snapshot
	stale bool
	// keys are the objects of listed, once needed.
	keys   []realtime.ObjectKey
	listed *List
}

// OpenPalette is a palette with the window's own commands.
func (s *Shell) OpenPalette(commands []Command) *Palette { return &Palette{commands: commands} }

// OpenSwitcher is a palette of the clusters.
func (s *Shell) OpenSwitcher() *Palette { return &Palette{ClustersOnly: true} }

// OpenChoice opens a palette of these commands only.
func (s *Shell) OpenChoice(commands []Command) *Palette {
	return &Palette{Only: true, commands: commands}
}

func (p *Palette) Query() string { return p.query }

// SetQuery looks for something else, and goes to the best match.
func (p *Palette) SetQuery(q string) {
	p.query, p.At, p.stale = q, 0, true
}

// SetCommands replaces those that the palette was opened with.
func (p *Palette) SetCommands(commands []Command) { p.commands, p.snap = commands, nil }

// Found are the best matches, the best first; without a query, all there is:
// the kinds, then the clusters, then the commands.
// Grouped says whether what it finds is under headings.
func (p *Palette) Grouped() bool { return !p.Only && !p.ClustersOnly }

// Row is a line of the palette: a heading, or what was found at At.
type Row struct {
	Heading string
	At      int
}

// Rows are the lines for what was found.
func (p *Palette) Rows(found []Command) []Row {
	out := make([]Row, 0, len(found)+len(groups))
	for i, c := range found {
		if g := c.group(); p.Grouped() && (i == 0 || g != found[i-1].group()) {
			out = append(out, Row{Heading: g})
		}
		out = append(out, Row{At: i})
	}
	return out
}

// Found are the best matches, by group: that of the best match first, and those
// that match as well in the order of the web app. Without a query it is the
// beginning of each group.
func (s *Shell) Found(p *Palette) []Command {
	snap := s.Snapshot()
	if p.snap == snap && !p.stale {
		return p.found
	}
	if p.snap != snap {
		p.all = entries(s.offers(p, snap))
	}
	p.snap, p.stale = snap, false
	best := search(p.all, p.query)
	if p.Grouped() && p.query != "" {
		best = append(best, s.objects(p)...)
	}
	p.found = grouped(best, p.Grouped(), p.query == "")
	return p.found
}

// offers is all there is to find, but for the objects.
func (s *Shell) offers(p *Palette, snap *state.Snapshot) []Command {
	if p.Only {
		return p.commands
	}
	var all []Command
	if !p.ClustersOnly {
		if snap.Active != "" {
			all = append(all, s.kindCommands(snap)...)
			all = append(all, s.filterCommands(snap)...)
		}
		all = append(append(all, s.placeCommands(snap)...), p.commands...)
	}
	for _, kc := range Clusters(snap.Contexts, "", "", nil) {
		c := ConnectionOf(kc)
		detail := c.Label
		if kc.ID == snap.Active {
			detail = "on screen, " + detail
		}
		if kc.Renamed() {
			detail += "  ·  " + visible.Name(kc.Name)
		}
		all = append(all, Command{Title: kc.DisplayName, Detail: detail, Kind: "Cluster", Tone: c.Tone, Do: func() { s.OpenCluster(kc.ID) }})
	}
	return all
}

func (s *Shell) kindCommands(snap *state.Snapshot) []Command {
	var out []Command
	add := func(k state.SidebarKind, group string) {
		if k.Available {
			out = append(out, Command{Title: k.Label, Detail: groupOf(k.GVR), Kind: "Kind", Group: group, Do: func() { s.OpenKind(k.GVR) }})
		}
	}
	out = append(out, Command{Title: "Overview", Kind: "Kind", Do: func() { s.OpenPlugin(ClusterOverview) }})
	for _, g := range snap.Groups {
		for _, k := range g.Kinds {
			add(k, "")
		}
	}
	add(eventStream, "")
	add(helmReleases, "")
	listed := map[string]bool{eventStream.GVR: true, "events.k8s.io.v1.events": true}
	for _, g := range snap.Groups {
		for _, k := range g.Kinds {
			listed[k.GVR] = true
		}
	}
	var in func([]state.Node)
	in = func(nodes []state.Node) {
		for _, n := range nodes {
			in(n.Children)
			for _, k := range n.Kinds {
				listed[k.GVR] = true
				add(k, customGroup)
			}
		}
	}
	in(snap.Custom)
	// Those that the sidebar leaves out, such as endpoints.
	for _, k := range snap.Kinds {
		if !listed[k.GVR] && !k.Unlisted {
			add(state.SidebarKind{GVR: k.GVR, Label: k.Kind, Available: true}, "")
		}
	}
	return out
}

// filterCommands are the saved filters of the kinds that are not listed now:
// the window has those of the list among its commands.
func (s *Shell) filterCommands(snap *state.Snapshot) (out []Command) {
	for _, gvr := range s.b.FilteredKinds(snap.Active) {
		if gvr == s.Place().GVR {
			continue
		}
		for _, f := range s.filtersOf(gvr) {
			out = append(out, Command{Title: f.Name, Detail: s.Label(gvr) + "  ·  " + f.Query, Kind: "Filter", Do: func() { s.OpenFiltered(gvr, f.Query+" ") }})
		}
	}
	return out
}

// placeCommands are the places the user was in, the last one first.
func (s *Shell) placeCommands(snap *state.Snapshot) (out []Command) {
	seen := map[Place]bool{s.Place(): true}
	for _, p := range slices.Backward(s.places) {
		kc, ok := snap.Context(p.Context)
		full := p
		p.Full = false
		if !ok || p.Page != "" || seen[p] || seen[full] {
			continue
		}
		seen[p] = true
		c := Command{Title: s.Label(p.GVR), Detail: kc.DisplayName, Kind: "Place", Do: func() { s.Go(p) }}
		if p.Plugin == ClusterOverview {
			c.Title = "Overview"
		} else if of := p.Plugin; of != (PluginPage{}) {
			c.Title, c.Detail = "Page "+of.ID, "Plugin "+of.Plugin+"  ·  "+kc.DisplayName
		} else if o := p.Object; o != (ObjectID{}) {
			c.Title, c.Detail = o.Name, strings.Join(slices.DeleteFunc([]string{s.KindOf(o.GVR), o.Namespace, kc.DisplayName}, func(s string) bool { return s == "" }), "  ·  ")
		}
		out = append(out, c)
	}
	return out
}

// objects are those of the list on screen that match best.
func (s *Shell) objects(p *Palette) (out []scored) {
	l := s.List()
	if l == nil || l.Events != nil || l.Table == nil {
		return nil
	}
	if p.listed != l {
		p.keys, _, _ = l.src.Keys(0, 0)
		p.listed = l
	}
	words, kind := strings.Fields(strings.ToLower(p.query)), s.KindOf(l.GVR)
	for _, k := range p.keys {
		score, loose := entry{title: k.Name, detail: k.Namespace}.score(words)
		if score <= 0 || loose || len(out) == shownObjects && score <= out[len(out)-1].score {
			continue
		}
		c := Command{Title: k.Name, Detail: strings.TrimSpace(kind + " " + k.Namespace), Kind: "Object", Do: func() { s.OpenObject(ObjectID{GVR: l.GVR, Namespace: k.Namespace, Name: k.Name}) }}
		at, _ := slices.BinarySearchFunc(out, score, func(o scored, score int) int {
			if o.score >= score {
				return -1
			}
			return 1
		})
		out = slices.Insert(out, at, scored{Command: c, score: score})
		out = out[:min(len(out), shownObjects)]
	}
	return out
}

// entry is a command as a search reads it.
type entry struct {
	Command
	title, detail string
}

func entries(all []Command) []entry {
	out := make([]entry, len(all))
	for i, c := range all {
		out[i] = entry{c, strings.ToLower(c.Title), strings.ToLower(c.Detail + " " + c.Keywords)}
	}
	return out
}

// score is how well it matches all words, -1 for not; loose if one of them is
// only its letters here and there.
func (e entry) score(words []string) (total int, loose bool) {
	for _, w := range words {
		n := match(e.title, w)
		if n < 2 && strings.Contains(e.detail, w) {
			n = 2
		}
		if n == 0 {
			return -1, false
		}
		total += n
		loose = loose || n == 1
	}
	return total, loose
}

type scored struct {
	Command
	score int
	loose bool
}

// search has the commands that match, best first.
func search(all []entry, query string) []scored {
	words := strings.Fields(strings.ToLower(query))
	var out []scored
	allLoose := true
	for _, e := range all {
		if total, loose := e.score(words); total >= 0 {
			out = append(out, scored{e.Command, total, loose})
			allLoose = allLoose && loose
		}
	}
	if !allLoose {
		// Letters here and there are a match only if there is no real one.
		out = slices.DeleteFunc(out, func(c scored) bool { return c.loose })
	}
	slices.SortStableFunc(out, func(a, b scored) int { return b.score - a.score })
	return out
}

// grouped is what to show of the matches: some of each group, or the best.
func grouped(all []scored, headings, some bool) []Command {
	slices.SortStableFunc(all, func(a, b scored) int { return b.score - a.score })
	if !some {
		all = all[:min(len(all), shownCommands)]
	}
	if headings {
		// The first of a group has its best score.
		best, count := map[string]int{}, map[string]int{}
		all = slices.DeleteFunc(all, func(c scored) bool {
			g := c.group()
			if _, ok := best[g]; !ok {
				best[g] = c.score
			}
			count[g]++
			return some && count[g] > shownInGroup
		})
		slices.SortStableFunc(all, func(a, b scored) int {
			x, y := a.group(), b.group()
			return cmp.Or(best[y]-best[x], slices.Index(groups, x)-slices.Index(groups, y))
		})
	}
	found := make([]Command, len(all))
	for i := range all {
		found[i] = all[i].Command
	}
	return found
}

// match is how well a word fits a title: 0 for not at all, more for all of it,
// its beginning, the beginning of a word in it, a part of it, its letters in
// order. What is found in the Detail counts as 2.
func match(title, word string) int {
	i := strings.Index(title, word)
	switch {
	case title == word:
		return 6
	case i == 0:
		return 5
	case i > 0:
		if at := title[i-1]; strings.IndexByte(" -_./:·", at) >= 0 {
			return 4
		}
		return 3
	}
	rest := title
	for _, r := range word {
		j := strings.IndexRune(rest, r)
		if j < 0 {
			return 0
		}
		rest = rest[j+len(string(r)):]
	}
	return 1
}
