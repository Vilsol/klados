package plugin

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/resource"
)

// A plugin descriptor's loadPlan is checked when the plugin registers
// (section 22.3): an invalid plan is logged once and dropped, the plugin and
// its descriptor stay.
func TestRegisterDropsAnInvalidLoadPlan(t *testing.T) {
	var logs bytes.Buffer
	reg := NewRegistry(slox.Into(context.Background(), slog.New(slog.NewTextHandler(&logs, nil))))
	good := &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}}
	bad := &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{FieldSelector: "spec.tier=gold"}, {FieldSelector: "spec.tier=silver"}}}
	p := makePlugin("widgets", []*resource.Descriptor{
		{Group: "example.com", Version: "v1", Resource: "widgets", Columns: resource.FallbackColumns, LoadPlan: bad},
		{Group: "example.com", Version: "v1", Resource: "gadgets", Columns: resource.FallbackColumns, LoadPlan: good},
	}, nil)

	testza.AssertNoError(t, reg.Register(p, newDescReg(t)))
	testza.AssertEqual(t, StatusActive, p.Status)
	widgets := reg.MergeDescriptor("example.com.v1.widgets", nil)
	testza.AssertNotNil(t, widgets, "the descriptor stays")
	testza.AssertNil(t, widgets.LoadPlan, "the invalid plan is dropped")
	testza.AssertEqual(t, good, reg.MergeDescriptor("example.com.v1.gadgets", nil).LoadPlan)
	testza.AssertEqual(t, 1, strings.Count(logs.String(), "invalid load plan"), logs.String())
	testza.AssertContains(t, logs.String(), "example.com.v1.widgets")
}
