package store_test

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/view"
)

// TestBackfillModel drives a Store and Views with random column changes,
// changes of the state outside the objects (of all, by UID, by name),
// updates, deletes, recreations, relists and opened and closed Views, and
// compares what they show at rest with a model in plain Go: a map of
// objects, the constants of the two columns and the outside state. Every
// third seed runs a rows-only Store, whose Source the model serves.
func TestBackfillModel(t *testing.T) {
	seeds := 30
	if testing.Short() {
		seeds = 9
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { backfillModel(t, uint64(seed)) })
	}
}

type modelObj struct {
	uid, name, rv string
	n             int64
}

func backfillModel(t *testing.T, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 99))
	rowsOnly := seed%3 == 2
	e, out := newSeamed(t, store.Config{RowsOnly: rowsOnly, BackfillChunk: 1 + rng.IntN(40), ShrinkDelay: time.Duration(rng.IntN(3)-1) * time.Millisecond, Workers: 1 + rng.IntN(4), QueueSize: 1 + rng.IntN(64)})
	e.acquire()
	model := map[string]modelObj{} // by name
	rv, gen := 1, 0
	addA, mulB := int64(0), int64(0)
	upsert := func(s realtime.Sink, o modelObj) { s.Upsert(realtimetest.Obj(o.uid, "", o.name, o.rv, o.n)) }
	served := 0
	push := func(fn func(s realtime.Sink)) {
		// A Source a relist stops meanwhile drops the call; the next one gets
		// the model as it is then (serve).
		src, err := e.f.Sources.Latest(e.key)
		testza.AssertNoError(t, err)
		_ = src.Do(fn)
	}
	obj := func(i int, fresh bool) modelObj {
		name := fmt.Sprintf("p%d", i)
		o := model[name]
		if o.uid == "" || fresh {
			gen++
			o = modelObj{uid: fmt.Sprintf("u-%d-%d", i, gen), name: name}
		}
		rv++
		o.rv, o.n = fmt.Sprint(rv), int64(rng.IntN(50))
		model[name] = o
		return o
	}
	// serve lists the model to every Source started since the last call,
	// sometimes leaving the list open for the next.
	var openList []modelObj
	listing := false
	serve := func(whole bool) {
		if n := e.f.Sources.Started(e.key); n != served {
			served, listing, openList = n, true, nil
			for _, o := range model {
				openList = append(openList, o)
			}
			push(func(s realtime.Sink) { s.BeginReplace() })
		}
		if !listing {
			return
		}
		n := len(openList)
		if !whole {
			n = rng.IntN(n + 1)
		}
		part := openList[:n]
		openList = openList[n:]
		listing = len(openList) > 0
		done := !listing
		push(func(s realtime.Sink) {
			for _, o := range part {
				if cur, ok := model[o.name]; ok && cur.uid == o.uid {
					upsert(s, cur)
				}
			}
			if done {
				s.EndReplace(fmt.Sprint(rv))
				s.SetStatus(realtime.Status{State: realtime.StateLive})
			}
		})
	}
	ext := func() int64 { return int64(rng.IntN(5)) }
	columns := func() {
		cols := []string{"E=ext"}
		if addA != 0 {
			cols = append(cols, fmt.Sprintf("A=spec.n + %d", addA))
		}
		if mulB != 0 {
			cols = append(cols, fmt.Sprintf("B=(spec.n * %d) %% 17", mulB))
		}
		e.setUser(cols...)
	}
	for i := range 80 {
		obj(i, false)
	}
	columns()
	serve(true)
	views := view.NewWithOptions(context.Background(), e.f.Stores, e.f.Harness.Projector, view.Options{Grace: time.Millisecond})
	t.Cleanup(views.Close)
	scope := realtime.Scope{Context: e.key.Context, GVR: e.key.GVR}
	open := func(q realtime.Query) (realtime.View, func()) {
		q.Scope = scope
		v, release, err := views.Acquire(context.Background(), q)
		testza.AssertNoError(t, err)
		return v, release
	}
	const filter = "(spec.n * 3) % 5 == 1"
	byA, r1 := open(realtime.Query{Sort: realtime.Sort{ColumnID: "A", Descending: true}})
	defer func() { r1() }()
	for range 80 {
		serve(false)
		switch op := rng.IntN(24); {
		case op < 4:
			addA = int64(rng.IntN(4)) * 100
			columns()
		case op < 7:
			mulB = int64(rng.IntN(4))
			columns()
		case op < 13:
			o := obj(rng.IntN(110), false)
			push(func(s realtime.Sink) { upsert(s, o) })
		case op < 14:
			// Deleted and created again under its name.
			i := rng.IntN(110)
			old, had := model[fmt.Sprintf("p%d", i)]
			o := obj(i, true)
			push(func(s realtime.Sink) {
				if had && rng.IntN(2) == 0 {
					s.Delete(old.uid, "")
				}
				upsert(s, o)
			})
		case op < 16:
			name := fmt.Sprintf("p%d", rng.IntN(110))
			if o, ok := model[name]; ok {
				delete(model, name)
				push(func(s realtime.Sink) { s.Delete(o.uid, "") })
			}
		case op < 17 && !listing:
			push(func(s realtime.Sink) {
				s.BeginReplace()
				for _, o := range model {
					upsert(s, o)
				}
				s.EndReplace(fmt.Sprint(rv))
			})
		case op < 18:
			r1()
			byA, r1 = open(realtime.Query{Sort: realtime.Sort{ColumnID: "A", Descending: true}})
		case op < 20:
			out.setExt("", ext())
			e.proj.Reproject("", e.key.GVR, nil)
		case op < 22:
			name := fmt.Sprintf("p%d", rng.IntN(110))
			out.setExt(name, ext())
			key := realtime.ObjectKey{Name: name}
			if rng.IntN(2) == 0 {
				key.UID = model[name].uid
			}
			e.proj.Reproject(e.key.Context, e.key.GVR, []realtime.ObjectKey{key})
		default:
			v, r := open(realtime.Query{Filter: realtime.Filter{CEL: filter}})
			v.Window(realtime.WindowRequest{Limit: 20})
			r()
		}
		if rng.IntN(3) == 0 {
			time.Sleep(time.Duration(rng.IntN(800)) * time.Microsecond)
		}
	}
	if addA == 0 {
		addA = 7
		columns()
	}
	matching, r2 := open(realtime.Query{Filter: realtime.Filter{CEL: filter}, Sort: realtime.Sort{ColumnID: "A"}})
	defer r2()

	var want []modelObj
	for _, o := range model {
		want = append(want, o)
	}
	slices.SortFunc(want, func(a, b modelObj) int {
		if c := cmp.Compare(b.n, a.n); c != 0 {
			return c
		}
		return cmp.Compare(a.uid, b.uid)
	})
	var wantUIDs, wantMatch []string
	for _, o := range want {
		wantUIDs = append(wantUIDs, o.uid)
		if (o.n*3)%5 == 1 {
			wantMatch = append(wantMatch, o.uid)
		}
	}
	uids := func(v realtime.View) []string {
		var out []string
		for _, r := range v.Window(realtime.WindowRequest{Limit: 500}).Records {
			out = append(out, r.UID)
		}
		return out
	}
	problem := func() string {
		if e.st.Len() != len(model) {
			return fmt.Sprintf("%d Records, want %d", e.st.Len(), len(model))
		}
		for _, o := range model {
			r := e.st.Get(o.uid)
			if r == nil || r.ResourceVersion != o.rv {
				return o.uid + " missing or old"
			}
			if c, ok := r.Cell("A"); !ok || c.Kind() != realtime.CellInt || c.Int() != o.n+addA {
				return fmt.Sprintf("%s: A is %v %v, want %d", o.uid, c.Kind(), ok, o.n+addA)
			}
			if c, ok := r.Cell("E"); !ok || c.Int() != out.ext(o.name) {
				return fmt.Sprintf("%s: E is %d, want %d", o.uid, c.Int(), out.ext(o.name))
			}
			c, ok := r.Cell("B")
			if mulB == 0 {
				if ok {
					return o.uid + " shows a dropped column"
				}
			} else if !ok || c.Int() != (o.n*mulB)%17 {
				return o.uid + ": B wrong"
			}
		}
		if byA.Status().State != realtime.StateLive || matching.Status().State != realtime.StateLive {
			return "views not live: " + byA.Status().Message + matching.Status().Message
		}
		if !slices.Equal(uids(byA), wantUIDs) {
			return "order by A"
		}
		got := uids(matching)
		slices.Sort(got)
		w := slices.Clone(wantMatch)
		slices.Sort(w)
		if !slices.Equal(got, w) {
			return fmt.Sprintf("filter: %d rows, want %d", len(got), len(w))
		}
		return ""
	}
	last := ""
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		serve(true)
		if last = problem(); last == "" {
			return
		}
	}
	t.Fatalf("seed %d at rest: %s", seed, last)
}
