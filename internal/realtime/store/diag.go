package store

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
)

// Debug logging of a Store (docs/REALTIME_REDESIGN.md, section 21). A Store
// has a diag only while debug logging is on; without one nothing is timed or
// counted.

// workerStats is what one ingest worker measured since the committer last
// took it. Only that worker and the committer touch it.
type workerStats struct {
	mu sync.Mutex
	// The Projector, when it can report into ProjectStats.
	sp realtime.StatsProjector
	ps realtime.ProjectStats

	objects, secretValues int
	bytes                 int64
	prep, projected       time.Duration
}

func (w *workerStats) project(proj realtime.Projector, key realtime.SourceKey, cols *realtime.ColumnSet, obj *unstructured.Unstructured) []realtime.Cell {
	if w.sp == nil {
		return proj.Project(key.Context, key.GVR, cols, obj, nil)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sp.ProjectWithStats(key.Context, key.GVR, cols, obj, nil, &w.ps)
}

func (w *workerStats) built(prep, project time.Duration, secretValues, bytes int) {
	w.mu.Lock()
	w.objects++
	w.prep += prep
	w.projected += project
	w.secretValues += secretValues
	w.bytes += int64(bytes)
	w.mu.Unlock()
}

// ingest is what the Store did over one interval or one snapshot.
type ingest struct {
	passes, jobs, upserts, deletes, unchanged, changes int
	recompute, apply, dispatchWait                     time.Duration

	objects, secretValues int
	bytes                 int64
	prep, project         time.Duration
	enrich, cells         time.Duration
}

func (a *ingest) add(b ingest) {
	a.passes += b.passes
	a.jobs += b.jobs
	a.upserts += b.upserts
	a.deletes += b.deletes
	a.unchanged += b.unchanged
	a.changes += b.changes
	a.recompute += b.recompute
	a.apply += b.apply
	a.dispatchWait += b.dispatchWait
	a.objects += b.objects
	a.secretValues += b.secretValues
	a.bytes += b.bytes
	a.prep += b.prep
	a.project += b.project
	a.enrich += b.enrich
	a.cells += b.cells
}

type storeDiag struct {
	ctx     context.Context
	store   string
	workers []*workerStats

	// Owned by the committer.
	cur      ingest
	lastLine time.Time

	mu sync.Mutex
	// The open snapshot: from the Sink's BeginReplace to its EndReplace barrier.
	loadOpen    bool
	loadStart   time.Time
	firstCommit time.Duration
	load        ingest
	source      *realtime.LoadStats
	skipped     int
}

// ingestEvery bounds rt.store.ingest lines: one per this much time, or per
// ingestItems jobs, whichever comes first, and one when a snapshot ends.
const (
	ingestEvery = time.Second
	ingestItems = 4096
)

func newStoreDiag(ctx context.Context, key realtime.SourceKey, workers int, proj realtime.Projector) *storeDiag {
	d := &storeDiag{ctx: ctx, store: realtime.LogKey(key), lastLine: time.Now()}
	sp, _ := proj.(realtime.StatsProjector)
	for range workers {
		d.workers = append(d.workers, &workerStats{sp: sp})
	}
	return d
}

// pass records one committer pass.
func (d *storeDiag) pass(p ingest) {
	d.cur.add(p)
	d.mu.Lock()
	if d.loadOpen && d.firstCommit == 0 && p.changes > 0 {
		d.firstCommit = time.Since(d.loadStart)
	}
	d.mu.Unlock()
}

// due reports whether an ingest line is due; the committer flushes then.
func (d *storeDiag) due() bool {
	return d.cur.jobs > 0 && (d.cur.jobs >= ingestItems || time.Since(d.lastLine) >= ingestEvery)
}

// flush takes the workers' numbers, logs the interval and the missing
// values per cell, and adds it all to the open snapshot. Committer only.
func (d *storeDiag) flush(records int) {
	missing := map[string]*realtime.MissingCells{}
	for _, w := range d.workers {
		w.mu.Lock()
		d.cur.objects += w.objects
		d.cur.secretValues += w.secretValues
		d.cur.bytes += w.bytes
		d.cur.prep += w.prep
		d.cur.project += w.projected
		d.cur.enrich += w.ps.Enrich
		d.cur.cells += w.ps.Cells
		for id, m := range w.ps.Missing {
			if have := missing[id]; have != nil {
				have.Count += m.Count
			} else {
				missing[id] = m
			}
		}
		w.objects, w.secretValues, w.bytes, w.prep, w.projected = 0, 0, 0, 0, 0
		w.ps = realtime.ProjectStats{}
		w.mu.Unlock()
	}
	c := d.cur
	d.cur = ingest{}
	interval := time.Since(d.lastLine)
	d.lastLine = time.Now()
	d.mu.Lock()
	open := d.loadOpen
	if open {
		d.load.add(c)
	}
	d.mu.Unlock()
	if c.jobs == 0 && c.objects == 0 && len(missing) == 0 {
		return
	}
	slox.Debug(d.ctx, "rt.store.ingest", "store", d.store, "passes", c.passes, "jobs", c.jobs, "upserts", c.upserts,
		"deletes", c.deletes, "unchanged", c.unchanged, "changes", c.changes, "objects", c.objects, "bytes", c.bytes,
		"prep_ms", realtime.Ms(c.prep), "project_ms", realtime.Ms(c.project), "enrich_ms", realtime.Ms(c.enrich),
		"cells_ms", realtime.Ms(c.cells), "recompute_ms", realtime.Ms(c.recompute), "commit_ms", realtime.Ms(c.apply),
		"dispatch_wait_ms", realtime.Ms(c.dispatchWait), "secret_values", c.secretValues, "records", records,
		"snapshot", open, "interval_ms", realtime.Ms(interval))
	for _, id := range slices.Sorted(maps.Keys(missing)) {
		m := missing[id]
		slox.Debug(d.ctx, "rt.proj.missing", "store", d.store, "cell", id, "count", m.Count, "example", m.Example, "error", m.Error)
	}
}

func (d *storeDiag) beginLoad() {
	d.mu.Lock()
	d.loadOpen, d.loadStart, d.firstCommit, d.load, d.source, d.skipped = true, time.Now(), 0, ingest{}, nil, 0
	d.mu.Unlock()
}

func (d *storeDiag) reportSource(s realtime.LoadStats) {
	d.mu.Lock()
	d.source = &s
	d.mu.Unlock()
}

// endLoad runs in the committer once the snapshot's EndReplace committed:
// every object of it is in the index. removed counts Records the snapshot
// no longer had.
func (d *storeDiag) endLoad(key realtime.SourceKey, records, removed, skipped int) {
	d.flush(records)
	d.mu.Lock()
	if !d.loadOpen {
		d.mu.Unlock()
		return
	}
	d.loadOpen = false
	l, src, wall, first := d.load, d.source, time.Since(d.loadStart), d.firstCommit
	d.mu.Unlock()
	scope := key.Namespace
	if scope == "" {
		scope = "*"
	}
	var s realtime.LoadStats
	if src != nil {
		s = *src
	}
	slox.Debug(d.ctx, "rt.store.synced", "store", d.store, "records", records, "removed", removed, "unchanged", l.unchanged+skipped,
		"objects", l.objects, "bytes", l.bytes, "prep_ms", realtime.Ms(l.prep), "project_ms", realtime.Ms(l.project),
		"enrich_ms", realtime.Ms(l.enrich), "cells_ms", realtime.Ms(l.cells), "recompute_ms", realtime.Ms(l.recompute),
		"commit_ms", realtime.Ms(l.apply), "dispatch_wait_ms", realtime.Ms(l.dispatchWait), "secret_values", l.secretValues,
		"first_commit_ms", realtime.Ms(first), "total_ms", realtime.Ms(wall))
	// One line per completed load, readable at a glance; the other rt. lines
	// break each part down. Times summed over parallel workers are CPU time.
	slox.Debug(d.ctx, "rt.load", "kind", key.GVR, "context", key.Context, "scope", scope, "strategy", s.Strategy,
		"items", s.Items, "records", records, "bytes", s.Bytes, "wire_bytes", s.WireBytes, "gzipped", s.Gzipped, "total_ms", realtime.Ms(wall),
		"network_ms", realtime.Ms(s.TTFB+s.Read), "decode_ms", realtime.Ms(s.Decode),
		"enrich_project_ms", realtime.Ms(l.project), "commit_ms", realtime.Ms(l.apply+l.recompute),
		"sink_wait_ms", realtime.Ms(s.SinkWait), "first_commit_ms", realtime.Ms(first), "requests", s.Requests, "store", d.store)
}
