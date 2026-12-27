// Package realtimetest is the shared test kit of the realtime engine:
// scripted Views and Topics for driving Sessions (this file); fakes for the
// Projector, ClusterInfo and Sources; reference implementations of Stores,
// Views and Objects; and the conformance suites every implementation must
// pass (RunStoresConformance, RunViewsConformance, RunObjectsConformance).
package realtimetest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/klados/internal/realtime"
)

// Columns is the column set every fake Record carries: "name" and "n".
var Columns = realtime.NewColumnSet(1, []string{"name", "n"})

// Rec builds a fake Record. version must increase on every change of uid.
func Rec(uid, name string, n int64, version uint64) *realtime.Record {
	return &realtime.Record{
		UID:       uid,
		Namespace: "default",
		Name:      name,
		Version:   version,
		Columns:   Columns,
		Cells:     []realtime.Cell{realtime.StringCell(name), realtime.IntCell(n)},
		Object:    realtime.Plain(fmt.Appendf(nil, `{"metadata":{"name":%q,"uid":%q}}`, name, uid)),
	}
}

// Views hands out one View per GVR, but to queries that have their own; tests
// script them through View(gvr) and ViewFor(query).
type Views struct {
	mu       sync.Mutex
	views    map[string]*View // by GVR, or by query
	acquired map[string]int
	held     map[string][]realtime.Query // by query
	// Err, when set, fails every Acquire.
	Err error
}

func NewViews() *Views {
	return &Views{views: map[string]*View{}, acquired: map[string]int{}, held: map[string][]realtime.Query{}}
}

func (v *Views) View(gvr string) *View {
	v.mu.Lock()
	defer v.mu.Unlock()
	view := v.views[gvr]
	if view == nil {
		view = NewView()
		v.views[gvr] = view
	}
	return view
}

// ViewFor is the View of exactly that query from now on.
func (v *Views) ViewFor(q realtime.Query) *View { return v.View(queryKey(q)) }

func queryKey(q realtime.Query) string { return fmt.Sprintf("%#v", q) }

// Queries are the queries somebody holds, each once.
func (v *Views) Queries() []realtime.Query {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []realtime.Query
	for _, key := range slices.Sorted(maps.Keys(v.held)) {
		out = append(out, v.held[key][0])
	}
	return out
}

// Acquired is the number of unreleased Acquire calls for gvr.
func (v *Views) Acquired(gvr string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.acquired[gvr]
}

func (v *Views) Acquire(_ context.Context, q realtime.Query) (realtime.View, func(), error) {
	if v.Err != nil {
		return nil, nil, v.Err
	}
	key := queryKey(q)
	v.mu.Lock()
	view := v.views[key]
	v.acquired[q.GVR]++
	v.held[key] = append(v.held[key], q)
	v.mu.Unlock()
	if view == nil {
		view = v.View(q.GVR)
	}
	var once sync.Once
	return view, func() {
		once.Do(func() {
			v.mu.Lock()
			v.acquired[q.GVR]--
			if v.held[key] = v.held[key][1:]; len(v.held[key]) == 0 {
				delete(v.held, key)
			}
			v.mu.Unlock()
		})
	}, nil
}

// View is an ordered list of Records the test replaces wholesale.
type View struct {
	windows     atomic.Int64
	upgrades    atomic.Int64
	mu          sync.Mutex
	records     []*realtime.Record
	status      realtime.Status
	provisional bool
	version     uint64
	subs        map[int]func()
	nextSub     int
	asked       map[string]bool
	reading     *realtime.Reading
	trouble     string
}

// Asked lists the cells somebody counted or added up.
func (v *View) Asked() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Sorted(maps.Keys(v.asked))
}

func NewView() *View {
	return &View{status: realtime.Status{State: realtime.StateLive}, subs: map[int]func(){}, asked: map[string]bool{}}
}

// Set replaces the ordered rows and notifies subscribers.
func (v *View) Set(records ...*realtime.Record) {
	v.mu.Lock()
	v.records = slices.Clone(records)
	v.version++
	subs := v.callbacks()
	v.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

func (v *View) SetStatus(st realtime.Status) {
	v.mu.Lock()
	v.status = st
	v.version++
	subs := v.callbacks()
	v.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

// SetProvisional sets WindowResult.Provisional and notifies subscribers.
func (v *View) SetProvisional(p bool) {
	v.mu.Lock()
	v.provisional = p
	v.version++
	subs := v.callbacks()
	v.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

// SetReading sets WindowResult.Reading and Trouble and notifies subscribers.
func (v *View) SetReading(r *realtime.Reading, trouble string) {
	v.mu.Lock()
	v.reading, v.trouble = r, trouble
	v.version++
	subs := v.callbacks()
	v.mu.Unlock()
	for _, fn := range subs {
		fn()
	}
}

func (v *View) callbacks() []func() {
	out := make([]func(), 0, len(v.subs))
	for _, fn := range v.subs {
		out = append(out, fn)
	}
	return out
}

// Subscribers is the number of live Subscribe registrations.
func (v *View) Subscribers() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.subs)
}

func (v *View) Version() uint64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.version
}

