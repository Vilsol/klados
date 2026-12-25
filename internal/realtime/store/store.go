package store

import (
	"context"
	"hash/maphash"
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// Store is one cache filled by one Source per step of its load plan
// (sections 5.1 and 22.4; plan.go). Ingest is a pipeline:
//
//	Source goroutine --Sink--> shard queues --workers--> committer --> dispatcher --> listeners
//
// Every job is numbered when it is queued, and the committer applies jobs in
// that order whichever worker finishes first, so Records are committed in
// the order the Sink was called (the server's arrival order) while the
// workers build them in parallel. The committer is the only goroutine that
// changes the index; it applies batches under mu and hands them to the
// dispatcher, which calls listeners outside every lock. A slow listener
// therefore delays only later deliveries, never a commit, until the bounded
// event queue between the two fills.
type Store struct {
	parent *Stores
	key    realtime.SourceKey
	ctx    context.Context
	// Debug logging only; nil otherwise.
	d *storeDiag

	// Guarded by parent.mu.
	refs     int
	grace    *time.Timer
	lastUsed time.Time
	created  time.Time
	removed  bool
	tooLarge bool
	cutSize  int64
	// The object bytes dropped for rows-only mode, which must fit again
	// before the Store gets them back.
	droppedSize int64

	quit     chan struct{}
	quitOnce sync.Once
	done     sync.WaitGroup
	shards   []chan job
	commitCh chan job
	// Numbers jobs as they are queued; the committer applies them in order.
	jobSeq atomic.Uint64
	// Every job up to this number is applied.
	applied atomic.Uint64
	events  chan event
	wake    chan struct{}
	seed    maphash.Seed

	// runMu guards the runs of the steps' Sources; it is never held while
	// waiting. srcOn is false while the Store is refused or stopping.
	runMu  sync.Mutex
	srcOn  bool
	active map[*step]struct{}
	runs   sync.WaitGroup
	// relistMu serialises relists (restartSource) end to end: two of them
	// overlapping would start two runs of one step. The committer never
	// takes it.
	relistMu sync.Mutex

	rowsOnly atomic.Bool
	// Mirrors tooLarge for the committer, which must not take parent.mu.
	refused           atomic.Bool
	demanded          atomic.Bool
	invalidPlanLogged atomic.Bool

	// mu guards the index. Only the committer writes under it.
	mu       sync.RWMutex
	byUID    map[string]*realtime.Record
	byName   map[nsName]*realtime.Record
	status   realtime.Status
	seq      uint64
	open     []realtime.Change
	ready    []event
	bytes    int64
	objBytes int64

	// The plan and its steps (plan.go). Guarded by mu, written by the
	// committer.
	plan        realtime.LoadPlan
	multi       bool
	first       *step
	steps       []*step
	frozen      *step
	frozenTimer *time.Timer
	tombs       map[string]tombstone
	tombTimer   *time.Timer
	// Tells a fired tomb timer from the one armed after it.
	tombGen uint64
	// The clock of the tombstone rules (tests replace it).
	now          func() time.Time
	held         int64
	nextSeq      uint64
	firstLoaded  bool
	autoDecided  bool
	autoOnDemand bool
	fellBack     bool
	// toSingle found a Store whose entries are not its visible Records.
	singleRefused bool
	begun         bool
	statusDirty   atomic.Bool
	lacks         map[string]lack // by UID
	stepsStarted  time.Time
	frozenWM      uint64
	tombWM        uint64
	// The committer's interner and carry plans, for reprojection while
	// settling.
	intern *interner
	cplans carryPlans

	retireDropped, retireKept, retireExpired int

	lmu       sync.Mutex
	listeners map[int]*listener
	nextL     int

	// Changes of the state outside the objects that concern every object;
	// Record.Epoch says which of them a Record's cells follow.
	epoch atomic.Uint32

	// The backfill (backfill.go). bfMu guards the requests; bfWake wakes a
	// loop that waits.
	bfMu      sync.Mutex
	bfRunning bool
	bfScan    bool
	bfKeys    []realtime.ObjectKey
	bfFocus   []string
	bfWake    chan struct{}
	// Statistics of the passes, for tests and the load test.
	bfStats backfillCounters
}

type listener struct {
	l     realtime.StoreListener
	after uint64
	dead  atomic.Bool
}

type jobKind uint8

const (
	jobUpsert jobKind = iota
	jobDelete
	jobReproject
	jobMarker
)

type job struct {
	seq  uint64
	kind jobKind
	step *step
	obj  *unstructured.Unstructured
	uid  string
	rv   string
	base *realtime.Record
	full bool
	rec  *realtime.Record
	// failed: klados panicked at the cells.
	failed bool
	marker *marker
}

// marker is a barrier: its op runs in the committer after every job queued
// before it.
type marker struct {
	op   func(tx *tx)
	done chan struct{}
}

type event struct {
	seq     uint64
	changes []realtime.Change
	status  *realtime.Status
}

const (
	maxBatch    = 1024
	maxOpen     = 8192
	eventsQueue = 64
	openDelay   = 2 * time.Millisecond
)

func newStore(parent *Stores, key realtime.SourceKey) *Store {
	st := &Store{
		parent:    parent,
		key:       key,
		ctx:       parent.ctx,
		created:   time.Now(),
		quit:      make(chan struct{}),
		commitCh:  make(chan job, parent.cfg.QueueSize),
		events:    make(chan event, eventsQueue),
		wake:      make(chan struct{}, 1),
		bfWake:    make(chan struct{}, 1),
		seed:      maphash.MakeSeed(),
		byUID:     map[string]*realtime.Record{},
		byName:    map[nsName]*realtime.Record{},
		status:    realtime.Status{State: realtime.StateSyncing, Since: time.Now()},
		listeners: map[int]*listener{},
		srcOn:     true,
		now:       time.Now,
		active:    map[*step]struct{}{},
		intern:    newInterner(),
		cplans:    carryPlans{},
	}
	st.rowsOnly.Store(parent.cfg.RowsOnly)
	if parent.dbg {
		st.d = newStoreDiag(parent.ctx, key, parent.cfg.Workers, parent.cfg.Projector)
	}
	st.shards = make([]chan job, parent.cfg.Workers)
	for i := range st.shards {
		st.shards[i] = make(chan job, parent.cfg.QueueSize)
		var ws *workerStats
		if st.d != nil {
			ws = st.d.workers[i]
		}
		st.done.Go(func() { st.worker(st.shards[i], ws) })
	}
	st.done.Go(st.commitLoop)
	st.done.Go(st.dispatchLoop)
	return st
}

func (st *Store) Key() realtime.SourceKey { return st.key }

func (st *Store) Status() realtime.Status {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.status
}

func (st *Store) Get(uid string) *realtime.Record {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.byUID[uid]
}

func (st *Store) GetByName(namespace, name string) *realtime.Record {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.byName[nsName{namespace, name}]
}

// Len is the number of Records.
func (st *Store) Len() int {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return len(st.byUID)
}

// Bytes is the Store's estimated memory (section 3.3).
func (st *Store) Bytes() int64 {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.bytes
}

// RowsOnly reports whether the Store dropped its stored objects.
func (st *Store) RowsOnly() bool { return st.rowsOnly.Load() }

// complete reports whether rec holds everything the Store keeps: its bytes,
// unless the Store is rows-only. A relist after leaving rows-only mode
// recommits Records that lack them although their resourceVersion is
// unchanged.
func (st *Store) complete(rec *realtime.Record) bool {
	return !rec.Object.None() || st.rowsOnly.Load()
}

// unchanged reports whether committing the object at rv again, projected
// now on cols, would change nothing about cur, s's entry (nil for none). mu
// held.
func (st *Store) unchanged(s *step, cur *realtime.Record, rv string, cols *realtime.ColumnSet) bool {
	if cur == nil || cur.ResourceVersion != rv || !st.complete(cur) {
		return false
	}
	behind, _ := st.behind(s, cur, cols)
	return !behind
}

func (st *Store) Subscribe(l realtime.StoreListener) ([]*realtime.Record, func()) {
	st.mu.Lock()
	// The snapshot needs a batch boundary: commits so far are in it, the
	// listener gets every batch after.
	st.finalizeLocked()
	kick := len(st.ready) > 0
	snap := slices.Collect(maps.Values(st.byUID))
	sub := &listener{l: l, after: st.seq}
	st.lmu.Lock()
	id := st.nextL
	st.nextL++
	st.listeners[id] = sub
	st.lmu.Unlock()
	st.mu.Unlock()
	if kick {
		select {
		case st.wake <- struct{}{}:
		default:
		}
	}
	return snap, func() {
		sub.dead.Store(true)
		st.lmu.Lock()
		delete(st.listeners, id)
		st.lmu.Unlock()
	}
}

func (st *Store) shardOf(uid string) int {
	return int(maphash.String(st.seed, uid) % uint64(len(st.shards)))
}

// enqueue numbers j and queues it on shard. Every numbered job reaches the
// committer (workers forward even the ones they drop), which waits for the
// numbers in order; only shutdown leaves a gap.
func (st *Store) enqueue(shard int, j job) bool { return st.enqueueSeq(shard, j) != 0 }

// enqueueSeq is enqueue returning the job's number, 0 at shutdown.
func (st *Store) enqueueSeq(shard int, j job) uint64 {
	j.seq = st.jobSeq.Add(1)
	select {
	case st.shards[shard] <- j:
		return j.seq
	case <-st.quit:
		return 0
	}
}

// barrier enqueues op behind everything already queued and returns a channel
// closed once it ran. It returns nil when the Store is shutting down.
func (st *Store) barrier(op func(tx *tx)) chan struct{} {
	m := &marker{op: op, done: make(chan struct{})}
	if !st.enqueue(0, job{kind: jobMarker, marker: m}) {
		return nil
	}
	return m.done
}

// wait waits for a barrier's channel or for shutdown.
func (st *Store) wait(done chan struct{}) {
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-st.quit:
	}
}

