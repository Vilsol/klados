package view

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
)

// member is one shared realtime.View: a family plus a filter.
type member struct {
	fam    *family
	key    string
	filter realtime.Filter
	celID  string
	// all is set for a member without a filter, which reads the base order.
	all        bool
	lowered    []string
	reqErr     error
	releaseReq func()

	// Guarded by Views.mu. idle runs while refs is zero within the grace.
	refs      int
	idle      *time.Timer
	idleSince time.Time

	// Owned by the family goroutine.
	celDef cellDef
	// The member's own demand (View.Upgrade, or its CEL filter waiting for
	// details): the family upgrades every Store it binds.
	demanded atomic.Bool

	// Guarded by the family lock; written only by the family goroutine.
	built   bool
	changed bool
	idx     *order
	pend    counts
	version uint64
	status  realtime.Status

	subs notifier

	// The last window served with rows, for backfill focus: its offset in
	// the high 32 bits, its limit in the low; 0 for none.
	lastWindow atomic.Uint64
}

// pendKind says why a cell a View reads is not known yet.
type pendKind uint8

const (
	pendNone pendKind = iota
	// A backfill is computing it.
	pendBackfill
	// A metadata Record waits for details (Record.MetadataOnly).
	pendDetails
)

// counts are a member's Records held back by pending cells.
type counts struct {
	// CEL cell pending for a backfill, or for details.
	cel, celDetails int
	// Matching Records whose sort cell is pending for details.
	sortDetails int
}

func (c counts) add(o counts) counts {
	return counts{c.cel + o.cel, c.celDetails + o.celDetails, c.sortDetails + o.sortDetails}
}

func (c counts) sub(o counts) counts {
	return counts{c.cel - o.cel, c.celDetails - o.celDetails, c.sortDetails - o.sortDetails}
}

var _ realtime.View = (*member)(nil)

func newMember(f *family, filter realtime.Filter, key string) *member {
	// Syncing until the family has built it: a Session that reads Status
	// at once must not forward an unspecified state.
	m := &member{fam: f, key: key, filter: filter, all: len(filter.Terms) == 0 && filter.CEL == "",
		status: realtime.Status{State: realtime.StateSyncing, Since: time.Now()}}
	m.lower()
	if filter.CEL != "" {
		m.celID = realtime.CELCellID(filter.CEL)
		m.releaseReq, m.reqErr = f.views.proj.Require(f.scope.GVR, []string{m.celID})
	}
	return m
}

func (m *member) lower() {
	m.lowered = make([]string, len(m.filter.Terms))
	for i, t := range m.filter.Terms {
		m.lowered[i] = strings.ToLower(t.Value)
	}
}

func (m *member) release() {
	if m.releaseReq != nil {
		m.releaseReq()
	}
}

// matches reports whether r passes the filter, and why that is not known yet
// when its CEL cell is still to be computed.
func (m *member) matches(r *realtime.Record) (bool, pendKind) {
	for i, t := range m.filter.Terms {
		if t.Field == realtime.FilterName {
			// FilterTerm.Matches, with the term lowered once per member.
			if strings.Contains(strings.ToLower(r.Name), m.lowered[i]) == t.Negated {
				return false, pendNone
			}
		} else if !t.Matches(r) {
			return false, pendNone
		}
	}
	if m.celID == "" {
		return true, pendNone
	}
	i, has := r.Columns.Index(m.celID)
	if !has || i >= len(r.Cells) {
		if m.celDef.has {
			return false, pendBackfill
		}
		return false, pendNone
	}
	c := r.Cells[i]
	switch {
	case c.Kind() == realtime.CellPending:
		if r.MetadataOnly {
			return false, pendDetails
		}
		return false, pendBackfill
	case m.celDef.superseded(r.Columns, i):
		// Kept where its old value put it, so an index never loses a row it
		// still holds, but counted.
		return c.Kind() == realtime.CellBool && c.Bool(), pendBackfill
	default:
		return c.Kind() == realtime.CellBool && c.Bool(), pendNone
	}
}

// check is matches with what r adds to the member's counts.
func (m *member) check(r *realtime.Record) (bool, counts) {
	ok, p := m.matches(r)
	var c counts
	switch p {
	case pendBackfill:
		c.cel = 1
	case pendDetails:
		c.celDetails = 1
	}
	if ok && r.MetadataOnly && m.fam.sortState(r) == pendDetails {
		c.sortDetails = 1
	}
	return ok, c
}

// filterFrom builds the member's order from entries sorted by s.
func (m *member) filterFrom(chunks [][]entry, n int, s sorter) (*order, counts) {
	sel, pending := filterChunks(chunks, n, func(e *entry) (bool, counts) { return m.check(e.rec) })
	idx := newOrder(s)
	idx.build(sel)
	return idx, pending
}

// order is the member's current order; the family lock must be held.
func (m *member) order() *order {
	switch {
	case !m.built || m.reqErr != nil:
		return nil
	case m.all:
		return m.fam.base
	default:
		return m.idx
	}
}

func (m *member) Version() uint64 {
	m.fam.mu.RLock()
	defer m.fam.mu.RUnlock()
	return m.version
}

func (m *member) Status() realtime.Status {
	m.fam.mu.RLock()
	defer m.fam.mu.RUnlock()
	return m.status
}

