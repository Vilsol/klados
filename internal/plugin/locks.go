//go:build !deadlock

package plugin

import "sync"

// The Enrichment's locks. Building with -tags deadlock swaps in go-deadlock,
// which reports lock-order inversions and long waits; the default build keeps
// sync for the projection path.
type (
	mutex   = sync.Mutex
	rwMutex = sync.RWMutex
)
