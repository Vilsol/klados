package services

import (
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

func TestAskMetrics(t *testing.T) {
	prom := newFakeProm(t, func(q string) string {
		if strings.Contains(q, "nothing") || strings.Contains(q, `"gone"`) {
			return ""
		}
		return matrix(`"container":"app"`, "0.25") + "," + matrix(`"container":"sidecar"`, "0.5")
	})
	f := newMetricsFixture(t, promCap(prom.URL, true), fakeMetricsAPI(t, "shop/gone"))
	bounds := metrics.Bounds{Time: 5 * time.Second, Series: 10, Bytes: 1 << 20}

	got, err := f.AskMetrics(t.Context(), ui.MetricQuery{Context: "ctx", Query: `up{pod="a"}`, Minutes: 60}, bounds)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, got, 2)
	testza.AssertTrue(t, prom.seen(`up{pod="a"}`))

	usage := ui.MetricQuery{Context: "ctx", Usage: "cpu", Target: ui.ObjectRef{Context: "ctx", GVR: "core.v1.pods", Namespace: "shop", Name: "web-0"}, Minutes: 60}
	got, err = f.AskMetrics(t.Context(), usage, bounds)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []metrics.TimeSeriesPoint{{Timestamp: 1700000000, Value: 0.2}, {Timestamp: 1700000015, Value: 0.75}}, got[0].Points, "of all containers")

	usage.By = "container"
	got, err = f.AskMetrics(t.Context(), usage, bounds)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, got, 2)
	testza.AssertEqual(t, "sidecar", got[1].Labels["container"])
	testza.AssertEqual(t, 0.5, got[1].Points[1].Value)
	usage.By = ""

	usage.Target.Name = "gone"
	got, err = f.AskMetrics(t.Context(), usage, bounds)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0.25, got[0].Points[0].Value, "metrics-server knows it")

	_, err = f.AskMetrics(t.Context(), ui.MetricQuery{Context: "other", Query: "up"}, bounds)
	testza.AssertNotNil(t, err, "there is only the panel's cluster")
}
