// Command contractserver serves the RealtimeService Session over the real
// WebSocket transport, backed by scripted fakes, real object watches and
// real Views for dotted GVRs (POST /load), for the frontend contract
// test (frontend/src/lib/realtime/__tests__/contract.test.ts). Clients reach
// it through a TCP proxy the test can stall or drop. It prints one JSON line
// with its URLs and exits when stdin closes.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/store"
	"github.com/Vilsol/klados/internal/realtime/transport"
	"github.com/Vilsol/klados/internal/realtime/view"
)

func main() {
	cfg := session.DefaultConfig()
	flag.DurationVar(&cfg.HeartbeatInterval, "heartbeat-interval", cfg.HeartbeatInterval, "")
	flag.DurationVar(&cfg.HeartbeatTimeout, "heartbeat-timeout", cfg.HeartbeatTimeout, "")
	flag.DurationVar(&cfg.Tick, "tick", 5*time.Millisecond, "")
	flag.Uint64Var(&cfg.MinCredit, "min-credit", 1, "")
	flag.Parse()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	views := realtimetest.NewViews()
	topics := realtimetest.NewTopics()
	// Object watches are the real ones (store.Objects over real Stores), fed
	// by scripted Sources: POST /object, /object/delete and /object/live push
	// into every running Source that covers the object.
	sources := realtimetest.NewSources()
	proj := realtimetest.NewProjector()
	proj.Offer("core.v1.pods", "overview:Node")
	stores := store.New(ctx, store.Config{Info: realtimetest.NewClusterInfo(), Projector: proj, Sources: sources.Factory, Grace: time.Second})
	defer stores.Close()
	objects := store.NewObjects(stores, proj)
	// Lists of dotted GVRs ("core.v1.secrets") are the real Views over the
	// reference Stores, fed by scripted Sources through POST /load, so a
	// load runs through the real View and Session rules.
	loadSources := realtimetest.NewSources()
	// POST /plan gives a kind a metadata-first plan, so loads have details.
	plans := realtimetest.NewPlans()
	loadStores := realtimetest.NewRefStores(realtimetest.StoresDeps{Info: realtimetest.NewClusterInfo(), Projector: proj, Sources: loadSources.Factory, Grace: time.Second, Plans: plans})
	defer loadStores.Close()
	realViews := view.New(ctx, loadStores, proj)
	defer realViews.Close()

	// Plugin panels: the scripted panel manager. POST /panel/echo publishes
	// a new model on every open panel, /panel/end ends them all as a lost
	// context would; both answer how many panels they touched.
	panels := realtimetest.NewPanels()
	server := connect.NewServer()
	backend := realtime.Backend{Views: routedViews{scripted: views, real: realViews}, Topics: topics, Objects: objects, ObjectStreams: streams{stores}, Panels: panels}
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(ctx, backend, cfg))
	mux := http.NewServeMux()
	transport.Mount(mux, server, []string{"*"})
	upstream := listen()
	go func() { _ = http.Serve(upstream, mux) }()

	p := &proxy{target: upstream.Addr().String(), conns: map[*pair]struct{}{}}
	front := listen()
	go p.serve(front)

	control := http.NewServeMux()
	control.HandleFunc("POST /rows", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		version, _ := strconv.ParseUint(r.URL.Query().Get("version"), 10, 64)
		insert, _ := strconv.Atoi(r.URL.Query().Get("insert"))
		// drop leaves out the first rows of the n; del leaves out the listed ones.
		drop, _ := strconv.Atoi(r.URL.Query().Get("drop"))
		del := map[int]bool{}
		for _, s := range strings.Split(r.URL.Query().Get("del"), ",") {
			if i, err := strconv.Atoi(s); err == nil {
				del[i] = true
			}
		}
		var recs []*realtime.Record
		for i := range insert {
			recs = append(recs, realtimetest.Rec(fmt.Sprintf("ins-%05d", i), fmt.Sprintf("ins-%05d", i), 0, version))
		}
		for i := drop; i < n; i++ {
			if !del[i] {
				recs = append(recs, realtimetest.Rec(fmt.Sprintf("uid-%05d", i), fmt.Sprintf("pod-%05d", i), int64(i), version))
			}
		}
		views.View(r.URL.Query().Get("gvr")).Set(recs...)
	})
	control.HandleFunc("POST /object", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		n, _ := strconv.ParseInt(q.Get("n"), 10, 64)
		pushObject(w, sources, q.Get("gvr"), q.Get("ns"), q.Get("name"), func(s realtime.Sink) {
			s.Upsert(realtimetest.Obj(q.Get("uid"), q.Get("ns"), q.Get("name"), q.Get("rv"), n))
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
	})
	control.HandleFunc("POST /object/delete", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		pushObject(w, sources, q.Get("gvr"), q.Get("ns"), q.Get("name"), func(s realtime.Sink) { s.Delete(q.Get("uid"), "") })
	})
	control.HandleFunc("POST /object/live", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		pushObject(w, sources, q.Get("gvr"), q.Get("ns"), q.Get("name"), func(s realtime.Sink) {
			s.SetStatus(realtime.Status{State: realtime.StateLive})
		})
	})
	// A load in steps: op=begin opens the snapshot, op=rows upserts objects
	// [from, to) in namespace-then-name order, op=end closes it and goes
	// LIVE; each step reports progress of expected objects. step=first
	// drives the metadata sweep of a metadata-first plan (POST /plan), whose
	// objects are metadata only; otherwise the full step.
	control.HandleFunc("POST /load", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		from, _ := strconv.Atoi(q.Get("from"))
		to, _ := strconv.Atoi(q.Get("to"))
		expected, _ := strconv.ParseInt(q.Get("expected"), 10, 64)
		step := realtimetest.DefaultStep
		if q.Get("step") == "first" {
			step = realtimetest.FirstStep
		}
		pushStep(w, loadSources, step, q.Get("gvr"), "load", "", func(s realtime.Sink) {
			switch q.Get("op") {
			case "begin":
				s.BeginReplace()
				s.SetStatus(realtime.Status{State: realtime.StateSyncing, Expected: expected})
			case "rows":
				for i := from; i < to; i++ {
					uid, name := fmt.Sprintf("s-%05d", i), fmt.Sprintf("secret-%05d", i)
					if step == realtimetest.FirstStep {
						s.Upsert(realtimetest.MetaObj(uid, "load", name, "1"))
					} else {
						s.Upsert(realtimetest.Obj(uid, "load", name, "1", int64(i)))
					}
				}
				s.SetStatus(realtime.Status{State: realtime.StateSyncing, Synced: to, Loaded: int64(to), Expected: expected})
			case "end":
				s.EndReplace("1")
				s.SetStatus(realtime.Status{State: realtime.StateLive, Loaded: expected, Expected: expected})
			}
		})
	})
	// sweep=always|onDemand gives (context, gvr) a metadata-first plan for
	// Stores started afterwards; no sweep restores the default plan.
	control.HandleFunc("POST /plan", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		plan := realtime.DefaultPlan()
		switch q.Get("sweep") {
		case "always":
			plan = realtimetest.MetadataFirstPlan(realtime.FullSweepAlways)
		case "onDemand":
			plan = realtimetest.MetadataFirstPlan(realtime.FullSweepOnDemand)
		case "":
		default:
			http.Error(w, "sweep must be always or onDemand", http.StatusBadRequest)
			return
		}
		plans.Set(q.Get("context"), q.Get("gvr"), plan)
	})
	control.HandleFunc("POST /publish", func(w http.ResponseWriter, r *http.Request) {
		topics.Publish(r.URL.Query().Get("topic"), []byte(r.URL.Query().Get("payload")))
	})
	control.HandleFunc("POST /panel/echo", func(w http.ResponseWriter, r *http.Request) {
		n := 0
		for _, key := range panels.Keys() {
			if panels.Echo(key) {
				n++
			}
		}
		_, _ = fmt.Fprint(w, n)
	})
	control.HandleFunc("POST /panel/end", func(w http.ResponseWriter, r *http.Request) {
		n := 0
		for _, key := range panels.Keys() {
			if panels.End(key, realtime.Errorf(realtime.CodeUnavailable, "%s", r.URL.Query().Get("message"))) {
				n++
			}
		}
		_, _ = fmt.Fprint(w, n)
	})
	control.HandleFunc("POST /stall", func(http.ResponseWriter, *http.Request) { p.each(func(c *pair) { c.stalled.Store(true) }) })
	control.HandleFunc("POST /drop", func(http.ResponseWriter, *http.Request) { p.each((*pair).close) })
	ctl := listen()
	go func() { _ = http.Serve(ctl, control) }()

	out, _ := json.Marshal(map[string]string{
		"url":     "http://" + front.Addr().String(),
		"control": "http://" + ctl.Addr().String(),
	})
	fmt.Println(string(out))
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// pushObject runs fn on every running Source whose key covers the object
// and answers how many there were, so a test can wait for a watch's Source.
func pushObject(w http.ResponseWriter, sources *realtimetest.Sources, gvr, ns, name string, fn func(realtime.Sink)) {
	pushStep(w, sources, realtimetest.DefaultStep, gvr, ns, name, fn)
}

