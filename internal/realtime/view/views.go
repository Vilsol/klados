// Package view implements realtime.Views: incremental ordered indexes over
// the Stores of a Coverage (docs/REALTIME_REDESIGN.md, section 6.8).
//
// Views with the same normalised scope and sort form a family. A family owns
// one goroutine, the subscriptions to its Stores, the scoped Records, the
// base order (every scoped Record, sorted) and the tallies of its facets; each
// member adds a filter and, unless it has none, its own order and the tallies
// of the cells of its rows. A Store change costs
// O(log n) per family plus O(log n) per member it matches. A new filter on an
// existing family is built by one ordered scan of the base, or of a member
// whose filter it narrows (typing more of a name), with no sorting.
package view

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// Views is the realtime.Views of the app.
type Views struct {
	ctx    context.Context
	stores realtime.Stores
	proj   realtime.Projector
	opts   Options

	// mu guards families and every family's members, reference counts and
	// members' idle timers. It is never held while calling Stores, the
	// Projector or a family lock.
	mu       sync.Mutex
	families map[string]*family
	closed   bool
	// running counts family goroutines, including those of families already
	// closed and still finishing a step.
	running sync.WaitGroup

	// Debug logging is on (section 21).
	dbg     bool
	nextFam atomic.Uint64
}

var _ realtime.Views = (*Views)(nil)

type Options struct {
	// Grace keeps a View nobody references, with its index, its family and
	// their Store references, for this long, so going back to a list reuses
	// the index instead of rebuilding it. Zero closes it at once.
	Grace time.Duration
	// How many unreferenced Views wait out their grace at once; past it the
	// one released longest ago closes early. Zero takes DefaultMaxIdle.
	MaxIdle int
	// Outside has columns to sort by that Records do not have; may be nil.
	Outside realtime.Outside
}

// DefaultMaxIdle bounds the Views kept in their grace. Each holds its family
// and, through the family's Coverage, Stores and their API watches.
const DefaultMaxIdle = 16

func New(ctx context.Context, stores realtime.Stores, proj realtime.Projector) *Views {
	return NewWithOptions(ctx, stores, proj, Options{})
}

func NewWithOptions(ctx context.Context, stores realtime.Stores, proj realtime.Projector, opts Options) *Views {
	if opts.MaxIdle <= 0 {
		opts.MaxIdle = DefaultMaxIdle
	}
	return &Views{ctx: ctx, stores: stores, proj: proj, opts: opts, families: map[string]*family{}, dbg: realtime.DebugEnabled(ctx)}
}

// Close stops every family, including those still referenced, and waits for
// every family goroutine, also of families closed before.
func (v *Views) Close() {
	v.mu.Lock()
	v.closed = true
	list := slices.Collect(maps.Values(v.families))
	v.families = map[string]*family{}
	for _, fam := range list {
		for _, m := range fam.members {
			if m.idle != nil {
				m.idle.Stop()
				m.idle = nil
			}
		}
	}
	v.mu.Unlock()
	for _, fam := range list {
		fam.close()
	}
	v.running.Wait()
}

func scopeKey(s realtime.Scope, sort realtime.Sort) string {
	return fmt.Sprintf("%q|%q|%q|%q|%q|%t", s.Context, s.GVR, s.Namespaces, s.FieldSelector, sort.ColumnID, sort.Descending)
}

// normalFilter sorts and de-duplicates the terms, which are ANDed, so equal
// filters share a member.
func normalFilter(f realtime.Filter) (realtime.Filter, string) {
	terms := slices.Clone(f.Terms)
	for i := range terms {
		terms[i].Values = slices.Compact(slices.Sorted(slices.Values(terms[i].Values)))
	}
	slices.SortFunc(terms, func(a, b realtime.FilterTerm) int {
		return cmp.Or(cmp.Compare(a.Field, b.Field), strings.Compare(a.Value, b.Value), strings.Compare(a.Key, b.Key),
			slices.Compare(a.Values, b.Values), cmp.Compare(btoi(a.Negated), btoi(b.Negated)))
	})
	terms = slices.CompactFunc(terms, sameTerm)
	if len(terms) == 0 {
		terms = nil
	}
	var key strings.Builder
	for _, t := range terms {
		fmt.Fprintf(&key, "%d %t %q %q %q|", t.Field, t.Negated, t.Value, t.Key, t.Values)
	}
	fmt.Fprintf(&key, "%q", f.CEL)
	return realtime.Filter{Terms: terms, CEL: f.CEL}, key.String()
}

