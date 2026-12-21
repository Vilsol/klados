package store

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// countedSources wraps the scripted Sources: it counts the runs alive and
// makes every run take a moment to exit after its ctx ends, like a reflector
// tearing down its watch, so overlapping starts and stops show.
type countedSources struct {
	*realtimetest.Sources
	running atomic.Int64

	mu      sync.Mutex
	perStep map[realtimetest.StepRef]int
	// The most runs any step had alive at once.
	maxPerStep int
}

type countedSource struct {
	inner realtime.Source
	step  realtimetest.StepRef
	c     *countedSources
}

func (c *countedSources) count(step realtimetest.StepRef, d int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.perStep == nil {
		c.perStep = map[realtimetest.StepRef]int{}
	}
	c.perStep[step] += d
	c.maxPerStep = max(c.maxPerStep, c.perStep[step])
}

func (s countedSource) Run(ctx context.Context, sink realtime.Sink) {
	s.c.running.Add(1)
	defer s.c.running.Add(-1)
	s.c.count(s.step, 1)
	defer s.c.count(s.step, -1)
	s.inner.Run(ctx, sink)
	time.Sleep(50 * time.Millisecond)
}

func (c *countedSources) factory(key realtime.SourceKey, step realtime.LoadStep) (realtime.Source, error) {
	src, err := c.Sources.Factory(key, step)
	if err != nil {
		return nil, err
	}
	return countedSource{src, realtimetest.StepOf(step), c}, nil
}

type lifecycle struct {
	t         *testing.T
	sources   *countedSources
	plans     *realtimetest.Plans
	stores    *Stores
	key       realtime.SourceKey
	releaseFn func()
}

func newLifecycle(t *testing.T, plan realtime.LoadPlan, cfg Config) *lifecycle {
	l := &lifecycle{t: t, sources: &countedSources{Sources: realtimetest.NewSources()}, plans: realtimetest.NewPlans(), key: realtimetest.Key("")}
	l.plans.Set(l.key.Context, l.key.GVR, plan)
	cfg.Info, cfg.Projector, cfg.Sources, cfg.Plans = realtimetest.NewClusterInfo(), realtimetest.NewProjector(), l.sources.factory, l.plans
	if cfg.Budget == 0 {
		cfg.Budget = -1
	}
	if cfg.Grace == 0 {
		cfg.Grace = time.Minute
	}
	l.stores = New(context.Background(), cfg)
	return l
}

func (l *lifecycle) push(step realtimetest.StepRef, fn func(realtime.Sink)) {
	l.t.Helper()
	src, err := l.sources.LatestStep(l.key, step)
	if err != nil {
		l.t.Fatal(err)
	}
	if err := src.Do(fn); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lifecycle) snapshot(step realtimetest.StepRef, rv string, objs ...[4]string) {
	l.t.Helper()
	l.push(step, func(s realtime.Sink) {
		s.BeginReplace()
		for _, o := range objs {
			if step.Fidelity == realtime.FidelityMetadata {
				s.Upsert(realtimetest.MetaObj(o[0], o[1], o[2], o[3]))
			} else {
				s.Upsert(realtimetest.Obj(o[0], o[1], o[2], o[3], 1))
			}
		}
		s.EndReplace(rv)
		s.SetStatus(realtime.Status{State: realtime.StateLive})
	})
}

// closeAndCount closes the Stores within a deadline and checks that no
// Source outlived them.
func (l *lifecycle) closeAndCount() {
	l.t.Helper()
	closed := make(chan struct{})
	go func() { l.stores.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(30 * time.Second):
		l.t.Fatalf("Close hung with %d Sources running", l.sources.running.Load())
	}
	if n := l.sources.running.Load(); n != 0 {
		l.t.Fatalf("%d Sources outlived their Store", n)
	}
}

