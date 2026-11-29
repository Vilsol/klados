package plugin_test

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

// TestBackfillTime measures how long one plugin takes to fill its cells for
// KLADOS_BACKFILL_N pods of about 5 KB each (unset: skipped), end to end:
// queue, guest call, output announcement and the Store's reprojection.
func TestBackfillTime(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("KLADOS_BACKFILL_N"))
	if n == 0 {
		t.Skip("set KLADOS_BACKFILL_N to run")
	}
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn(), pluginColumn("guest-echo", "uid")}})
	r.plugin(t, "echo", podGet, []string{"core.v1.pods"}, plugin.Limits{})

	key := realtime.SourceKey{Context: "kind-a", GVR: "core.v1.pods"}
	st, release, err := r.stores.Acquire(t.Context(), key)
	testza.AssertNoError(t, err)
	defer release()
	src, err := r.sources.Latest(key)
	testza.AssertNoError(t, err)
	pad := strings.Repeat("p", 4800)
	start := time.Now()
	testza.AssertNoError(t, src.Do(func(sink realtime.Sink) {
		sink.BeginReplace()
		for i := range n {
			obj := realtimetest.Obj(uid(i), "default", name(i), "1", int64(i))
			obj.Object["spec"].(map[string]any)["pad"] = pad
			sink.Upsert(obj)
		}
		sink.EndReplace("1")
		sink.SetStatus(realtime.Status{State: realtime.StateLive})
	}))
	waitFor(t, time.Hour, "built-in cells", func() bool { return count(st, n, "Name", isName) == n })
	builtin := time.Since(start)
	waitFor(t, time.Hour, "plugin cells", func() bool { return count(st, n, "guest-echo/out", isUID) == n })
	total := time.Since(start)
	t.Logf("%d pods: built-in cells after %s, plugin cells after %s (%s per object)", n, builtin, total, (total-builtin)/time.Duration(n))
}