func sameTerm(a, b realtime.FilterTerm) bool {
	return a.Field == b.Field && a.Value == b.Value && a.Negated == b.Negated && a.Key == b.Key && slices.Equal(a.Values, b.Values)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (v *Views) Acquire(ctx context.Context, q realtime.Query) (realtime.View, func(), error) {
	scope := v.stores.Normalize(q.Scope)
	fkey := scopeKey(scope, q.Sort)
	filter, mkey := normalFilter(q.Filter)
	for {
		v.mu.Lock()
		fam := v.families[fkey]
		if fam != nil {
			if m := fam.members[mkey]; m != nil {
				return v.take(ctx, fam, m, false)
			}
		}
		v.mu.Unlock()

		if fam == nil {
			created, err := v.newFamily(ctx, scope, q.Sort, fkey)
			if err != nil {
				return nil, nil, err
			}
			v.mu.Lock()
			won := v.families[fkey] == nil
			if won {
				v.families[fkey] = created
			}
			v.mu.Unlock()
			if won {
				created.start()
			} else {
				created.discard()
			}
			continue
		}

		m := newMember(fam, filter, mkey)
		v.mu.Lock()
		if v.families[fkey] == fam && fam.members[mkey] == nil {
			fam.members[mkey] = m
			fam.publishMembers()
			return v.take(ctx, fam, m, true)
		}
		v.mu.Unlock()
		m.release()
	}
}

// take adds a reference to m. Views.mu held; take unlocks it. ctx carries
// the logger of the caller (a Session's ids), fresh says m is new.
func (v *Views) take(ctx context.Context, fam *family, m *member, fresh bool) (realtime.View, func(), error) {
	m.refs++
	fam.refs++
	warm := m.idle != nil
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	refs, famRefs := m.refs, fam.refs
	v.mu.Unlock()
	if fam.d != nil {
		st := m.Status()
		slox.Debug(ctx, "rt.view.acquire", "fam", fam.d.id, "member", m.key, "new_member", fresh, "warm", warm, "refs", refs,
			"family_refs", famRefs, "built", m.Version() > 0, "state", realtime.StateName(st.State))
	}
	fam.poke()
	var once sync.Once
	return m, func() { once.Do(func() { v.release(fam, m) }) }, nil
}

func (v *Views) release(fam *family, m *member) {
	v.mu.Lock()
	m.refs--
	fam.refs--
	if fam.d != nil {
		slox.Debug(v.ctx, "rt.view.release", "fam", fam.d.id, "member", m.key, "refs", m.refs, "family_refs", fam.refs,
			"grace_s", v.opts.Grace.Seconds())
	}
	// One that is forbidden has nothing to keep, and opened again it asks again.
	if m.refs == 0 && v.opts.Grace > 0 && m.Status().State != realtime.StateForbidden && !v.closed && v.families[fam.key] == fam {
		// Timers are compared by identity, so a release, re-acquire and
		// release within the grace period keeps the View a full period.
		var timer *time.Timer
		timer = time.AfterFunc(v.opts.Grace, func() {
			v.mu.Lock()
			if m.idle != timer || m.refs > 0 {
				v.mu.Unlock()
				return
			}
			m.idle = nil
			v.drop(fam, m)
		})
		m.idle = timer
		m.idleSince = time.Now()
		v.mu.Unlock()
		fam.poke()
		v.trimIdle()
		return
	}
	if m.refs > 0 {
		v.mu.Unlock()
		fam.poke()
		return
	}
	v.drop(fam, m)
}

// trimIdle closes the Views released longest ago while more than MaxIdle wait
// out their grace. Only unreferenced Views count, so churn never closes a
// View someone holds.
func (v *Views) trimIdle() {
	for {
		v.mu.Lock()
		var oldest *member
		n := 0
		for _, fam := range v.families {
			for _, m := range fam.members {
				if m.idle == nil {
					continue
				}
				n++
				if oldest == nil || m.idleSince.Before(oldest.idleSince) {
					oldest = m
				}
			}
		}
		if n <= v.opts.MaxIdle {
			v.mu.Unlock()
			return
		}
		oldest.idle.Stop()
		oldest.idle = nil
		v.drop(oldest.fam, oldest)
	}
}

// drop removes an unreferenced member, and its family when nothing else is
// left in it. Views.mu held; drop unlocks it.
func (v *Views) drop(fam *family, m *member) {
	if fam.members[m.key] == m {
		delete(fam.members, m.key)
		fam.publishMembers()
	}
	closeFamily := fam.refs == 0 && len(fam.members) == 0 && v.families[fam.key] == fam
	if closeFamily {
		delete(v.families, fam.key)
	}
	v.mu.Unlock()
	if fam.d != nil {
		slox.Debug(v.ctx, "rt.view.drop", "fam", fam.d.id, "member", m.key, "family_closed", closeFamily)
	}
	m.release()
	if closeFamily {
		fam.close()
	} else {
		fam.poke()
	}
}

// family is every View over one normalised scope and sort.
type family struct {
	views  *Views
	key    string
	scope  realtime.Scope
	sorter sorter
	sortID string

	cov        realtime.Coverage
	releaseCov func()
	releaseReq func()
	cancelCov  func()
	cancelCols func()

	// Guarded by Views.mu.
	members map[string]*member
	refs    int
	// The members, for the family goroutine.
	list atomic.Pointer[[]*member]

	// The listener side, guarded by pendMu: Store callbacks only append here
	// and poke the goroutine (package rule 2).
	pendMu    sync.Mutex
	pending   []batch
	npending  int
	limit     int
	listenGen int
	rebind    bool
	resync    bool
	wake      chan struct{}
	done      chan struct{}
	stopped   chan struct{}

	// Owned by the family goroutine.
	gen       int
	stores    []realtime.Store
	cancels   []func()
	covState  realtime.CoverageState
	covFilter map[string]bool
	qNS       map[string]bool
	sortDef   cellDef
	bound     bool
	// The Stores' statuses as they delivered them with their batches, one
	// per stores entry.
	stStatus []realtime.Status
	// Per Store, the last status with progress (realtime.KeepProgress).
	stLast []realtime.Status
	// settled is set once the first load completed and sorter applies;
	// until then cur is arrival order (realtime.View). It never clears.
	settled bool
	// The first load completed but the sort waited for details
	// (realtime.Settles), for the debug log.
	waited  bool
	nextSeq uint64
	// The arrival order is known not to match sorter.
	outOfOrder bool
	// The sort waited for details on a Store that loads them on demand: the
	// family upgrades every Store it binds from then on.
	sortDemand bool
	// What made the family demand details last: sort or filter; empty for
	// View.Upgrade only.
	demandReason string
	// Per stores entry, Upgrade was called in this binding.
	upgraded []bool

	// Debug logging only; nil otherwise.
	d *famDiag

	// The bound Stores that take backfill focus (realtime.BackfillFocus),
	// for any goroutine.
	focusTo atomic.Pointer[[]realtime.BackfillFocus]
	// For a sort by a column of Options.Outside, else nil.
	out *outside
	// The last step panicked, and the one before it too (contained).
	renews, failed bool
	// lacks is what a live Store says of objects that it could not read.
	lacks string
	// The column set changed, also when it is lastCols again: what a window
	// shows of the same Records may have (realtime.Record.Cell).
	colsChanged atomic.Bool

	// mu guards what readers see. Only the family goroutine writes it, and
	// it reads without the lock.
	mu     sync.RWMutex
	scoped map[string]*realtime.Record
	base   *order
	// Scoped Records whose sort cell is pending for a backfill, and for
	// details (Record.MetadataOnly).
	sortPending, sortDetails int
	tallies                  tallies
	// The set the family goroutine saw last.
	lastCols *realtime.ColumnSet
	// The order in use: arrival until settled, then sorter.
	cur         sorter
	provisional bool
	// WindowResult's, of a sort by a column of Options.Outside.
	reading *realtime.Reading
	trouble string
}

func (v *Views) newFamily(ctx context.Context, scope realtime.Scope, sort realtime.Sort, key string) (*family, error) {
	cov, releaseCov, err := v.stores.AcquireScope(ctx, scope)
	if err != nil {
		return nil, err
	}
	f := &family{
		views: v, key: key, scope: scope, sorter: newSorter(sort), sortID: newSorter(sort).id,
		cov: cov, releaseCov: releaseCov, members: map[string]*member{},
		limit: pendingFloor, wake: make(chan struct{}, 1), done: make(chan struct{}), stopped: make(chan struct{}),
		rebind: true, scoped: map[string]*realtime.Record{}, cur: arrivalSorter(map[string]uint64{}),
	}
	f.list.Store(&[]*member{})
	if o := v.opts.Outside; o != nil && o.Has(scope.GVR, sort.ColumnID) {
		f.out = &outside{src: o, column: sort.ColumnID, answer: make(chan answer, 1)}
		f.sorter.outside, f.sortID = true, ""
	}
	if v.dbg {
		f.d = &famDiag{id: v.nextFam.Add(1), lastLine: time.Now()}
		slox.Debug(ctx, "rt.view.family", "fam", f.d.id, "context", scope.Context, "gvr", scope.GVR, "namespaces", scope.Namespaces,
			"field_selector", scope.FieldSelector, "sort", sort.ColumnID, "descending", sort.Descending, "sort_cell", f.sortID)
	}
	if f.sortID != "" {
		if release, err := v.proj.Require(scope.GVR, []string{f.sortID}); err == nil {
			f.releaseReq = release
		}
	}
	return f, nil
}

func (f *family) start() {
	f.cancelCov = f.cov.Subscribe(func() {
		f.pendMu.Lock()
		f.rebind = true
		f.pendMu.Unlock()
		f.poke()
	})
	f.cancelCols = f.views.proj.OnColumnsChanged(func(gvr string) {
		if gvr == f.scope.GVR {
			f.colsChanged.Store(true)
			f.poke()
		}
	})
	f.views.running.Go(f.run)
	f.poke()
}

// discard releases a family that lost the race to be created.
func (f *family) discard() {
	if f.releaseReq != nil {
		f.releaseReq()
	}
	f.releaseCov()
}

func (f *family) close() { close(f.done) }

func (f *family) poke() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// publishMembers hands the goroutine the current member list. Views.mu held.
func (f *family) publishMembers() {
	list := slices.Collect(maps.Values(f.members))
	f.list.Store(&list)
}

func (f *family) run() {
	defer close(f.stopped)
	for {
		var flush <-chan time.Time
		if f.d != nil && f.d.cur.steps > 0 {
			flush = time.After(stepsEvery)
		}
		select {
		case <-f.done:
			if f.d != nil {
				f.flushSteps()
				f.logf("rt.view.family.close")
			}
			for _, c := range f.cancels {
				c()
			}
			if f.out != nil {
				f.out.rest()
			}
			f.cancelCov()
			f.cancelCols()
			f.discard()
			return
		case <-flush:
			f.flushSteps()
			continue
		case <-f.wake:
		}
		select {
		case <-f.done:
			continue
		default:
		}
		f.contained(f.step)
	}
}

// contained runs a step. After one that panicked, which may have left half of the
// family changed, the next one builds it anew from its Stores; if that panics too,
// the family has failed: its Views say so, and who asks for them later gets others.
func (f *family) contained(step func()) {
	if f.failed {
		return
	}
	defer caught.Panic(f.views.ctx, "sorting and filtering a list", func(err error) {
		if f.failed = f.renews; f.failed {
			f.fail(err)
			return
		}
		f.renews = true
		f.pendMu.Lock()
		f.rebind = true
		f.pendMu.Unlock()
		f.poke()
	})
	step()
	f.renews = false
}

func (f *family) fail(err error) {
	v := f.views
	v.mu.Lock()
	if v.families[f.key] == f {
		delete(v.families, f.key)
		f.key = fmt.Sprintf("%s|failed %p", f.key, f)
		v.families[f.key] = f
	}
	v.mu.Unlock()
	members := *f.list.Load()
	f.mu.Lock()
	for _, m := range members {
		m.status = realtime.Status{State: realtime.StateError, Message: err.Error(), Since: time.Now()}
	}
	f.mu.Unlock()
	for _, m := range members {
		m.subs.notify()
	}
}

// pendingFloor is the smallest number of queued changes a family drops for
// a full re-read (section 7.5: the Store never waits for a View).
var pendingFloor = 8192

type batch struct {
	gen     int
	changes []realtime.Change
	// A status store delivered after the batches before it.
	store  int
	status *realtime.Status
}

type listener struct {
	f     *family
	gen   int
	store int
}

func (l listener) OnChanges(changes []realtime.Change) {
	l.queue(batch{gen: l.gen, changes: slices.Clone(changes)}, len(changes))
}

func (l listener) OnStatus(s realtime.Status) {
	l.queue(batch{gen: l.gen, store: l.store, status: &s}, 1)
}

func (l listener) queue(b batch, n int) {
	f := l.f
	f.pendMu.Lock()
	if l.gen == f.listenGen && !f.resync {
		f.npending += n
		if f.npending > f.limit {
			f.pending, f.npending, f.resync = nil, 0, true
		} else {
			f.pending = append(f.pending, b)
		}
	}
	f.pendMu.Unlock()
	f.poke()
}

func (f *family) inScope(r *realtime.Record) bool {
	if f.covFilter != nil && !f.covFilter[r.Namespace] {
		return false
	}
	return f.qNS == nil || f.qNS[r.Namespace]
}

// cellDef is a derived cell as the set a family saw last defines it. Counts
// of Records held back by the cell are kept against one cellDef and redone
// when it changes (recount).
type cellDef struct {
	has bool
	// Generation of the definition; known is false when the set does not say.
	gen   uint64
	known bool
}

func defOf(cols *realtime.ColumnSet, id string) cellDef {
	if id == "" {
		return cellDef{}
	}
	i, ok := cols.Index(id)
	if !ok {
		return cellDef{}
	}
	gen, known := cols.Gen(i)
	return cellDef{has: true, gen: gen, known: known}
}

// superseded reports whether cell i of cols is by another definition than d,
// so a backfill is about to replace it.
func (d cellDef) superseded(cols *realtime.ColumnSet, i int) bool {
	if !d.known {
		return false
	}
	gen, ok := cols.Gen(i)
	return ok && gen != d.gen
}

// sortState says why r's sort cell is not known yet: it is missing, or
// pending, or by a definition the set replaced (r then sorts by its old
// value until the backfill reaches it). Safe for concurrent use while the
// family goroutine does not write sortDef.
func (f *family) sortState(r *realtime.Record) pendKind {
	if f.sortID == "" {
		return pendNone
	}
	i, ok := r.Columns.Index(f.sortID)
	switch {
	case !ok || i >= len(r.Cells):
		if f.sortDef.has {
			return pendBackfill
		}
	case r.Cells[i].Kind() == realtime.CellPending:
		if r.MetadataOnly {
			return pendDetails
		}
		return pendBackfill
	case f.sortDef.superseded(r.Columns, i):
		return pendBackfill
	}
	return pendNone
}

// detailsWait counts the Records that hold the sort back (realtime.Settles):
// matching a built member, their sort cell pending for details. Without
// members (a new family binds before its first member joins) every scoped
// Record counts.
func (f *family) detailsWait(members []*member) int {
	if len(members) == 0 {
		return f.sortDetails
	}
	n := 0
	for _, m := range members {
		switch {
		case !m.built || m.reqErr != nil:
		case m.all:
			n += f.sortDetails
		default:
			n += m.pend.sortDetails
		}
	}
	return n
}

// detailsWaitIn is detailsWait over scoped, for a binding.
func (f *family) detailsWaitIn(scoped map[string]*realtime.Record, members []*member) int {
	n := 0
	for _, r := range scoped {
		if !r.MetadataOnly || f.sortState(r) != pendDetails {
			continue
		}
		if len(members) == 0 {
			n++
			continue
		}
		for _, m := range members {
			if m.reqErr != nil {
				continue
			}
			if ok, _ := m.matches(r, ""); ok {
				n++
				break
			}
		}
	}
	return n
}

// demand upgrades the bound Stores while the View's sort or a member's
// filter waits for details a Store loads on demand, and after any such
// demand or View.Upgrade (realtime.View, "Demand").
func (f *family) demand(members []*member) {
	onDemand := false
	for _, s := range f.stStatus {
		onDemand = onDemand || s.Details.OnDemand
	}
	if onDemand {
		if !f.sortDemand && f.detailsWait(members) > 0 {
			f.sortDemand, f.demandReason = true, "sort"
		}
		for _, m := range members {
			if m.built && m.pend.celDetails > 0 && !m.demanded.Load() {
				m.demanded.Store(true)
				f.demandReason = "filter"
			}
		}
	}
	demanded := f.sortDemand
	for _, m := range members {
		demanded = demanded || m.demanded.Load()
	}
	if !demanded {
		return
	}
	n := 0
	for i, st := range f.stores {
		if !f.upgraded[i] {
			f.upgraded[i] = true
			st.Upgrade()
			n++
		}
	}
	if n > 0 && f.d != nil {
		// View.Upgrade's callers log their own reason (button, export).
		reason := cmp.Or(f.demandReason, "requested")
		f.logf("rt.view.upgrade", "reason", reason, "stores", n)
	}
}

func (f *family) step() {
	var t0 time.Time
	var s stepStats
	if f.d != nil {
		t0 = time.Now()
	}
	f.pendMu.Lock()
	batches, rebind, resync := f.pending, f.rebind, f.resync
	f.pending, f.npending, f.rebind, f.resync = nil, 0, false, false
	f.pendMu.Unlock()
	if f.d != nil && resync {
		f.logf("rt.view.resync", "reason", "pending_changes_over_limit")
	}

	members := *f.list.Load()
	colsChanged := f.colsChanged.Swap(false)
	cols := f.views.proj.Columns(f.scope.GVR)
	if cols != f.lastCols {
		if f.lastCols != nil {
			f.focusWindows(members)
		}
		func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.lastCols = cols
			f.tallies.recolumn(cols)
			for _, m := range members {
				m.tallies.recolumn(cols)
			}
		}()
	}
	sortDef := defOf(cols, f.sortID)
	recount := sortDef != f.sortDef
	f.sortDef = sortDef
	for _, m := range members {
		for i := range m.conds {
			c := &m.conds[i]
			if def := defOf(cols, c.id); def != c.def {
				recount = recount || m.built
				f.mu.Lock()
				c.def = def
				f.mu.Unlock()
			}
		}
	}

	switch {
	case rebind || resync || !f.bound:
		f.bind(rebind || !f.bound, members)
	default:
		var changes []realtime.Change
		for _, b := range batches {
			switch {
			case b.gen != f.gen:
			case b.status != nil:
				f.stStatus[b.store] = *b.status
				realtime.KeepProgress(&f.stLast[b.store], *b.status)
			default:
				changes = append(changes, b.changes...)
			}
		}
		var t time.Time
		if f.d != nil {
			s.batches, s.changes = len(batches), len(changes)
			t = time.Now()
		}
		if len(changes) > max(bulkFloor, len(f.scoped)/8) {
			f.bulk(changes, members)
			if f.d != nil {
				s.bulk, s.bulkTime = 1, time.Since(t)
			}
		} else if len(changes) > 0 {
			f.apply(changes, members)
			if f.d != nil {
				s.applied, s.apply = len(changes), time.Since(t)
			}
		}
		if recount {
			f.recount(members)
			s.recounts++
		}
	}
	var t time.Time
	if f.d != nil {
		t = time.Now()
	}
	if f.out != nil {
		f.takeReading(members)
	}
	// Before the settle check, which counts what new members match.
	f.buildNew(members)
	f.pendMu.Lock()
	f.limit = max(pendingFloor, len(f.scoped)/20)
	f.pendMu.Unlock()
	if f.d != nil {
		s.buildNew = time.Since(t)
	}
	if !f.settled && realtime.LoadComplete(f.covState, f.stStatus) {
		if !f.out.awaited(len(f.scoped)) && realtime.Settles(f.covState, f.stStatus, f.detailsWait(members)) {
			// The first load completed: Sort applies, once.
			f.settled = true
			f.rebuild(f.scoped, f.sorter, members, "settle")
		} else {
			f.waited = true
		}
	}
	f.demand(members)
	if f.out != nil {
		f.ask()
	}
	if f.d != nil {
		t = time.Now()
	}
	s.notified = f.publish(members, colsChanged)
	if f.d != nil {
		s.publish = time.Since(t)
		s.total = time.Since(t0)
		f.stepDone(s)
	}
}

