package plugin

import (
	"context"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

// The output cache: the last output of every plugin per object, by (context
// id, GVR, UID), kept until the next output replaces it, the object is
// deleted, the plugin goes, or the entry is evicted (PLUGIN_ARCHITECTURE.md,
// "Retained output").
//
// An entry is live while an attached Store holds its object, and retained
// once none does (the Stores were released). Only retained entries are
// evicted, oldest first: a live entry is what that Store's cells show.
// Limits:
//
//   - value bytes (valueCost: the estimated heap of the decoded outputs,
//     live and retained) per plugin and in total. When evicting every retained entry
//     cannot make room, the new output is refused: the entry records the
//     failure failOverBudget instead of the value, never evicting another
//     live output (which would only be enriched again).
//   - retained entries per plugin and in total. Live entries are bounded by
//     the Stores: one per Record of an attached Store that has object bytes
//     (a rows-only Store keeps none, and its objects are not enriched).
//
// Never retained: Secret outputs, outputs of a context that is disconnected
// (forgotten), and the output of an object deleted while it was computed.
// Those are dropped once no Store holds the object.
type cacheLimits struct {
	PluginBytes    int64
	TotalBytes     int64
	PluginRetained int
	TotalRetained  int
}

// Defaults. An entry costs entryOverhead bytes of its own plus its value,
// whose heap valueCost estimates from the decoded value's shape
// (TestEntryCostMatchesTheHeap checks the estimate against the heap: 1.01 to
// 1.14 times it). A typical output (node-annotator's three fields) costs
// about 600 bytes in all, 480 of them its value: 128 MiB of values hold such
// outputs for 280,000 objects, more than a 1 GiB cache keeps objects of, or
// a 3.5 KB status object for 36,000; three plugins that large fill the total.
// 100,000 retained entries of a typical output cost about 60 MiB.
var defaultCacheLimits = cacheLimits{
	PluginBytes:    128 << 20,
	TotalBytes:     384 << 20,
	PluginRetained: 100_000,
	TotalRetained:  250_000,
}

// entryOverhead is an entry's own heap besides its value: the entry and its
// map slot.
const entryOverhead = 208

// valueCost estimates the heap of a decoded output (decodeOutput: maps,
// slices, strings, int64, float64, bool, nil) from Go's allocation sizes:
// a map's header and slots of 16-byte keys and values (at least a group of
// 8, filled to 7/8), its keys' bytes, strings boxed in interfaces, 8-byte
// boxed numbers, 16-byte elements in slices.
func valueCost(v any) int64 {
	switch t := v.(type) {
	case map[string]any:
		slots := max(8, (len(t)*8/7+7)&^7)
		c := int64(48 + 40*slots)
		for k, x := range t {
			c += roundBytes(len(k)) + valueCost(x)
		}
		return c
	case []any:
		c := int64(24 + 16*cap(t))
		for _, x := range t {
			c += valueCost(x)
		}
		return c
	case string:
		return 16 + roundBytes(len(t))
	case int64, float64:
		return 8
	}
	return 0
}

// roundBytes is n rounded up to the allocator's 8-byte steps.
func roundBytes(n int) int64 { return int64((n + 7) &^ 7) }

type failure uint8

const (
	failNone failure = iota
	// plugin_enrich failed or returned invalid JSON for this object.
	failEnrich
	// The Store keeps no object bytes (rows-only): nothing to enrich. Never
	// stored; Output reports it.
	failNoObject
	// The output did not fit in the plugin's or the total budget.
	failOverBudget
)

func (f failure) String() string {
	switch f {
	case failEnrich:
		return "the plugin's enricher failed for this object"
	case failNoObject:
		return "the object's bytes are not kept (the cache is over its budget), so the plugin cannot read it"
	case failOverBudget:
		return "the plugin's output does not fit in its memory budget"
	}
	return ""
}

type kindKey struct{ ctx, gvr string }

// entry is one plugin's output for one object. Guarded by outputCache.mu.
type entry struct {
	kind kindKey
	uid  string
	// The resourceVersion of the object the output was computed for.
	rv    string
	value any
	fail  failure
	cost  int64
	// Unix nanoseconds when an attached Store first held a newer version of
	// the object than rv; zero while none did.
	staleAt int64
	// Unix nanoseconds when no attached Store followed the object any more.
	// It stays set, after a Store holds the object again, until an output
	// replaces the entry or the object proves unchanged (same rv): such an
	// output may be arbitrarily old for the object's current state.
	retainedAt int64
	// Retained LRU links; inLRU while no attached Store holds the object.
	prev, next *entry
	inLRU      bool
}

// unconfirmed reports whether e was kept while no Store followed the object
// and the object has changed since (rv is its current resourceVersion).
func (e *entry) unconfirmed(rv string) bool { return e.retainedAt != 0 && e.rv != rv }

// lru is a list of retained entries, oldest first.
type lru struct{ head, tail *entry }

func (l *lru) push(e *entry) {
	e.prev, e.next, e.inLRU = l.tail, nil, true
	if l.tail != nil {
		l.tail.next = e
	} else {
		l.head = e
	}
	l.tail = e
}

func (l *lru) remove(e *entry) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		l.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		l.tail = e.prev
	}
	e.prev, e.next, e.inLRU = nil, nil, false
}

// pluginOutputs is one plugin's part of the cache. Guarded by outputCache.mu.
type pluginOutputs struct {
	out      map[kindKey]map[string]*entry
	bytes    int64
	retained int
	lru      lru
	removed  bool
	warned   bool
	// The object the plugin is being called for, and whether it was deleted
	// since the call began: its output is then no longer wanted. A plugin
	// has one executor, so one call at a time.
	calling *objectID
	deleted bool
}

