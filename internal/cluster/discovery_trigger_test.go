package cluster

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/discovery"
	discoveryfake "k8s.io/client-go/discovery/fake"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/metrics"
)

// steppedDiscovery hands every pass to the test, which ends it.
type steppedDiscovery struct {
	discovery.DiscoveryInterface
	passes chan chan error
}

func (d steppedDiscovery) ServerGroupsAndResources() ([]*metav1.APIGroup, []*metav1.APIResourceList, error) {
	end := make(chan error)
	d.passes <- end
	return nil, nil, <-end
}

func steppedManager() (*Manager, *Connection, steppedDiscovery, *eventLog) {
	log := &eventLog{}
	m := NewManager(log.emit, nil, noopLogger())
	disc := steppedDiscovery{passes: make(chan chan error)}
	conn := NewTestConnection(nil, disc)
	m.SetConnectionForTest("c", conn)
	return m, conn, disc, log
}

// A trigger that arrives while a pass is under way, whose answer may be older
// than what triggered it, gets a pass of its own; several get one.
func TestDiscovery_TriggerDuringAPassRunsAgain(t *testing.T) {
	m, conn, disc, log := steppedManager()
	defer conn.CloseForTest()
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.emitDiscovery(conn.Context(), conn, time.Now())
	}()
	first := <-disc.passes
	m.emitDiscovery(conn.Context(), conn, time.Now())
	m.emitDiscovery(conn.Context(), conn, time.Now())
	first <- nil
	<-disc.passes <- nil
	<-done
	testza.AssertLen(t, log.on("discovery:c:resources"), 2)
	testza.AssertLen(t, m.discovering, 0)
}

// Whoever needs the kinds at a start asks for them in any order: the list that was
// open, the activation, the sidebar, and the recovery of a cluster that was not
// there yet. On a large cluster discovery is expensive: it runs once.
func TestDiscovery_OncePerStart(t *testing.T) {
	type start struct {
		linkFixture
		info *RealtimeInfo
	}
	list := func(t *testing.T, s start) {
		testza.AssertFalse(t, s.info.Discovered(s.id, "core.v1.pods"))
		eventually(t, "the run that the list began", func() bool {
			s.m.mu.RLock()
			defer s.m.mu.RUnlock()
			return len(s.m.discovering) == 1
		})
	}
	activate := func(t *testing.T, s start) { testza.AssertNoError(t, s.m.Activate(context.Background(), s.id)) }
	for name, tc := range map[string]struct {
		before func(*clustertest.Outage)
		steps  []func(*testing.T, start)
	}{
		"the list first":            {nil, []func(*testing.T, start){list, activate}},
		"the activation first":      {nil, []func(*testing.T, start){activate, list}},
		"a cluster that comes late": {(*clustertest.Outage).Refuse, []func(*testing.T, start){activate}},
		"and a list of it":          {(*clustertest.Outage).Refuse, []func(*testing.T, start){list, activate}},
	} {
		t.Run(name, func(t *testing.T) {
			api, answer := syntheticAPI(), make(chan struct{})
			var asked atomic.Int32
			f := connectThrough(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1" {
					asked.Add(1)
					<-answer
				}
				api.ServeHTTP(w, r)
			}), "{}", tc.before)
			recovered := make(chan struct{}, 1)
			f.m.OnRecovery(func(string) { recovered <- struct{}{} })
			s := start{f, f.m.RealtimeInfo(nil)}
			for _, step := range tc.steps {
				step(t, s)
			}
			if tc.before != nil {
				f.await(t, StatusError)
				f.outage.Restore()
				<-recovered
			}
			eventually(t, "the question", func() bool { return asked.Load() == 1 })
			kinds := make(chan int, 3)
			for range cap(kinds) {
				go func() {
					known, err := f.m.Resources(f.id)
					testza.AssertNoError(t, err)
					kinds <- len(known)
				}()
			}
			time.Sleep(50 * time.Millisecond) // for a second question to be there, if anybody has one
			close(answer)
			for range cap(kinds) {
				testza.AssertGreater(t, <-kinds, 5)
			}
			eventually(t, "the run to end", func() bool {
				f.m.mu.RLock()
				defer f.m.mu.RUnlock()
				return len(f.m.discovering) == 0
			})
			testza.AssertEqual(t, int32(1), asked.Load())
			testza.AssertLen(t, f.log.on("discovery:"+f.id+":resources"), 1)
		})
	}
}

