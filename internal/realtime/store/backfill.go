package store

import (
	"maps"
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// The backfill (docs/REALTIME_REDESIGN.md, section 6.3) keeps this true
// whatever interleaves with it:
//
//	Once a column set or the state outside the objects (a plugin's output or
//	load, drain state) has changed and the Store has settled, every entry
//	was projected against the newest set and after the last such change.
//
// Whether an entry is behind can be read off it (behind): its ColumnSet, its
// Epoch, and its step's redo set. A Record computed before a change can
// still be in the ingest pipeline when the change arrives, so the loop first
// queues a barrier: what was queued before it is committed, and visible to
// the scan, once it runs, and what is queued after it is projected after the
// change. After its last chunk a pass scans again, until nothing is behind;
// that catches entries replaced by copies while a chunk was on its way.
// Every entry brought up to date gets a new Record.Version, so Views and
// Sessions send it again.
//
// One loop serves every kind of change, in chunks. A chunk is queued behind
// the ingest already queued, and the next one waits until it is committed,
// so live updates wait at most one chunk and at most one chunk's objects are
// decoded at a time (pace.go bounds the garbage). Between chunks the loop
// takes new requests, and each chunk takes the rows a View shows
// (FocusBackfill) first, then the objects whose outside state changed by
// key, then the rest. An entry only behind on columns gets the cells its set
// lacks (or holds with another definition) and keeps the others; any other
// entry gets all its cells again. An entry that only has cells the set
// dropped is remapped after ShrinkDelay, so a set that shrinks and grows
// back (a plugin reloaded, a filter typed again) costs nothing
// when the Projector hands the earlier set back.
//
// An entry without a stored object (a rows-only Store) that needs cells makes
// its step relist instead. A change during that relist leaves entries
// already delivered behind, so the end of the relist asks for another scan.

const (
	DefaultBackfillChunk = 512
	// Longer than a Store waits for somebody to come back: one that goes is
	// not remapped first.
	DefaultShrinkDelay = 10 * time.Minute
	// maxFocus bounds the UIDs waiting to be taken first.
	maxFocus = 4096
)

type backfillCounters struct {
	passes, chunks, computed, remapped, full, focused atomic.Int64
}

// BackfillStats counts what the Store's backfills did since it started.
type BackfillStats struct {
	// Scans that found entries to compute or remap, and chunks queued.
	Passes, Chunks int64
	// Records whose new cells were computed from the stored object; Records
	// only remapped (no new cell); Records computed whole (OnReproject).
	Computed, Remapped, Full int64
	// Records a View's focus moved ahead.
	Focused int64
}

func (st *Store) BackfillStats() BackfillStats {
	c := &st.bfStats
	return BackfillStats{Passes: c.passes.Load(), Chunks: c.chunks.Load(), Computed: c.computed.Load(),
		Remapped: c.remapped.Load(), Full: c.full.Load(), Focused: c.focused.Load()}
}

// carryPlan says how a Record on one set becomes a Record on another.
type carryPlan struct {
	// Per id of the target set: the index of the cell to carry over, or -1.
	take []int
	// The ids to compute, nil when there are none; at[k] is the index of
	// missing.IDs[k] in the target set.
	missing *realtime.ColumnSet
	at      []int
}

// carryPlans caches plans by (from, to); one per goroutine.
type carryPlans map[[2]*realtime.ColumnSet]*carryPlan

func (ps carryPlans) get(from, to *realtime.ColumnSet) *carryPlan {
	k := [2]*realtime.ColumnSet{from, to}
	if p := ps[k]; p != nil {
		return p
	}
	if len(ps) >= 32 {
		clear(ps)
	}
	p := &carryPlan{take: make([]int, len(to.IDs))}
	var ids []string
	var gens []uint64
	for i := range to.IDs {
		if j, ok := to.Carry(i, from); ok {
			p.take[i] = j
			continue
		}
		p.take[i] = -1
		ids = append(ids, to.IDs[i])
		p.at = append(p.at, i)
		if g, ok := to.Gen(i); ok {
			gens = append(gens, g)
		}
	}
	if len(ids) > 0 {
		// The ids keep their generations: the Projector evaluates exactly
		// the definitions of to, whatever its set is by then.
		p.missing = realtime.BuildColumnSet(realtime.ColumnSetSpec{IDs: ids, Gens: gens})
	}
	ps[k] = p
	return p
}

// behind reports whether rec, s's entry, is not current: its cells are of an
// older set (proj.Columns gives cols), or were projected before the state
// outside the objects last changed. whole says a carried-over cell may be
// out of date, so all of them are computed again. mu held.
func (st *Store) behind(s *step, rec *realtime.Record, cols *realtime.ColumnSet) (behind, whole bool) {
	whole = rec.Epoch != st.epoch.Load()
	if !whole && len(s.redo) > 0 {
		_, whole = s.redo[rec.UID]
	}
	return whole || rec.Columns != cols, whole
}

// requestBackfill asks for the Records that a change left behind to be
// brought up to date: a new column set, or, with outside, a change of state
// the enrichers read outside the objects, of every object or of keys. The
// change must be visible to Projector calls that begin after this.
func (st *Store) requestBackfill(outside bool, keys []realtime.ObjectKey) {
	st.bfMu.Lock()
	if outside && keys != nil {
		st.bfKeys = append(st.bfKeys, keys...)
	} else {
		st.bfScan = true
		if outside {
			st.epoch.Add(1)
		}
	}
	if st.bfRunning {
		st.bfMu.Unlock()
		select {
		case st.bfWake <- struct{}{}:
		default:
		}
		return
	}
	st.bfRunning = true
	st.bfMu.Unlock()
	go caught.Loop(st.parent.ctx, "bringing the rows of a list up to date", st.backfillLoop)
}

// FocusBackfill implements realtime.BackfillFocus. Focus that arrives
// before the pass has scanned is kept for it.
func (st *Store) FocusBackfill(uids []string) {
	if len(uids) == 0 {
		return
	}
	st.bfMu.Lock()
	st.bfFocus = append(st.bfFocus, uids...)
	if n := len(st.bfFocus); n > maxFocus {
		st.bfFocus = append(st.bfFocus[:0], st.bfFocus[n-maxFocus:]...)
	}
	st.bfMu.Unlock()
}

// target is one entry to bring up to date.
type target struct {
	step *step
	uid  string
}

// pass is what one scan found behind and is not handled yet.
type pass struct {
	// Entries that need cells computed, and those that only drop cells.
	grow, shrink []target
	// When shrink may be remapped.
	shrinkAt time.Time
	// The last of grow or shrink was handled: scan again.
	verify bool

	// For the debug log.
	start          time.Time
	before         BackfillStats
	nGrow, nShrink int
}

func (st *Store) backfillLoop() {
	p := &pass{}
	defer func() { st.passDone(p) }()
	for {
		scan, ok := st.takeRequests()
		if !ok {
			return
		}
		if scan || p.verify {
			at := p.shrinkAt
			if scan {
				at = time.Now().Add(st.parent.cfg.ShrinkDelay)
			}
			st.passDone(p)
			p = st.scan(at)
		}
		batch, wait := st.nextChunk(p)
		switch {
		case len(batch) > 0:
			if !st.process(batch) {
				return
			}
			paceBackfill(st.parent.cfg.Budget)
		case p.verify:
		case wait > 0:
			if !st.waitRequest(wait) {
				return
			}
		case st.backfillIdle():
			return
		}
	}
}

// takeRequests takes what was requested since the last call and waits until
// everything queued before is committed. scan reports whether any entry may
// be behind; ok is false at shutdown.
func (st *Store) takeRequests() (scan, ok bool) {
	st.bfMu.Lock()
	scan, keys := st.bfScan, st.bfKeys
	st.bfScan, st.bfKeys = false, nil
	st.bfMu.Unlock()
	if !scan && len(keys) == 0 {
		return false, true
	}
	return scan, st.settle(func(*tx) { st.markRedo(keys) })
}

// settle runs op behind everything queued and waits for it. False at
// shutdown.
func (st *Store) settle(op func(*tx)) bool {
	done := st.barrier(op)
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	case <-st.quit:
		return false
	}
}

