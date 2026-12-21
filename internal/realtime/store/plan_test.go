package store_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/store"
)

func push(t *testing.T, sources *realtimetest.Sources, key realtime.SourceKey, step realtimetest.StepRef, fn func(realtime.Sink)) {
	t.Helper()
	var src *realtimetest.Source
	realtimetest.Eventually(t, "step started", func() bool {
		var err error
		src, err = sources.LatestStep(key, step)
		return err == nil
	})
	testza.AssertNoError(t, src.Do(fn))
}

// A metadata-first load on demand at debug level: the plan, the per-step
// load lines, the upgrade, the retirement, and details on the status line.
func TestDebugLogOfALoadPlan(t *testing.T) {
	logs := &lockedBuffer{}
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	sources, plans := realtimetest.NewSources(), realtimetest.NewPlans()
	key := realtimetest.Key("")
	plans.Set(key.Context, key.GVR, realtimetest.MetadataFirstPlan(realtime.FullSweepOnDemand))
	stores := store.New(ctx, store.Config{
		Info:      realtimetest.NewClusterInfo(),
		Projector: realtimetest.NewProjector(),
		Sources:   sources.Factory,
		Plans:     plans,
		Budget:    -1,
	})
	t.Cleanup(stores.Close)
	st, release, err := stores.Acquire(ctx, key)
	testza.AssertNoError(t, err)
	t.Cleanup(release)

	push(t, sources, key, realtimetest.FirstStep, func(s realtime.Sink) {
		s.BeginReplace()
		s.Upsert(realtimetest.MetaObj("a", "ns", "a", "5"))
		s.EndReplace("10")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(t, "on demand", func() bool { return st.Status().Details.OnDemand })
	st.Upgrade()
	push(t, sources, key, realtimetest.FullStep, func(s realtime.Sink) {
		s.BeginReplace()
		s.Upsert(realtimetest.Obj("a", "ns", "a", "5", 1))
		s.EndReplace("11")
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
	realtimetest.Eventually(t, "retire line", func() bool { return logLine(logs, "rt.store.retire") != "" })

	testza.AssertContains(t, logLine(logs, "rt.store.plan"), "first=true")
	testza.AssertContains(t, logLine(logs, "rt.store.plan"), "on_demand=true reason=start")
	testza.AssertNotEqual(t, "", logLine(logs, "rt.store.upgrade"))
	testza.AssertContains(t, logLine(logs, "rt.store.retire"), "dropped=0 kept_newer=0 expired=0")
	testza.AssertContains(t, logLine(logs, "rt.load"), "step=first fidelity=metadata")
	testza.AssertContains(t, logLine(logs, "rt.store.status"), "details_pending=")
	full := ""
	for l := range strings.SplitSeq(logs.String(), "\n") {
		if strings.Contains(l, "msg=rt.load ") && strings.Contains(l, "step=0 fidelity=full") {
			full = l
		}
	}
	testza.AssertNotEqual(t, "", full, "a load line for the full step")
}

// A step's Source runs with the step on its ctx logger, so rt.source.* lines
// carry it.
func TestStepSourcesLogTheirStep(t *testing.T) {
	logs := &lockedBuffer{}
	ctx := slox.Into(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	plans := realtimetest.NewPlans()
	key := realtimetest.Key("")
	plans.Set(key.Context, key.GVR, realtimetest.SecretsPlan(false, realtime.FullSweepAlways))
	ran := make(chan struct{}, 2)
	stores := store.New(ctx, store.Config{
		Info:      realtimetest.NewClusterInfo(),
		Projector: realtimetest.NewProjector(),
		Sources: func(realtime.SourceKey, realtime.LoadStep) (realtime.Source, error) {
			return logSource{ran}, nil
		},
		Plans:  plans,
		Budget: -1,
	})
	t.Cleanup(stores.Close)
	_, release, err := stores.Acquire(ctx, key)
	testza.AssertNoError(t, err)
	t.Cleanup(release)
	for range 2 {
		select {
		case <-ran:
		case <-time.After(30 * time.Second):
			t.Fatal("steps did not run")
		}
	}
	testza.AssertContains(t, logs.String(), "msg=rt.source.test step=0 fidelity=full")
	testza.AssertContains(t, logs.String(), "msg=rt.source.test step=1 fidelity=metadata")
}

type logSource struct{ ran chan struct{} }

func (s logSource) Run(ctx context.Context, _ realtime.Sink) {
	slox.Debug(ctx, "rt.source.test")
	s.ran <- struct{}{}
	<-ctx.Done()
}
