package engine_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/resource"
)

func on(b bool) *bool { return &b }

type descriptors struct {
	mu    sync.Mutex
	byGVR map[string]*resource.Descriptor
	calls int
}

func builtinDescriptors() *descriptors {
	d := &descriptors{byGVR: map[string]*resource.Descriptor{}}
	for _, desc := range resource.BuiltinDescriptors() {
		d.byGVR[desc.GVR()] = desc
	}
	return d
}

func (d *descriptors) get(gvr string) *resource.Descriptor {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++
	return d.byGVR[gvr]
}

func (d *descriptors) set(gvr string, desc *resource.Descriptor) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.byGVR[gvr] = desc
}

func global(metadataFirst *bool, sweep string) config.LoadingSettings {
	return config.LoadingSettings{Global: config.LoadingConfig{MetadataFirst: metadataFirst, FullSweep: sweep}}
}

const helmReleases = "helm.klados.io.v1.releases"

func isVirtual(gvr string) bool { return gvr == helmReleases }

// The precedence of section 22.3: descriptor steps, settings for the first
// sweep (per cluster over global, then off), descriptor opt-out over the
// settings, virtual kinds always by DefaultPlan.
func TestPlansPrecedence(t *testing.T) {
	cases := []struct {
		name     string
		settings config.LoadingSettings
		context  string
		gvr      string
		want     realtime.LoadPlan
	}{
		{"default", config.LoadingSettings{}, "c", "core.v1.pods", realtime.DefaultPlan()},
		{"unknown kind", config.LoadingSettings{}, "c", "example.com.v1.widgets", realtime.DefaultPlan()},
		{"metadata first on", global(on(true), ""), "c", "core.v1.pods", realtimetest.MetadataFirstPlan(realtime.FullSweepAlways)},
		{"metadata first, unknown kind", global(on(true), config.FullSweepOnDemand), "c", "example.com.v1.widgets", realtimetest.MetadataFirstPlan(realtime.FullSweepOnDemand)},
		{"secrets", config.LoadingSettings{}, "c", "core.v1.secrets", realtimetest.SecretsPlan(false, realtime.FullSweepAlways)},
		{"secrets, metadata first on", global(on(true), config.FullSweepAuto), "c", "core.v1.secrets", realtimetest.SecretsPlan(true, realtime.FullSweepAuto)},
		{"full sweep without metadata first", global(nil, config.FullSweepOnDemand), "c", "core.v1.pods", realtime.DefaultPlan()},
		{"unknown full sweep is always", global(on(true), "sometimes"), "c", "core.v1.pods", realtimetest.MetadataFirstPlan(realtime.FullSweepAlways)},
		{"events opt out", global(on(true), ""), "c", "core.v1.events", realtime.DefaultPlan()},
		{"virtual Sources", global(on(true), ""), "c", helmReleases, realtime.DefaultPlan()},
		{"virtual descriptors", global(on(true), ""), "c", "helm.v1.releases", realtime.DefaultPlan()},
		{"cluster turns it on", config.LoadingSettings{Clusters: map[string]config.LoadingConfig{
			"prod": {MetadataFirst: on(true), FullSweep: config.FullSweepOnDemand},
		}}, "prod", "core.v1.pods", realtimetest.MetadataFirstPlan(realtime.FullSweepOnDemand)},
		{"another cluster inherits", config.LoadingSettings{Clusters: map[string]config.LoadingConfig{
			"prod": {MetadataFirst: on(true)},
		}}, "dev", "core.v1.pods", realtime.DefaultPlan()},
		{"cluster turns it off", config.LoadingSettings{Global: config.LoadingConfig{MetadataFirst: on(true)}, Clusters: map[string]config.LoadingConfig{
			"prod": {MetadataFirst: on(false)},
		}}, "prod", "core.v1.pods", realtime.DefaultPlan()},
		{"cluster inherits the global sweep", config.LoadingSettings{Global: config.LoadingConfig{FullSweep: config.FullSweepOnDemand}, Clusters: map[string]config.LoadingConfig{
			"prod": {MetadataFirst: on(true)},
		}}, "prod", "core.v1.pods", realtimetest.MetadataFirstPlan(realtime.FullSweepOnDemand)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plans := engine.NewPlans(context.Background(), builtinDescriptors().get, isVirtual, tc.settings)
			got := plans.Plan(tc.context, tc.gvr)
			testza.AssertEqual(t, tc.want, got)
			testza.AssertNoError(t, realtime.ValidatePlan(got))
		})
	}
}