// markRedo marks the entries of keys as projected before the state outside
// them changed. Later entries of the same objects are projected after it.
// Committer only.
func (st *Store) markRedo(keys []realtime.ObjectKey) {
	steps, entriesOf := st.sets()
	for _, s := range steps {
		entries := entriesOf(s)
		maps.DeleteFunc(s.redo, func(uid string, _ struct{}) bool { return entries[uid] == nil })
		for _, k := range keys {
			uid := k.UID
			if uid == "" {
				if v := st.byName[nsName{k.Namespace, k.Name}]; v != nil {
					uid = v.UID
				}
			}
			if entries[uid] == nil {
				continue
			}
			if s.redo == nil {
				s.redo = map[string]struct{}{}
			}
			s.redo[uid] = struct{}{}
		}
	}
}

// backfillIdle ends the loop unless something was requested meanwhile.
func (st *Store) backfillIdle() bool {
	st.bfMu.Lock()
	defer st.bfMu.Unlock()
	if st.bfScan || len(st.bfKeys) > 0 {
		return false
	}
	st.bfRunning = false
	st.bfFocus = nil
	return true
}

// waitRequest waits until d passed or something was requested. False at
// shutdown.
func (st *Store) waitRequest(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-st.bfWake:
		return true
	case <-st.quit:
		return false
	}
}

