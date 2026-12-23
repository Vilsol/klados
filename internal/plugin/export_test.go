package plugin

import "context"

// Test access to the output cache.

type CacheLimits = cacheLimits

func SetCacheLimits(e *Enrichment, l CacheLimits) {
	e.cache.mu.Lock()
	defer e.cache.mu.Unlock()
	e.cache.limits = l
}

// CacheStat is one plugin's (or the total) use of the output cache.
type CacheStat struct {
	Live, Retained int
	Bytes          int64
}

// CacheStats counts the cache by walking it, and checks the walk against the
// counters the limits use.
func CacheStats(e *Enrichment) (per map[string]CacheStat, total CacheStat, consistent bool) {
	e.cache.mu.RLock()
	defer e.cache.mu.RUnlock()
	per = map[string]CacheStat{}
	consistent = true
	for p := range e.cache.plugins {
		var st CacheStat
		for _, m := range p.cache.out {
			for _, en := range m {
				if en.inLRU {
					st.Retained++
				} else {
					st.Live++
				}
				st.Bytes += en.cost
			}
		}
		if st.Retained != p.cache.retained || st.Bytes != p.cache.bytes {
			consistent = false
		}
		per[p.name] = st
		total.Live += st.Live
		total.Retained += st.Retained
		total.Bytes += st.Bytes
	}
	if total.Retained != e.cache.retained || total.Bytes != e.cache.bytes {
		consistent = false
	}
	return per, total, consistent
}

// OnEnrichCall calls fn before every plugin_enrich call, on the executor.
func OnEnrichCall(e *Enrichment, fn func(plugin string, id ObjectID)) {
	e.callHook.Store(&fn)
}

// ValueCost is the bytes an output, given as JSON, is charged.
func ValueCost(raw string) int64 {
	v, err := decodeOutput([]byte(raw))
	if err != nil {
		panic(err)
	}
	return valueCost(v)
}

// NewWithoutExports is a module that exports neither plugin_data nor plugin_action.
func NewWithoutExports(ctx context.Context) *WasmRuntime { return &WasmRuntime{name: "old", ctx: ctx} }

// QueuedCalls is how many calls wait for the executor.
func (r *WasmRuntime) QueuedCalls() int { return len(r.calls) }

func NotRunForTest(err error) error { return notRun{err} }

var ParseAnswer = parseAnswer