// No path that starts or stops a step's Source leaves one running past the
// Store's shutdown, and relists never run two Sources for one step.
func TestNoSourceOutlivesItsStore(t *testing.T) {
	secrets := realtimetest.SecretsPlan(false, realtime.FullSweepAlways)
	first := realtimetest.MetadataFirstPlan(realtime.FullSweepOnDemand)
	cases := map[string]struct {
		plan realtime.LoadPlan
		cfg  Config
		run  func(t *testing.T, l *lifecycle, st *Store)
	}{
		"concurrent relists": {plan: secrets, run: func(t *testing.T, l *lifecycle, st *Store) {
			var wg sync.WaitGroup
			for range 4 {
				wg.Go(st.restartSource)
			}
			wg.Wait()
			realtimetest.Eventually(t, "one Source per step", func() bool { return l.sources.running.Load() == 2 })
			l.sources.mu.Lock()
			defer l.sources.mu.Unlock()
			if n := l.sources.maxPerStep; n != 1 {
				t.Fatalf("%d Sources ran for one step at once", n)
			}
		}},
		"a relist racing a change of steps": {plan: secrets, run: func(t *testing.T, l *lifecycle, st *Store) {
			go st.restartSource()
			l.plans.Set(l.key.Context, l.key.GVR, realtime.DefaultPlan())
			go st.restartSource()
			realtimetest.Eventually(t, "default step", func() bool { return l.sources.Started(l.key) == 1 })
		}},
		"the 400 fallback": {plan: secrets, run: func(t *testing.T, l *lifecycle, st *Store) {
			l.push(realtimetest.NonHelmRef, func(s realtime.Sink) {
				s.SetStatus(realtime.Status{State: realtime.StateInvalidQuery})
			})
			go st.restartSource()
			realtimetest.Eventually(t, "default step", func() bool { return l.sources.Started(l.key) == 1 })
		}},
		"the resourceVersion guard": {plan: secrets, run: func(t *testing.T, l *lifecycle, st *Store) {
			l.push(realtimetest.NonHelmRef, func(s realtime.Sink) { s.Upsert(realtimetest.Obj("a", "ns", "a", "x1", 1)) })
			realtimetest.Eventually(t, "default step", func() bool { return l.sources.Started(l.key) == 1 })
		}},
		"upgrade and retirement": {plan: first, run: func(t *testing.T, l *lifecycle, st *Store) {
			l.snapshot(realtimetest.FirstStep, "10", [4]string{"a", "ns", "a", "5"})
			st.Upgrade()
			realtimetest.Eventually(t, "full step", func() bool { return l.sources.Started(l.key) == 1 })
			// Synchronous: a push to a Source the relist is replacing fails.
			st.restartSource()
			l.snapshot(realtimetest.FullStep, "11", [4]string{"a", "ns", "a", "5"})
			realtimetest.Eventually(t, "retired", func() bool {
				return st.Status().Details == (realtime.Details{}) && st.Status().State == realtime.StateLive
			})
			go st.restartSource()
		}},
		"refused by the budget and retried": {plan: secrets, run: func(t *testing.T, l *lifecycle, st *Store) {
			l.snapshot(realtimetest.NonHelmRef, "10", [4]string{"a", "ns", "a", "5"})
			go st.restartSource()
			l.stores.SetBudget(1)
			realtimetest.Eventually(t, "refused", func() bool { return st.Status().State == realtime.StateTooLarge })
			l.stores.SetBudget(-1)
			realtimetest.Eventually(t, "retried", func() bool { return l.sources.StartedStep(l.key, realtimetest.NonHelmRef) >= 2 })
			go st.restartSource()
		}},
		"evicted by the budget": {plan: secrets, cfg: Config{Grace: time.Hour}, run: func(t *testing.T, l *lifecycle, st *Store) {
			l.snapshot(realtimetest.NonHelmRef, "10", [4]string{"a", "ns", "a", "5"})
			l.release()
			go st.restartSource()
			l.stores.SetBudget(1)
			realtimetest.Eventually(t, "evicted", func() bool { return l.stores.Stats().Stores == 0 })
		}},
		"info changes": {plan: secrets, run: func(t *testing.T, l *lifecycle, st *Store) {
			l.push(realtimetest.HelmRef, func(s realtime.Sink) { s.SetStatus(realtime.Status{State: realtime.StateForbidden}) })
			realtimetest.Eventually(t, "forbidden", func() bool { return st.Status().State == realtime.StateForbidden })
			for range 4 {
				go l.stores.infoChanged(l.key.Context)
			}
			time.Sleep(100 * time.Millisecond)
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			l := newLifecycle(t, tc.plan, tc.cfg)
			l.t = t
			acquired, release, err := l.stores.Acquire(context.Background(), l.key)
			if err != nil {
				t.Fatal(err)
			}
			var once sync.Once
			l.releaseFn = func() { once.Do(release) }
			tc.run(t, l, acquired.(*Store))
			l.release()
			l.closeAndCount()
		})
	}
}

func (l *lifecycle) release() {
	if l.releaseFn != nil {
		l.releaseFn()
	}
}