// focusStale asks the Stores to backfill first the rows of recs whose set is
// behind (realtime.BackfillFocus). Any goroutine.
func (f *family) focusStale(recs []*realtime.Record) {
	var uids []string
	for _, r := range recs {
		if r.Columns.Latest() != r.Columns {
			uids = append(uids, r.UID)
		}
	}
	f.focus(uids)
}

func (f *family) focus(uids []string) {
	to := f.focusTo.Load()
	if len(uids) == 0 || to == nil {
		return
	}
	for _, st := range *to {
		st.FocusBackfill(uids)
	}
}

// focusWindows asks the Stores to backfill first the rows in the windows the
// members served last, after the column set changed.
func (f *family) focusWindows(members []*member) {
	var recs []*realtime.Record
	for _, m := range members {
		if at := m.lastWindow.Load(); at != 0 {
			recs = m.order().appendRange(recs, int(at>>32), int(at&math.MaxUint32))
		}
	}
	uids := make([]string, len(recs))
	for i, r := range recs {
		uids[i] = r.UID
	}
	f.focus(uids)
}

// bulkFloor is the batch size below which changes are always applied one by
// one; above max(bulkFloor, n/8) a full rebuild is cheaper.
var bulkFloor = 4096

// bind (re)subscribes to the Coverage's Stores, re-resolving the Coverage
// when rebind is set, and rebuilds everything from their snapshots.
func (f *family) bind(rebind bool, members []*member) {
	var t time.Time
	if f.d != nil {
		t = time.Now()
	}
	for _, c := range f.cancels {
		c()
	}
	f.cancels = nil
	if rebind {
		f.covState = f.cov.Current()
		f.stores = f.covState.Stores
		f.upgraded = make([]bool, len(f.stores))
		var focus []realtime.BackfillFocus
		for _, st := range f.stores {
			if bf, ok := st.(realtime.BackfillFocus); ok {
				focus = append(focus, bf)
			}
		}
		f.focusTo.Store(&focus)
		f.covFilter = nil
		if f.covState.Filter != nil {
			f.covFilter = setOf(f.covState.Filter)
		}
		f.qNS = nil
		if len(f.scope.Namespaces) > 0 {
			f.qNS = setOf(f.scope.Namespaces)
		}
	}
	f.pendMu.Lock()
	f.listenGen++
	f.gen = f.listenGen
	f.pendMu.Unlock()
	gen := f.gen
	scoped := map[string]*realtime.Record{}
	f.stStatus = make([]realtime.Status, len(f.stores))
	f.stLast = make([]realtime.Status, len(f.stores))
	for i, st := range f.stores {
		snap, cancel := st.Subscribe(listener{f: f, gen: gen, store: i})
		f.cancels = append(f.cancels, cancel)
		// After Subscribe: a later status reaches the listener too.
		f.stStatus[i] = st.Status()
		realtime.KeepProgress(&f.stLast[i], f.stStatus[i])
		for _, r := range snap {
			if _, dup := scoped[r.UID]; !dup && f.inScope(r) {
				scoped[r.UID] = r
			}
		}
	}
	f.bound = true
	if !f.settled && realtime.LoadComplete(f.covState, f.stStatus) {
		f.settled = !f.out.awaited(len(scoped)) && realtime.Settles(f.covState, f.stStatus, f.detailsWaitIn(scoped, members))
		f.waited = f.waited || !f.settled
	}
	s := f.sorter
	if !f.settled {
		s = f.arrivals(scoped)
	}
	var subscribed time.Duration
	if f.d != nil {
		subscribed = time.Since(t)
		keys := make([]string, len(f.stores))
		for i, st := range f.stores {
			keys[i] = realtime.LogKey(st.Key())
		}
		f.logf("rt.view.bind", "rebind", rebind, "stores", keys, "records", len(scoped), "cov_filter", f.covState.Filter,
			"cov_state", realtime.StateName(f.covState.Status.State), "partial", f.covState.Partial,
			"subscribe_ms", realtime.Ms(subscribed))
	}
	f.rebuild(scoped, s, members, "bind")
}

