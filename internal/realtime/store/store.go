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
// Workers are sharded by UID, so jobs for one object stay in order. The
// committer is the only goroutine that changes the index; it applies batches
// under mu and hands them to the dispatcher, which calls listeners outside
// every lock. A slow listener therefore delays only later deliveries, never
// a commit, until the bounded event queue between the two fills.
type Store struct {
	parent *Stores
	key    realtime.SourceKey
	ctx    context.Context

	// Guarded by parent.mu.
	refs     int
	grace    *time.Timer
	lastUsed time.Time
	created  time.Time
	removed  bool
	tooLarge bool
	cutSize  int64

	quit     chan struct{}
	quitOnce sync.Once
	done     sync.WaitGroup
	shards   []chan job
	commitCh chan job
	events   chan event
	seed     maphash.Seed

	// srcMu serialises Source starts, stops and restarts.
	srcMu     sync.Mutex
	srcCancel context.CancelFunc
	srcDone   chan struct{}
	srcGen    atomic.Uint64

	rowsOnly atomic.Bool

	// mu guards the index. Only the committer writes under it.
	mu       sync.RWMutex
	byUID    map[string]*realtime.Record
	byName   map[nsName]*realtime.Record
	status   realtime.Status
	seq      uint64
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
	kind   jobKind
	obj    *unstructured.Unstructured
	uid    string
	base   *realtime.Record
	full   bool
	rec    *realtime.Record
	marker *marker
}

// marker is a barrier through every shard: its op runs in the committer once
// all shards passed it, i.e. after every job enqueued before it.
type marker struct {
	remaining int
	op        func(tx *tx)
	done      chan struct{}
}

type event struct {
	seq     uint64
	changes []realtime.Change
	status  *realtime.Status
}