func (st *Store) worker(in chan job, ws *workerStats) {
	intern := newInterner()
	// Metadata alone is little like whole objects.
	var whole, metadata packer
	plans := carryPlans{}
	proj := st.parent.cfg.Projector
	gvr := st.key.GVR
	gr := parseGroupResource(gvr)
	for {
		var j job
		select {
		case j = <-in:
		case <-st.quit:
			return
		}
		switch j.kind {
		case jobUpsert:
			epoch := st.epoch.Load()
			pack := &whole
			if j.step.partial != nil {
				pack = &metadata
			}
			// A nil Record still goes on: the committer waits for its number.
			j.rec = st.contained(func() *realtime.Record {
				return build(st.key, gr, j.obj, proj.Columns(gvr), proj, j.step.partial, intern, pack, ws)
			})
			if j.rec != nil {
				j.rec.Epoch = epoch
			}
			j.obj = nil
		case jobReproject:
			epoch, cols, failed := st.epoch.Load(), proj.Columns(gvr), true
			j.rec = st.contained(func() *realtime.Record {
				rec := st.reprojected(j.base, j.full, j.step.partial, intern, plans)
				failed = false
				return rec
			})
			if j.failed = failed; failed {
				j.rec = failedCells(j.base, j.full, cols, plans)
				j.rec.Epoch = epoch
			}
		}
		select {
		case st.commitCh <- j:
		case <-st.quit:
			return
		}
	}
}

