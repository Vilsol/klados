package store

import (
	"context"
	"hash/maphash"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// Store is one cache filled by one Source (section 5.1). Ingest is a
// pipeline:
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
	events   chan event
	wake     chan struct{}
	seed     maphash.Seed

	// srcMu serialises Source starts, stops and restarts.
	srcMu     sync.Mutex
	srcCancel context.CancelFunc
	srcDone   chan struct{}
	srcGen    atomic.Uint64

	rowsOnly      atomic.Bool
	relistPending atomic.Bool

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

	lmu       sync.Mutex
	listeners map[int]*listener
	nextL     int

	bfMu      sync.Mutex
	bfRunning bool
	bfColumns bool
	bfAll     bool
	bfKeys    []realtime.ObjectKey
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
	seq    uint64
	kind   jobKind
	obj    *unstructured.Unstructured
	uid    string
	base   *realtime.Record
	full   bool
	rec    *realtime.Record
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
		seed:      maphash.MakeSeed(),
		byUID:     map[string]*realtime.Record{},
		byName:    map[nsName]*realtime.Record{},
		status:    realtime.Status{State: realtime.StateSyncing, Since: time.Now()},
		listeners: map[int]*listener{},
	}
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
	return rec.Object != nil || st.rowsOnly.Load()
}

// Upgrade is a no-op: every Store loads by DefaultPlan, so no full step
// waits for demand.
func (st *Store) Upgrade() {}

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
func (st *Store) enqueue(shard int, j job) bool {
	j.seq = st.jobSeq.Add(1)
	select {
	case st.shards[shard] <- j:
		return true
	case <-st.quit:
		return false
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
			j.rec = build(st.key, gr, j.obj, proj.Columns(gvr), proj, intern, ws)
			j.obj = nil
		case jobReproject:
			// A nil Record still goes on: the committer waits for its number.
			j.rec = st.reprojected(j.base, j.full, intern)
		}
		select {
		case st.commitCh <- j:
		case <-st.quit:
			return
		}
	}
}

// reprojected recomputes base's cells against the current column set: by
// remapping when no new id is needed and nothing outside the object changed,
// otherwise from the stored object. Nil when neither is possible (rows-only);
// the caller relists instead.
func (st *Store) reprojected(base *realtime.Record, full bool, intern *interner) *realtime.Record {
	proj := st.parent.cfg.Projector
	cols := proj.Columns(st.key.GVR)
	if !full {
		if cells, ok := remap(base, cols); ok {
			return withCells(base, cols, cells)
		}
	}
	if base.Object == nil {
		st.requestRelist()
		return nil
	}
	obj, err := decode(base.Object)
	if err != nil {
		slox.Warn(st.ctx, "realtime store: stored object does not decode", "gvr", st.key.GVR, "uid", base.UID, "error", err)
		return nil
	}
	return withCells(base, cols, intern.cells(proj.Project(st.key.Context, st.key.GVR, cols, obj, nil)))
}

// tx is one pass of the committer, applied under mu. Its changes join the
// Store's open batch; statuses and finalised batches go to the ready queue.
type tx struct {
	st    *Store
	after []func()
	delta int64
	// For the debug log.
	changes, unchanged int
}

func (t *tx) change(old, new *realtime.Record) {
	st := t.st
	t.changes++
	st.open = append(st.open, realtime.Change{Old: old, New: new})
	t.delta += estimate(new) - estimate(old)
	if old != nil {
		st.objBytes -= int64(len(old.Object))
	}
	if new != nil {
		st.objBytes += int64(len(new.Object))
	}
}

