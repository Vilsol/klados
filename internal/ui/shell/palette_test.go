package shell

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/state"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// lines are what the palette shows: "# heading" and "title | detail".
func (w *window) lines(p *Palette) (out []string) {
	found := w.Found(p)
	for _, r := range p.Rows(found) {
		if r.Heading != "" {
			out = append(out, "# "+r.Heading)
		} else {
			out = append(out, found[r.At].Title+" | "+found[r.At].Detail)
		}
	}
	return out
}

func (w *window) finds(query string) []string {
	p := w.OpenPalette([]Command{{Title: "Go back", Kind: "Command"}})
	p.SetQuery(query)
	return w.lines(p)
}

func TestPalette_Groups(t *testing.T) {
	m := uitest.New(t, two())
	m.Clusters["a"].Wrap(func(api http.Handler) http.Handler { return uitest.CustomKinds(30, api) })
	w := open(t, m)
	w.OpenCluster(w.id("a"))
	w.rows(30)
	w.until("the kinds", func() bool { return w.Snapshot().KindsKnown })

	t.Run("without a query, the beginning of each in the order of the web app", func(t *testing.T) {
		all := w.finds("")
		var headings []string
		for _, l := range all {
			if l[0] == '#' {
				headings = append(headings, l)
			}
		}
		testza.AssertEqual(t, []string{"# Navigate", "# Custom Resources", "# Actions", "# Clusters"}, headings)
		at := slices.Index(all, "# Custom Resources")
		testza.AssertEqual(t, shownInGroup, slices.Index(all, "# Actions")-at-1)
	})
	t.Run("objects of the list", func(t *testing.T) {
		all := w.finds("pod-0000003")
		testza.AssertEqual(t, []string{"# Objects", "pod-0000003 | Pod " + pod(3).Namespace}, all)
		p := w.OpenPalette(nil)
		p.SetQuery("pod-")
		testza.AssertLen(t, w.Found(p), shownObjects)
		p.SetQuery("pod-0000003")
		w.Found(p)[0].Do()
		testza.AssertEqual(t, pod(3), w.Place().Object)
	})
	t.Run("the group of the best match first", func(t *testing.T) {
		testza.AssertEqual(t, []string{"# Clusters", "a | on screen, connected"}, w.finds("a")[:2])
		testza.AssertEqual(t, []string{"# Navigate", "Pods | "}, w.finds("pods")[:2])
	})
	t.Run("places", func(t *testing.T) {
		w.OpenKind(synthetic.GVRDeployments)
		testza.AssertContains(t, w.finds(""), "# Places")
		all := w.finds("pod-0000003")
		testza.AssertEqual(t, []string{"# Places", "pod-0000003 | Pod  ·  " + pod(3).Namespace + "  ·  a"}, all)
		p := w.OpenPalette(nil)
		p.SetQuery("pod-0000003")
		w.Found(p)[0].Do()
		testza.AssertEqual(t, pod(3), w.Place().Object)
		testza.AssertEqual(t, "core.v1.pods", w.Place().GVR)
	})
	t.Run("filters of other kinds", func(t *testing.T) {
		w.OpenKind("core.v1.pods")
		w.SaveFilter("mine only", "app=web", true)
		testza.AssertLen(t, w.finds("mine"), 0, "the window has those of the list")
		w.OpenKind(synthetic.GVRDeployments)
		testza.AssertEqual(t, []string{"# Filters", "mine only | Pods  ·  app=web"}, w.finds("mine"))
		p := w.OpenPalette(nil)
		p.SetQuery("mine")
		w.Found(p)[0].Do()
		testza.AssertEqual(t, "core.v1.pods", w.Place().GVR)
		testza.AssertEqual(t, "app=web ", w.List().Table.Filter())
	})
}

// What the sidebar has no row for is found, too: Helm releases, and the kinds
// of the cluster that it leaves out. Events have a page.
func TestPalette_KindsThatTheSidebarLeavesOut(t *testing.T) {
	snap := &state.Snapshot{
		Kinds:  []backend.Kind{{GVR: "core.v1.pods", Kind: "Pod"}, {GVR: "core.v1.endpoints", Kind: "Endpoints"}, {GVR: "core.v1.events", Kind: "Event"}, {GVR: "events.k8s.io.v1.events", Kind: "Event"}},
		Groups: []state.Group{{Kinds: []state.SidebarKind{{GVR: "core.v1.pods", Label: "Pods", Available: true}}}},
	}
	var titles []string
	for _, c := range (&Shell{}).kindCommands(snap) {
		titles = append(titles, c.Title)
	}
	testza.AssertEqual(t, []string{"Overview", "Pods", "Event Stream", "Helm Releases", "Endpoints"}, titles)
}

// many is a snapshot of a user with 1,000 contexts, in a cluster with 2,000
// kinds.
func many() []Command {
	snap := &state.Snapshot{}
	for i := range 1000 {
		snap.Contexts = append(snap.Contexts, cluster.KubeContext{ID: cluster.ContextID(fmt.Sprint(i)), DisplayName: fmt.Sprintf("arn:aws:eks:eu-west-%d:123456789012:cluster/team-%03d", i%3, i)})
	}
	var kinds []state.SidebarKind
	for i := range 2000 {
		kinds = append(kinds, state.SidebarKind{GVR: fmt.Sprintf("group%d.example.com.v1.widgets%d", i/10, i), Label: fmt.Sprint("Widget", i), Available: true})
	}
	snap.Custom = []state.Node{{Label: "example.com", Kinds: kinds}}
	s := &Shell{places: []Place{{}}}
	return append(s.kindCommands(snap), s.offers(&Palette{ClustersOnly: true}, snap)...)
}

func BenchmarkPalette(b *testing.B) {
	all := entries(many())
	for b.Loop() {
		for _, q := range []string{"w", "wi", "widget19", "team-512", "eks team"} {
			grouped(search(all, q), true, false)
		}
	}
}

func TestPalette_OfManyThings(t *testing.T) {
	all := entries(many())
	testza.AssertLen(t, all, 3003)
	first := func(q string) string { return grouped(search(all, q), true, false)[0].Title }
	testza.AssertEqual(t, "Widget1999", first("widget1999"))
	testza.AssertEqual(t, "arn:aws:eks:eu-west-2:123456789012:cluster/team-512", first("team-512"))
	testza.AssertLen(t, grouped(search(all, "widget"), true, false), shownCommands)
	testza.AssertLen(t, grouped(search(all, ""), true, true), 2*shownInGroup+3)
}