// contained is the Record that fn makes of an object, or nil if it panics: the
// others go on, and the status says that one is missing. What the committer does to
// the index has no such net: half a change of that would show and count wrong rows.
func (st *Store) contained(fn func() *realtime.Record) (rec *realtime.Record) {
	defer caught.Panic(st.parent.ctx, "reading an object of a list", func(error) {}) // the committer says so
	return fn()
}

// failedCells is base on cols with an error in each cell that klados panicked at. Left
// behind, the entry would be tried again at once, and that for ever.
func failedCells(base *realtime.Record, full bool, cols *realtime.ColumnSet, plans carryPlans) *realtime.Record {
	cells := make([]realtime.Cell, len(cols.IDs))
	for i, j := range plans.get(base.Columns, cols).take {
		if cells[i] = realtime.StateCell(realtime.CellError); !full && j >= 0 && j < len(base.Cells) {
			cells[i] = base.Cells[j]
		}
	}
	return withCells(base, cols, cells)
}

// lack is an object that klados panicked at: it is missing, or here as it was before.
// cells: only some of its cells are, and say so themselves.
type lack struct {
	step  *step
	cells bool
}

const notAll = "Not every object is here as it is now: "

// honest is s with a word about what st lacks, which a View shows as StatePartial.
func (st *Store) honest(s realtime.Status) realtime.Status {
	switch {
	case s.State != realtime.StateLive:
	case len(st.lacks) > 0:
		s.Message = notAll + caught.Err.Error()
	case strings.HasPrefix(s.Message, notAll):
		s.Message = ""
	}
	return s
}

func (t *tx) lacking(uid string, l lack) {
	st := t.st
	whole := len(st.lacks) == 0
	if st.lacks == nil {
		st.lacks = map[string]lack{}
	}
	if st.lacks[uid] = l; whole {
		t.setStatus(st.status)
	}
}

