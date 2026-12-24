package view

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

const (
	phaseID = "cel:phase"
	sizeID  = "cel:size"
)

var phaseCells = []realtime.Cell{
	realtime.StringCell("Running"), realtime.StringCell("Running"), realtime.StringCell("Pending"), realtime.StringCell("Failed"),
	realtime.StringCell(""), {}, realtime.StateCell(realtime.CellPending), realtime.StateCell(realtime.CellError),
	realtime.StateCell(realtime.CellUnavailable), realtime.TimeCell(time.Unix(1, 0)), realtime.JSONCell([]byte(`["a"]`)),
	realtime.StringCell(string(make([]byte, 300))), realtime.BoolCell(true), realtime.IntCell(7), realtime.DoubleCell(0.5),
	realtime.JSONCell([]byte(`["a","Running","a"]`)), realtime.JSONCell([]byte(`[]`)), realtime.JSONCell([]byte(`[7,true,null,""]`)), realtime.JSONCell([]byte(`[{"a":1}]`)),
}

var sizeCells = []realtime.Cell{
	realtime.StringCell("100m"), realtime.StringCell("1Gi"), realtime.StringCell("2500M"), realtime.StringCell("0.1"), realtime.StringCell("-3"),
	realtime.IntCell(1), realtime.IntCell(math.MaxInt64), realtime.IntCell(-5), realtime.DoubleCell(0.1), realtime.DoubleCell(1e300),
	realtime.DoubleCell(math.NaN()), realtime.DoubleCell(math.Inf(1)), realtime.DoubleCell(5e-324), realtime.DoubleCell(-2.5), {},
	realtime.StringCell(""), realtime.StringCell("much"), realtime.StringCell("1e30000000"), realtime.BoolCell(true),
	realtime.StateCell(realtime.CellPending), realtime.StateCell(realtime.CellError), realtime.JSONCell([]byte(`"2Gi"`)), realtime.JSONCell([]byte(`[1]`)),
}

func cellOf(field string, cells []realtime.Cell) func(*unstructured.Unstructured) realtime.Cell {
	return func(o *unstructured.Unstructured) realtime.Cell {
		i, _, _ := unstructured.NestedInt64(o.Object, "spec", field)
		return cells[i]
	}
}

func cellTerm(negated bool, id string, values ...string) realtime.FilterTerm {
	return realtime.FilterTerm{Field: realtime.FilterCell, Key: id, Values: values, Negated: negated}
}

