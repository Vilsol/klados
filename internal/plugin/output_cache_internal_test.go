package plugin

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
)

// TestEntryCostMatchesTheHeap measures what an output entry really costs on
// the heap, for the shapes plugins return, against what the cache charges
// (entryOverhead, and valueCost for the value). The UID and resourceVersion
// strings are excluded: an entry shares them with the Store's Record. The
// charge must be within 10% below and 30% above the heap, so the byte limits
// bound the real memory without starving plugins.
func TestEntryCostMatchesTheHeap(t *testing.T) {
	const n = 20_000
	shapes := map[string]func(i int) string{
		"node-annotator (3 fields)": func(i int) string {
			return fmt.Sprintf(`{"taintCount":%d,"readinessSummary":"Ready","annotationPrefix":"klados.io"}`, i%3)
		},
		"echo (4 strings)": func(i int) string {
			return fmt.Sprintf(`{"uid":"uid-%07d","name":"web-%07d","gvr":"core.v1.pods","context":"k0123456789"}`, i, i)
		},
		"status with conditions (about 600 bytes)": func(i int) string {
			return fmt.Sprintf(`{"state":"Ready","message":"Certificate is up to date and has not expired %d","revision":%d,`+
				`"conditions":[{"type":"Ready","status":"True","reason":"Ready","message":"ok"},{"type":"Issuing","status":"False","reason":"Done","message":"done"}],`+
				`"notAfter":"2027-03-01T10:00:00Z","dnsNames":["a.example.com","b.example.com","c.example.com"],"secret":"shop-tls-%d","issuer":{"name":"letsencrypt-prod","kind":"ClusterIssuer"},`+
				`"renewal":{"at":"2027-02-01T10:00:00Z","attempts":0,"lastError":""},"labels":{"app":"shop","tier":"web","team":"payments"}}`, i, i, i)
		},
		"one 4 KiB string": func(i int) string {
			return fmt.Sprintf(`{"uid":"uid-%07d","blob":"%s"}`, i, strings.Repeat("x", 4096))
		},
	}
	for name, shape := range shapes {
		t.Run(name, func(t *testing.T) {
			raws := make([][]byte, n)
			uids := make([]string, n)
			for i := range n {
				raws[i] = []byte(shape(i))
				uids[i] = fmt.Sprintf("uid-%07d", i)
			}
			c := newOutputCache()
			c.limits = cacheLimits{PluginBytes: 1 << 40, TotalBytes: 1 << 40, PluginRetained: n, TotalRetained: n}
			p := &enrichedPlugin{name: "measure", cache: pluginOutputs{out: map[kindKey]map[string]*entry{}}}
			c.add(p)
			k := kindKey{"k0123456789", "core.v1.pods"}
			cur := &realtime.Record{ResourceVersion: "1"}

			before := heapInUse()
			c.mu.Lock()
			for i := range n {
				v, err := decodeOutput(raws[i])
				testza.AssertNoError(t, err)
				_, ok := c.put(t.Context(), p, k, uids[i], "1", v, failNone, cur, 1)
				testza.AssertTrue(t, ok)
			}
			c.mu.Unlock()
			after := heapInUse()
			measured := float64(after-before) / n
			charged := float64(entryOverhead) + float64(p.cache.bytes)/n
			t.Logf("%s: JSON %d bytes; heap %.0f bytes per entry; charged %.0f (overhead %d + value %.0f)",
				name, len(raws[0]), measured, charged, entryOverhead, float64(p.cache.bytes)/n)
			testza.AssertTrue(t, charged >= 0.9*measured && charged <= 1.3*measured, fmt.Sprintf("charged %.0f, heap %.0f", charged, measured))
			runtime.KeepAlive(raws)
			runtime.KeepAlive(c)
		})
	}
}

func heapInUse() uint64 {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}