// arrivals returns an arrival sorter over scoped: Records that already have
// a number keep it, the others follow in commit order (Record.Version).
func (f *family) arrivals(scoped map[string]*realtime.Record) sorter {
	seq := make(map[string]uint64, len(scoped))
	var fresh []*realtime.Record
	for uid, r := range scoped {
		if n, ok := f.cur.seq[uid]; ok {
			seq[uid] = n
		} else {
			fresh = append(fresh, r)
		}
	}
	slices.SortFunc(fresh, func(a, b *realtime.Record) int { return cmp.Compare(a.Version, b.Version) })
	for _, r := range fresh {
		f.nextSeq++
		seq[r.UID] = f.nextSeq
	}
	return arrivalSorter(seq)
}

func setOf(xs []string) map[string]bool {
	out := make(map[string]bool, len(xs))
	for _, x := range xs {
		out[x] = true
	}
	return out
}

// rebuild replaces every order with one computed from scoped by s, building
// off the lock and swapping under it. cause is for the debug log.
func (f *family) rebuild(scoped map[string]*realtime.Record, s sorter, members []*member, cause string) {
	var rs rebuildStats
	var t0, t time.Time
	if f.d != nil {
		t0 = time.Now()
		t = t0
	}
	lap := func(d *time.Duration) {
		if f.d != nil {
			now := time.Now()
			*d, t = now.Sub(t), now
		}
	}
	entries := make([]entry, 0, len(scoped))
	sortPending, sortDetails := 0, 0
	for _, r := range scoped {
		entries = append(entries, s.entry(r))
		switch f.sortState(r) {
		case pendBackfill:
			sortPending++
		case pendDetails:
			sortDetails++
		}
	}
	lap(&rs.collect)
	sortEntries(entries, s)
	base := newOrder(s)
	base.build(entries)
	f.outOfOrder = false
	if s.seq != nil {
		for i := 1; i < len(entries) && !f.outOfOrder; i++ {
			f.outOfOrder = f.sortedAfter(entries[i-1].rec, entries[i].rec)
		}
	}
	lap(&rs.sort)

	type built struct {
		idx     *order
		pending counts
	}
	next := map[*member]built{}
	chunks := chunked(entries)
	wait := 0
	if len(members) == 0 {
		wait = sortDetails
	}
	for _, m := range members {
		switch {
		case m.reqErr != nil:
		case m.all:
			wait += sortDetails
		default:
			idx, pending := m.filterFrom(chunks, len(entries), s)
			next[m] = built{idx, pending}
			wait += pending.sortDetails
		}
	}
	// A sort cell pending for details is not a value yet: arrival order
	// waiting for it is provisional whatever the order (WindowResult).
	provisional := s.seq != nil && (f.outOfOrder || wait > 0 || f.out.awaited(len(scoped)))
	lap(&rs.filter)

	f.mu.RLock()
	scopeTallies, ownTallies, nTallies := maps.Clone(f.tallies), map[*member]tallies{}, len(f.tallies)
	for _, m := range members {
		if len(m.tallies) > 0 && m.reqErr == nil {
			ownTallies[m] = maps.Clone(m.tallies)
			nTallies += len(m.tallies)
		}
	}
	f.mu.RUnlock()
	for k, t := range scopeTallies {
		scopeTallies[k] = tallyOf(k, base, f.lastCols, nil).insteadOf(t)
	}
	for m, ts := range ownTallies {
		for k, t := range ts {
			ts[k] = m.tally(k, base, next[m].idx).insteadOf(t)
		}
	}
	lap(&rs.facetTime)

	f.swap(func() {
		oldBase := f.base
		flipped := provisional != f.provisional
		f.scoped, f.base, f.sortPending, f.sortDetails = scoped, base, sortPending, sortDetails
		f.cur, f.provisional = s, provisional
		f.tallies = scopeTallies
		f.tallies.expire(time.Now())
		for _, m := range members {
			m.tallies = ownTallies[m]
			switch {
			case m.reqErr != nil:
				m.changed = m.changed || !m.built
			case m.all:
				m.changed = m.changed || !m.built || flipped || !sameRecords(oldBase, base)
			default:
				b := next[m]
				m.changed = m.changed || !m.built || flipped || !sameRecords(m.idx, b.idx)
				m.idx, m.pend = b.idx, b.pending
			}
			m.built = true
		}
	})
	if f.d != nil {
		f.logf("rt.view.rebuild", "cause", cause, "rows", len(entries), "members", len(members), "facets", nTallies,
			"provisional", provisional, "settled", f.settled, "waited_for_details", f.waited,
			"sort_pending", sortPending, "sort_details", sortDetails, "collect_ms", realtime.Ms(rs.collect), "sort_ms", realtime.Ms(rs.sort),
			"filter_ms", realtime.Ms(rs.filter), "facets_ms", realtime.Ms(rs.facetTime), "total_ms", realtime.Ms(time.Since(t0)))
	}
}

