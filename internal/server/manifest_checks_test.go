package server

import (
	"bytes"
	"context"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/manifest"
)

// noCluster says nothing of any.
type noCluster struct{ manifest.Backend }

func (noCluster) WatchKinds(context.Context, cluster.ContextID, func([]backend.Kind)) {}

func (noCluster) WatchNamespaces(context.Context, cluster.ContextID, func(backend.Namespaces)) {}

type checksRig struct{ *draftPanel }

func newChecksRig(t *testing.T) checksRig {
	p := &draftPanel{panelLoop: newPanelLoop(), checks: true}
	p.d = manifest.Open(t.Context(), manifest.Options{Backend: noCluster{}, Post: p.post, Recheck: p.look, Changed: func() {}})
	return checksRig{p}
}

func (r checksRig) writes(seq int, text string) {
	r.heard(panelMessage{Type: "text", panelDraftMessage: panelDraftMessage{Seq: seq, Text: text}})
}

// turn does what run does, and gives what is to be said then.
func (r checksRig) turn() *draftMarks {
	r.mu.Lock()
	todo := r.todo
	r.todo = nil
	r.mu.Unlock()
	for _, fn := range todo {
		fn()
	}
	f, _ := r.frame()
	return f.Marks
}

// Of a text that takes longer than the pauses in the typing one look runs at a time, and
// the next one is at the text of then.
func TestChecks_OneLookAtATime(t *testing.T) {
	r := newChecksRig(t)
	large := strings.Repeat("{apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n---\n", 20_000)
	for seq := range 20 {
		r.writes(seq+1, large+"a: [\n")
	}
	var stacks bytes.Buffer
	testza.AssertNoError(t, pprof.Lookup("goroutine").WriteTo(&stacks, 2))
	testza.AssertTrue(t, strings.Count(stacks.String(), "(*draftPanel).look.func1(") <= 1, "looks at once: %d", strings.Count(stacks.String(), "(*draftPanel).look.func1("))
	var last *draftMarks
	testenv.Eventually(t, "the marks of the last text", func() bool {
		if m := r.turn(); m != nil {
			last = m
		}
		return last != nil && last.Seq == 20
	})
	testza.AssertLen(t, last.Marks, 1)
}

// A cluster whose namespaces keep changing does not keep the marks away.
func TestChecks_WhileTheClusterKeepsChanging(t *testing.T) {
	r := newChecksRig(t)
	r.writes(1, "a: [\n")
	for range 300 {
		r.look() // Recheck
		if m := r.turn(); m != nil {
			testza.AssertLen(t, m.Marks, 1)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no marks")
}