// Rule 2 of section 22.3, through the descriptor merge the app uses: a
// plugin's loadPlan counts only for a kind without a built-in descriptor.
func TestPlansTakePluginPlansOnlyForTheirOwnKinds(t *testing.T) {
	descReg, err := resource.NewRegistry()
	testza.AssertNoError(t, err)
	for _, d := range resource.BuiltinDescriptors() {
		c := *d
		testza.AssertNoError(t, descReg.Register(&c))
	}
	metadataOnly := &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}}
	reg := plugin.NewRegistry(t.Context())
	testza.AssertNoError(t, reg.Register(&plugin.LoadedPlugin{
		Manifest: &types.ManifestV1Json{Name: "p"},
		Descriptors: []*resource.Descriptor{
			{Group: "", Version: "v1", Resource: "pods", Columns: resource.FallbackColumns, LoadPlan: metadataOnly},
			{Group: "example.com", Version: "v1", Resource: "widgets", Columns: resource.FallbackColumns, LoadPlan: metadataOnly},
		},
	}, descReg))
	merged := func(gvr string) *resource.Descriptor {
		d, _ := descReg.Get(gvr)
		return reg.MergeDescriptor(gvr, d)
	}
	plans := engine.NewPlans(context.Background(), merged, isVirtual, config.LoadingSettings{})
	testza.AssertEqual(t, realtime.DefaultPlan(), plans.Plan("c", "core.v1.pods"))
	testza.AssertEqual(t, realtime.LoadPlan{Steps: []realtime.LoadStep{{Fidelity: realtime.FidelityMetadata}}}, plans.Plan("c", "example.com.v1.widgets"))
}

func TestPlansGiveNoFirstSweepWithoutAFullStep(t *testing.T) {
	descs := builtinDescriptors()
	descs.set("example.com.v1.widgets", &resource.Descriptor{Group: "example.com", Version: "v1", Resource: "widgets",
		LoadPlan: &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "metadata"}}}})
	plans := engine.NewPlans(context.Background(), descs.get, isVirtual, global(on(true), ""))
	got := plans.Plan("c", "example.com.v1.widgets")
	testza.AssertEqual(t, realtime.LoadPlan{Steps: []realtime.LoadStep{{Fidelity: realtime.FidelityMetadata}}}, got)
	testza.AssertNoError(t, realtime.ValidatePlan(got))
}

func TestPlansIgnoreAnInvalidPlanAndLogItOnce(t *testing.T) {
	var logs bytes.Buffer
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	descs := builtinDescriptors()
	bad := &resource.LoadPlanSpec{MetadataFirst: resource.LoadPlanNever, Steps: []resource.LoadStepSpec{
		{FieldSelector: "spec.tier=gold"}, {FieldSelector: "spec.tier=silver", Fidelity: "metadata"},
	}}
	descs.set("example.com.v1.widgets", &resource.Descriptor{Group: "example.com", Version: "v1", Resource: "widgets", LoadPlan: bad})
	plans := engine.NewPlans(ctx, descs.get, isVirtual, global(on(true), ""))

	for range 3 {
		testza.AssertEqual(t, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways), plans.Plan("c", "example.com.v1.widgets"),
			"the default steps, and the settings still apply")
		// A plugin reload hands out a new descriptor with an equal plan.
		again := *bad
		descs.set("example.com.v1.widgets", &resource.Descriptor{Group: "example.com", Version: "v1", Resource: "widgets", LoadPlan: &again})
		plans.Refresh(global(on(true), ""))
	}
	testza.AssertEqual(t, 1, strings.Count(logs.String(), "invalid load plan"), logs.String())
	testza.AssertContains(t, logs.String(), "example.com.v1.widgets")

	worse := &resource.LoadPlanSpec{Steps: []resource.LoadStepSpec{{Fidelity: "partial"}}}
	descs.set("example.com.v1.widgets", &resource.Descriptor{Group: "example.com", Version: "v1", Resource: "widgets", LoadPlan: worse})
	plans.Refresh(global(on(true), ""))
	plans.Plan("c", "example.com.v1.widgets")
	testza.AssertEqual(t, 2, strings.Count(logs.String(), "invalid load plan"), "a different fault is logged again")
}

func TestPlansReadDescriptorsOncePerRefresh(t *testing.T) {
	descs := builtinDescriptors()
	plans := engine.NewPlans(context.Background(), descs.get, isVirtual, config.LoadingSettings{})
	for range 5 {
		plans.Plan("a", "core.v1.secrets")
		plans.Plan("b", "core.v1.secrets")
	}
	testza.AssertEqual(t, 1, descs.calls)
	plans.Refresh(config.LoadingSettings{})
	plans.Plan("a", "core.v1.secrets")
	testza.AssertEqual(t, 2, descs.calls)
}

