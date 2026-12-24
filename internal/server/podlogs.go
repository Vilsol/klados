package server

import (
	"bytes"
	"cmp"
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/logview"
	"github.com/Vilsol/klados/internal/ui/podlogs"
)

const (
	// logsPending is how many bytes of lines wait for a browser that is slow, about.
	// Beyond that they wait in the containers' logs.
	logsPending = 1 << 20
	// logsPage bounds what is read of older lines at once.
	logsPage  = 16 << 20
	logsStamp = "2006-01-02T15:04:05.000000000Z"
	// logsRequestSize bounds a message of the browser: a few hundred bytes for each
	// container that it has lines of.
	logsRequestSize = 4 << 20
)

// logsPanel is a panel of the web app with the logs of a pod, or of the pods of a
// workload or a selector: the podlogs.View of the native client, over a websocket
// (/ws/podlogs). The lines are kept by the browser alone (packages/ui, LogLines),
// which says in its first message what it has already. So a new connection goes on
// where the last one broke.
//
// Every message with something new waits until the browser has taken the one before.
// So the slower it is, the more each brings, and what it cannot take stays in the
// cluster.
type logsPanel struct {
	view *podlogs.View
	log  *sentLog
	set  bool

	mu   sync.Mutex
	todo []func()
	wake chan struct{}
	// taken: the browser has taken the last message.
	taken chan struct{}

	sources map[int]podlogs.Held // as the browser knows them
	state   *logsState           // nil before the first message
	loads   int                  // how often it asked for older lines
}

// logsRequest is the first message.
type logsRequest struct {
	Context   string `json:"context"`
	Namespace string `json:"namespace"`
	// Of a pod or a workload; without a name Labels select the pods.
	GVR       string            `json:"gvr"`
	Name      string            `json:"name"`
	Labels    map[string]string `json:"labels"`
	Container string            `json:"container"` // "" for all
	Previous  bool              `json:"previous"`
	Lines     int               `json:"lines"`
	Once      bool              `json:"once"`
	// Keep is how many lines the browser keeps, Count how many those are now, First
	// the time of the first one, and Dropped whether there were others before.
	Keep    int            `json:"keep"`
	Count   int            `json:"count"`
	First   time.Time      `json:"first"`
	Dropped bool           `json:"dropped"`
	Held    []podlogs.Held `json:"held"`
}

type logsFrame struct {
	Puts    []logsPut        `json:"puts,omitempty"`
	Sources []podlogs.Source `json:"sources,omitempty"`
	State   *logsState       `json:"state,omitempty"`
}

// logsPut are lines and where they go: to the "end", to the "start", or by "time".
type logsPut struct {
	At    string     `json:"at"`
	Lines []logsLine `json:"lines"`
}

type logsLine struct {
	From int    `json:"f,omitempty"` // 0 for a note of klados
	Time string `json:"t,omitempty"`
	Text string `json:"x"`
}

type logsState struct {
	Tone  string `json:"tone,omitempty"` // of Text, "warn" or "bad" or none
	Text  string `json:"text,omitempty"`
	Retry bool   `json:"retry,omitempty"`
	// Ended: all that is read came to its end.
	Ended bool `json:"ended,omitempty"`
	// Older lines are there. Loads is how often what was asked for of them has come,
	// and OlderError why it could not the last time.
	Older      bool   `json:"older,omitempty"`
	Loads      int    `json:"loads,omitempty"`
	OlderError string `json:"olderError,omitempty"`
	// Pods is how many there are, in words.
	Pods string `json:"pods,omitempty"`
}

func (s *Server) servePodLogs(conn *websocket.Conn) {
	var req logsRequest
	conn.SetReadLimit(logsRequestSize)
	if s.deps.Realtime == nil || conn.ReadJSON(&req) != nil {
		return
	}
	ctx, end := context.WithCancel(s.closing)
	defer end()
	p := &logsPanel{
		log:  &sentLog{keep: min(cmp.Or(req.Keep, logview.DefaultLimits.Lines), logview.DefaultLimits.Lines), count: req.Count, first: req.First, dropped: req.Dropped},
		wake: make(chan struct{}, 1), taken: make(chan struct{}, 1), sources: map[int]podlogs.Held{},
	}
	p.open(ctx, logsBackend{s: s, post: p.post}, req)
	go func() {
		defer end()
		for {
			var msg struct {
				Type string `json:"type"`
				All  bool   `json:"all"`
			}
			if conn.ReadJSON(&msg) != nil {
				return
			}
			switch msg.Type {
			case "taken":
				select {
				case p.taken <- struct{}{}:
				default:
				}
			case "older":
				p.post(func() {
					p.loads++
					p.view.LoadOlder(msg.All)
				})
			case "retry":
				p.post(p.view.Retry)
			}
		}
	}()
	p.run(ctx, conn.WriteJSON)
}

