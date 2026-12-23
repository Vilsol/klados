package inproc

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const gvrWidgets = "example.com.v1.widgets"

func bareKinds() map[string]synthetic.Config {
	cfg := uitest.Pods(3)
	cfg.BareKinds = 2
	return map[string]synthetic.Config{"a": cfg}
}

func (c *client) nth(gvr string, i int) realtime.ObjectRef {
	api := c.m.Clusters["a"].API
	return realtime.ObjectRef{Context: string(c.id("a")), GVR: gvr, Namespace: api.Namespace(gvr, i), Name: api.Name(gvr, i)}
}

// A page gets the object, the descriptor of its kind and the values of the
// overview at once, also of a kind that nobody described.
func TestWatchDetail(t *testing.T) {
	c := start(t, uitest.New(t, bareKinds()))
	c.connected("a")
	c.Activate(c.id("a"))
	ctx, cancel := context.WithCancel(context.Background())
	var pod, widget backend.Detail
	c.WatchDetail(ctx, c.nth(synthetic.GVRPods, 1), func(d backend.Detail) { pod = d })
	c.WatchDetail(ctx, c.nth(gvrWidgets, 1), func(d backend.Detail) { widget = d })

	c.Until(t, "the pod", func() bool { return pod.Record != nil })
	testza.AssertEqual(t, "Pod", pod.Descriptor.Kind)
	c.Until(t, "its node", func() bool {
		cell, ok := pod.Record.Cell("overview:Node")
		return ok && cell.Str() != ""
	})
	c.Until(t, "the widget's panels", func() bool { return widget.Record != nil && len(widget.Descriptor.DetailPanels) > 0 })
	testza.AssertContains(t, widget.Descriptor.DetailPanels, "related")
	c.Until(t, "its age", func() bool {
		cell, ok := widget.Record.Cell("overview:Age")
		return ok && !cell.IsState()
	})

	cancel()
	pod = backend.Detail{}
	testza.AssertNoError(t, c.m.Clusters["a"].API.Update(synthetic.GVRPods, 1))
	c.stop() // which asserts that nothing is held
	testza.AssertNil(t, pod.Record)
}

// klados' own panel opens through the gate, rests while it is hidden, and ends
// with its ctx.
func TestOpenPanel(t *testing.T) {
	c := start(t, uitest.New(t, bareKinds()))
	c.connected("a")
	ref := c.nth("policy.v1.poddisruptionbudgets", 0)
	ctx, cancel := context.WithCancel(context.Background())
	req := realtime.PanelRequest{
		Plugin: ui.App, Slot: "detailTab", TemplateID: "pdb", Context: ref.Context,
		Target: &realtime.PanelTarget{GVR: ref.GVR, Namespace: ref.Namespace, Name: ref.Name}, Caps: realtime.RendererCaps{Model: "model/1.0"},
	}
	var got realtime.PanelState
	calls := 0
	p := c.OpenPanel(ctx, req, func(st realtime.PanelState) { got, calls = st, calls+1 })
	c.Until(t, "the model", func() bool { return len(got.Model) > 0 })
	testza.AssertNoError(t, got.Ended)
	testza.AssertContains(t, string(got.Model), `"t":"`)

	p.SetHost(realtime.PanelHost{Hidden: true})
	cancel()
	c.Drain()
	calls = 0
	c.m.Clusters["a"].Net.Refuse()
	c.status("a", cluster.StatusError)
	testza.AssertEqual(t, 0, calls)

	var ended error
	req.TemplateID = "none"
	c.OpenPanel(context.Background(), req, func(st realtime.PanelState) { ended = st.Ended })
	c.Until(t, "the refusal", func() bool { return ended != nil })
}
