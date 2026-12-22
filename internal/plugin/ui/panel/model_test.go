package panel

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

// restless is a world that also changes in the middle of the manager's work:
// right after a value was read, and before and after a subscription begins.
type restless struct {
	*world
	mu     sync.Mutex
	rng    *rand.Rand
	inside int
	on     bool
}

func (r *restless) maybe() {
	r.mu.Lock()
	if !r.on || r.inside > 0 || r.rng.IntN(2) != 0 {
		r.mu.Unlock()
		return
	}
	r.inside++
	change := r.change()
	r.mu.Unlock()
	change()
	r.mu.Lock()
	r.inside--
	r.mu.Unlock()
}

// change picks a random change of the world. r.mu held.
func (r *restless) change() func() {
	n, w := r.rng.IntN(1000), r.world
	secrets := []string{"a", "b", ""}
	uids := []string{"u1", "u2"}
	uid, secret := uids[r.rng.IntN(2)], secrets[r.rng.IntN(3)]
	switch r.rng.IntN(12) {
	case 0, 1, 2:
		return func() {
			w.put(pod("web"), uid, map[string]any{"spec": map[string]any{"n": n, "secret": secret}})
		}
	case 3:
		states := []realtime.SourceState{realtime.StateLive, realtime.StateForbidden, realtime.StateError, realtime.StateSyncing}
		st := states[r.rng.IntN(len(states))]
		return func() { w.set(pod("web"), nil, st, "why") }
	case 4, 5:
		out := plugin.Output{State: plugin.OutputFresh, Value: map[string]any{"n": n}}
		if n%5 == 0 {
			out = plugin.Output{State: plugin.OutputError, Reason: "broken"}
		}
		return func() { w.setOutput(uid, out) }
	case 6:
		if secret == "" {
			secret = "a"
		}
		if n%4 == 0 {
			return func() { w.set(secretRef(secret), nil, realtime.StateLive, "") }
		}
		return func() { w.put(secretRef(secret), fmt.Sprint("s", n), nil) }
	case 7:
		recs := make([]*realtime.Record, n%4)
		for i := range recs {
			recs[i] = realtimetest.Rec(fmt.Sprint("d", i), fmt.Sprint("set", n), 1, realtime.NextVersion())
		}
		return func() { w.views.View("apps.v1.deployments").Set(recs...) }
	case 8:
		st := []realtime.SourceState{realtime.StateLive, realtime.StateForbidden, realtime.StateSyncing}[n%3]
		return func() { w.views.View("apps.v1.deployments").SetStatus(realtime.Status{State: st}) }
	case 9:
		return func() {
			w.locked(func() { w.settings = map[string]any{"x": n} })
			w.settingsSubs.tell()
		}
	case 10:
		return func() { w.setFacts(func(f *Facts) { f.ReadOnly, f.Name = n%2 == 0, fmt.Sprint("prod", n%7) }) }
	default:
		return func() {
			w.setFacts(func(f *Facts) {
				if f.Trouble = ""; n%2 == 0 {
					f.Trouble = "the cluster is down"
				}
			})
		}
	}
}

func (r *restless) Settings(name string) map[string]any {
	s := r.world.Settings(name)
	r.maybe()
	return s
}

func (r *restless) WatchSettings(name string, fn func()) func() {
	r.maybe()
	defer r.maybe()
	return r.world.WatchSettings(name, fn)
}

func (r *restless) Facts(id string) Facts {
	f := r.world.Facts(id)
	r.maybe()
	return f
}

func (r *restless) Watch(id string, fn func()) func() {
	r.maybe()
	defer r.maybe()
	return r.world.Watch(id, fn)
}

func (r *restless) Output(ref plugin.OutputRef) plugin.Output {
	o := r.world.Output(ref)
	r.maybe()
	return o
}

func (r *restless) WatchOutput(ref plugin.OutputRef, fn func()) func() {
	r.maybe()
	defer r.maybe()
	return r.world.WatchOutput(ref, fn)
}

type restlessObjects struct{ *restless }

type restlessWatch struct {
	realtime.ObjectWatch
	r *restless
}

func (o restlessObjects) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, cells []string) (realtime.ObjectWatch, func(), error) {
	w, release, err := fakeObjects{o.world}.Watch(ctx, ref, need, cells)
	o.maybe()
	return restlessWatch{w, o.restless}, release, err
}