func (p *logsPanel) open(ctx context.Context, b logsBackend, req logsRequest) {
	if id, ok := b.s.deps.App.ContextID(req.Context); ok {
		req.Context = id
	}
	b.contextID = req.Context
	opt := podlogs.Options{
		Container: req.Container, All: req.Container == "", Previous: req.Previous, Lines: req.Lines, Once: req.Once,
		Limits: logview.Limits{Lines: p.log.keep, Bytes: logsPage},
		Log:    p.log, Held: req.Held,
		Changed: func() {}, Post: p.post,
		After: func(d time.Duration, fn func()) { time.AfterFunc(d, func() { p.post(fn) }) },
	}
	ref := realtime.ObjectRef{Context: req.Context, GVR: req.GVR, Namespace: req.Namespace, Name: req.Name}
	switch {
	case req.Name == "":
		p.view = podlogs.OpenSelected(ctx, b, req.Context, req.Namespace, labels.SelectorFromSet(req.Labels), opt)
	case req.GVR == "core.v1.pods":
		p.view = podlogs.Open(ctx, b, ref, opt)
	default:
		kind := req.GVR[strings.LastIndexByte(req.GVR, '.')+1:]
		if d := b.s.deps.Realtime.Descriptor(req.GVR); d != nil && d.Kind != "" {
			kind = strings.ToLower(d.Kind)
		}
		p.view = podlogs.OpenWorkload(ctx, b, ref, kind+" "+req.Name, opt)
	}
	p.set = p.view.Set()
	p.post(func() {})
}

// post has fn run in run, after what was posted before. It never waits.
func (p *logsPanel) post(fn func()) {
	p.mu.Lock()
	p.todo = append(p.todo, fn)
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// run is the goroutine that the View belongs to.
func (p *logsPanel) run(ctx context.Context, send func(any) error) {
	waits := false
	for {
		wake := p.wake
		if waits && p.log.size > logsPending {
			wake = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-p.taken:
			waits = false
		case <-wake:
			p.mu.Lock()
			todo := p.todo
			p.todo = nil
			p.mu.Unlock()
			for _, fn := range todo {
				fn()
			}
		}
		if waits {
			continue
		}
		if f, ok := p.frame(); ok {
			if send(f) != nil {
				return
			}
			waits = true
		}
	}
}

// frame is what the browser does not know yet.
func (p *logsPanel) frame() (f logsFrame, news bool) {
	f.Puts, p.log.puts, p.log.size = p.log.puts, nil, 0
	for _, s := range p.view.Sources() {
		if was, ok := p.sources[s.From]; !ok || was != s.Held {
			p.sources[s.From] = s.Held
			f.Sources = append(f.Sources, s)
		}
	}
	n := p.view.Notice()
	now := logsState{Text: n.Text, Retry: n.Retry, Ended: p.view.Ended()}
	now.Tone = map[podlogs.Tone]string{podlogs.Warn: "warn", podlogs.Bad: "bad"}[n.Tone]
	older, reading := p.view.Older()
	if now.Older = older; !reading {
		now.Loads = p.loads
	} else if p.state != nil {
		now.Loads = p.state.Loads
	}
	if err := p.view.OlderErr(); err != nil {
		now.OlderError = cluster.Cause(err)
	}
	if p.set {
		now.Pods = p.view.Says()
	}
	if p.state == nil || now != *p.state {
		p.state, f.State = &now, &now
	}
	return f, len(f.Puts)+len(f.Sources) > 0 || f.State != nil
}

// sentLog is the podlogs.Log of a panel: it has only the lines that are not sent
// yet, and knows of the others how many there are.
type sentLog struct {
	keep, count int
	first       time.Time
	dropped     bool
	origins     int
	puts        []logsPut
	size        int
}

func (l *sentLog) put(at string, lines []logview.Line) {
	if len(lines) == 0 {
		return
	}
	if l.count == 0 {
		l.first = lines[0].Time
	}
	if l.count += len(lines); l.count > l.keep {
		l.count, l.dropped = l.keep, true
	}
	out := make([]logsLine, len(lines))
	for i, line := range lines {
		out[i] = logsLine{From: line.From, Text: string(bytes.TrimSuffix(line.Text, []byte("\r")))}
		if !line.Time.IsZero() {
			out[i].Time = line.Time.UTC().Format(logsStamp)
		}
		l.size += len(line.Text) + len(logsStamp)
	}
	if last := len(l.puts) - 1; last >= 0 && at == "end" && l.puts[last].At == at {
		l.puts[last].Lines = append(l.puts[last].Lines, out...)
		return
	}
	l.puts = append(l.puts, logsPut{at, out})
}

func (l *sentLog) Append(lines []logview.Line) { l.put("end", lines) }

func (l *sentLog) Prepend(lines []logview.Line) int {
	lines = lines[len(lines)-min(len(lines), l.room()):]
	if len(lines) > 0 {
		l.first = lines[0].Time
	}
	l.put("start", lines)
	return len(lines)
}

func (l *sentLog) Merge(lines []logview.Line) int {
	older := 0
	for l.count > 0 && older < len(lines) && lines[older].Time.Before(l.first) {
		older++
	}
	lines = lines[max(older-l.room(), 0):]
	if older > 0 && len(lines) > 0 && lines[0].Time.Before(l.first) {
		l.first = lines[0].Time
	}
	l.put("time", lines)
	return len(lines)
}

func (l *sentLog) room() int {
	if l.dropped {
		return 0
	}
	return l.keep - l.count
}

// Clear is for a View that shows something else, which a panel opens anew for.
func (l *sentLog) Clear() {}

func (l *sentLog) Hide(map[int]bool) {}

func (l *sentLog) AddOrigin(logview.Origin) int {
	l.origins++
	return l.origins
}

func (l *sentLog) SetOrigin(int, logview.Origin) {}

func (l *sentLog) Len() int         { return l.count }
func (l *sentLog) Bytes() int       { return 0 }
func (l *sentLog) Full() bool       { return l.room() == 0 }
func (l *sentLog) First() time.Time { return l.first }

// logsBackend is the podlogs.Backend of a panel, over this process' services.
type logsBackend struct {
	s         *Server
	post      func(fn func())
	contextID string
}

func (b logsBackend) deliver(ctx context.Context, fn func()) {
	b.post(func() {
		if ctx.Err() == nil {
			fn()
		}
	})
}

// follow runs fn now, and after each change that subscribe tells of, until ctx ends.
func (b logsBackend) follow(ctx context.Context, subscribe func(fn func()) (cancel func()), fn func()) {
	var posted atomic.Bool
	tell := func() {
		if !posted.Swap(true) {
			b.deliver(ctx, func() {
				posted.Store(false)
				fn()
			})
		}
	}
	context.AfterFunc(ctx, subscribe(tell))
	tell()
}

func (b logsBackend) WatchContexts(ctx context.Context, fn func([]cluster.KubeContext)) {
	b.follow(ctx, func(tell func()) func() {
		var cancels []func()
		for _, topic := range []string{"kubeconfigs:updated", "status:" + b.contextID + ":connection", "status:" + b.contextID + ":problem"} {
			cancels = append(cancels, b.s.hub.On(topic, func([]byte) { tell() }))
		}
		return func() {
			for _, cancel := range cancels {
				cancel()
			}
		}
	}, func() { fn(b.s.deps.Cluster.ListContexts()) })
}

func (b logsBackend) WatchObject(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Object)) {
	watch, release, err := b.s.deps.Realtime.Objects.Watch(b.s.ctx, ref, realtime.FidelityFull, nil)
	if err != nil {
		b.deliver(ctx, func() { fn(backend.Object{Status: refused(err)}) })
		return
	}
	context.AfterFunc(ctx, release)
	b.follow(ctx, watch.Subscribe, func() {
		rec, status := watch.Current()
		fn(backend.Object{Record: rec, Status: status})
	})
}