// hasAgain: the object could be read, or is gone.
func (t *tx) hasAgain(uid string) {
	st := t.st
	if _, ok := st.lacks[uid]; !ok {
		return
	}
	if delete(st.lacks, uid); len(st.lacks) == 0 {
		t.setStatus(st.status)
	}
}

// readAgain lists once more if an object is missing: it may be one of the columns that
// klados panicked at, and these are other ones now. What else helps is that the object
// changes.
func (st *Store) readAgain() {
	st.mu.RLock()
	missing := false
	for _, l := range st.lacks {
		missing = missing || !l.cells
	}
	st.mu.RUnlock()
	if missing {
		st.relistAll()
	}
}

// reprojected recomputes base's cells against the current column set. With
// full, every cell from the stored object (something outside the object
// changed); otherwise only the cells base lacks, carrying the rest over
// (st.recompute). Nil when that needs the stored object and base has none:
// the entry stays behind, and the backfill relists.
func (st *Store) reprojected(base *realtime.Record, full bool, partial *realtime.Partial, intern *interner, plans carryPlans) *realtime.Record {
	proj := st.parent.cfg.Projector
	// Read before the cells are computed: they are at least as new.
	epoch := st.epoch.Load()
	cols := proj.Columns(st.key.GVR)
	if !full {
		return st.recompute(base, cols, partial, intern, plans)
	}
	if base.Object.None() {
		return nil
	}
	var rec *realtime.Record
	if obj := st.decoded(base, intern); obj != nil {
		st.bfStats.full.Add(1)
		rec = withCells(base, cols, intern.cells(proj.Project(st.key.Context, st.key.GVR, cols, obj, partial)))
	} else {
		rec = st.recompute(base, cols, partial, intern, plans)
	}
	rec.Epoch = epoch
	return rec
}

// decoded is base's stored object, or nil when it does not decode. Its cells
// then stay what they are, and new ones are unavailable, until it changes.
func (st *Store) decoded(base *realtime.Record, in *interner) *unstructured.Unstructured {
	obj, err := in.decode(base.Object.JSON())
	if err != nil {
		slox.Warn(st.ctx, "realtime store: stored object does not decode", "gvr", st.key.GVR, "uid", base.UID, "error", err)
		return nil
	}
	return &unstructured.Unstructured{Object: obj}
}

// recompute returns base on cols: the cells cols shares with base's set are
// carried over, the others computed from the stored object with a Project
// call over just those ids. Nil when base has no stored object and needs
// one.
func (st *Store) recompute(base *realtime.Record, cols *realtime.ColumnSet, partial *realtime.Partial, intern *interner, plans carryPlans) *realtime.Record {
	plan := plans.get(base.Columns, cols)
	cells := make([]realtime.Cell, len(cols.IDs))
	for i, j := range plan.take {
		if j >= 0 && j < len(base.Cells) {
			cells[i] = base.Cells[j]
		}
	}
	if plan.missing == nil {
		st.bfStats.remapped.Add(1)
		return withCells(base, cols, cells)
	}
	if base.Object.None() {
		return nil
	}
	var sub []realtime.Cell
	if obj := st.decoded(base, intern); obj != nil {
		sub = intern.cells(st.parent.cfg.Projector.Project(st.key.Context, st.key.GVR, plan.missing, obj, partial))
	}
	for k, i := range plan.at {
		if k < len(sub) {
			cells[i] = sub[k]
		} else {
			cells[i] = realtime.StateCell(realtime.CellUnavailable)
		}
	}
	st.bfStats.computed.Add(1)
	return withCells(base, cols, cells)
}

// time is the clock of the tombstone rules, read once per pass.
func (t *tx) time() time.Time {
	if t.clock.IsZero() {
		t.clock = t.st.now()
	}
	return t.clock
}

// tx is one pass of the committer, applied under mu. Its changes join the
// Store's open batch; statuses and finalised batches go to the ready queue.
type tx struct {
	st    *Store
	after []func()
	delta int64
	// For the debug log.
	changes, unchanged int
	// The pass's one reading of the clock: the tombstone rules decide
	// against a single instant, or a tombstone expiring between the timer's
	// prune and its re-arm would get neither.
	clock time.Time
}

// change publishes and accounts a change of a single-mode Store, whose
// visible Records are its only entries.
func (t *tx) change(old, new *realtime.Record) {
	t.publish(old, new)
	t.account(old, new)
}