// sets lists the steps whose entries a backfill visits, with the map that
// holds them: in single mode the one step's entries are the visible
// Records. mu held.
func (st *Store) sets() ([]*step, func(*step) map[string]*realtime.Record) {
	if st.multi {
		return st.allSteps(), func(s *step) map[string]*realtime.Record { return s.entries }
	}
	if len(st.steps) == 1 {
		return st.steps, func(*step) map[string]*realtime.Record { return st.byUID }
	}
	return nil, nil
}

// scan finds every entry that is behind. Steps with entries that need cells
// and have no stored object relist.
func (st *Store) scan(shrinkAt time.Time) *pass {
	p := &pass{shrinkAt: shrinkAt, start: time.Now(), before: st.BackfillStats()}
	cols := st.parent.cfg.Projector.Columns(st.key.GVR)
	plans := carryPlans{}
	var relist []*step
	st.mu.RLock()
	steps, entriesOf := st.sets()
	for _, s := range steps {
		bare := false
		for uid, rec := range entriesOf(s) {
			behind, whole := st.behind(s, rec, cols)
			switch {
			case !behind:
			case !whole && plans.get(rec.Columns, cols).missing == nil:
				p.shrink = append(p.shrink, target{s, uid})
			case rec.Object.None():
				bare = true
			default:
				p.grow = append(p.grow, target{s, uid})
			}
		}
		if bare {
			relist = append(relist, s)
		}
	}
	st.mu.RUnlock()
	st.relist(relist)
	p.nGrow, p.nShrink = len(p.grow), len(p.shrink)
	if p.nGrow+p.nShrink > 0 {
		st.bfStats.passes.Add(1)
	}
	return p
}

// passDone writes the debug log's line of a pass that had work.
func (st *Store) passDone(p *pass) {
	d := st.d
	if d == nil || p.nGrow+p.nShrink == 0 {
		return
	}
	after := st.BackfillStats()
	slox.Debug(d.ctx, "rt.store.backfill", "store", d.store, "grow", p.nGrow, "shrink", p.nShrink,
		"computed", after.Computed-p.before.Computed, "whole", after.Full-p.before.Full, "remapped", after.Remapped-p.before.Remapped,
		"chunks", after.Chunks-p.before.Chunks, "focused", after.Focused-p.before.Focused, "ms", realtime.Ms(time.Since(p.start)))
}