func refused(err error) realtime.Status {
	return realtime.Status{State: realtime.StateInvalidQuery, Message: err.Error()}
}

// logsList is as much of a backend.List as a podlogs.Backend has to give.
type logsList struct {
	backend.List
	view   realtime.View
	status realtime.Status
}

func (l *logsList) Status() realtime.Status {
	if l.view == nil {
		return l.status
	}
	return l.view.Status()
}

func (l *logsList) Window(req realtime.WindowRequest) realtime.WindowResult {
	if l.view == nil {
		return realtime.WindowResult{}
	}
	return l.view.Window(req)
}

func (b logsBackend) OpenList(ctx context.Context, id cluster.ContextID, gvr string, q backend.Query, changed func()) backend.List {
	view, release, err := b.s.deps.Realtime.Views.Acquire(b.s.ctx, realtime.Query{Scope: realtime.Scope{Context: string(id), GVR: gvr, Namespaces: q.Namespaces}, Filter: q.Filter})
	if err != nil {
		b.deliver(ctx, changed)
		return &logsList{status: refused(err)}
	}
	context.AfterFunc(ctx, release)
	b.follow(ctx, view.Subscribe, changed)
	return &logsList{view: view}
}

func (b logsBackend) ReadLog(ctx context.Context, pod logs.Pod, page logs.PageOptions, fn func(logs.Page, error)) {
	askLogs(ctx, b, pod, func(ctx context.Context, pod logs.Pod) (logs.Page, error) {
		return b.s.deps.App.LogStreamer().ReadPage(ctx, pod, page)
	}, fn)
}

func (b logsBackend) FollowLog(ctx context.Context, pod logs.Pod, opts logs.LogOptions, fn func(logs.Batch), ended func(error)) {
	askLogs(ctx, b, pod, func(ctx context.Context, pod logs.Pod) (struct{}, error) {
		return struct{}{}, b.s.deps.App.LogStreamer().Follow(ctx, pod, opts, func(fn func()) { b.deliver(ctx, fn) }, fn)
	}, func(_ struct{}, err error) { ended(err) })
}

func askLogs[T any](ctx context.Context, b logsBackend, pod logs.Pod, read func(context.Context, logs.Pod) (T, error), then func(T, error)) {
	go func() {
		v, err := services.Ask(cluster.ReadsOnly(ctx), b.s.deps.App, cluster.Request{Context: pod.Context}, func(ctx context.Context, id string) (T, error) {
			pod.Context = id
			return read(ctx, pod)
		})
		b.deliver(ctx, func() { then(v, err) })
	}()
}
