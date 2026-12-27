package view

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// oracle is a realtime.Outside with the column "use", whose answers a test gives.
type oracle struct{ asked chan *question }

type question struct {
	realtime.OutsideQuery
	ctx    context.Context
	answer chan answer
}

func (o oracle) Has(gvr, column string) bool { return gvr == "core.v1.pods" && column == "use" }

func (o oracle) Read(ctx context.Context, q realtime.OutsideQuery) (*realtime.Reading, time.Duration, error) {
	of := &question{q, ctx, make(chan answer, 1)}
	o.asked <- of
	select {
	case a := <-of.answer:
		if a.err != nil && a.err.Error() == "panic" {
			panic("on purpose")
		}
		return a.reading, a.again, a.err
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
}

const every = 15 * time.Second

func (q *question) tells(use map[string]float64) *realtime.Reading {
	r := &realtime.Reading{At: time.Now(), Columns: map[string]map[realtime.ObjectName]float64{"use": {}}}
	for name, v := range use {
		r.Columns["use"][realtime.ObjectName{Namespace: "ns", Name: name}] = v
	}
	q.answer <- answer{reading: r, again: every}
	return r
}

// next is the question under way, nil for none.
func (o oracle) next() *question {
	synctest.Wait()
	select {
	case q := <-o.asked:
		return q
	default:
		return nil
	}
}

func outsideFixture(t *testing.T, grace time.Duration) (*realtimetest.ViewsFixture, oracle) {
	o := oracle{make(chan *question, 16)}
	f := realtimetest.NewViewsFixture(t, func(t *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		caught.Expect(t)
		v := NewWithOptions(context.Background(), deps.Stores, deps.Projector, Options{Outside: o, Grace: grace})
		t.Cleanup(v.Close)
		return v
	})
	f.Acquire(realtimetest.Key(""))
	return f, o
}

func named(names ...string) (out [][4]string) {
	for _, n := range names {
		out = append(out, [4]string{n, "ns", n, "1"})
	}
	return out
}

func rows(v realtime.View) string {
	synctest.Wait()
	return strings.Join(uidsOf(v.Window(realtime.WindowRequest{Limit: 1000}).Records), " ")
}

func byUse(descending bool) realtime.Query {
	return realtime.Query{Scope: pods(), Sort: realtime.Sort{ColumnID: "use", Descending: descending}}
}

func TestOutside_OrdersTheWholeList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, o := outsideFixture(t, 0)
		key := realtimetest.Key("")
		f.Live(key, named("c", "f", "a", "e", "b", "d")...)
		most, _ := f.View(byUse(true))
		plain, _ := f.View(realtime.Query{Scope: pods()})
		filtered := byUse(true)
		filtered.Filter.Terms = []realtime.FilterTerm{{Field: realtime.FilterName, Value: "a", Negated: true}}
		others, _ := f.View(filtered)

		q := o.next()
		testza.AssertEqual(t, realtime.OutsideQuery{Context: "c", GVR: "core.v1.pods", Column: "use", Objects: 6}, q.OutsideQuery)
		w := most.Window(realtime.WindowRequest{Limit: 10})
		testza.AssertTrue(t, w.Provisional && w.Reading == nil && w.Total == 6)
		testza.AssertEqual(t, "a b c d e f", rows(plain))
		version := plain.Version()

		told := 0
		defer most.Subscribe(func() { told++ })()
		r := q.tells(map[string]float64{"a": 1, "c": 3, "b": 3, "d": 2, "gone": 9})
		testza.AssertEqual(t, "b c d a e f", rows(most), "equal ones by name, those without a value last")
		testza.AssertEqual(t, "b c d e f", rows(others))
		testza.AssertEqual(t, 1, told, "the rows move once")
		w = most.Window(realtime.WindowRequest{Limit: 10})
		testza.AssertTrue(t, !w.Provisional && w.Reading == r && w.Trouble == "")
		testza.AssertEqual(t, realtime.StateLive, most.Status().State)
		testza.AssertEqual(t, version, plain.Version(), "a list with another order does not notice")

		// Between two readings only objects come, go and change.
		f.Push(key, func(s realtime.Sink) {
			s.Upsert(realtimetest.Obj("aa", "ns", "aa", "2", 1))
			s.Upsert(realtimetest.Obj("a", "ns", "a", "3", 7))
			s.Delete("c", "")
		})
		testza.AssertEqual(t, "b d a aa e f", rows(most))
		version = plain.Version()
		testza.AssertNil(t, o.next(), "one question in 15 seconds, for all of them")

		time.Sleep(every)
		q = o.next()
		testza.AssertEqual(t, 6, q.Objects)
		// Late, changed, and vanished; and the anchor stays where it was.
		q.tells(map[string]float64{"a": 5, "b": 0, "e": 1})
		testza.AssertEqual(t, "a e b aa d f", rows(most))
		w = most.Window(realtime.WindowRequest{Limit: 2, Anchors: []realtime.Anchor{{UID: "d", Pos: 1}}})
		testza.AssertEqual(t, []string{"aa", "d"}, uidsOf(w.Records))
		testza.AssertEqual(t, "d", w.AnchorUID)
		testza.AssertNotNil(t, most.Get("d"))

		least, _ := f.View(byUse(false))
		o.next().tells(map[string]float64{"a": 5, "b": 0, "e": 1})
		testza.AssertEqual(t, "b e a aa d f", rows(least), "without a value: last in both directions")
		testza.AssertEqual(t, version, plain.Version())
	})
}