func (v *View) Status() realtime.Status {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.status
}

// WindowCalls counts Window calls.
func (v *View) WindowCalls() int64 { return v.windows.Load() }

func (v *View) Upgrade() { v.upgrades.Add(1) }

// Upgrades counts Upgrade calls.
func (v *View) Upgrades() int64 { return v.upgrades.Load() }

func (v *View) Window(req realtime.WindowRequest) realtime.WindowResult {
	v.windows.Add(1)
	v.mu.Lock()
	defer v.mu.Unlock()
	res := realtime.WindowResult{Version: v.version, Total: len(v.records), Offset: req.Offset, Provisional: v.provisional, Reading: v.reading, Trouble: v.trouble}
	for _, a := range req.Anchors {
		i := slices.IndexFunc(v.records, func(r *realtime.Record) bool { return r.UID == a.UID })
		if i >= 0 {
			res.Offset = max(0, i-a.Pos)
			res.AnchorUID = a.UID
			break
		}
	}
	if res.Offset < len(v.records) {
		res.Records = slices.Clone(v.records[res.Offset:min(len(v.records), res.Offset+req.Limit)])
	}
	return res
}

func (v *View) Keys(offset, limit int) ([]realtime.ObjectKey, int, uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	end := len(v.records)
	if limit > 0 {
		end = min(end, offset+limit)
	}
	var keys []realtime.ObjectKey
	for _, r := range v.records[min(offset, end):end] {
		keys = append(keys, realtime.ObjectKey{UID: r.UID, Namespace: r.Namespace, Name: r.Name})
	}
	return keys, len(v.records), v.version
}

func (v *View) Get(uid string) *realtime.Record {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, r := range v.records {
		if r.UID == uid {
			return r
		}
	}
	return nil
}

func (v *View) Facets(reqs []realtime.FacetRequest) []realtime.FacetResult {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]realtime.FacetResult, len(reqs))
	for i, req := range reqs {
		out[i] = realtime.FacetResult{Kind: req.Kind, Key: req.Key}
		if req.Kind == realtime.FacetCell || req.Kind == realtime.FacetItems {
			v.asked[req.Key] = true
			out[i] = FacetsOf(v.records, reqs[i:i+1])[0]
		}
		if req.Kind == realtime.FacetNamespace {
			counts := map[string]int{}
			for _, r := range v.records {
				if strings.HasPrefix(strings.ToLower(r.Namespace), strings.ToLower(req.Prefix)) {
					counts[r.Namespace]++
				}
			}
			for value, n := range counts {
				out[i].Values = append(out[i].Values, realtime.FacetValue{Value: value, Count: n})
			}
		}
	}
	return out
}

func (v *View) Sums(reqs []realtime.SumRequest) []realtime.SumResult {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, req := range reqs {
		v.asked[req.Key] = true
		if req.By != "" {
			v.asked[req.By] = true
		}
	}
	return SumsOf(v.records, reqs)
}

func (v *View) Subscribe(fn func()) func() {
	v.mu.Lock()
	defer v.mu.Unlock()
	id := v.nextSub
	v.nextSub++
	v.subs[id] = fn
	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		delete(v.subs, id)
	}
}

// Topics is an in-memory bus.
type Topics struct {
	mu   sync.Mutex
	subs map[int]topicSub
	next int
}

type topicSub struct {
	names []string
	fn    func(realtime.TopicEvent)
}

func NewTopics() *Topics { return &Topics{subs: map[int]topicSub{}} }

func (t *Topics) Subscribe(names []string, fn func(realtime.TopicEvent)) func() {
	t.mu.Lock()
	defer t.mu.Unlock()
	id := t.next
	t.next++
	t.subs[id] = topicSub{names: slices.Clone(names), fn: fn}
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		delete(t.subs, id)
	}
}

func (t *Topics) Publish(name string, payload []byte) {
	t.mu.Lock()
	var fns []func(realtime.TopicEvent)
	for _, sub := range t.subs {
		if slices.Contains(sub.names, name) {
			fns = append(fns, sub.fn)
		}
	}
	t.mu.Unlock()
	for _, fn := range fns {
		fn(realtime.TopicEvent{Name: name, Payload: payload})
	}
}
