package shell

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/state"
)

// Leftovers are helper pods of a volume browser that another klados left in a
// cluster (internal/volumebrowser).
type Leftovers struct {
	// Title and Text say what they are, and Verb is what can be done with them,
	// "" in a cluster that nothing may be changed in.
	Title, Text, Verb string

	context cluster.ContextID
	asked   []string
}

// lookForLeftovers looks through a cluster when it was connected, if this client
// could delete what it finds.
func (s *Shell) lookForLeftovers(snap *state.Snapshot) {
	if !s.b.AllowsWrites() {
		return
	}
	for _, kc := range snap.Contexts {
		switch {
		case kc.Status == cluster.StatusDisconnected:
			delete(s.looked, kc.ID)
		case kc.Status == cluster.StatusConnected && !s.looked[kc.ID]:
			s.looked[kc.ID] = true
			s.b.Leftovers(s.ctx, kc.ID, func(pods []services.OrphanPodDTO, err error) {
				if err != nil {
					return // the services log it, and the next connection asks again
				}
				unsure := func(p services.OrphanPodDTO) bool { return p.Unsure }
				s.found(kc, slices.DeleteFunc(slices.Clone(pods), unsure), false)
				s.found(kc, slices.DeleteFunc(slices.Clone(pods), func(p services.OrphanPodDTO) bool { return !unsure(p) }), true)
			})
		}
	}
}

func (s *Shell) found(kc cluster.KubeContext, pods []services.OrphanPodDTO, unsure bool) {
	s.leftovers = slices.DeleteFunc(s.leftovers, func(l *Leftovers) bool { return l.context == kc.ID && (len(l.asked) > 0) == unsure })
	if len(pods) == 0 {
		return
	}
	l := &Leftovers{context: kc.ID}
	var lines []string
	for _, p := range pods {
		name := p.Namespace + "/" + p.PodName
		if unsure {
			l.asked = append(l.asked, name)
		}
		lines = append(lines, name+" of the claim "+p.PVCName+", "+p.CreatedAt.Local().Format("2 Jan 2006 15:04"))
	}
	what := "volume browser pod"
	if len(pods) != 1 {
		what += "s"
	}
	n := strconv.Itoa(len(pods))
	l.Title, l.Verb = n+" leftover "+what+" in "+kc.DisplayName, "Clean up"
	if unsure {
		l.Title, l.Verb = n+" "+what+" in "+kc.DisplayName+" may be left over", "Delete"
		lines = append(lines, "An older klados made them, or one that keeps its state elsewhere, such as on another machine of this name. Delete them only if no klados uses them any more.")
	}
	if s.b.ReadOnly(kc.ID) {
		l.Verb = ""
		lines = append(lines, "The cluster is read-only in your settings, so they stay.")
	}
	l.Text = strings.Join(lines, "\n")
	s.leftovers = append(s.leftovers, l)
	s.opt.Leftovers(l)
}

// Leftovers are those that were not deleted yet.
func (s *Shell) Leftovers() []*Leftovers { return s.leftovers }

// CleanUp deletes them, and gives why not.
func (s *Shell) CleanUp(l *Leftovers, failed func(error)) {
	s.leftovers = slices.DeleteFunc(s.leftovers, func(o *Leftovers) bool { return o == l })
	s.b.DeleteLeftovers(s.ctx, l.context, l.asked, func(err error) {
		if err != nil {
			failed(err)
			return
		}
		s.Say("Deleted: " + l.Title)
	})
}