// swap changes what readers see. A panic in fn costs the family (contained), whose
// readers must not wait for the lock then.
func (f *family) swap(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// bulk applies a burst too large for one-by-one moves: a fresh scoped map
// and a full rebuild, so readers keep the old version until the swap.
func (f *family) bulk(changes []realtime.Change, members []*member) {
	scoped := maps.Clone(f.scoped)
	s := f.cur
	if s.seq != nil {
		s = arrivalSorter(maps.Clone(s.seq))
	}
	for _, ch := range changes {
		if ch.Old != nil {
			delete(scoped, ch.Old.UID)
		}
		if ch.New != nil {
			if f.inScope(ch.New) {
				scoped[ch.New.UID] = ch.New
			} else {
				delete(scoped, ch.New.UID)
			}
		}
		if s.seq == nil {
			continue
		}
		if ch.New != nil && scoped[ch.New.UID] != nil {
			if _, ok := s.seq[ch.New.UID]; !ok {
				f.nextSeq++
				s.seq[ch.New.UID] = f.nextSeq
			}
		} else if ch.Old != nil {
			delete(s.seq, ch.Old.UID)
		}
	}
	f.rebuild(scoped, s, members, "bulk")
}

// sortedAfter reports whether a sorts after b by the requested sort.
func (f *family) sortedAfter(a, b *realtime.Record) bool {
	ea, eb := f.sorter.entry(a), f.sorter.entry(b)
	return f.sorter.cmp(&ea, &eb) > 0
}

// apply moves each changed Record to its new place in every order.
func (f *family) apply(changes []realtime.Change, members []*member) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ch := range changes {
		var uid string
		if ch.New != nil {
			uid = ch.New.UID
		} else {
			uid = ch.Old.UID
		}
		old := f.scoped[uid]
		var nw *realtime.Record
		if ch.New != nil && f.inScope(ch.New) {
			nw = ch.New
		}
		if old == nw {
			continue
		}
		f.move(old, nw, members)
	}
	f.tallies.expire(time.Now())
}