// pushStep is pushObject for the Sources of one step of the Stores' plans.
func pushStep(w http.ResponseWriter, sources *realtimetest.Sources, step realtimetest.StepRef, gvr, ns, name string, fn func(realtime.Sink)) {
	matched := 0
	for _, k := range sources.Keys() {
		if k.GVR != gvr || (k.Namespace != "" && k.Namespace != ns) || (k.FieldSelector != "" && k.FieldSelector != "metadata.name="+name) {
			continue
		}
		if sources.StartedStep(k, step) == 0 {
			continue
		}
		if src, err := sources.LatestStep(k, step); err == nil && !src.Stopped() && src.Do(fn) == nil {
			matched++
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]int{"matched": matched})
}

type routedViews struct{ scripted, real realtime.Views }

func (v routedViews) Acquire(ctx context.Context, q realtime.Query) (realtime.View, func(), error) {
	if strings.Contains(q.GVR, ".") {
		return v.real.Acquire(ctx, q)
	}
	return v.scripted.Acquire(ctx, q)
}

// streams are the plugin object streams over the same Stores, capped at 5
// objects and without a permission check.
type streams struct{ stores realtime.Stores }

func (s streams) Open(ctx context.Context, _ string, key realtime.SourceKey, notify func()) (realtime.ObjectStream, error) {
	st, err := plugin.OpenObjectStream(ctx, s.stores, key, 5, notify)
	if err != nil {
		return nil, err
	}
	return stream{st}, nil
}