// The counts and sums of cells always equal a recount of the rows, across
// random changes, bursts that rebuild, columns that come and go, and filters
// on the counted cells themselves.
func TestTalliesMatchARecount(t *testing.T) {
	bulk := bulkFloor
	bulkFloor = 48
	t.Cleanup(func() { bulkFloor = bulk })
	name := realtime.FilterTerm{Field: realtime.FilterName, Value: "web"}
	filters := []realtime.Filter{
		{},
		{Terms: []realtime.FilterTerm{name}},
		{Terms: []realtime.FilterTerm{cellTerm(false, phaseID, "Running", "")}},
		{Terms: []realtime.FilterTerm{cellTerm(true, phaseID, "Running"), name}},
		{Terms: []realtime.FilterTerm{cellTerm(false, phaseID, "Running", "Pending"), cellTerm(true, sizeID, "1")}},
		{Terms: []realtime.FilterTerm{cellTerm(false, sizeID, "1", "100m")}, CEL: "spec.n > 1"},
	}
	reqs := []realtime.FacetRequest{
		{Kind: realtime.FacetCell, Key: phaseID, Limit: 50}, {Kind: realtime.FacetCell, Key: phaseID, Prefix: "r", Limit: 1},
		{Kind: realtime.FacetCell, Key: sizeID, Limit: 3}, {Kind: realtime.FacetCell, Key: "nowhere", Limit: 3},
		{Kind: realtime.FacetNamespace, Limit: 5},
		{Kind: realtime.FacetItems, Key: phaseID, Limit: 4}, {Kind: realtime.FacetItems, Key: sizeID, Limit: 50}, {Kind: realtime.FacetItems, Key: "nowhere", Limit: 3},
	}
	sums := []realtime.SumRequest{
		{Key: sizeID}, {Key: "spec.n"}, {Key: phaseID}, {Key: "nowhere"},
		{Key: sizeID, By: phaseID, Limit: 3}, {Key: "spec.n", By: phaseID, Limit: 50}, {Key: phaseID, By: "spec.n", Limit: 5}, {Key: "spec.n", By: "nowhere", Limit: 5},
	}
	all := []string{"metadata.name", "spec.n", phaseID, sizeID}

	for seed := range uint64(6) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var views *Views
				f := realtimetest.NewViewsFixture(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
					views = New(context.Background(), deps.Stores, deps.Projector)
					return views
				})
				t.Cleanup(views.Close)
				f.Proj.DefineCEL("spec.n > 1", celGT1)
				f.Proj.DefineCEL("phase", cellOf("phase", phaseCells))
				f.Proj.DefineCEL("size", cellOf("size", sizeCells))
				f.Proj.SetColumns("core.v1.pods", all)
				store, _ := f.Acquire(realtimetest.Key(""))
				f.Live(realtimetest.Key(""))
				rng := rand.New(rand.NewPCG(seed, 7))
				var uids []string
				for i := range 200 {
					uids = append(uids, fmt.Sprintf("u%03d", i))
				}
				type open struct {
					q       realtime.Query
					v       realtime.View
					release func()
				}
				var live []open
				for step := range 80 {
					size := 1 + rng.IntN(8)
					if rng.IntN(8) == 0 {
						size = 100
					}
					f.Push(realtimetest.Key(""), func(s realtime.Sink) {
						for range size {
							u := uids[rng.IntN(len(uids))]
							if rng.IntN(5) == 0 {
								s.Delete(u, "")
								continue
							}
							o := realtimetest.Obj(u, []string{"a", "b"}[rng.IntN(2)], []string{"web", "db"}[rng.IntN(2)]+u[1:], fmt.Sprint(step*100+rng.IntN(100)), int64(rng.IntN(4)))
							testza.AssertNoError(t, unstructured.SetNestedField(o.Object, int64(rng.IntN(len(phaseCells))), "spec", "phase"))
							testza.AssertNoError(t, unstructured.SetNestedField(o.Object, int64(rng.IntN(len(sizeCells))), "spec", "size"))
							s.Upsert(o)
						}
					})
					switch rng.IntN(8) {
					case 0:
						f.Proj.SetColumns("core.v1.pods", [][]string{all, all[:3], all[:2], {"metadata.name", "spec.n", sizeID}}[rng.IntN(4)])
					case 1:
						time.Sleep(2 * tallyIdle)
					case 2:
						if len(live) > 0 {
							i := rng.IntN(len(live))
							live[i].release()
							live = slices.Delete(live, i, i+1)
						}
					}
					for len(live) < 4 {
						q := realtime.Query{Scope: pods(), Filter: filters[rng.IntN(len(filters))]}
						if rng.IntN(3) == 0 {
							q.Namespaces = []string{"a"}
						}
						v, release, err := f.Views.Acquire(context.Background(), q)
						testza.AssertNoError(t, err)
						live = append(live, open{q, v, release})
					}
					synctest.Wait()
					for _, o := range live {
						if rng.IntN(4) == 0 {
							continue
						}
						var scoped, rows []*realtime.Record
						for _, u := range uids {
							if r := store.Get(u); r != nil && (len(o.q.Namespaces) == 0 || slices.Contains(o.q.Namespaces, r.Namespace)) {
								scoped = append(scoped, r)
								if realtimetest.PassesBut(o.q.Filter, r, "") {
									rows = append(rows, r)
								}
							}
						}
						testza.AssertEqual(t, len(rows), o.v.Window(realtime.WindowRequest{}).Total, step, o.q)
						for i, got := range o.v.Facets(reqs) {
							of := scoped
							if reqs[i].Kind == realtime.FacetItems {
								of = rows
							}
							if reqs[i].Kind == realtime.FacetCell {
								of = slices.DeleteFunc(slices.Clone(scoped), func(r *realtime.Record) bool { return !realtimetest.PassesBut(o.q.Filter, r, reqs[i].Key) })
							}
							want := realtimetest.FacetsOf(of, reqs[i:i+1])[0]
							if len(want.Values) == 0 {
								want.Values, got.Values = nil, nil
							}
							if !reflect.DeepEqual(got, want) {
								t.Fatalf("step %d, %+v\ngot  %+v\nwant %+v", step, o.q, got, want)
							}
						}
						if got, want := o.v.Sums(sums), realtimetest.SumsOf(rows, sums); !reflect.DeepEqual(got, want) {
							t.Fatalf("step %d, %+v\ngot  %+v\nwant %+v", step, o.q, got, want)
						}
					}
				}
				for _, o := range live {
					o.release()
				}
			})
		})
	}
}