// Leaving a cluster and coming back while its pass still hangs: the pass
// ends with the first visit, and the second visit gets its own.
func TestDiscovery_ReactivationIsNotLostToTheOldPass(t *testing.T) {
	m, conn, disc, log := steppedManager()
	defer conn.CloseForTest()
	visit, leave := context.WithCancel(conn.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.emitDiscovery(visit, conn, time.Now())
	}()
	first := <-disc.passes
	leave()
	m.emitDiscovery(conn.Context(), conn, time.Now())
	first <- errors.New("cut short")
	<-disc.passes <- nil
	<-done
	testza.AssertLen(t, log.on("discovery:c:resources"), 1)
}

// The result of a replaced connection's pass does not reach its successor.
func TestDiscovery_OldConnectionPublishesNothing(t *testing.T) {
	m, old, disc, log := steppedManager()
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.emitDiscovery(old.Context(), old, time.Now())
	}()
	first := <-disc.passes
	next := NewTestConnection(nil, nil)
	defer next.CloseForTest()
	m.SetConnectionForTest("c", next)
	first <- nil
	<-done
	testza.AssertLen(t, log.on("discovery:c:resources"), 0)
	testza.AssertFalse(t, m.RealtimeInfo(nil).Discovered("c", "core.v1.pods"))
}

func crdNamed(name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]any{"name": name, "uid": name, "resourceVersion": "1"},
	}}
}

// A CRD installed while no watch was open is found by the next list, when the
// server cannot go on from the old watch (a long outage).
func TestWatchCRDs_ChangeBetweenWatches(t *testing.T) {
	gvr := schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "CustomResourceDefinitionList"})
	var watches atomic.Int32
	open := make(chan *watch.FakeWatcher)
	dyn.PrependWatchReactor("customresourcedefinitions", func(k8stesting.Action) (bool, watch.Interface, error) {
		watches.Add(1)
		w := watch.NewFake()
		open <- w
		return true, w, nil
	})
	discovered := make(chan struct{}, 8)
	m := NewManager(func(topic string, _ any) {
		if topic == "discovery:c:resources" {
			discovered <- struct{}{}
		}
	}, nil, noopLogger())
	conn := NewTestConnection(dyn, &discoveryfake.FakeDiscovery{Fake: &k8stesting.Fake{}})
	m.SetConnectionForTest("c", conn)
	m.kinds = kindsTiming{debounce: time.Millisecond}

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.watchKinds(conn.Context(), conn, crdGVR)
	}()
	defer func() {
		conn.CloseForTest()
		// The watch opened last ends with the test.
		select {
		case w := <-open:
			w.Stop()
		case <-done:
		}
		<-done
	}()

	first := <-open
	_, err := dyn.Resource(gvr).Create(context.Background(), crdNamed("things.xyz.io"), metav1.CreateOptions{})
	testza.AssertNoError(t, err)
	tooOld := &k8serrors.NewResourceExpired("too old").ErrStatus
	first.Error(tooOld)
	first.Stop()
	second := <-open
	<-discovered

	// An unchanged list after the next watch triggers nothing.
	second.Error(tooOld)
	second.Stop()
	third := <-open
	testza.AssertLen(t, discovered, 0)
	third.Stop()
}

// The Prometheus URL set in the cluster settings is the one detection uses;
// the older top-level setting still counts without one.
func TestPrometheusURL_FromClusterSettings(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Metrics = map[string]*config.MetricsConfig{"a": {PrometheusURL: "http://old"}, "b": {PrometheusURL: "http://old"}}
	cfg.Clusters = map[string]*config.ClusterPrefs{"a": {Metrics: &config.MetricsConfig{PrometheusURL: "http://new"}}}
	m := NewManager(nil, cfg, noopLogger())
	testza.AssertEqual(t, "http://new", m.prometheusURL("a"))
	testza.AssertEqual(t, "http://old", m.prometheusURL("b"))
	testza.AssertEqual(t, "", m.prometheusURL("c"))
}