func TestOutside_AsksOnlyForWhoLooks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, o := outsideFixture(t, time.Minute)
		f.Live(realtimetest.Key(""), named("a", "b")...)
		v, release := f.View(byUse(true))
		o.next().tells(map[string]float64{"b": 1})
		synctest.Wait()

		time.Sleep(time.Hour)
		testza.AssertNil(t, o.next(), "nobody read what the last one brought")
		testza.AssertEqual(t, "b a", rows(v))
		o.next().tells(map[string]float64{"b": 1})
		testza.AssertEqual(t, "b a", rows(v))
		time.Sleep(every)
		o.next().tells(map[string]float64{"b": 1})
		testza.AssertEqual(t, "b a", rows(v), "also where nothing changed they ask on")
		time.Sleep(every)
		q := o.next()

		// The last who holds it ends the question, also while the index is kept.
		again, releaseAgain := f.View(byUse(true))
		release()
		synctest.Wait()
		testza.AssertNoError(t, q.ctx.Err())
		releaseAgain()
		synctest.Wait()
		testza.AssertErrorIs(t, q.ctx.Err(), context.Canceled)
		_ = again.Window(realtime.WindowRequest{Limit: 1})
		time.Sleep(every)
		testza.AssertNil(t, o.next())

		back, _ := f.View(byUse(true))
		testza.AssertEqual(t, "b a", rows(back), "as it was left")
		o.next().tells(map[string]float64{"a": 1})
		testza.AssertEqual(t, "a b", rows(back))
	})
}

func TestOutside_Trouble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, o := outsideFixture(t, 0)
		v, _ := f.View(byUse(true))
		f.Live(realtimetest.Key(""))
		testza.AssertNil(t, o.next(), "there is nothing to ask about")
		testza.AssertFalse(t, v.Window(realtime.WindowRequest{}).Provisional)
		f.Push(realtimetest.Key(""), func(s realtime.Sink) {
			for i, n := range []string{"c", "a", "b"} {
				s.Upsert(realtimetest.Obj(n, "ns", n, fmt.Sprint(i+2), 1))
			}
		})

		fails := func(with string) realtime.WindowResult {
			t.Helper()
			o.next().answer <- answer{again: every, err: errors.New(with)}
			synctest.Wait()
			return v.Window(realtime.WindowRequest{Limit: 3})
		}
		w := fails("no answer")
		testza.AssertEqual(t, []string{"a", "b", "c"}, uidsOf(w.Records))
		testza.AssertTrue(t, w.Trouble == "no answer" && w.Reading == nil && !w.Provisional)
		time.Sleep(every)
		r := o.next().tells(map[string]float64{"b": 1})
		testza.AssertEqual(t, "b a c", rows(v))
		testza.AssertEqual(t, "", v.Window(realtime.WindowRequest{}).Trouble)
		time.Sleep(every)
		w = fails("panic")
		testza.AssertTrue(t, w.Reading == r && w.Trouble == caught.Err.Error(), "what was known stays")
		testza.AssertEqual(t, []string{"b", "a", "c"}, uidsOf(w.Records))
		time.Sleep(time.Minute)
		testza.AssertNotNil(t, o.next())
	})
}

// The order is always what sorting everything anew gives.
func TestOutside_MatchesAFullSort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, o := outsideFixture(t, 0)
		key := realtimetest.Key("")
		f.Live(key)
		rng := rand.New(rand.NewPCG(3, 5))
		live, use := map[string]bool{}, map[string]float64{}
		views := map[bool]realtime.View{}
		for step := range 300 {
			f.Push(key, func(s realtime.Sink) {
				for range 1 + rng.IntN(20) {
					n := fmt.Sprintf("p%d", rng.IntN(1200))
					if live[n] && rng.IntN(3) == 0 {
						delete(live, n)
						s.Delete(n, "")
						continue
					}
					live[n] = true
					s.Upsert(realtimetest.Obj(n, "ns", n, fmt.Sprint(step+2), int64(step)))
				}
			})
			if step == 0 {
				views[true], _ = f.View(byUse(true))
				views[false], _ = f.View(byUse(false))
			}
			if step%3 == 0 {
				if step > 0 {
					time.Sleep(every)
				}
				use = map[string]float64{}
				for i := range 900 {
					use[fmt.Sprintf("p%d", i)] = float64(rng.IntN(50))
				}
				for range views {
					o.next().tells(use)
				}
			}
			for down, v := range views {
				want := slices.SortedFunc(maps.Keys(live), func(a, b string) int {
					ua, hasA := use[a]
					ub, hasB := use[b]
					switch {
					case hasA != hasB:
						return map[bool]int{true: -1, false: 1}[hasA]
					case ua != ub:
						return map[bool]int{true: -1, false: 1}[(ua > ub) == down]
					}
					return realtime.CompareNatural(a, b)
				})
				if got := rows(v); got != strings.Join(want[:min(len(want), 1000)], " ") {
					t.Fatalf("step %d, descending %v:\n got %s\nwant %s", step, down, got, strings.Join(want, " "))
				}
			}
		}
	})
}

// BenchmarkReading is what one round costs a list that is sorted by it: the
// lookup of every value and the new order, with a filter and without.
func BenchmarkReading(b *testing.B) {
	for _, n := range []int{10_000, 20_000, 100_000} {
		recs := benchRecords(n)
		values := make(map[realtime.ObjectName]float64, n)
		for i, r := range recs {
			values[realtime.ObjectName{Namespace: r.Namespace, Name: r.Name}] = float64(i * 7919 % 3000)
		}
		f := benchFamily(recs, realtime.Sort{ColumnID: "use"})
		m := benchMember(f, realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: "web-1"}}})
		m.built = true
		f.sorter.outside, f.sorter.values = true, values
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				f.rebuild(f.scoped, f.sorter, []*member{m}, "bench")
			}
		})
	}
}