func (t *tx) setStatus(s realtime.Status) {
	st := t.st
	st.finalizeLocked()
	if s.Since.IsZero() {
		s.Since = time.Now()
	}
	if d := st.d; d != nil {
		prev, records := st.status, len(st.byUID)
		t.after = append(t.after, func() {
			slox.Debug(d.ctx, "rt.store.status", "store", d.store, "from", realtime.StateName(prev.State), "to", realtime.StateName(s.State),
				"message", s.Message, "synced", s.Synced, "loaded", s.Loaded, "expected", s.Expected, "records", records,
				"in_state_ms", realtime.Ms(s.Since.Sub(prev.Since)))
		})
	}
	st.status = s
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
		rec.Object = nil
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
	intern := newInterner()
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
				if p.rec.Object == nil {
					break
				}
				obj, err := decode(p.rec.Object)
				if err != nil {
					break
				}
				p.rec = withCells(p.rec, cols, intern.cells(proj.Project(st.key.Context, gvr, cols, obj, nil)))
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
		rec := j.rec
		cur := st.byUID[rec.UID]
		if cur != nil && rec.ResourceVersion != "" && cur.ResourceVersion == rec.ResourceVersion && cur.Columns == rec.Columns && st.complete(cur) {
			t.unchanged++
			return
		}
		t.install(cur, rec)
	case jobReproject:
		cur := st.byUID[j.base.UID]
		if j.rec == nil || cur != j.base {
			return
		}
		t.install(cur, j.rec)
	case jobDelete:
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

// startSource runs a fresh Source from the factory. Callers hold srcMu.
func (st *Store) startSourceLocked() {
	gen := st.srcGen.Add(1)
	src, err := st.parent.cfg.Sources(st.key, realtime.DefaultPlan().Steps[0])
	if err != nil {
		slox.Warn(st.ctx, "realtime store: no source", "key", st.key, "error", err)
		st.barrier(func(t *tx) { t.setStatus(realtime.Status{State: realtime.StateError, Message: err.Error()}) })
		st.srcCancel, st.srcDone = nil, nil
		return
	}
	ctx, cancel := context.WithCancel(st.ctx)
	done := make(chan struct{})
	st.srcCancel, st.srcDone = cancel, done
	go func() {
		defer close(done)
		src.Run(ctx, &sink{st: st, gen: gen})
	}()
}

// stopSourceLocked cancels the running Source and waits for Run to return.
// Callers hold srcMu.
func (st *Store) stopSourceLocked() {
	if st.srcCancel == nil {
		return
	}
	st.srcCancel()
	<-st.srcDone
	st.srcCancel, st.srcDone = nil, nil
}

func (st *Store) sourceRunning() bool {
	st.srcMu.Lock()
	defer st.srcMu.Unlock()
	return st.srcCancel != nil
}

func (st *Store) startSource() {
	st.srcMu.Lock()
	defer st.srcMu.Unlock()
	st.startSourceLocked()
}

// restartSource replaces the Source: a relist that Replace reconciles.
func (st *Store) restartSource() {
	st.srcMu.Lock()
	defer st.srcMu.Unlock()
	select {
	case <-st.quit:
		return
	default:
	}
	st.stopSourceLocked()
	st.startSourceLocked()
}

// requestRelist restarts the Source once for a reprojection that needs the
// objects back (rows-only mode); the next EndReplace re-arms it.
func (st *Store) requestRelist() {
	if st.relistPending.CompareAndSwap(false, true) {
		go st.restartSource()
	}
}

// shutdown stops the Source, then the pipeline, and returns the Store's
// memory to the budget.
func (st *Store) shutdown() {
	st.srcMu.Lock()
	st.stopSourceLocked()
	st.quitOnce.Do(func() { close(st.quit) })
	st.srcMu.Unlock()
	st.done.Wait()
	st.mu.Lock()
	if d := st.d; d != nil {
		slox.Debug(d.ctx, "rt.store.shutdown", "store", d.store, "records", len(st.byUID), "bytes", st.bytes,
			"lifetime_ms", realtime.Ms(time.Since(st.created)))
	}
	freed := st.bytes
	st.bytes, st.objBytes = 0, 0
	st.mu.Unlock()
	st.parent.budget.add(-freed)
	st.parent.kickBudget()
}

// requestBackfill schedules reprojection: of every Record whose column set
// is not current (columns), of every Record (all), or of keys.
func (st *Store) requestBackfill(columns, all bool, keys []realtime.ObjectKey) {
	st.bfMu.Lock()
	st.bfColumns = st.bfColumns || columns
	st.bfAll = st.bfAll || all
	if !all {
		st.bfKeys = append(st.bfKeys, keys...)
	}
	if st.bfRunning {
		st.bfMu.Unlock()
		return
	}
	st.bfRunning = true
	st.bfMu.Unlock()
	go st.backfillLoop()
}

func (st *Store) backfillLoop() {
	proj := st.parent.cfg.Projector
	for {
		st.bfMu.Lock()
		columns, all, keys := st.bfColumns, st.bfAll, st.bfKeys
		st.bfColumns, st.bfAll, st.bfKeys = false, false, nil
		if !columns && !all && len(keys) == 0 {
			st.bfRunning = false
			st.bfMu.Unlock()
			return
		}
		st.bfMu.Unlock()

		cols := proj.Columns(st.key.GVR)
		type target struct {
			rec  *realtime.Record
			full bool
		}
		var targets []target
		st.mu.RLock()
		if all {
			for _, rec := range st.byUID {
				targets = append(targets, target{rec, true})
			}
		} else {
			for _, k := range keys {
				rec := st.byUID[k.UID]
				if k.UID == "" {
					rec = st.byName[nsName{k.Namespace, k.Name}]
				}
				if rec != nil {
					targets = append(targets, target{rec, true})
				}
			}
			if columns {
				for _, rec := range st.byUID {
					if rec.Columns != cols {
						targets = append(targets, target{rec, false})
					}
				}
			}
		}
		st.mu.RUnlock()

		for _, tg := range targets {
			if !tg.full && st.bfPending() {
				break
			}
			if tg.rec.Object == nil {
				if _, ok := remap(tg.rec, cols); tg.full || !ok {
					st.requestRelist()
					break
				}
			}
			if !st.enqueue(st.shardOf(tg.rec.UID), job{kind: jobReproject, base: tg.rec, full: tg.full}) {
				return
			}
		}
	}
}

// bfPending reports whether a newer column-set change arrived, so a running
// backfill may stop early and restart against it.
func (st *Store) bfPending() bool {
	st.bfMu.Lock()
	defer st.bfMu.Unlock()
	return st.bfColumns
}

// dropObjects switches the Store to rows-only mode (section 3.3): new
// commits keep no object bytes and every Record is recommitted without them.
func (st *Store) dropObjects() chan struct{} {
	st.rowsOnly.Store(true)
	return st.barrier(func(t *tx) {
		for _, rec := range st.byUID {
			if rec.Object == nil {
				continue
			}
			cp := *rec
			cp.Object = nil
			t.install(rec, &cp)
		}
	})
}

// clearRecords deletes every Record and sets status, behind everything
// queued.
func (st *Store) clearRecords(status realtime.Status) chan struct{} {
	return st.barrier(func(t *tx) {
		for _, rec := range st.byUID {
			t.remove(rec)
		}
		t.setStatus(status)
	})
}