// move replaces old with nw (either may be nil) everywhere. f.mu held.
func (f *family) move(old, nw *realtime.Record, members []*member) {
	var oe, ne entry
	if old != nil {
		oe = f.cur.entry(old)
		f.countSort(old, -1)
	}
	if nw != nil {
		if f.cur.seq != nil {
			f.arrive(old, nw)
		}
		ne = f.cur.entry(nw)
		f.scoped[nw.UID] = nw
		f.countSort(nw, 1)
	} else {
		delete(f.scoped, old.UID)
	}
	same := old != nil && nw != nil && f.cur.sameKey(&oe, &ne)
	moveIn(f.base, old != nil, nw != nil, same, &oe, ne)
	if nw == nil && f.cur.seq != nil {
		delete(f.cur.seq, old.UID)
	}
	for _, t := range f.tallies {
		t.replace(old, nw)
	}
	for _, m := range members {
		switch {
		case !m.built || m.reqErr != nil:
		case m.all:
			m.changed = true
		default:
			om, nm := false, false
			var oc, nc counts
			if old != nil {
				om, oc = m.check(old)
			}
			if nw != nil {
				nm, nc = m.check(nw)
			}
			m.pend = m.pend.add(nc).sub(oc)
			moveIn(m.idx, om, nm, same, &oe, ne)
			m.retally(old, nw, om, nm)
			m.changed = m.changed || om || nm
		}
	}
	f.syncProvisional(members)
}