// A Prometheus URL saved, or sources set, while a detection runs are newer
// than what the detection finds.
func TestDetectMetrics_NeverOverwritesANewerSave(t *testing.T) {
	newer := metrics.MetricsCapability{HasPrometheus: true, PrometheusURL: "http://newer"}
	for name, meanwhile := range map[string]func(t *testing.T, m *Manager, cfg *config.Config){
		"nothing": func(*testing.T, *Manager, *config.Config) {},
		"URL saved": func(t *testing.T, _ *Manager, cfg *config.Config) {
			testza.AssertNoError(t, cfg.Update(func(c *config.Config) {
				c.Clusters = map[string]*config.ClusterPrefs{"c": {Metrics: &config.MetricsConfig{PrometheusURL: "http://newer"}}}
			}))
		},
		"sources set": func(_ *testing.T, m *Manager, _ *config.Config) { m.SetMetricsCapability("c", newer) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			xdg.Reload()
			t.Cleanup(xdg.Reload)
			probed, release := make(chan struct{}, 8), make(chan struct{})
			prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				probed <- struct{}{}
				<-release
				_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
			}))
			defer prom.Close()
			cfg := config.DefaultConfig()
			cfg.Clusters = map[string]*config.ClusterPrefs{"c": {Metrics: &config.MetricsConfig{PrometheusURL: prom.URL}}}
			log := &eventLog{}
			m := NewManager(log.emit, cfg, noopLogger())
			cs := fake.NewClientset()
			conn := NewTestConnection(nil, cs.Discovery())
			defer conn.CloseForTest()
			conn.Clientset = cs
			m.SetConnectionForTest("c", conn)

			done := make(chan struct{})
			go func() {
				defer close(done)
				m.detectMetrics(conn.Context(), conn)
			}()
			<-probed
			meanwhile(t, m, cfg)
			close(release)
			<-done

			want, events := metrics.MetricsCapability{}, 0
			switch name {
			case "nothing":
				want, events = metrics.MetricsCapability{HasPrometheus: true, PrometheusURL: prom.URL}, 1
			case "sources set":
				want = newer
			}
			testza.AssertEqual(t, want, m.GetMetricsCapability("c"))
			testza.AssertLen(t, log.on("metrics:c:capabilities"), events)
		})
	}
}

// Of two detections that overlap the one started later is right about the
// cluster as it is now, whichever ends first.
func TestDetectMetrics_LatestStartedWins(t *testing.T) {
	arrived, releaseOld, releaseLatest := make(chan struct{}, 16), make(chan struct{}), make(chan struct{})
	var n atomic.Int32
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mine := n.Add(1)
		arrived <- struct{}{}
		if mine == 1 {
			<-releaseOld
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if mine > 2 {
			// The old one asks once more.
			select {
			case <-releaseLatest:
			default:
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		<-releaseLatest
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	defer prom.Close()
	cfg := config.DefaultConfig()
	cfg.Clusters = map[string]*config.ClusterPrefs{"c": {Metrics: &config.MetricsConfig{PrometheusURL: prom.URL}}}
	m := NewManager(nil, cfg, noopLogger())
	cs := fake.NewClientset()
	conn := NewTestConnection(nil, cs.Discovery())
	defer conn.CloseForTest()
	conn.Clientset = cs
	m.SetConnectionForTest("c", conn)
	detect := func() chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.detectMetrics(conn.Context(), conn)
		}()
		<-arrived
		return done
	}
	old := detect()
	latest := detect()
	close(releaseOld)
	<-old
	close(releaseLatest)
	<-latest
	testza.AssertTrue(t, m.GetMetricsCapability("c").HasPrometheus)
}

// Who waits for the first run of a discovery does not wait for ever if that ends before
// it asked anything: the user left the cluster while it did not answer yet.
func TestResources_OfARunThatNeverAsked(t *testing.T) {
	api, answer := syntheticAPI(), make(chan struct{})
	f := connectThrough(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-answer
		api.ServeHTTP(w, r)
	}), "{}", nil)
	running := func() int {
		f.m.mu.RLock()
		defer f.m.mu.RUnlock()
		return len(f.m.discovering)
	}
	testza.AssertNoError(t, f.m.Activate(context.Background(), f.id))
	eventually(t, "the run", func() bool { return running() == 1 })
	kinds := make(chan int, 1)
	go func() {
		known, _ := f.m.Resources(f.id)
		kinds <- len(known)
	}()
	time.Sleep(50 * time.Millisecond) // it waits for the run
	f.m.Deactivate(f.id)
	eventually(t, "the end of the run", func() bool { return running() == 0 })
	close(answer)
	select {
	case n := <-kinds:
		testza.AssertGreater(t, n, 5)
	case <-time.After(10 * time.Second):
		t.Fatal("it waits for a run that is over")
	}
}
