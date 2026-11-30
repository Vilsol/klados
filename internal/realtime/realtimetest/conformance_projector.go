package realtimetest

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// ProjectorGVR is the kind the Projector suite and the Stores suite project.
const ProjectorGVR = "core.v1.pods"

// ProjectorHarness is a Projector under test plus the knobs the suites need.
// Everything refers to ProjectorGVR.
type ProjectorHarness struct {
	Projector realtime.Projector
	// ChangeColumns changes the declared column set (a user column added or
	// removed, a plugin loaded); each call must produce a different set.
	ChangeColumns func()
	// Reproject makes the Projector announce OnReproject for the GVR in
	// contextName (an enricher's outside input changed); nil when it cannot
	// be triggered.
	Reproject func(contextName string)
	// ValidCEL compiles against pods; InvalidCEL does not; ExpensiveCEL
	// compiles but exceeds the cost limit on Obj objects (or is refused at
	// compile time for its cost).
	ValidCEL, InvalidCEL, ExpensiveCEL string
	// OnDemand is an id computed only while required (an overview field).
	OnDemand string
}

// FakeProjectorHarness wraps a fresh scripted Projector.
func FakeProjectorHarness(*testing.T) ProjectorHarness {
	p := NewProjector()
	p.DefineCEL("spec.n > 1", func(o *unstructured.Unstructured) realtime.Cell {
		n, _, _ := unstructured.NestedFieldNoCopy(o.Object, "spec", "n")
		i, _ := n.(int64)
		return realtime.BoolCell(i > 1)
	})
	p.DefineCEL("expensive", func(*unstructured.Unstructured) realtime.Cell { return realtime.StateCell(realtime.CellError) })
	p.Offer(ProjectorGVR, "overview:Node")
	var flip atomic.Bool
	return ProjectorHarness{
		Projector: p,
		ChangeColumns: func() {
			cols := []string{"metadata.name", "spec.n", "gen"}
			if !flip.Load() {
				cols = append(cols, "metadata.namespace")
			}
			flip.Store(!flip.Load())
			p.SetColumns(ProjectorGVR, cols)
		},
		Reproject:    func(contextName string) { p.Reproject(contextName, ProjectorGVR, nil) },
		ValidCEL:     "spec.n > 1",
		InvalidCEL:   "does not compile",
		ExpensiveCEL: "expensive",
		OnDemand:     "overview:Node",
	}
}

