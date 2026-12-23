package panel

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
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

func (r *restless) Settings(name string) (map[string]any, []string) {
	s, secrets := r.world.Settings(name)
	r.maybe()
	return s, secrets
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
` + echoForm

// Whatever changes in whatever order, also while the manager reads and
// subscribes, an open panel comes to show what one that is opened afterwards
// shows, for the window that types too, and the windows are told of the last
// state.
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
				host := tab("t", "web").Host
				if host.Hidden = round%2 == 1; host.Hidden {
					wins[0].Update(host)
				}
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
				if round > 2 {
					for rev := range 5 {
						typist := wins[len(wins)-1]
						typist.input(uint32(round*10+rev), typed(fmt.Sprint(round, rev)))
						time.Sleep(30 * time.Millisecond)
					}
				}
				wg.Wait()
				if round == 4 {
					wins[0].Close()
					wins = wins[1:]
				}
				r.mu.Lock()
				r.on = false
				r.mu.Unlock()
				host.Hidden = false
				wins[0].Update(host)
				time.Sleep(3 * time.Second)
				synctest.Wait()

				fresh := New(context.Background(), Config{Plugins: w, Clusters: w, Outputs: w, Objects: fakeObjects{w}, Views: w.views})
				open := func() *window {
					p, err := fresh.Open(context.Background(), tab("t", "web"), func() {})
					testza.AssertNoError(t, err)
					return &window{t: t, Panel: p}
				}
				quiet, typist := open(), open()
				typist.input(uint32(round*10+4), typed(fmt.Sprint(round, 4)))
				time.Sleep(time.Second)
				synctest.Wait()
				states := map[bool]*window{false: quiet, true: typist}
				for i, win := range wins {
					like := states[round > 2 && i == len(wins)-1]
					if a, b := like.echo(), win.echo(); like.Current().Status == realtime.PanelLive && a != b {
						t.Fatalf("seed %d round %d\n want input %s\n got  %s", seed, round, a, b)
					}
					want, got := like.Current(), win.Current()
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
				fresh.Close()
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

// Windows open, change what they contribute, hide and close in any order while
// everything changes. Each shows its own inputs, never another's, and nothing
// is left of those that closed.
func TestChurnOfWindows(t *testing.T) {
	own := map[string]string{
		"a": "tick: 5s\nblocks:\n  - text: \"a ${metadata.name} ${host.namespaces} ${host.locale} ${host.cluster.id}\"\n  - text: \"${host.now}\"\n",
		"b": everythingTab + "  - text: \"b ${metadata.name} ${host.namespaces} ${host.locale} ${host.cluster.id}\"\n",
	}
	for seed := range 12 {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.install("test-plugin", own)
			r := &restless{world: w, rng: rand.New(rand.NewPCG(uint64(seed), 3)), on: true}
			w.m.Close()
			w.m = New(context.Background(), Config{Plugins: r, Clusters: r, Outputs: r, Objects: restlessObjects{r}, Views: restlessViews{r}})
			host := func(rng *rand.Rand) realtime.PanelHost {
				return realtime.PanelHost{Namespaces: [][]string{nil, {"one"}, {"one", "two"}}[rng.IntN(3)], Locale: []string{"en", "de"}[rng.IntN(2)], Hidden: rng.IntN(3) == 0}
			}
			var wg sync.WaitGroup
			for g := range 6 {
				wg.Go(func() {
					rng := rand.New(rand.NewPCG(uint64(seed), uint64(100+g)))
					for range 8 {
						req := tab([]string{"a", "b"}[rng.IntN(2)], []string{"web", "db"}[rng.IntN(2)])
						req.Context, req.Host, req.PluginLoad = []string{"k1", "k2"}[rng.IntN(2)], host(rng), uint64(1+rng.IntN(2))
						win := w.open(req)
						for rev := range uint32(rng.IntN(4)) {
							time.Sleep(time.Duration(rng.IntN(60)) * time.Millisecond)
							req.Host = host(rng)
							win.Update(req.Host)
							if rng.IntN(2) == 0 {
								win.input(rev+1, typed(fmt.Sprint("window ", g, " ", rev)))
							}
						}
						req.Host.Hidden = false
						win.Update(req.Host)
						// The world may take the object or the cluster away at any moment.
						ref := pod(req.Target.Name)
						ref.Context = req.Context
						model := []byte(nil)
						for try := 0; model == nil; try++ {
							if try > 500 {
								t.Errorf("seed %d: no model: %s", seed, describe(t, win.Current()))
								break
							}
							if st := win.Current(); st.Status == realtime.PanelLive || st.Status == realtime.PanelStale {
								model = st.Model
								break
							}
							w.put(ref, ref.Name+"-"+ref.Context, map[string]any{"spec": map[string]any{"secret": "a"}})
							time.Sleep(time.Duration(1+rng.IntN(120)) * time.Millisecond)
						}
						want := fmt.Sprintf("%s %s %s %s %s", req.TemplateID, req.Target.Name, strings.Join(req.Host.Namespaces, ", "), req.Host.Locale, req.Context)
						if got := texts(t, model); !strings.Contains(got, want) {
							t.Errorf("seed %d: want %q in %q", seed, want, got)
						}
						// The state of before the last input may still be shown.
						if got := string(model); req.TemplateID == "b" && strings.Contains(got, "typed window ") && !strings.Contains(got, fmt.Sprint("typed window ", g, " ")) {
							t.Errorf("seed %d: another window's input in %q", seed, got)
						}
						win.Close()
						win.Close()
						if st := win.Current(); st.Model != nil || st.Ended != nil {
							t.Errorf("a closed panel has a state")
						}
					}
				})
			}
			wg.Wait()
			r.mu.Lock()
			r.on = false
			r.mu.Unlock()
			testza.AssertEqual(t, "", w.held())
			time.Sleep(remembered)
			synctest.Wait()
			testza.AssertEqual(t, 0, len(w.m.shown.states))
			testza.AssertTrue(t, w.m.shown.timer == nil && w.m.shown.bytes == 0)
			w.m.Close()
		})
		if t.Failed() {
			return
		}
	}
}