func TestPlansReturnCopies(t *testing.T) {
	plans := engine.NewPlans(context.Background(), builtinDescriptors().get, isVirtual, config.LoadingSettings{})
	p := plans.Plan("c", "core.v1.secrets")
	p.Steps[0].FieldSelector = "changed"
	testza.AssertEqual(t, realtimetest.SecretsPlan(false, realtime.FullSweepAlways), plans.Plan("c", "core.v1.secrets"))
}

type announced struct {
	mu   sync.Mutex
	got  []string
	stop func()
}

func (a *announced) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.got
	a.got = nil
	return out
}

func listen(plans *engine.Plans) *announced {
	a := &announced{}
	a.stop = plans.OnChange(func(context string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.got = append(a.got, context)
	})
	return a
}

func TestPlansAnnounceWhatChanged(t *testing.T) {
	descs := builtinDescriptors()
	settings := config.LoadingSettings{Clusters: map[string]config.LoadingConfig{"prod": {MetadataFirst: on(true)}}}
	plans := engine.NewPlans(context.Background(), descs.get, isVirtual, settings)
	plans.Plan("prod", "core.v1.pods")
	a := listen(plans)

	plans.Refresh(settings)
	testza.AssertEqual(t, []string(nil), a.take(), "nothing changed")

	plans.Refresh(config.LoadingSettings{Clusters: map[string]config.LoadingConfig{"prod": {MetadataFirst: on(true), FullSweep: config.FullSweepOnDemand}}})
	testza.AssertEqual(t, []string{"prod"}, a.take(), "one cluster's settings")

	plans.Refresh(config.LoadingSettings{Clusters: map[string]config.LoadingConfig{"prod": {MetadataFirst: on(true), FullSweep: config.FullSweepOnDemand}, "dev": {MetadataFirst: on(false)}}})
	testza.AssertEqual(t, []string(nil), a.take(), "a new override that resolves as before")

	plans.Refresh(global(on(true), ""))
	testza.AssertEqual(t, []string{""}, a.take(), "the global settings")
	testza.AssertEqual(t, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways), plans.Plan("prod", "core.v1.pods"))

	descs.set("core.v1.pods", &resource.Descriptor{Group: "", Version: "v1", Resource: "pods", LoadPlan: &resource.LoadPlanSpec{MetadataFirst: resource.LoadPlanNever}})
	plans.Refresh(global(on(true), ""))
	testza.AssertEqual(t, []string{""}, a.take(), "a descriptor change of a kind in use")
	testza.AssertEqual(t, realtime.DefaultPlan(), plans.Plan("prod", "core.v1.pods"))

	descs.set("core.v1.nodes", &resource.Descriptor{Group: "", Version: "v1", Resource: "nodes", LoadPlan: &resource.LoadPlanSpec{MetadataFirst: resource.LoadPlanNever}})
	plans.Refresh(global(on(true), ""))
	testza.AssertEqual(t, []string(nil), a.take(), "a kind no Store asked for")

	a.stop()
	a.stop()
	plans.Refresh(config.LoadingSettings{})
	testza.AssertEqual(t, []string(nil), a.take(), "cancelled")
}

func TestPlansCallbackMayCancelAndReadPlans(t *testing.T) {
	plans := engine.NewPlans(context.Background(), builtinDescriptors().get, isVirtual, config.LoadingSettings{})
	var stop func()
	calls := 0
	var seen realtime.LoadPlan
	stop = plans.OnChange(func(string) {
		calls++
		seen = plans.Plan("c", "core.v1.pods")
		stop()
	})
	plans.Refresh(global(on(true), ""))
	plans.Refresh(config.LoadingSettings{})
	testza.AssertEqual(t, 1, calls)
	testza.AssertEqual(t, realtimetest.MetadataFirstPlan(realtime.FullSweepAlways), seen)
}

// Plan may run while Refresh compares the kinds it reread (run with -race).
func TestPlansRefreshWhilePlanning(t *testing.T) {
	plans := engine.NewPlans(context.Background(), builtinDescriptors().get, isVirtual, config.LoadingSettings{})
	plans.Plan("c", "core.v1.pods")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			plans.Plan("c", fmt.Sprintf("example.com.v1.kind%d", i%50))
		}
	})
	for i := range 200 {
		plans.Refresh(global(on(i%2 == 0), ""))
	}
	close(stop)
	wg.Wait()
}
