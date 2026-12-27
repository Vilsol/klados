package view

import (
	"math"
	"slices"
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
	// The filter's conditions on cells: its CEL and its FilterCell terms.
	conds []cellCond
	// all is set for a member without a filter, which reads the base order.
	all        bool
	lowered    []string
	reqErr     error
	releaseReq func()

	// Guarded by Views.mu. idle runs while refs is zero within the grace.
	refs      int
	idle      *time.Timer
	idleSince time.Time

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
	// What was asked for of the rows the filter lets through.
	tallies tallies

	subs notifier

	// The last window served with rows, for backfill focus: its offset in
	// the high 32 bits, its limit in the low; 0 for none.
	lastWindow atomic.Uint64
}

// cellCond is a condition of a filter on one cell.
type cellCond struct {
	id string
	// The FilterCell term; nil for the filter's CEL, which must be true.
	term *realtime.FilterTerm
	// Guarded as built is.
	def cellDef
}

func (c *cellCond) holds(cell realtime.Cell) bool {
	if c.term != nil {
		// normalFilter sorted them; there may be hundreds.
		v, ok := cell.FacetValue()
		if ok {
			_, ok = slices.BinarySearch(c.term.Values, v)
		}
		return ok != c.term.Negated
	}
	return cell.Kind() == realtime.CellBool && cell.Bool()
}

// check reports whether r meets c, and why that is not known yet.
func (c *cellCond) check(r *realtime.Record) (bool, pendKind) {
	i, has := r.Columns.Index(c.id)
	if !has || i >= len(r.Cells) {
		if c.def.has {
			return false, pendBackfill
		}
		return false, pendNone
	}
	cell := r.Cells[i]
	switch {
	case cell.Kind() == realtime.CellPending:
		if r.MetadataOnly {
			return false, pendDetails
		}
		return false, pendBackfill
	case c.def.superseded(r.Columns, i):
		// Kept where its old value put it, so an index never loses a row it
		// still holds, but counted.
		return c.holds(cell), pendBackfill
	default:
		return c.holds(cell), pendNone
	}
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
	// A cell of the filter pending for a backfill, or for details.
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
	m.conditions()
	var cel []string
	for _, c := range m.conds {
		if realtime.IsCELCellID(c.id) {
			cel = append(cel, c.id)
		}
	}
	if len(cel) > 0 {
		m.releaseReq, m.reqErr = f.views.proj.Require(f.scope.GVR, cel)
	}
	return m
}

func (m *member) conditions() {
	for i := range m.filter.Terms {
		if t := &m.filter.Terms[i]; t.Field == realtime.FilterCell {
			m.conds = append(m.conds, cellCond{id: t.Key, term: t})
		}
	}
	if m.filter.CEL != "" {
		m.conds = append(m.conds, cellCond{id: realtime.CELCellID(m.filter.CEL)})
	}
}

