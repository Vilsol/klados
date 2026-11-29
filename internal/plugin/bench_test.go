package plugin_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/Vilsol/klados/internal/plugin"
)

// BenchmarkEnrich measures one plugin_enrich round trip through the executor
// with the SDK-built test guest (standard Go, reactor): request framing, the
// guest's JSON decode and encode, and copying the result out. 4800 bytes of
// padding make a pod of about 5 KB of stored JSON, section 3.1's stripped pod.
// KLADOS_BENCH_GUEST names another build of testdata/guest, e.g. a TinyGo one.
func BenchmarkEnrich(b *testing.B) {
	for _, pad := range []int{0, 4800} {
		b.Run(fmt.Sprintf("pad=%d", pad), func(b *testing.B) {
			wasm := guestWasm(b)
			if path := os.Getenv("KLADOS_BENCH_GUEST"); path != "" {
				var err error
				if wasm, err = os.ReadFile(path); err != nil {
					b.Fatal(err)
				}
			}
			rt, err := plugin.NewWasmRuntime(b.Context(), wasm, "guest-echo", perms(nil, nil), nil, plugin.HostAPIDeps{})
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = rt.Close() })
			obj := podJSON("u1", "web-1", pad)
			b.SetBytes(int64(len(obj)))
			for b.Loop() {
				if _, err := rt.Enrich(b.Context(), "", "core.v1.pods", obj); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