// countSort adds d to the count r's sort cell is pending in.
func (f *family) countSort(r *realtime.Record, d int) {
	switch f.sortState(r) {
	case pendBackfill:
		f.sortPending += d
	case pendDetails:
		f.sortDetails += d
	}
}

// arrive numbers nw when it is new to the arrival order and notes when that
// order stops matching sorter: a new row that sorts before the last one, or
// a row whose sort key changed. f.mu held.
func (f *family) arrive(old, nw *realtime.Record) {
	if _, ok := f.cur.seq[nw.UID]; !ok {
		if last := f.base.last(); last != nil && f.sortedAfter(last.rec, nw) {
			f.outOfOrder = true
		}
		f.nextSeq++
		f.cur.seq[nw.UID] = f.nextSeq
		return
	}
	if old != nil && f.base.Len() > 1 {
		eo, en := f.sorter.entry(old), f.sorter.entry(nw)
		f.outOfOrder = f.outOfOrder || !f.sorter.sameKey(&eo, &en)
	}
}

func moveIn(o *order, hadOld, hasNew, same bool, oe *entry, ne entry) {
	switch {
	case hadOld && hasNew && same:
		o.replace(oe, ne.rec)
	default:
		if hadOld {
			o.remove(oe)
		}
		if hasNew {
			o.insert(ne)
		}
	}
}

