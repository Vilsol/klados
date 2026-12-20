package store

import (
	"runtime"
	"runtime/metrics"
	"sync"
)

// A backfill decodes every stored object it computes cells for: about as
// many bytes of garbage as the objects' decoded size, gigabytes at 100,000
// pods, while what it keeps is a few cells per Record. Go's collector lets
// the heap grow to twice what was live before it runs (GOGC=100), so
// without pacing such a pass holds up to a second cache's worth of garbage.
// Between chunks the backfill collects once the heap holds more than
// paceAllowance of garbage above what the last cycle found live, keeping the
// transient within a quarter of the cache budget. Only backfills pace;
// ingest never does.

var (
	paceMu      sync.Mutex
	paceSamples = []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/heap/live:bytes"}}
)

// paceAllowance is the garbage a backfill lets accumulate: a quarter of the
// cache budget, at least 64 MiB (also without a budget).
func paceAllowance(budget int64) uint64 {
	const floor = 64 << 20
	if budget <= 0 {
		return 4 * floor
	}
	return max(uint64(budget)/4, floor)
}

// paceBackfill collects when the heap's garbage is past the allowance. One
// backfill collects at a time; the others go on.
func paceBackfill(budget int64) {
	if !paceMu.TryLock() {
		return
	}
	defer paceMu.Unlock()
	metrics.Read(paceSamples)
	objects, live := paceSamples[0].Value.Uint64(), paceSamples[1].Value.Uint64()
	if objects > live+paceAllowance(budget) {
		runtime.GC()
	}
}
