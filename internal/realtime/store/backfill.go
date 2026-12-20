package store

import (
	"sync/atomic"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

// The backfill (docs/REALTIME_REDESIGN.md, section 6.3): after a column-set
// change a Store brings every Record to the new set. It is incremental: a
// Record gets only the cells its set lacks (or holds with another
// definition), computed from its stored object with one Project call over
// just those ids, and keeps every other cell. It runs in chunks: each chunk
// is queued behind the ingest already queued, and the next one waits until
// it is committed, so live updates wait at most one chunk and at most one
// chunk's objects are decoded at a time. Rows a View shows (FocusBackfill)
// go into the next chunk. A Record that only has cells the set dropped is
// remapped after ShrinkDelay, so a set that shrinks and grows back (a plugin
// reloaded) costs nothing when the Projector hands the earlier set back.

const (
	DefaultBackfillChunk = 512
	DefaultShrinkDelay   = 30 * time.Second
	// maxFocus bounds the UIDs waiting to be taken first.
	maxFocus = 4096
)

type backfillCounters struct {
	passes, chunks, computed, remapped, full, focused atomic.Int64
}

// BackfillStats counts what the Store's backfills did since it started.
type BackfillStats struct {
	// Column-set passes and chunks queued.
	Passes, Chunks int64
	// Records whose new cells were computed from the stored object; Records
	// only remapped (no new cell); Records reprojected whole (OnReproject).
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
		select {
		case st.bfWake <- struct{}{}:
		default:
		}
		return
	}
	st.bfRunning = true
	st.bfMu.Unlock()
	go st.backfillLoop()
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

// requested reports whether a column-set change, or a reprojection of
// everything, arrived since the pass began, which ends it: the loop scans
// again against the newest set.
func (st *Store) requested() bool {
	st.bfMu.Lock()
	defer st.bfMu.Unlock()
	return st.bfColumns || st.bfAll
}

// keysBetween reprojects the keys requested meanwhile (plugin output,
// drain state), between two chunks of a pass. False at shutdown.
func (st *Store) keysBetween() bool {
	st.bfMu.Lock()
	keys := st.bfKeys
	st.bfKeys = nil
	st.bfMu.Unlock()
	return len(keys) == 0 || st.reprojectWhole(false, keys)
}

func (st *Store) backfillLoop() {
	for {
		st.bfMu.Lock()
		columns, all, keys := st.bfColumns, st.bfAll, st.bfKeys
		st.bfColumns, st.bfAll, st.bfKeys = false, false, nil
		if !columns && !all && len(keys) == 0 {
			st.bfRunning = false
			st.bfFocus = nil
			st.bfMu.Unlock()
			return
		}
		st.bfMu.Unlock()
		if (all || len(keys) > 0) && !st.reprojectWhole(all, keys) {
			return
		}
		if columns && !st.columnPass() {
			return
		}
	}
}

// target is one entry to bring to the current set.
type target struct {
	step *step
	uid  string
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

// reprojectWhole reprojects every Record (all) or those of keys from their
// stored objects, in chunks. False at shutdown.
func (st *Store) reprojectWhole(all bool, keys []realtime.ObjectKey) bool {
	var targets []target
	st.mu.RLock()
	steps, entriesOf := st.sets()
	for _, s := range steps {
		entries := entriesOf(s)
		if all {
			for uid := range entries {
				targets = append(targets, target{s, uid})
			}
			continue
		}
		for _, k := range keys {
			uid := k.UID
			if uid == "" {
				if v := st.byName[nsName{k.Namespace, k.Name}]; v != nil {
					uid = v.UID
				}
			}
			if entries[uid] != nil {
				targets = append(targets, target{s, uid})
			}
		}
	}
	st.mu.RUnlock()
	chunk := st.parent.cfg.BackfillChunk
	for len(targets) > 0 {
		n := min(chunk, len(targets))
		ok, stop := st.process(targets[:n], true)
		if !ok {
			return false
		}
		if stop {
			return true
		}
		targets = targets[n:]
	}
	return true
}

// columnPass brings every entry to the current set: first those that need
// cells computed, rows a View shows ahead of the rest, then, after
// ShrinkDelay, those that only drop cells. It ends early, true, when a newer
// request arrives (the loop starts over against it). False at shutdown.
func (st *Store) columnPass() bool {
	cols := st.parent.cfg.Projector.Columns(st.key.GVR)
	plans := carryPlans{}
	var grow, shrink []target
	st.mu.RLock()
	steps, entriesOf := st.sets()
	for _, s := range steps {
		for uid, rec := range entriesOf(s) {
			if rec.Columns == cols {
				continue
			}
			if plans.get(rec.Columns, cols).missing != nil {
				grow = append(grow, target{s, uid})
			} else {
				shrink = append(shrink, target{s, uid})
			}
		}
	}
	st.mu.RUnlock()
	if len(grow) == 0 && len(shrink) == 0 {
		return true
	}
	st.bfStats.passes.Add(1)
	start := time.Now()
	before := st.BackfillStats()
	defer func() {
		if d := st.d; d != nil {
			after := st.BackfillStats()
			slox.Debug(d.ctx, "rt.store.backfill", "store", d.store, "grow", len(grow), "shrink", len(shrink),
				"computed", after.Computed-before.Computed, "remapped", after.Remapped-before.Remapped,
				"chunks", after.Chunks-before.Chunks, "focused", after.Focused-before.Focused, "ms", realtime.Ms(time.Since(start)))
		}
	}()

	chunk := st.parent.cfg.BackfillChunk
	for len(grow) > 0 {
		if st.requested() {
			return true
		}
		if !st.keysBetween() {
			return false
		}
		batch := st.focused(cols, chunk)
		n := min(chunk-len(batch), len(grow))
		batch = append(batch, grow[:n]...)
		grow = grow[n:]
		ok, stop := st.process(batch, false)
		if !ok {
			return false
		}
		if stop {
			return true
		}
		paceBackfill(st.parent.cfg.Budget)
	}
	if len(shrink) == 0 {
		return true
	}
	if ok, again := st.waitShrink(); !ok || again {
		return ok
	}
	for len(shrink) > 0 {
		if st.requested() {
			return true
		}
		if !st.keysBetween() {
			return false
		}
		n := min(chunk, len(shrink))
		ok, stop := st.process(shrink[:n], false)
		if !ok {
			return false
		}
		if stop {
			return true
		}
		shrink = shrink[n:]
	}
	return true
}

// focused takes the waiting focus: the entries of those UIDs not on cols,
// at most limit.
func (st *Store) focused(cols *realtime.ColumnSet, limit int) []target {
	st.bfMu.Lock()
	uids := st.bfFocus
	st.bfFocus = nil
	st.bfMu.Unlock()
	if len(uids) == 0 {
		return nil
	}
	var out []target
	seen := map[string]bool{}
	st.mu.RLock()
	steps, entriesOf := st.sets()
	for _, uid := range uids {
		if seen[uid] || len(out) >= limit {
			continue
		}
		seen[uid] = true
		for _, s := range steps {
			if rec := entriesOf(s)[uid]; rec != nil && rec.Columns != cols {
				out = append(out, target{s, uid})
			}
		}
	}
	st.mu.RUnlock()
	st.bfStats.focused.Add(int64(len(out)))
	return out
}

// process queues one chunk: the current entry of each target that is not on
// the current set (whole: every one), and waits until the chunk is
// committed. ok is false at shutdown; stop when a Record needs its stored
// object and the Store is rows-only (it relists instead).
func (st *Store) process(batch []target, whole bool) (ok, stop bool) {
	cols := st.parent.cfg.Projector.Columns(st.key.GVR)
	plans := carryPlans{}
	type queued struct {
		step *step
		rec  *realtime.Record
	}
	jobs := make([]queued, 0, len(batch))
	seen := make(map[*realtime.Record]bool, len(batch))
	st.mu.RLock()
	_, entriesOf := st.sets()
	for _, tg := range batch {
		if entriesOf == nil {
			break
		}
		rec := entriesOf(tg.step)[tg.uid]
		if rec == nil || seen[rec] || (!whole && rec.Columns == cols) {
			continue
		}
		seen[rec] = true
		if rec.Object == nil && (whole || plans.get(rec.Columns, cols).missing != nil) {
			stop = true
			break
		}
		jobs = append(jobs, queued{tg.step, rec})
	}
	st.mu.RUnlock()
	if stop {
		st.requestRelist()
		return true, true
	}
	if len(jobs) == 0 {
		return true, false
	}
	for _, j := range jobs {
		if !st.enqueue(st.shardOf(j.rec.UID), job{kind: jobReproject, step: j.step, base: j.rec, full: whole}) {
			return false, false
		}
	}
	st.bfStats.chunks.Add(1)
	done := st.barrier(nil)
	if done == nil {
		return false, false
	}
	select {
	case <-done:
		return true, false
	case <-st.quit:
		return false, false
	}
}

// waitShrink waits ShrinkDelay before a pass remaps Records that only drop
// cells. again is true when a request arrived meanwhile; ok is false at
// shutdown.
func (st *Store) waitShrink() (ok, again bool) {
	timer := time.NewTimer(st.parent.cfg.ShrinkDelay)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return true, false
		case <-st.quit:
			return false, false
		case <-st.bfWake:
			if st.requested() {
				return true, true
			}
			if !st.keysBetween() {
				return false, false
			}
		}
	}
}