// publish adds a change of the visible Record to the open batch.
func (t *tx) publish(old, new *realtime.Record) {
	t.changes++
	t.st.open = append(t.st.open, realtime.Change{Old: old, New: new})
}

// account counts a change of an entry against the budget.
func (t *tx) account(old, new *realtime.Record) {
	st := t.st
	t.delta += estimate(new) - estimate(old)
	if old != nil {
		st.objBytes -= int64(old.Object.Size())
	}
	if new != nil {
		st.objBytes += int64(new.Object.Size())
	}
}

func (t *tx) setStatus(s realtime.Status) {
	st := t.st
	s = st.honest(s)
	st.finalizeLocked()
	if s.Since.IsZero() {
		s.Since = time.Now()
	}
	if d := st.d; d != nil {
		prev, records := st.status, len(st.byUID)
		t.after = append(t.after, func() {
			slox.Debug(d.ctx, "rt.store.status", "store", d.store, "from", realtime.StateName(prev.State), "to", realtime.StateName(s.State),
				"message", s.Message, "synced", s.Synced, "loaded", s.Loaded, "expected", s.Expected, "records", records,
				"in_state_ms", realtime.Ms(s.Since.Sub(prev.Since)), "details_pending", s.Details.Pending, "details_loaded", s.Details.Loaded,
				"details_on_demand", s.Details.OnDemand, "details_state", realtime.StateName(s.Details.State))
		})
	}
	st.status = s
	st.statusDirty.Store(false)
	st.seq++
	st.ready = append(st.ready, event{seq: st.seq, status: &s})
}

// finalizeLocked closes the open batch: it becomes the next committed batch.
// Callers hold mu.
func (st *Store) finalizeLocked() {
	if len(st.open) == 0 {
		return
	}
	st.seq++
	st.ready = append(st.ready, event{seq: st.seq, changes: st.open})
	st.open = nil
}

func (t *tx) remove(rec *realtime.Record) {
	delete(t.st.byUID, rec.UID)
	if t.st.byName[nsName{rec.Namespace, rec.Name}] == rec {
		delete(t.st.byName, nsName{rec.Namespace, rec.Name})
	}
	t.change(rec, nil)
}

// install commits rec as the object's new state, replacing cur and any other
// UID holding the same name.
func (t *tx) install(cur, rec *realtime.Record) {
	st := t.st
	if st.rowsOnly.Load() {
		rec.Object = realtime.Packed{}
	}
	name := nsName{rec.Namespace, rec.Name}
	if other := st.byName[name]; other != nil && other.UID != rec.UID {
		t.remove(other)
	}
	if cur != nil && (cur.Namespace != rec.Namespace || cur.Name != rec.Name) && st.byName[nsName{cur.Namespace, cur.Name}] == cur {
		delete(st.byName, nsName{cur.Namespace, cur.Name})
	}
	rec.Version = realtime.NextVersion()
	st.byUID[rec.UID] = rec
	st.byName[name] = rec
	t.change(cur, rec)
}