// filtersOn reports whether the filter has terms on the cell id.
func (m *member) filtersOn(id string) bool {
	return slices.ContainsFunc(m.conds, func(c cellCond) bool { return c.term != nil && c.id == id })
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
// when a cell it is about is still to be computed. The filter's terms on the
// cell but ("" for none) are left out.
func (m *member) matches(r *realtime.Record, but string) (bool, pendKind) {
	for i, t := range m.filter.Terms {
		switch {
		case t.Field == realtime.FilterCell:
		case t.Field == realtime.FilterName:
			// FilterTerm.Matches, with the term lowered once per member.
			if strings.Contains(strings.ToLower(r.Name), m.lowered[i]) == t.Negated {
				return false, pendNone
			}
		case !t.Matches(r):
			return false, pendNone
		}
	}
	all, wait := true, pendNone
	for i := range m.conds {
		c := &m.conds[i]
		if but != "" && c.term != nil && c.id == but {
			continue
		}
		ok, p := c.check(r)
		if !ok && p == pendNone {
			return false, pendNone
		}
		all = all && ok
		if wait == pendNone {
			wait = p
		}
	}
	return all, wait
}

// check is matches with what r adds to the member's counts.
func (m *member) check(r *realtime.Record) (bool, counts) {
	ok, p := m.matches(r, "")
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
	if m.fam.out != nil {
		m.fam.lookedAt()
	}
	m.fam.mu.RLock()
	defer m.fam.mu.RUnlock()
	o := m.order()
	res := realtime.WindowResult{Version: m.version, Total: o.Len(), Offset: max(0, req.Offset), Provisional: o != nil && m.fam.provisional,
		Reading: m.fam.reading, Trouble: m.fam.trouble}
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
	keys := make([]tallyKey, len(reqs))
	for i, req := range reqs {
		keys[i].kind = req.Kind
		switch req.Kind {
		case realtime.FacetLabelValue, realtime.FacetAnnotationValue, realtime.FacetCell, realtime.FacetItems:
			keys[i].key = req.Key
		}
	}
	out := make([]realtime.FacetResult, len(reqs))
	m.read(keys, func(i int, t *tally) { out[i] = t.result(reqs[i]) })
	return out
}

func (m *member) Sums(reqs []realtime.SumRequest) []realtime.SumResult {
	keys := make([]tallyKey, len(reqs))
	for i, req := range reqs {
		keys[i] = tallyKey{kind: tallySum, key: req.Key, by: req.By}
	}
	out := make([]realtime.SumResult, len(reqs))
	m.read(keys, func(i int, t *tally) { out[i] = t.sums(reqs[i]) })
	return out
}

// read calls fn with the tally of each key, building those there are not.
func (m *member) read(keys []tallyKey, fn func(i int, t *tally)) {
	f := m.fam
	now := time.Now()
	missing := func() bool {
		f.mu.RLock()
		defer f.mu.RUnlock()
		return slices.ContainsFunc(keys, func(k tallyKey) bool { return (*m.talliesOf(k))[k] == nil })
	}()
	if missing {
		// The first request scans the rows once, on every core and under the
		// write lock (readers wait for it, once); the family goroutine keeps
		// the tally current from then on.
		func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, k := range keys {
				if ts := m.talliesOf(k); (*ts)[k] == nil {
					t := m.tally(k, f.base, m.order())
					t.lastRead.Store(now.UnixNano())
					ts.insert(t)
				}
			}
		}()
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	for i, k := range keys {
		t := (*m.talliesOf(k))[k]
		if t == nil {
			// Evicted by a concurrent request for many others.
			t = m.tally(k, f.base, m.order())
		}
		t.lastRead.Store(now.UnixNano())
		t.missed.Store(0)
		fn(i, t)
	}
	if f.d != nil {
		f.logf("rt.view.facets", "member", m.key, "requests", len(keys), "computed", missing, "facets_ms", realtime.Ms(time.Since(now)))
	}
}

// talliesOf is where the tally for k is kept: with the family, whose scope it
// is over, or with the member, over its rows. The family lock must be held,
// as for tally.
func (m *member) talliesOf(k tallyKey) *tallies {
	if k.ofCell() && !m.all {
		return &m.tallies
	}
	return &m.fam.tallies
}

// tally counts k, where base is the family's order and own the member's.
func (m *member) tally(k tallyKey, base, own *order) *tally {
	f := m.fam
	if m.talliesOf(k) == &f.tallies {
		return tallyOf(k, base, f.lastCols, nil)
	}
	if k.kind == realtime.FacetCell && m.filtersOn(k.key) {
		return tallyOf(k, base, f.lastCols, func(r *realtime.Record) bool {
			ok, _ := m.matches(r, k.key)
			return ok
		})
	}
	return tallyOf(k, own, f.lastCols, nil)
}

// retally follows the change of old to nw, which the member had and has when
// had and has say so.
func (m *member) retally(old, nw *realtime.Record, had, has bool) {
	for k, t := range m.tallies {
		h, s := had, has
		if k.kind == realtime.FacetCell && m.filtersOn(k.key) {
			h, s = false, false
			if old != nil {
				h, _ = m.matches(old, k.key)
			}
			if nw != nil {
				s, _ = m.matches(nw, k.key)
			}
		}
		o, n := old, nw
		if !h {
			o = nil
		}
		if !s {
			n = nil
		}
		t.replace(o, n)
	}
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
