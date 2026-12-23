package shell

import (
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/state"
)

// Command is something the palette can do.
type Command struct {
	Title string
	// Detail tells it from others of that title.
	Detail string
	// Kind is what it is: "Kind", "Cluster", "Command".
	Kind string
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

// shownCommands is how many matches the palette has.
const shownCommands = 50

// Palette finds commands, clusters and kinds by what the user types.
type Palette struct {
	Cursor
	// ClustersOnly makes it the cluster switcher.
	ClustersOnly bool
	// Only: it has the commands it was opened with, and nothing else.
	Only bool
	// Says is what it is for, if not for any of that.
	Says string

	query    string
	commands []Command
	// found is for query over snap.
	found []Command
	snap  *state.Snapshot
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
	p.query, p.At, p.snap = q, 0, nil
}

// SetCommands replaces those that the palette was opened with.
func (p *Palette) SetCommands(commands []Command) { p.commands, p.snap = commands, nil }

// Found are the best matches, the best first; without a query, all there is:
// the kinds, then the clusters, then the commands.
func (s *Shell) Found(p *Palette) []Command {
	snap := s.Snapshot()
	if p.snap == snap {
		return p.found
	}
	p.snap = snap
	if p.Only {
		p.found = search(p.commands, p.query)
		return p.found
	}
	var all []Command
	if !p.ClustersOnly && snap.Active != "" {
		all = append(all, s.kindCommands(snap)...)
	}
	for _, kc := range Clusters(snap.Contexts, "") {
		c := ConnectionOf(kc)
		detail := c.Label
		if kc.ID == snap.Active {
			detail = "on screen, " + detail
		}
		all = append(all, Command{Title: kc.DisplayName, Detail: detail, Kind: "Cluster", Tone: c.Tone, Do: func() { s.OpenCluster(kc.ID) }})
	}
	if !p.ClustersOnly {
		all = append(all, p.commands...)
	}
	p.found = search(all, p.query)
	return p.found
}

func (s *Shell) kindCommands(snap *state.Snapshot) []Command {
	var out []Command
	add := func(k state.SidebarKind) {
		if k.Available {
			out = append(out, Command{Title: k.Label, Detail: groupOf(k.GVR), Kind: "Kind", Do: func() { s.OpenKind(k.GVR) }})
		}
	}
	for _, g := range snap.Groups {
		for _, k := range g.Kinds {
			add(k)
		}
	}
	var in func([]state.Node)
	in = func(nodes []state.Node) {
		for _, n := range nodes {
			in(n.Children)
			for _, k := range n.Kinds {
				add(k)
			}
		}
	}
	in(snap.Custom)
	add(eventStream)
	return out
}

// search has the commands that match, best first, and no more than are shown.
func search(all []Command, query string) []Command {
	type scored struct {
		Command
		score int
		loose bool
	}
	words := strings.Fields(strings.ToLower(query))
	var out []scored
	allLoose := true
	for _, c := range all {
		total, loose := 0, false
		for _, w := range words {
			n := match(strings.ToLower(c.Title), w)
			if n < 2 && strings.Contains(strings.ToLower(c.Detail+" "+c.Keywords), w) {
				n = 2
			}
			if n == 0 {
				total = -1
				break
			}
			total += n
			loose = loose || n == 1
		}
		if total >= 0 {
			out = append(out, scored{c, total, loose})
			allLoose = allLoose && loose
		}
	}
	if !allLoose {
		// Letters here and there are a match only if there is no real one.
		out = slices.DeleteFunc(out, func(c scored) bool { return c.loose })
	}
	slices.SortStableFunc(out, func(a, b scored) int { return b.score - a.score })
	if len(words) > 0 && len(out) > shownCommands {
		out = out[:shownCommands]
	}
	found := make([]Command, len(out))
	for i := range out {
		found[i] = out[i].Command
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