// commitLoop is the single committer. A committed batch stays open while
// the dispatcher is still delivering earlier ones, so listeners that fall
// behind get fewer, larger batches and never pace the commits; a batch
// closes when the dispatcher is idle, when it reaches maxOpen changes, at a
// status, or when Subscribe needs a boundary for its snapshot.
func (st *Store) commitLoop() {
	proj := st.parent.cfg.Projector
	gvr := st.key.GVR
	intern := st.intern
	plans := st.cplans
	pending := make([]job, 0, maxBatch)
	// Jobs that arrived before an earlier-numbered one, by number.
	held := map[uint64]job{}
	next := uint64(1)
	open := false
	d := st.d
	for {
		var tick, flush <-chan time.Time
		if open {
			tick = time.After(openDelay)
		}
		if d != nil && d.cur.jobs > 0 {
			flush = time.After(ingestEvery)
		}
		pending = pending[:0]
		if _, ready := held[next]; !ready {
			if st.statusDirty.Load() && len(st.commitCh) == 0 {
				if !st.publishStatus() {
					return
				}
				continue
			}
			select {
			case j := <-st.commitCh:
				held[j.seq] = j
			case <-st.wake:
			case <-tick:
			case <-flush:
				d.flush(st.Len())
				continue
			case <-st.quit:
				return
			}
		}
	drain:
		for range maxBatch {
			select {
			case j := <-st.commitCh:
				held[j.seq] = j
			default:
				break drain
			}
		}
		for len(pending) < maxBatch {
			j, ok := held[next]
			if !ok {
				break
			}
			delete(held, next)
			next++
			pending = append(pending, j)
		}
		var t0 time.Time
		if d != nil {
			t0 = time.Now()
		}
		// The column-set check runs here, in the single committer and before
		// the index lock, so a worker that raced a set change cannot win
		// and a slow reprojection never blocks readers.
		cols := proj.Columns(gvr)
		for i := range pending {
			p := &pending[i]
			if p.rec == nil {
				continue
			}
			for p.rec.Columns != cols {
				rec := st.contained(func() *realtime.Record {
					return st.recompute(p.rec, cols, p.step.partial, intern, plans)
				})
				if rec == nil {
					break
				}
				p.rec = rec
				cols = proj.Columns(gvr)
			}
		}
		var p ingest
		if d != nil {
			p = ingest{passes: 1, jobs: len(pending), recompute: time.Since(t0)}
			for i := range pending {
				switch pending[i].kind {
				case jobUpsert:
					p.upserts++
				case jobDelete:
					p.deletes++
				}
			}
			t0 = time.Now()
		}
		t := &tx{st: st}
		st.mu.Lock()
		for i := range pending {
			st.apply(t, &pending[i])
			pending[i] = job{}
		}
		st.applied.Store(next - 1)
		t.endPass()
		if len(st.events) == 0 || len(st.open) >= maxOpen {
			st.finalizeLocked()
		}
		ready := st.ready
		st.ready = nil
		open = len(st.open) > 0
		st.bytes += t.delta
		records := len(st.byUID)
		st.mu.Unlock()
		if d != nil {
			p.apply, p.changes, p.unchanged = time.Since(t0), t.changes, t.unchanged
			t0 = time.Now()
		}
		if t.delta != 0 {
			st.parent.budget.add(t.delta)
		}
		for _, e := range ready {
			select {
			case st.events <- e:
			case <-st.quit:
				return
			}
		}
		if d != nil {
			p.dispatchWait = time.Since(t0)
			d.pass(p)
			if d.due() {
				d.flush(records)
			}
		}
		for _, fn := range t.after {
			fn()
		}
	}
}

func (st *Store) apply(t *tx, j *job) {
	switch j.kind {
	case jobUpsert:
		if j.step.dead.Load() {
			return
		}
		if j.rec == nil {
			t.lacking(j.uid, lack{step: j.step})
			return
		}
		defer t.hasAgain(j.uid)
		if st.multi {
			t.upsert(j.step, j.rec)
			return
		}
		rec := j.rec
		cur := st.byUID[rec.UID]
		if rec.ResourceVersion != "" && st.unchanged(j.step, cur, rec.ResourceVersion, rec.Columns) {
			t.unchanged++
			return
		}
		t.install(cur, rec)
		delete(j.step.redo, rec.UID)
	case jobReproject:
		// The retired first sweep is stopped, but its kept entries are
		// visible and follow column-set changes like any other.
		if (j.step.dead.Load() && j.step != st.frozen) || j.rec == nil {
			return
		}
		if st.multi {
			uid := j.base.UID
			if j.step.entries[uid] != j.base {
				return
			}
			held := st.heldVisible(uid)
			t.putEntry(j.step, j.base, j.rec)
			t.reprojected(j)
			if j.full {
				delete(j.step.redo, uid)
			}
			t.settle(uid, held)
			return
		}
		cur := st.byUID[j.base.UID]
		if cur != j.base {
			return
		}
		t.install(cur, j.rec)
		t.reprojected(j)
		if j.full {
			delete(j.step.redo, j.rec.UID)
		}
	case jobDelete:
		if j.step.dead.Load() {
			return
		}
		defer t.hasAgain(j.uid)
		if st.multi {
			t.delete(j.step, j.uid, j.rv)
			return
		}
		if cur := st.byUID[j.uid]; cur != nil {
			t.remove(cur)
		}
	case jobMarker:
		m := j.marker
		if m.op != nil {
			m.op(t)
		}
		t.after = append(t.after, func() { close(m.done) })
	}
}

// reprojected keeps whether the cells of j could be computed.
func (t *tx) reprojected(j *job) {
	l, ok := t.st.lacks[j.base.UID]
	switch {
	case ok && !l.cells:
	case j.failed:
		t.lacking(j.base.UID, lack{step: j.step, cells: true})
	default:
		t.hasAgain(j.base.UID)
	}
}

