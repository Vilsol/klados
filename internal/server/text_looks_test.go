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

type looksRig struct{ *textPanel }

func newLooksRig(t *testing.T) looksRig {
	p := &textPanel{panelLoop: newPanelLoop()}
	d := manifest.Open(t.Context(), manifest.Options{Backend: noCluster{}, Post: p.post, Recheck: p.look, Changed: p.answer})
	p.help, p.lint, p.learning = d.Help(), d.Lint, d.Learning
	return looksRig{p}
}

func (r looksRig) asks(kind string, seq int, text string) {
	msg := panelMessage{Type: kind, panelDraftMessage: panelDraftMessage{Seq: seq}}
	msg.Text = text
	r.heard(msg)
}

// turn does what run does, and gives what is to be said then.
func (r looksRig) turn() *textMessage {
	r.mu.Lock()
	todo := r.todo
	r.todo = nil
	r.mu.Unlock()
	for _, fn := range todo {
		fn()
	}
	f, _ := r.frame()
	return f.(*textMessage)
}

// Of a text that takes longer than the pauses in the typing one look runs at a time, and
// the next one is at the text of then.
func TestText_OneLookAtATime(t *testing.T) {
	r := newLooksRig(t)
	large := strings.Repeat("{apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n---\n", 20_000)
	for seq := range 20 {
		r.asks("lint", seq+1, large+"a: [\n")
	}
	var stacks bytes.Buffer
	testza.AssertNoError(t, pprof.Lookup("goroutine").WriteTo(&stacks, 2))
	testza.AssertTrue(t, strings.Count(stacks.String(), "(*textPanel).look.func1(") <= 1, "looks at once: %d", strings.Count(stacks.String(), "(*textPanel).look.func1("))
	var last *textMessage
	testenv.Eventually(t, "the marks of the last text", func() bool {
		if m := r.turn(); m != nil {
			last = m
		}
		return last != nil && last.Seq == 20
	})
	testza.AssertLen(t, last.Marks, 1)
}

// A cluster whose namespaces keep changing does not keep the marks away.
func TestText_WhileTheClusterKeepsChanging(t *testing.T) {
	r := newLooksRig(t)
	r.asks("lint", 1, "a: [\n")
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

// Marks that are found meanwhile do not hold up an answer that somebody waits for, and of
// two places that are asked about only the last one matters.
func TestText_APlaceComesFirst(t *testing.T) {
	r := newLooksRig(t)
	r.learning = func() bool { return true }
	r.asks("complete", 1, "a: ")
	r.asks("hover", 2, "a: ")
	testza.AssertNil(t, r.turn(), "the cluster may say more")
	r.asks("lint", 3, "a: [\n")
	testenv.Eventually(t, "the marks", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.todo) > 0
	})
	r.learning = func() bool { return false }
	r.answer() // Changed
	testza.AssertEqual(t, 2, r.turn().Seq)
	testza.AssertEqual(t, 3, r.turn().Seq)
	testza.AssertNil(t, r.turn())
}