// A sum takes back exactly what it was given, whatever came in between.
func TestSumTakesBackWhatItWasGiven(t *testing.T) {
	var s exactSum
	add := func(d int, cells ...realtime.Cell) {
		for _, c := range cells {
			testza.AssertTrue(t, s.add(c, d))
		}
	}
	add(1, realtime.IntCell(3))
	big := []realtime.Cell{realtime.DoubleCell(1e300), realtime.DoubleCell(0.1), realtime.DoubleCell(-1e300), realtime.StringCell("1Gi"), realtime.StringCell("1n")}
	add(1, big...)
	testza.AssertEqual(t, realtime.DoubleCell(3+0.1+(1<<30)+1e-9), s.value())
	add(-1, big...)
	testza.AssertEqual(t, realtime.IntCell(3), s.value())
	add(1, realtime.StringCell("250m"), realtime.StringCell("250m"))
	testza.AssertEqual(t, realtime.StringCell("3500m"), s.value())
	add(1, realtime.IntCell(math.MaxInt64))
	add(-1, realtime.StringCell("250m"), realtime.StringCell("250m"))
	testza.AssertEqual(t, realtime.StringCell("9223372036854775810"), s.value(), "past int64 it stays exact")
}

func TestAColumnWithTooManyValuesIsNotListed(t *testing.T) {
	recs := make([]*realtime.Record, realtime.MaxFacetValues+1)
	for i := range recs {
		recs[i] = benchRecord(rand.New(rand.NewPCG(1, uint64(i))), i)
		recs[i].Cells = []realtime.Cell{realtime.StringCell(fmt.Sprint("v", i)), realtime.IntCell(1)}
	}
	req := []realtime.FacetRequest{{Kind: realtime.FacetCell, Key: "name", Limit: 2}}
	f := benchFamily(recs[1:], realtime.Sort{})
	m := &member{fam: f, all: true, built: true}
	res := m.Facets(req)[0]
	testza.AssertEqual(t, realtime.FacetRest{}, res.Rest)
	testza.AssertLen(t, res.Values, 2)

	f.move(nil, recs[0], []*member{m})
	res = m.Facets(req)[0]
	testza.AssertLen(t, res.Values, 0)
	testza.AssertTrue(t, res.Truncated)
	testza.AssertEqual(t, len(recs), res.Rows)
	testza.AssertEqual(t, realtime.FacetRest{Other: len(recs)}, res.Rest)
	f.move(recs[0], nil, []*member{m})
	testza.AssertEqual(t, realtime.FacetRest{Other: len(recs) - 1}, m.Facets(req)[0].Rest)
}

func TestTooManyGroupsAreNotListed(t *testing.T) {
	recs := make([]*realtime.Record, realtime.MaxFacetValues+1)
	for i := range recs {
		recs[i] = benchRecord(rand.New(rand.NewPCG(1, uint64(i))), i)
		recs[i].Cells = []realtime.Cell{realtime.StringCell(fmt.Sprint("v", i)), realtime.IntCell(int64(i))}
	}
	f := benchFamily(recs[1:], realtime.Sort{})
	m := &member{fam: f, all: true, built: true}
	req := []realtime.SumRequest{{Key: "n", By: "name", Limit: 2}}
	res := m.Sums(req)[0]
	last := int64(realtime.MaxFacetValues)
	testza.AssertEqual(t, []realtime.SumGroup{{Value: fmt.Sprint("v", last), Sum: realtime.IntCell(last)}, {Value: fmt.Sprint("v", last-1), Sum: realtime.IntCell(last - 1)}}, res.Groups)
	testza.AssertTrue(t, res.Truncated)
	f.move(nil, recs[0], []*member{m})
	testza.AssertEqual(t, realtime.SumResult{Rows: len(recs), Truncated: true, Rest: realtime.FacetRest{Other: len(recs)}}, m.Sums(req)[0])
	f.move(recs[0], nil, []*member{m})
	testza.AssertEqual(t, len(recs)-1, m.Sums(req)[0].Rest.Other)
}

