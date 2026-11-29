package view

import (
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

// Debug logging of Views (docs/REALTIME_REDESIGN.md, section 21). A family
// has a famDiag only while debug logging is on.

// stepsEvery bounds rt.view.steps lines to one per family per this interval.
const stepsEvery = time.Second

// famDiag aggregates a family's steps. Owned by the family goroutine.
type famDiag struct {
	id       uint64
	cur      stepStats
	lastLine time.Time
}

type stepStats struct {
	steps, batches, changes, applied, bulk, recounts int
	apply, bulkTime, buildNew, publish, total        time.Duration
	notified                                         int
}

func (f *family) logf(msg string, args ...any) {
	slox.Debug(f.views.ctx, msg, append([]any{"fam", f.d.id}, args...)...)
}

// stepDone adds one step and logs the interval when it is due.
func (f *family) stepDone(s stepStats) {
	d := f.d
	c := &d.cur
	c.steps++
	c.batches += s.batches
	c.changes += s.changes
	c.applied += s.applied
	c.bulk += s.bulk
	c.recounts += s.recounts
	c.apply += s.apply
	c.bulkTime += s.bulkTime
	c.buildNew += s.buildNew
	c.publish += s.publish
	c.total += s.total
	c.notified += s.notified
	if time.Since(d.lastLine) >= stepsEvery {
		f.flushSteps()
	}
}

func (f *family) flushSteps() {
	d := f.d
	c := d.cur
	if c.steps == 0 {
		return
	}
	d.cur = stepStats{}
	interval := time.Since(d.lastLine)
	d.lastLine = time.Now()
	f.mu.RLock()
	rows := f.base.Len()
	f.mu.RUnlock()
	f.logf("rt.view.steps", "steps", c.steps, "batches", c.batches, "changes", c.changes, "applied", c.applied,
		"bulk_rebuilds", c.bulk, "recounts", c.recounts, "apply_ms", realtime.Ms(c.apply), "bulk_ms", realtime.Ms(c.bulkTime),
		"build_members_ms", realtime.Ms(c.buildNew), "publish_ms", realtime.Ms(c.publish), "step_ms", realtime.Ms(c.total),
		"notified", c.notified, "rows", rows, "interval_ms", realtime.Ms(interval))
}

// rebuildStats is one rebuild's breakdown.
type rebuildStats struct {
	collect, sort, filter, facetTime time.Duration
}