// upsert commits rec as s's entry in multi mode.
func (t *tx) upsert(s *step, rec *realtime.Record) {
	st := t.st
	if _, err := strconv.ParseUint(rec.ResourceVersion, 10, 64); err != nil {
		slox.Info(st.ctx, "realtime store: an unparsable resourceVersion under a load plan, restarting by the default plan",
			"key", st.key, "uid", rec.UID, "resource_version", rec.ResourceVersion)
		t.fallBack("fallback_rv")
		return
	}
	s.advance(rec.ResourceVersion)
	cur := s.entries[rec.UID]
	if st.unchanged(s, cur, rec.ResourceVersion, rec.Columns) {
		t.unchanged++
		return
	}
	// The first sweep keeps no entry of a UID a step shows (package comment,
	// "Load plans"): it could not be shown while the step holds the UID.
	if s.role == realtime.RoleFirst && st.shownByStep(rec.UID) {
		t.unchanged++
		return
	}
	held := st.heldVisible(rec.UID)
	t.putEntry(s, cur, rec)
	delete(s.redo, rec.UID)
	if f := st.first; s.role == realtime.RoleStep && f != nil && !st.hidden(rec) {
		if old := f.entries[rec.UID]; old != nil {
			delete(f.entries, rec.UID)
			t.account(old, nil)
		}
	}
	t.settle(rec.UID, held)
}

// delete removes s's entry of uid in multi mode, recording a tombstone at a
// parsable rv.
func (t *tx) delete(s *step, uid, rv string) {
	st := t.st
	s.advance(rv)
	t.recordTomb(uid, rv)
	held := st.heldVisible(uid)
	if rec := s.entries[uid]; rec != nil {
		delete(s.entries, uid)
		t.account(rec, nil)
	}
	t.settle(uid, held)
}

// publishStatus delivers a status whose Details counts changed without a
// status of their own, once the committer is idle. It reports false when
// the Store is shutting down.
func (st *Store) publishStatus() bool {
	t := &tx{st: st}
	st.mu.Lock()
	t.setStatus(st.status)
	ready := st.ready
	st.ready = nil
	st.mu.Unlock()
	for _, e := range ready {
		select {
		case st.events <- e:
		case <-st.quit:
			return false
		}
	}
	for _, fn := range t.after {
		fn()
	}
	return true
}

func (st *Store) dispatchLoop() {
	var subs []*listener
	for {
		var e event
		select {
		case e = <-st.events:
		case <-st.quit:
			return
		}
		st.lmu.Lock()
		subs = subs[:0]
		for _, l := range st.listeners {
			subs = append(subs, l)
		}
		st.lmu.Unlock()
		for _, l := range subs {
			if l.dead.Load() || e.seq <= l.after {
				continue
			}
			if e.status != nil {
				l.l.OnStatus(*e.status)
			} else {
				l.l.OnChanges(e.changes)
			}
		}
		clear(subs)
	}
}

// start begins plan, behind everything queued; Acquire calls it for a fresh
// Store.
func (st *Store) start() {
	st.mu.Lock()
	if st.begun {
		st.mu.Unlock()
		return
	}
	st.begun = true
	// Before any Source runs nothing else writes the index, so the first
	// steps start here, synchronously, and the committer delivers what the
	// start published.
	t := &tx{st: st}
	t.begin(st.parent.planFor(st), "start")
	st.mu.Unlock()
	for _, fn := range t.after {
		fn()
	}
	select {
	case st.wake <- struct{}{}:
	default:
	}
}

func (st *Store) sourceRunning() bool {
	st.runMu.Lock()
	defer st.runMu.Unlock()
	for s := range st.active {
		if s.src {
			return true
		}
	}
	return false
}

// restartSource relists: every running step's Source is replaced, and each
// step's next snapshot reconciles its entries.
func (st *Store) restartSource() { st.restartSteps(nil) }

// restartSteps is restartSource for the running steps among only; nil for
// all.
func (st *Store) restartSteps(only []*step) {
	st.relistMu.Lock()
	defer st.relistMu.Unlock()
	st.runMu.Lock()
	var steps []*step
	var dones []chan struct{}
	for s := range st.active {
		if only != nil && !slices.Contains(only, s) {
			continue
		}
		steps = append(steps, s)
		if s.cancel != nil {
			s.cancel()
			dones = append(dones, s.done)
		}
	}
	st.runMu.Unlock()
	for _, done := range dones {
		select {
		case <-done:
		case <-st.quit:
			return
		}
	}
	for _, s := range steps {
		if err := st.runStep(s); err != nil {
			slox.Warn(s.ctx, "realtime store: no source", "key", st.key, "error", err)
			msg := err.Error()
			st.barrier(func(t *tx) { t.stepStatus(s, realtime.Status{State: realtime.StateError, Message: msg}) })
		}
	}
}

