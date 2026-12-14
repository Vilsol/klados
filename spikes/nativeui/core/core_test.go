package core

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

func eventually(t *testing.T, what string, cond func() bool, detail ...*string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			if len(detail) > 0 {
				what += ": " + *detail[0]
			}
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The adapter over the in-process engine: the View loads the fake cluster's
// pods, windows, sorts and filters on the engine side, follows churn, and
// the object pane serves YAML.
func TestTableOverEngine(t *testing.T) {
	eng, err := Start(context.Background(), "pods=3000,churn=300")
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	var changes atomic.Int64
	tbl := eng.OpenTable("core.v1.pods", func() { changes.Add(1) }, "Node")
	defer tbl.Close()

	ids := map[string]bool{}
	for _, c := range tbl.Columns {
		ids[c.ID] = true
	}
	for _, want := range []string{"Name", "Namespace", "Status", "Restarts", "Age", "Node"} {
		if !ids[want] {
			t.Fatalf("column %s missing from %v", want, tbl.Columns)
		}
	}

	var last string
	eventually(t, "live with every pod", func() bool {
		w := tbl.Window(0, 50)
		last = fmt.Sprintf("%s provisional=%v", tbl.StatusLine(w.Total), w.Provisional)
		return strings.HasPrefix(last, "live") && w.Total >= 2900 && !w.Provisional
	}, &last)
	w := tbl.Window(100, 40)
	if len(w.Records) != 40 || w.Offset != 100 {
		t.Fatalf("window: %d rows at %d", len(w.Records), w.Offset)
	}
	now := time.Now()
	for _, c := range tbl.Columns {
		if c.ID == "Name" && CellText(w.Records[0], c, now) != w.Records[0].Name {
			t.Fatalf("name cell %q", CellText(w.Records[0], c, now))
		}
	}

	before := changes.Load()
	eventually(t, "churn reaches the view", func() bool { return changes.Load() > before+3 })

	tbl.ToggleSort("Name")
	eventually(t, "ascending by name", func() bool {
		w := tbl.Window(0, 200)
		return len(w.Records) == 200 && !w.Provisional && sortedBy(w.Records, false)
	})
	tbl.ToggleSort("Name")
	eventually(t, "descending by name", func() bool {
		w := tbl.Window(0, 200)
		return len(w.Records) == 200 && !w.Provisional && sortedBy(w.Records, true)
	})
	if id, desc := tbl.Sort(); id != "Name" || !desc {
		t.Fatalf("sort %s %v", id, desc)
	}

	first := tbl.Window(0, 1).Records[0].Name
	needle := first[len(first)-5:]
	tbl.SetSearch(needle)
	eventually(t, "filtered", func() bool {
		w := tbl.Window(0, 1000)
		if w.Total == 0 || w.Total >= 2900 {
			return false
		}
		for _, r := range w.Records {
			if !strings.Contains(strings.ToLower(r.Name), strings.ToLower(needle)) {
				return false
			}
		}
		return true
	})
	tbl.SetSearch("")
	eventually(t, "unfiltered", func() bool { return tbl.Window(0, 1).Total >= 2900 })

	key, ok := tbl.KeyAt(5)
	if !ok {
		t.Fatal("no key at 5")
	}
	pane, err := eng.OpenObject("core.v1.pods", key, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer pane.Close()
	eventually(t, "object yaml", func() bool {
		y := pane.YAML()
		return strings.Contains(y, "kind: Pod") && strings.Contains(y, "name: "+key.Name)
	})
}

func sortedBy(recs []*realtime.Record, desc bool) bool {
	for i := 1; i < len(recs); i++ {
		a, b := recs[i-1].Name, recs[i].Name
		if desc {
			a, b = b, a
		}
		if a > b {
			return false
		}
	}
	return true
}

func TestSelectionTarget(t *testing.T) {
	s := Selection{}
	if got := s.Target(NavDown, 10, 100); got != 0 {
		t.Fatalf("first down from nothing: %d", got)
	}
	s = Selection{Index: 50, Valid: true}
	cases := map[Nav]int{NavUp: 49, NavDown: 51, NavPageDown: 59, NavPageUp: 41, NavHome: 0, NavEnd: 99}
	for nav, want := range cases {
		if got := s.Target(nav, 10, 100); got != want {
			t.Fatalf("nav %d: %d, want %d", nav, got, want)
		}
	}
	s.Index = 98
	if got := s.Target(NavPageDown, 10, 100); got != 99 {
		t.Fatalf("clamped: %d", got)
	}
	if ScrollTo(5, 10, 20) != 5 || ScrollTo(35, 10, 20) != 16 || ScrollTo(15, 10, 20) != 10 {
		t.Fatal("ScrollTo")
	}
}

func TestFrameMeterAndScrollTest(t *testing.T) {
	m := NewFrameMeter()
	m.Record(true)
	t0 := time.Now()
	for i := range 120 {
		start := t0.Add(time.Duration(i) * 16667 * time.Microsecond)
		if i == 60 {
			start = start.Add(16667 * time.Microsecond) // one missed refresh
		}
		m.End(start, start.Add(2*time.Millisecond), start.Add(3*time.Millisecond))
	}
	st := m.History()
	if st.Frames != 120 || st.BuildAvg != 2*time.Millisecond || st.SubmitAvg != time.Millisecond || st.Dropped != 1 {
		t.Fatalf("%+v", st)
	}
	s := ScrollTest{Step: 40}
	var seen []int
	for p := s.Next(100, 20, true); p >= 0; p = s.Next(100, 20, true) {
		seen = append(seen, p)
	}
	if seen[0] != 0 || seen[2] != 80 || seen[len(seen)-1] != 0 || !s.Done {
		t.Fatalf("%v", seen)
	}
}