// RunProjectorConformance checks a realtime.Projector against the rules the
// Stores rely on: stable column sets, sort cells for every column without a
// backfill, Require's handling of every kind of id, OnColumnsChanged after
// the swap, Project on any set it handed out, cost limits, OnReproject, and
// the callback rules. newHarness is called once per subtest.
func RunProjectorConformance(t *testing.T, newHarness func(*testing.T) ProjectorHarness) {
	gvr := ProjectorGVR
	changes := func(h ProjectorHarness) (*atomic.Int32, func()) {
		var n atomic.Int32
		return &n, h.Projector.OnColumnsChanged(func(g string) {
			if g == gvr {
				n.Add(1)
			}
		})
	}

	t.Run("Columns is stable until a change", func(t *testing.T) {
		h := newHarness(t)
		a, b := h.Projector.Columns(gvr), h.Projector.Columns(gvr)
		if a != b {
			t.Fatal("Columns returned a new set without a change")
		}
		h.ChangeColumns()
		c := h.Projector.Columns(gvr)
		if c == a || c.Version <= a.Version {
			t.Fatalf("a change gave version %d after %d", c.Version, a.Version)
		}
	})

	t.Run("every column has its sort cell without Require", func(t *testing.T) {
		h := newHarness(t)
		cols := h.Projector.Columns(gvr)
		plain := 0
		for _, id := range cols.IDs {
			if strings.Contains(id, ":") {
				continue
			}
			plain++
			if !cols.Has(realtime.SortCellID(id)) {
				t.Fatalf("%s has no sort cell: sorting by it would cost a backfill", id)
			}
		}
		if plain == 0 {
			t.Fatal("no plain column to check")
		}
	})

	t.Run("Require of present and unknown ids changes nothing", func(t *testing.T) {
		h := newHarness(t)
		before := h.Projector.Columns(gvr)
		n, cancel := changes(h)
		defer cancel()
		first := before.IDs[0]
		release, err := h.Projector.Require(gvr, []string{first, realtime.SortCellID(first), "no.such.column", realtime.SortCellID("no.such.column")})
		must(t, err)
		defer release()
		if h.Projector.Columns(gvr) != before || n.Load() != 0 {
			t.Fatal("requiring ids already present, or unknown ones, changed the set")
		}
		if h.Projector.Columns(gvr).Has("no.such.column") {
			t.Fatal("an unknown id joined the set")
		}
	})

	t.Run("only a cel: id that does not compile is an error", func(t *testing.T) {
		h := newHarness(t)
		before := h.Projector.Columns(gvr)
		_, err := h.Projector.Require(gvr, []string{realtime.CELCellID(h.InvalidCEL), h.OnDemand})
		if codeOf(err) != realtime.CodeInvalidArgument {
			t.Fatalf("invalid CEL: %v", err)
		}
		if h.Projector.Columns(gvr) != before || h.Projector.Columns(gvr).Has(h.OnDemand) {
			t.Fatal("a refused Require changed the set")
		}
	})

	t.Run("on-demand ids are reference counted and Columns is current in the callback", func(t *testing.T) {
		h := newHarness(t)
		ids := []string{realtime.CELCellID(h.ValidCEL), h.OnDemand}
		var mu sync.Mutex
		var seen []bool
		cancel := h.Projector.OnColumnsChanged(func(g string) {
			if g != gvr {
				return
			}
			cols := h.Projector.Columns(gvr)
			mu.Lock()
			seen = append(seen, cols.Has(ids[0]) && cols.Has(ids[1]))
			mu.Unlock()
		})
		defer cancel()
		got := func() []bool {
			mu.Lock()
			defer mu.Unlock()
			return append([]bool(nil), seen...)
		}
		r1, err := h.Projector.Require(gvr, ids)
		must(t, err)
		Eventually(t, "a change announced with the new set in place", func() bool { s := got(); return len(s) == 1 && s[0] })
		r2, err := h.Projector.Require(gvr, ids)
		must(t, err)
		r1()
		r1()
		if !h.Projector.Columns(gvr).Has(ids[0]) {
			t.Fatal("released while another requirement holds it")
		}
		r2()
		Eventually(t, "a change announced with the ids gone", func() bool { s := got(); return len(s) == 2 && !s[1] })
	})

	t.Run("Project answers any set it handed out", func(t *testing.T) {
		h := newHarness(t)
		release, err := h.Projector.Require(gvr, []string{realtime.CELCellID(h.ValidCEL)})
		must(t, err)
		with := h.Projector.Columns(gvr)
		release()
		h.ChangeColumns()
		for _, cols := range []*realtime.ColumnSet{with, h.Projector.Columns(gvr)} {
			if cells := h.Projector.Project("c", gvr, cols, Obj("u", "ns", "web", "1", 3), nil); len(cells) != len(cols.IDs) {
				t.Fatalf("%d cells for %d ids", len(cells), len(cols.IDs))
			}
		}
	})

	t.Run("an expensive expression is a CellError, not a stall", func(t *testing.T) {
		h := newHarness(t)
		id := realtime.CELCellID(h.ExpensiveCEL)
		release, err := h.Projector.Require(gvr, []string{id})
		if err != nil {
			if codeOf(err) != realtime.CodeInvalidArgument {
				t.Fatalf("refused with %v", err)
			}
			return
		}
		defer release()
		cols := h.Projector.Columns(gvr)
		done := make(chan realtime.Cell, 1)
		go func() {
			cells := h.Projector.Project("c", gvr, cols, Obj("u", "ns", "web", "1", 3), nil)
			i, _ := cols.Index(id)
			done <- cells[i]
		}()
		select {
		case c := <-done:
			if c.Kind() != realtime.CellError {
				t.Fatalf("cell %v", c.Kind())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("an expensive expression stalled Project")
		}
	})

	t.Run("OnReproject reaches subscribers that may cancel themselves", func(t *testing.T) {
		h := newHarness(t)
		if h.Reproject == nil {
			t.Skip("no way to trigger a reprojection")
		}
		var mu sync.Mutex
		calls := 0
		var cancel func()
		mu.Lock()
		cancel = h.Projector.OnReproject(func(c, g string, _ []realtime.ObjectKey) {
			mu.Lock()
			defer mu.Unlock()
			if c == "c" && g == gvr {
				calls++
				cancel()
			}
		})
		mu.Unlock()
		h.Reproject("c")
		Eventually(t, "reprojection announced with its context", func() bool { mu.Lock(); defer mu.Unlock(); return calls == 1 })
		h.Reproject("c")
		Never(t, "a call after self-cancel", 30*time.Millisecond, func() bool { mu.Lock(); defer mu.Unlock(); return calls > 1 })
	})
}