const (
	maxBatch    = 1024
	eventsQueue = 256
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
		seed:      maphash.MakeSeed(),
		byUID:     map[string]*realtime.Record{},
		byName:    map[nsName]*realtime.Record{},
		status:    realtime.Status{State: realtime.StateSyncing, Since: time.Now()},
		listeners: map[int]*listener{},
	}
	st.shards = make([]chan job, parent.cfg.Workers)
	for i := range st.shards {
		st.shards[i] = make(chan job, parent.cfg.QueueSize)
		st.done.Go(func() { st.worker(st.shards[i]) })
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

func (st *Store) Subscribe(l realtime.StoreListener) ([]*realtime.Record, func()) {
	st.mu.RLock()
	snap := slices.Collect(maps.Values(st.byUID))
	sub := &listener{l: l, after: st.seq}
	st.lmu.Lock()
	id := st.nextL
	st.nextL++
	st.listeners[id] = sub
	st.lmu.Unlock()
	st.mu.RUnlock()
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

func (st *Store) enqueue(shard int, j job) bool {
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
	m := &marker{remaining: len(st.shards), op: op, done: make(chan struct{})}
	for i := range st.shards {
		if !st.enqueue(i, job{kind: jobMarker, marker: m}) {
			return nil
		}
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

func (st *Store) worker(in chan job) {
	intern := newInterner()
	proj := st.parent.cfg.Projector
	gvr := st.key.GVR
	for {
		var j job
		select {
		case j = <-in:
		case <-st.quit:
			return
		}
		switch j.kind {
		case jobUpsert:
			j.rec = build(gvr, j.obj, proj.Columns(gvr), proj, intern)
			j.obj = nil
		case jobReproject:
			j.rec = st.reprojected(j.base, j.full, intern)
			if j.rec == nil {
				continue
			}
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
	return withCells(base, cols, intern.cells(proj.Project(st.key.GVR, cols, obj)))
}

// tx is one committer batch, applied under mu.
type tx struct {
	st      *Store
	events  []event
	changes []realtime.Change
	after   []func()
	delta   int64
}

func (t *tx) change(old, new *realtime.Record) {
	t.changes = append(t.changes, realtime.Change{Old: old, New: new})
	t.delta += estimate(new) - estimate(old)
	if old != nil {
		t.st.objBytes -= int64(len(old.Object))
	}
	if new != nil {
		t.st.objBytes += int64(len(new.Object))
	}
}

func (t *tx) flush() {
	if len(t.changes) == 0 {
		return
	}
	t.st.seq++
	t.events = append(t.events, event{seq: t.st.seq, changes: t.changes})
	t.changes = nil
}

func (t *tx) setStatus(s realtime.Status) {
	t.flush()
	if s.Since.IsZero() {
		s.Since = time.Now()
	}
	t.st.status = s
	t.st.seq++
	t.events = append(t.events, event{seq: t.st.seq, status: &s})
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

func (st *Store) commitLoop() {
	proj := st.parent.cfg.Projector
	gvr := st.key.GVR
	intern := newInterner()
	pending := make([]job, 0, maxBatch)
	for {
		var j job
		select {
		case j = <-st.commitCh:
		case <-st.quit:
			return
		}
		pending = append(pending[:0], j)
	drain:
		for len(pending) < maxBatch {
			select {
			case j := <-st.commitCh:
				pending = append(pending, j)
			default:
				break drain
			}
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
				p.rec = withCells(p.rec, cols, intern.cells(proj.Project(gvr, cols, obj)))
				cols = proj.Columns(gvr)
			}
		}
		t := &tx{st: st}
		st.mu.Lock()
		for i := range pending {
			st.apply(t, &pending[i])
			pending[i] = job{}
		}
		t.flush()
		st.bytes += t.delta
		st.mu.Unlock()
		if t.delta != 0 {
			st.parent.budget.add(t.delta)
		}
		for _, e := range t.events {
			select {
			case st.events <- e:
			case <-st.quit:
				return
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
		if cur != nil && rec.ResourceVersion != "" && cur.ResourceVersion == rec.ResourceVersion && cur.Columns == rec.Columns {
			return
		}
		t.install(cur, rec)
	case jobReproject:
		cur := st.byUID[j.base.UID]
		if cur != j.base {
			return
		}
		t.install(cur, j.rec)
	case jobDelete:
		if cur := st.byUID[j.uid]; cur != nil {
			t.remove(cur)
		}
	case jobMarker:
		m := j.marker
		m.remaining--
		if m.remaining > 0 {
			return
		}
		if m.op != nil {
			m.op(t)
		}
		t.after = append(t.after, func() { close(m.done) })
	}
}

// dispatchLoop delivers events in commit order. When listeners fall behind,
// the events that queued up meanwhile are delivered as one merged batch, so
// a slow listener costs one call per catch-up rather than one per commit,
// and the committer keeps going.
func (st *Store) dispatchLoop() {
	var subs []*listener
	var run []event
	var merged []realtime.Change
	for {
		var e event
		select {
		case e = <-st.events:
		case <-st.quit:
			return
		}
		run = append(run[:0], e)
	drain:
		for len(run) < eventsQueue {
			select {
			case e := <-st.events:
				run = append(run, e)
			default:
				break drain
			}
		}
		st.lmu.Lock()
		subs = subs[:0]
		for _, l := range st.listeners {
			subs = append(subs, l)
		}
		st.lmu.Unlock()
		for i := 0; i < len(run); {
			if run[i].status != nil {
				st.deliverStatus(subs, run[i])
				i++
				continue
			}
			j := i
			for j < len(run) && run[j].status == nil {
				j++
			}
			merged = st.deliverChanges(subs, run[i:j], merged)
			i = j
		}
		clear(subs)
		clear(run)
	}
}

func (st *Store) deliverStatus(subs []*listener, e event) {
	for _, l := range subs {
		if !l.dead.Load() && e.seq > l.after {
			l.l.OnStatus(*e.status)
		}
	}
}

// deliverChanges hands a run of change events to each listener as one
// slice, leaving out events from before the listener subscribed.
func (st *Store) deliverChanges(subs []*listener, run []event, buf []realtime.Change) []realtime.Change {
	if len(run) == 1 {
		for _, l := range subs {
			if !l.dead.Load() && run[0].seq > l.after {
				l.l.OnChanges(run[0].changes)
			}
		}
		return buf
	}
	buf = buf[:0]
	for _, e := range run {
		buf = append(buf, e.changes...)
	}
	for _, l := range subs {
		if l.dead.Load() || run[len(run)-1].seq <= l.after {
			continue
		}
		if run[0].seq > l.after {
			l.l.OnChanges(buf)
			continue
		}
		var own []realtime.Change
		for _, e := range run {
			if e.seq > l.after {
				own = append(own, e.changes...)
			}
		}
		l.l.OnChanges(own)
	}
	clear(buf)
	return buf
}

// startSource runs a fresh Source from the factory. Callers hold srcMu.
func (st *Store) startSourceLocked() {
	gen := st.srcGen.Add(1)
	src, err := st.parent.cfg.Sources(st.key)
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

func (st *Store) requestRelist() {
	go st.restartSource()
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