type stream struct{ *plugin.ObjectStream }

func (s stream) Next(max int) ([]realtime.ObjectEvent, bool, error) {
	events, end, err := s.ObjectStream.Next(max)
	out := make([]realtime.ObjectEvent, len(events))
	for i, ev := range events {
		out[i] = realtime.ObjectEvent{Type: ev.Type, UID: ev.UID, Namespace: ev.Namespace, Name: ev.Name, Object: ev.Object, Fidelity: ev.Fidelity}
	}
	return out, end, err
}

func listen() net.Listener {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	return ln
}

type proxy struct {
	target string
	mu     sync.Mutex
	conns  map[*pair]struct{}
}

type pair struct {
	a, b    net.Conn
	stalled atomic.Bool
	once    sync.Once
}

func (c *pair) close() {
	c.once.Do(func() {
		_ = c.a.Close()
		_ = c.b.Close()
	})
}

func (p *proxy) each(fn func(*pair)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		fn(c)
	}
}

func (p *proxy) serve(ln net.Listener) {
	for {
		a, err := ln.Accept()
		if err != nil {
			return
		}
		b, err := net.Dial("tcp", p.target)
		if err != nil {
			_ = a.Close()
			continue
		}
		c := &pair{a: a, b: b}
		p.mu.Lock()
		p.conns[c] = struct{}{}
		p.mu.Unlock()
		done := func() {
			c.close()
			p.mu.Lock()
			delete(p.conns, c)
			p.mu.Unlock()
		}
		go func() { c.pipe(a, b); done() }()
		go func() { c.pipe(b, a); done() }()
	}
}

// pipe copies src to dst until either closes. Once stalled it forwards
// nothing more, so both peers see a connection that is open but silent.
func (c *pair) pipe(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		for c.stalled.Load() {
			time.Sleep(10 * time.Millisecond)
			if _, err := dst.Write(nil); err != nil {
				return
			}
		}
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