// stopSources stops every step's Source and waits for them; with off they
// stay stopped until sourcesOn.
func (st *Store) stopSources(off bool) {
	st.runMu.Lock()
	if off {
		st.srcOn = false
	}
	var dones []chan struct{}
	for s := range st.active {
		if s.cancel != nil {
			s.cancel()
			dones = append(dones, s.done)
		}
		if off {
			delete(st.active, s)
		}
	}
	st.runMu.Unlock()
	for _, done := range dones {
		<-done
	}
}

func (st *Store) sourcesOn() {
	st.runMu.Lock()
	st.srcOn = true
	st.runMu.Unlock()
}

// relist lists steps again, because entries of theirs need the objects back.
// A step already relisting for that reason is left alone: when its snapshot
// ends, the backfill looks again (sink.EndReplace). So is a retired first
// sweep, whose entries go soon.
func (st *Store) relist(steps []*step) {
	var todo []*step
	for _, s := range steps {
		if !s.dead.Load() && s.relistFrom.CompareAndSwap(0, s.gen.Load()+1) {
			todo = append(todo, s)
		}
	}
	if len(todo) > 0 {
		go st.restartSteps(todo)
	}
}

// relistAll is relist for every step: the Store keeps the objects from now
// on.
func (st *Store) relistAll() {
	st.mu.RLock()
	steps := st.allSteps()
	st.mu.RUnlock()
	st.relist(steps)
}

// shutdown stops the Sources, then the pipeline, and returns the Store's
// memory to the budget.
func (st *Store) shutdown() {
	st.stopSources(true)
	st.runs.Wait()
	st.quitOnce.Do(func() { close(st.quit) })
	st.done.Wait()
	st.mu.Lock()
	if st.frozenTimer != nil {
		st.frozenTimer.Stop()
	}
	if st.tombTimer != nil {
		st.tombTimer.Stop()
	}
	if d := st.d; d != nil {
		slox.Debug(d.ctx, "rt.store.shutdown", "store", d.store, "records", len(st.byUID), "bytes", st.bytes,
			"lifetime_ms", realtime.Ms(time.Since(st.created)))
	}
	freed := st.bytes
	st.bytes, st.objBytes = 0, 0
	st.mu.Unlock()
	st.parent.budget.add(-freed)
	st.parent.kickBudget()
	if freed > collectAbove {
		go collect()
	}
}

// collectAbove is the size of a Store whose end is worth a collection.
const collectAbove = 16 << 20

// collect returns the memory of what is gone to the system: in an idle
// process the next collection is up to two minutes away, and the runtime
// gives back only what the collection before the last did not need.
func collect() {
	runtime.GC()
	runtime.GC()
}

// dropObjects switches the Store to rows-only mode (section 3.3): new
// commits keep no object bytes and every Record is recommitted without them.
func (st *Store) dropObjects() chan struct{} {
	st.rowsOnly.Store(true)
	return st.barrier(func(t *tx) {
		if !st.multi {
			for _, rec := range st.byUID {
				if rec.Object.None() {
					continue
				}
				cp := *rec
				cp.Object = realtime.Packed{}
				t.install(rec, &cp)
			}
			return
		}
		for _, s := range st.allSteps() {
			for uid, rec := range s.entries {
				if rec.Object.None() {
					continue
				}
				cp := *rec
				cp.Object = realtime.Packed{}
				cp.Version = realtime.NextVersion()
				s.entries[uid] = &cp
				t.account(rec, &cp)
				if st.byUID[uid] == rec {
					st.byUID[uid] = &cp
					if st.byName[nsName{rec.Namespace, rec.Name}] == rec {
						st.byName[nsName{rec.Namespace, rec.Name}] = &cp
					}
					t.publish(rec, &cp)
				}
			}
		}
	})
}

// clearRecords stops every step, deletes every Record and sets status,
// behind everything queued.
func (st *Store) clearRecords(status realtime.Status) chan struct{} {
	return st.barrier(func(t *tx) {
		t.clear()
		st.multi = false
		t.setStatus(status)
	})
}