// What was asked for once is not kept up for ever, and what a reader follows
// is, however rarely the View changes.
func TestATallyNobodyReadsIsDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		recs := benchRecords(100)
		f := benchFamily(recs, realtime.Sort{})
		m := &member{fam: f, all: true, built: true}
		members := []*member{m}
		req := []realtime.FacetRequest{{Kind: realtime.FacetCell, Key: "n", Limit: 2}}
		change := func() {
			nw := *f.scoped[recs[0].UID]
			nw.Version++
			f.apply([]realtime.Change{{Old: f.scoped[nw.UID], New: &nw}}, members)
		}
		testza.AssertLen(t, f.tallies, 0)
		m.Facets(req)
		first := f.tallies[tallyKey{realtime.FacetCell, "n", ""}]
		for range 2 * tallyMissed {
			time.Sleep(tallyIdle)
			change()
			m.Facets(req)
		}
		testza.AssertTrue(t, f.tallies[first.k] == first)
		time.Sleep(2 * tallyIdle)
		for range tallyMissed {
			change()
		}
		testza.AssertLen(t, f.tallies, 1)
		change()
		testza.AssertLen(t, f.tallies, 0)
	})
}

// A filter by a column's value says what it waits for, and that there is no
// such column (a plugin that is gone), until there is.
func TestCellFilterStates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := fixture(t)
		f.Proj.SetColumns("core.v1.pods", []string{"metadata.name"})
		f.Acquire(realtimetest.Key(""))
		f.Live(realtimetest.Key(""), [4]string{"b", "ns", "b", "1"})
		v, release := f.View(realtime.Query{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{cellTerm(false, "spec.n", "0")}}})
		defer release()
		synctest.Wait()
		testza.AssertEqual(t, realtime.StateInvalidQuery, v.Status().State)
		testza.AssertEqual(t, `there is no column "spec.n"`, v.Status().Message)
		testza.AssertEqual(t, 0, v.Window(realtime.WindowRequest{}).Total)

		open := f.Proj.Gate("b")
		f.Proj.SetColumns("core.v1.pods", realtimetest.DefaultColumns)
		synctest.Wait()
		testza.AssertEqual(t, realtime.StateSyncing, v.Status().State)
		testza.AssertEqual(t, 0, v.Window(realtime.WindowRequest{}).Total)
		testza.AssertEqual(t, realtime.FacetRest{Pending: 1}, v.Facets([]realtime.FacetRequest{{Kind: realtime.FacetCell, Key: "spec.n", Limit: 1}})[0].Rest)
		open()
		synctest.Wait()
		testza.AssertEqual(t, realtime.StateLive, v.Status().State)
		testza.AssertEqual(t, 1, v.Window(realtime.WindowRequest{}).Total)
	})
}

// What a filter compares a constant with may be a cell of its own, which nobody
// else has to ask for.
func TestACellFilterAsksForItsCell(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := fixture(t)
		f.Proj.DefineCEL("phase", cellOf("phase", phaseCells))
		f.Acquire(realtimetest.Key(""))
		f.Live(realtimetest.Key(""), [4]string{"b", "ns", "b", "1"})
		v, release := f.View(realtime.Query{Scope: pods(), Filter: realtime.Filter{Terms: []realtime.FilterTerm{cellTerm(false, phaseID, "Running", "a")}}})
		synctest.Wait()
		testza.AssertEqual(t, realtime.StateLive, v.Status().State)
		testza.AssertEqual(t, 1, v.Window(realtime.WindowRequest{}).Total)
		testza.AssertEqual(t, 1, f.Proj.Required("core.v1.pods", phaseID))
		release()
	})
}