func (w restlessWatch) Current() (*realtime.Record, realtime.Status) {
	rec, st := w.ObjectWatch.Current()
	w.r.maybe()
	return rec, st
}

func (w restlessWatch) Subscribe(fn func()) func() {
	defer w.r.maybe()
	return w.ObjectWatch.Subscribe(fn)
}

type restlessViews struct{ r *restless }

type restlessView struct {
	realtime.View
	r *restless
}

func (v restlessViews) Acquire(ctx context.Context, q realtime.Query) (realtime.View, func(), error) {
	view, release, err := v.r.views.Acquire(ctx, q)
	v.r.maybe()
	return restlessView{view, v.r}, release, err
}

func (v restlessView) Window(req realtime.WindowRequest) realtime.WindowResult {
	res := v.View.Window(req)
	v.r.maybe()
	return res
}

func (v restlessView) Status() realtime.Status {
	st := v.View.Status()
	v.r.maybe()
	return st
}

const everythingTab = `data:
  tls: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: spec.secret}}
  sets: {lookupAll: {gvr: apps.v1.deployments, namespace: metadata.namespace}}
views:
  own: {gvr: apps.v1.deployments}
blocks:
  - text: "n ${spec.n} of ${metadata.uid}"
  - text: "output ${plugins.testPlugin.n}"
  - text: "secret ${data.tls == null ? 'none' : data.tls.metadata.uid}"
  - text: "sets ${data.sets.map(s, s.metadata.name).join(',')}"
  - text: "views ${views.own.count} ${views.own.state}"
  - text: "host ${host.cluster.name} ${host.cluster.readOnly} ${host.settings.x}"
`

// Whatever changes in whatever order, also while the manager reads and
// subscribes, an open panel comes to show what one that is opened afterwards
// shows, and the windows of an evaluation are told of its last state.
func TestNoChangeIsLost(t *testing.T) {
	seeds := 300
	if testing.Short() {
		seeds = 20
	}
	for seed := range seeds {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.install("test-plugin", map[string]string{"t": everythingTab})
			r := &restless{world: w, rng: rand.New(rand.NewPCG(uint64(seed), 7)), on: true}
			w.m.Close()
			w.m = New(context.Background(), Config{Plugins: r, Clusters: r, Outputs: r, Objects: restlessObjects{r}, Views: restlessViews{r}})
			wins := []*window{w.open(tab("t", "web"))}
			for round := range 6 {
				var wg sync.WaitGroup
				for range 3 {
					wg.Go(func() {
						for range 6 {
							r.mu.Lock()
							change, pause := r.change(), time.Duration(r.rng.IntN(3))*20*time.Millisecond
							r.mu.Unlock()
							change()
							time.Sleep(pause)
						}
					})
				}
				if round == 2 {
					wins = append(wins, w.open(tab("t", "web")))
				}
				wg.Wait()
				if round == 4 {
					wins[0].Close()
					wins = wins[1:]
				}
				r.mu.Lock()
				r.on = false
				r.mu.Unlock()
				time.Sleep(3 * time.Second)
				synctest.Wait()

				fresh := New(context.Background(), Config{Plugins: w, Clusters: w, Outputs: w, Objects: fakeObjects{w}, Views: w.views})
				p, err := fresh.Open(context.Background(), tab("t", "web"), func() {})
				testza.AssertNoError(t, err)
				time.Sleep(time.Second)
				synctest.Wait()
				want := p.Current()
				fresh.Close()
				for _, win := range wins {
					got := win.Current()
					w1, g1 := describe(t, want), describe(t, got)
					if want.Status != realtime.PanelLive && want.Status != realtime.PanelStale {
						// The last model may stay.
						want.Model, got.Model = nil, nil
						w1, g1 = describe(t, want), describe(t, got)
					}
					if w1 != g1 || want.TargetUID != got.TargetUID {
						t.Fatalf("seed %d round %d\n want %s (%s)\n got  %s (%s)", seed, round, w1, want.TargetUID, g1, got.TargetUID)
					}
					if told := win.take(); len(told) > 0 && told[len(told)-1].Revision != win.Current().Revision {
						t.Fatalf("seed %d round %d: a window was not told of the last state", seed, round)
					}
				}
				r.mu.Lock()
				r.on = true
				r.mu.Unlock()
			}
			for _, win := range wins {
				win.Close()
			}
			w.m.Close()
			testza.AssertEqual(t, "", w.held())
		})
		if t.Failed() {
			return
		}
	}
}