// recount redoes the pending counts after the Projector gained or lost a
// derived id that Records may still lack.
func (f *family) recount(members []*member) {
	sortPending, sortDetails := 0, 0
	pend := map[*member]counts{}
	for _, r := range f.scoped {
		switch f.sortState(r) {
		case pendBackfill:
			sortPending++
		case pendDetails:
			sortDetails++
		}
		for _, m := range members {
			if m.built && len(m.conds) > 0 && m.reqErr == nil {
				_, c := m.check(r)
				pend[m] = pend[m].add(c)
			}
		}
	}
	f.mu.Lock()
	f.sortPending, f.sortDetails = sortPending, sortDetails
	for _, m := range members {
		if m.built && len(m.conds) > 0 && m.reqErr == nil {
			m.pend = pend[m]
		}
	}
	f.mu.Unlock()
}

// buildNew builds members that joined since the last step, each by one
// ordered scan of the narrowest built order it narrows further.
func (f *family) buildNew(members []*member) {
	for _, m := range members {
		if m.built {
			continue
		}
		if m.all || m.reqErr != nil {
			f.mu.Lock()
			m.built, m.changed = true, true
			f.mu.Unlock()
			continue
		}
		parent := f.base
		for _, p := range members {
			if p.built && p.reqErr == nil && p.filter.CEL == "" && !p.all && implies(m.filter, p.filter) && p.idx.Len() < parent.Len() {
				parent = p.idx
			}
		}
		var t time.Time
		if f.d != nil {
			t = time.Now()
		}
		idx, pending := m.filterFrom(parent.blocks, parent.Len(), f.cur)
		f.mu.Lock()
		m.idx, m.pend, m.built, m.changed, m.tallies = idx, pending, true, true, nil
		f.syncProvisional(members)
		f.mu.Unlock()
		if f.d != nil {
			f.logf("rt.view.member.build", "member", m.key, "rows", idx.Len(), "scanned", parent.Len(), "from_base", parent == f.base,
				"cel_pending", pending.cel, "cel_details", pending.celDetails, "sort_details", pending.sortDetails,
				"build_ms", realtime.Ms(time.Since(t)))
		}
	}
}

// syncProvisional updates provisional after counts or the arrival order
// changed outside a rebuild. f.mu held.
func (f *family) syncProvisional(members []*member) {
	if provisional := f.cur.seq != nil && (f.outOfOrder || f.detailsWait(members) > 0 || f.out.awaited(len(f.scoped))); provisional != f.provisional {
		f.provisional = provisional
		for _, m := range members {
			m.changed = m.changed || m.built
		}
	}
}

// implies reports whether every Record matching a matches b, from the terms
// alone: each term of b is in a, or is a name substring that a term of a
// extends. b must have no CEL filter.
func implies(a, b realtime.Filter) bool {
	for _, t := range b.Terms {
		ok := false
		for _, u := range a.Terms {
			if sameTerm(u, t) || (t.Field == realtime.FilterName && u.Field == realtime.FilterName && !t.Negated && !u.Negated &&
				strings.Contains(strings.ToLower(u.Value), strings.ToLower(t.Value))) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// publish brings statuses and versions up to date and notifies the members
// whose result or status changed, or all with cells (what their Records show
// may have changed), after releasing the lock. It returns how many it
// notified.
func (f *family) publish(members []*member, cells bool) int {
	worst := realtime.Status{State: realtime.StateLive}
	f.lacks = ""
	for _, ss := range f.stStatus {
		if ss.State == realtime.StateLive && ss.Message != "" {
			f.lacks = ss.Message
		}
		if realtime.Worst(worst.State, ss.State) != worst.State {
			worst = ss
		}
	}
	worst.Loaded, worst.Expected = realtime.LoadProgress(f.stStatus, f.stLast)
	worst.Details = realtime.DetailsProgress(f.stStatus)
	now := time.Now()
	var notify []*member
	f.swap(func() {
		for _, m := range members {
			st := f.statusOf(m, worst)
			changed := st.State != m.status.State || st.Message != m.status.Message || st.Synced != m.status.Synced ||
				st.Loaded != m.status.Loaded || st.Expected != m.status.Expected || st.Details != m.status.Details
			if changed {
				if st.State != m.status.State || m.status.Since.IsZero() {
					st.Since = now
				} else {
					st.Since = m.status.Since
				}
				m.status = st
			}
			if m.changed {
				m.tallies.expire(now)
			}
			if m.changed || (cells && m.built) {
				m.version++
				m.changed = false
				changed = true
			}
			if changed {
				notify = append(notify, m)
			}
		}
	})
	for _, m := range notify {
		m.subs.notify()
	}
	return len(notify)
}

func (f *family) statusOf(m *member, worst realtime.Status) realtime.Status {
	if m.reqErr != nil {
		return realtime.Status{State: realtime.StateInvalidQuery, Message: m.reqErr.Error()}
	}
	if f.covState.Status.State != realtime.StateUnspecified {
		return f.covState.Status
	}
	for _, c := range m.conds {
		if c.term != nil && !c.def.has {
			return realtime.Status{State: realtime.StateInvalidQuery, Message: fmt.Sprintf("there is no column %q", c.id)}
		}
	}
	st := worst
	if why := cmp.Or(f.covState.Partial, f.lacks); st.State == realtime.StateLive && why != "" {
		st = realtime.Status{State: realtime.StatePartial, Message: why, Details: worst.Details}
	}
	settledState := st.State == realtime.StateLive || st.State == realtime.StatePartial
	if pending := f.sortPending + m.pend.cel; pending > 0 && settledState {
		st = realtime.Status{State: realtime.StateSyncing, Message: fmt.Sprintf("computing %d rows", pending), Details: worst.Details}
	} else if m.pend.celDetails > 0 && settledState {
		d := worst.Details
		st = realtime.Status{State: realtime.StateSyncing, Message: fmt.Sprintf("Filter waits for details: %d of %d", d.Loaded, d.Loaded+d.Pending), Details: d}
	}
	return st
}