func (po *pluginOutputs) get(k kindKey, uid string) *entry { return po.out[k][uid] }

type outputCache struct {
	mu       rwMutex
	limits   cacheLimits
	bytes    int64
	retained int
	plugins  map[*enrichedPlugin]struct{}
	// Contexts whose cluster disconnected and did not connect again.
	forgotten map[string]bool
}

func newOutputCache() *outputCache {
	return &outputCache{limits: defaultCacheLimits, plugins: map[*enrichedPlugin]struct{}{}, forgotten: map[string]bool{}}
}

// retainable reports whether outputs of k are kept once no Store follows
// the object. A plugin may put anything in its output, including what it
// read about a Secret; those outputs live only as long as a Store shows the
// Secret. Callers hold mu.
func (c *outputCache) retainable(k kindKey) bool {
	return k.gvr != "core.v1.secrets" && !c.forgotten[k.ctx]
}

func (c *outputCache) add(p *enrichedPlugin) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.plugins[p] = struct{}{}
}

// remove drops every output of p; later stores for it are ignored.
func (c *outputCache) remove(p *enrichedPlugin) {
	c.mu.Lock()
	defer c.mu.Unlock()
	po := &p.cache
	if po.removed {
		return
	}
	po.removed = true
	c.bytes -= po.bytes
	c.retained -= po.retained
	po.out, po.bytes, po.retained, po.lru = nil, 0, 0, lru{}
	delete(c.plugins, p)
}

// unlink deletes e from its plugin's map and LRU and uncharges it. Callers
// hold mu.
func (c *outputCache) unlink(po *pluginOutputs, e *entry) {
	m := po.out[e.kind]
	delete(m, e.uid)
	if len(m) == 0 {
		delete(po.out, e.kind)
	}
	if e.inLRU {
		po.lru.remove(e)
		po.retained--
		c.retained--
	}
	po.bytes -= e.cost
	c.bytes -= e.cost
}

// retain moves e to the retained LRU. Callers hold mu.
func (c *outputCache) retain(po *pluginOutputs, e *entry, now int64) {
	if e.inLRU {
		return
	}
	e.retainedAt = now
	po.lru.push(e)
	po.retained++
	c.retained++
}

// follow takes e off the retained LRU: an attached Store holds its object at
// rv. Callers hold mu.
func (c *outputCache) follow(po *pluginOutputs, e *entry, rv string, now int64) {
	if e.inLRU {
		po.lru.remove(e)
		po.retained--
		c.retained--
	}
	if e.rv == rv {
		e.retainedAt, e.staleAt = 0, 0
	} else if e.staleAt == 0 {
		e.staleAt = now
	}
}

// evict drops retained entries until p and the total are within the
// retained limits and, for need more value bytes, the byte limits. It
// returns the entries dropped and whether need fits. Callers hold mu.
func (c *outputCache) evict(p *enrichedPlugin, need int64) (dropped []*entry, fits bool) {
	po := &p.cache
	for (po.retained > c.limits.PluginRetained || po.bytes+need > c.limits.PluginBytes) && po.lru.head != nil {
		e := po.lru.head
		c.unlink(po, e)
		dropped = append(dropped, e)
	}
	for c.retained > c.limits.TotalRetained || c.bytes+need > c.limits.TotalBytes {
		q, oldest := c.oldestRetained()
		if oldest == nil {
			break
		}
		c.unlink(&q.cache, oldest)
		dropped = append(dropped, oldest)
	}
	return dropped, po.bytes+need <= c.limits.PluginBytes && c.bytes+need <= c.limits.TotalBytes
}

func (c *outputCache) oldestRetained() (*enrichedPlugin, *entry) {
	var best *enrichedPlugin
	var oldest *entry
	for p := range c.plugins {
		if h := p.cache.lru.head; h != nil && (oldest == nil || h.retainedAt < oldest.retainedAt) {
			best, oldest = p, h
		}
	}
	return best, oldest
}

// put stores an output for (k, uid) computed at rv, replacing the entry
// there. cur is the object's newest Record in an attached Store; with none
// the output is kept as retained. It reports false when p is gone. Callers
// hold mu.
func (c *outputCache) put(ctx context.Context, p *enrichedPlugin, k kindKey, uid, rv string, value any, fail failure, cur *realtime.Record, now int64) (dropped []*entry, ok bool) {
	po := &p.cache
	if po.removed {
		return nil, false
	}
	old := po.get(k, uid)
	if old != nil {
		c.unlink(po, old)
	}
	e := &entry{kind: k, uid: uid, rv: rv, value: value, fail: fail}
	if cur != nil && cur.ResourceVersion != rv {
		e.staleAt = now
	}
	if fail == failNone {
		e.cost = valueCost(value)
	}
	var fits bool
	dropped, fits = c.evict(p, e.cost)
	if !fits {
		if !po.warned {
			po.warned = true
			slox.Warn(ctx, "plugin output over its memory budget; further outputs that do not fit are dropped", "plugin", p.name,
				"plugin_bytes", po.bytes, "plugin_limit", c.limits.PluginBytes, "total_bytes", c.bytes, "total_limit", c.limits.TotalBytes)
		}
		e.value, e.fail, e.cost = nil, failOverBudget, 0
	}
	m := po.out[k]
	if m == nil {
		m = map[string]*entry{}
		po.out[k] = m
	}
	m[uid] = e
	po.bytes += e.cost
	c.bytes += e.cost
	if cur == nil {
		c.retain(po, e, now)
		more, _ := c.evict(p, 0)
		dropped = append(dropped, more...)
	}
	return dropped, true
}

func nowNanos() int64 { return time.Now().UnixNano() }