// lookup returns the position of uid in o; family lock held.
func (m *member) lookup(o *order, uid string) (int, *realtime.Record, bool) {
	r := m.fam.scoped[uid]
	if r == nil || o == nil {
		return 0, nil, false
	}
	e := o.s.entry(r)
	i, ok := o.rank(&e)
	return i, r, ok
}

func (m *member) Window(req realtime.WindowRequest) realtime.WindowResult {
	m.fam.mu.RLock()
	defer m.fam.mu.RUnlock()
	o := m.order()
	res := realtime.WindowResult{Version: m.version, Total: o.Len(), Offset: max(0, req.Offset), Provisional: o != nil && m.fam.provisional}
	for _, a := range req.Anchors {
		if i, _, ok := m.lookup(o, a.UID); ok {
			res.Offset = max(0, i-a.Pos)
			res.AnchorUID = a.UID
			break
		}
	}
	if res.Offset < res.Total && req.Limit > 0 {
		res.Records = o.appendRange(make([]*realtime.Record, 0, min(req.Limit, res.Total-res.Offset)), res.Offset, req.Limit)
		m.lastWindow.Store(uint64(min(res.Offset, math.MaxUint32))<<32 | uint64(min(req.Limit, math.MaxUint32)))
		m.fam.focusStale(res.Records)
	}
	return res
}

func (m *member) Keys(offset, limit int) ([]realtime.ObjectKey, int, uint64) {
	m.fam.mu.RLock()
	defer m.fam.mu.RUnlock()
	o := m.order()
	total := o.Len()
	offset = max(0, offset)
	end := total
	if limit > 0 {
		end = min(end, offset+limit)
	}
	if offset >= end {
		return nil, total, m.version
	}
	recs := o.appendRange(make([]*realtime.Record, 0, end-offset), offset, end-offset)
	keys := make([]realtime.ObjectKey, len(recs))
	for i, r := range recs {
		keys[i] = realtime.ObjectKey{UID: r.UID, Namespace: r.Namespace, Name: r.Name}
	}
	return keys, total, m.version
}

func (m *member) Get(uid string) *realtime.Record {
	m.fam.mu.RLock()
	defer m.fam.mu.RUnlock()
	_, r, ok := m.lookup(m.order(), uid)
	if !ok {
		return nil
	}
	return r
}

func (m *member) Facets(reqs []realtime.FacetRequest) []realtime.FacetResult {
	f := m.fam
	keys := make([]facetKey, len(reqs))
	for i, req := range reqs {
		keys[i] = facetKey{kind: req.Kind}
		if req.Kind == realtime.FacetLabelValue || req.Kind == realtime.FacetAnnotationValue {
			keys[i].key = req.Key
		}
	}
	var t time.Time
	if f.d != nil {
		t = time.Now()
	}
	f.mu.RLock()
	missing := false
	for _, k := range keys {
		missing = missing || f.facets.tables[k] == nil
	}
	if f.d != nil {
		defer func() {
			f.logf("rt.view.facets", "member", m.key, "requests", len(reqs), "computed", missing, "facets_ms", realtime.Ms(time.Since(t)))
		}()
	}
	if missing {
		// The first request for a facet scans the scope once, on every core
		// and under the write lock (readers wait for it, once); the family
		// goroutine keeps the table current from then on.
		f.mu.RUnlock()
		f.mu.Lock()
		for _, k := range keys {
			if f.facets.tables[k] == nil {
				f.facets.insert(k, countFacet(k, f.base))
			}
		}
		f.mu.Unlock()
		f.mu.RLock()
	}
	defer f.mu.RUnlock()
	out := make([]realtime.FacetResult, len(reqs))
	now := f.facets.clock.Add(1)
	for i, req := range reqs {
		t := f.facets.tables[keys[i]]
		if t == nil {
			// Evicted by a concurrent request for many other facets.
			t = countFacet(keys[i], f.base)
		}
		t.lastUsed.Store(now)
		out[i] = t.result(req)
	}
	return out
}

func (m *member) Subscribe(fn func()) func() { return m.subs.subscribe(fn) }

// Upgrade makes the family upgrade every Store of its Coverage, now and on
// every later binding.
func (m *member) Upgrade() {
	m.demanded.Store(true)
	m.fam.poke()
}

// notifier calls subscribers by the package rules: only the family goroutine
// notifies, so calls are serialised; cancel never waits and may run inside a
// callback, and a notification that already picked a subscriber may still
// reach it once.
type notifier struct {
	mu   sync.Mutex
	subs map[int]*subscriber
	next int
}

type subscriber struct {
	fn   func()
	dead atomic.Bool
}

func (n *notifier) subscribe(fn func()) func() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.subs == nil {
		n.subs = map[int]*subscriber{}
	}
	id := n.next
	n.next++
	s := &subscriber{fn: fn}
	n.subs[id] = s
	return func() {
		s.dead.Store(true)
		n.mu.Lock()
		delete(n.subs, id)
		n.mu.Unlock()
	}
}

func (n *notifier) notify() {
	n.mu.Lock()
	subs := make([]*subscriber, 0, len(n.subs))
	for _, s := range n.subs {
		subs = append(subs, s)
	}
	n.mu.Unlock()
	for _, s := range subs {
		if !s.dead.Load() {
			s.fn()
		}
	}
}