// nextChunk takes the next chunk of work; with none to do yet, wait is how
// long until there is, 0 when there is none at all.
func (st *Store) nextChunk(p *pass) (batch []target, wait time.Duration) {
	chunk := st.parent.cfg.BackfillChunk
	batch = st.urgent(chunk, len(p.grow) > 0)
	if n := min(chunk-len(batch), len(p.grow)); n > 0 {
		batch = append(batch, p.grow[:n]...)
		p.grow = p.grow[n:]
		p.verify = len(p.grow) == 0
	}
	if len(batch) > 0 || p.verify || len(p.shrink) == 0 {
		return batch, 0
	}
	if wait := time.Until(p.shrinkAt); wait > 0 {
		return nil, wait
	}
	n := min(chunk, len(p.shrink))
	batch, p.shrink = p.shrink[:n], p.shrink[n:]
	p.verify = len(p.shrink) == 0
	return batch, 0
}

// urgent takes the entries to do before the rest, at most limit: the
// waiting focus, then the objects whose outside state changed. With more,
// the latter leave half the chunk to the pass, so a plugin whose output
// keeps coming does not hold it up.
func (st *Store) urgent(limit int, more bool) []target {
	st.bfMu.Lock()
	uids := st.bfFocus
	st.bfFocus = nil
	st.bfMu.Unlock()
	cols := st.parent.cfg.Projector.Columns(st.key.GVR)
	plans := carryPlans{}
	var out []target
	var relist []*step
	st.mu.RLock()
	steps, entriesOf := st.sets()
	for len(uids) > 0 && len(out) < limit {
		uid := uids[0]
		uids = uids[1:]
		for _, s := range steps {
			rec := entriesOf(s)[uid]
			if rec == nil || rec.Object.None() {
				continue
			}
			if behind, whole := st.behind(s, rec, cols); whole || (behind && plans.get(rec.Columns, cols).missing != nil) {
				out = append(out, target{s, uid})
			}
		}
	}
	focused := len(out)
	if more {
		limit = max(limit/2, 1)
	}
	for _, s := range steps {
		if len(s.redo) == 0 {
			continue
		}
		entries := entriesOf(s)
		bare := false
		for uid := range s.redo {
			if len(out) >= limit {
				break
			}
			switch rec := entries[uid]; {
			case rec == nil:
			case rec.Object.None():
				bare = true
			default:
				out = append(out, target{s, uid})
			}
		}
		if bare {
			relist = append(relist, s)
		}
	}
	st.mu.RUnlock()
	if len(uids) > 0 {
		// More than a chunk of rows on screen: the next one goes on.
		st.bfMu.Lock()
		st.bfFocus = append(uids, st.bfFocus...)
		st.bfMu.Unlock()
	}
	st.bfStats.focused.Add(int64(focused))
	st.relist(relist)
	return out
}

// process queues one chunk, the targets whose current entry is still
// behind, and waits until it is committed. False at shutdown.
func (st *Store) process(batch []target) bool {
	cols := st.parent.cfg.Projector.Columns(st.key.GVR)
	plans := carryPlans{}
	jobs := make([]job, 0, len(batch))
	seen := make(map[*realtime.Record]bool, len(batch))
	st.mu.RLock()
	_, entriesOf := st.sets()
	for _, tg := range batch {
		if entriesOf == nil {
			break
		}
		rec := entriesOf(tg.step)[tg.uid]
		if rec == nil || seen[rec] {
			continue
		}
		seen[rec] = true
		behind, whole := st.behind(tg.step, rec, cols)
		if !behind || (rec.Object.None() && (whole || plans.get(rec.Columns, cols).missing != nil)) {
			// Without its object since the scan: the next one relists.
			continue
		}
		jobs = append(jobs, job{kind: jobReproject, step: tg.step, base: rec, full: whole})
	}
	st.mu.RUnlock()
	if len(jobs) == 0 {
		return true
	}
	for _, j := range jobs {
		if !st.enqueue(st.shardOf(j.base.UID), j) {
			return false
		}
	}
	st.bfStats.chunks.Add(1)
	return st.settle(nil)
}
