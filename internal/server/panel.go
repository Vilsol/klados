package server

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// panelLoop is the UI goroutine of something of internal/ui that a panel of the web
// app shows, as the native client does: the panel has it over a websocket, and draws.
//
// Every message with something new waits until the browser has taken the one before.
// So the slower it is, the more each brings.
type panelLoop struct {
	mu   sync.Mutex
	todo []func()
	wake chan struct{}
	// taken: the browser has taken the last message.
	taken chan struct{}
}

func newPanelLoop() *panelLoop {
	return &panelLoop{wake: make(chan struct{}, 1), taken: make(chan struct{}, 1)}
}

// panelMessage is what the browser says. Each type has fields of its own.
type panelMessage struct {
	Type string `json:"type"`
	panelLogsMessage
	panelDraftMessage
	panelEventsMessage
	panelTextMessage
}

// post has fn run in run, after what was posted before. It never waits.
func (l *panelLoop) post(fn func()) {
	l.mu.Lock()
	l.todo = append(l.todo, fn)
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// panelAsks is how long a connection may take to say what it is for. Tests shorten it.
var panelAsks atomic.Int64

func init() { panelAsks.Store(int64(30 * time.Second)) }

// asked reads that, the first message.
func asked(conn *websocket.Conn, req any) error {
	_ = conn.SetReadDeadline(time.Now().Add(time.Duration(panelAsks.Load())))
	if err := conn.ReadJSON(req); err != nil {
		return err
	}
	return conn.SetReadDeadline(time.Time{})
}

// hear has on run for each message of the browser, until the connection ends.
func (l *panelLoop) hear(conn *websocket.Conn, on func(panelMessage)) {
	defer caught.Panic(context.Background(), "reading what a panel says", nil)
	for {
		var msg panelMessage
		if conn.ReadJSON(&msg) != nil {
			return
		}
		if msg.Type != "taken" {
			l.post(func() { on(msg) })
			continue
		}
		select {
		case l.taken <- struct{}{}:
		default:
		}
	}
}

// run does what was posted, and sends what frame has then if that is news. While full
// says so, the rest waits for the browser.
func (l *panelLoop) run(ctx context.Context, send func(any) error, full func() bool, frame func() (f any, news bool)) {
	waits := false
	for {
		wake := l.wake
		if waits && full() {
			wake = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-l.taken:
			waits = false
		case <-wake:
			l.mu.Lock()
			todo := l.todo
			l.todo = nil
			l.mu.Unlock()
			for _, fn := range todo {
				if ctx.Err() != nil {
					return
				}
				func() {
					defer caught.Panic(ctx, "doing what a panel asks for", nil)
					fn()
				}()
			}
		}
		if waits {
			continue
		}
		var f any
		ok, err := caught.Do(ctx, "making what a panel shows", func() (ok bool, _ error) {
			f, ok = frame()
			return ok, nil
		})
		if err != nil {
			return // the browser connects again, and begins anew
		}
		if ok {
			if send(f) != nil {
				return
			}
			waits = true
		}
	}
}

// panelBackend is as much of a backend.Backend as the panels need, over this process'
// services.
type panelBackend struct {
	s         *Server
	post      func(fn func())
	contextID string
}

func (b panelBackend) deliver(ctx context.Context, fn func()) {
	b.post(func() {
		if ctx.Err() == nil {
			fn()
		}
	})
}

// follow runs fn now, and after each change that subscribe tells of, until ctx ends.
func (b panelBackend) follow(ctx context.Context, subscribe func(fn func()) (cancel func()), fn func()) {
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

// topics subscribes to some of the hub.
func (b panelBackend) topics(names ...string) func(fn func()) (cancel func()) {
	return func(tell func()) func() {
		var cancels []func()
		for _, topic := range names {
			cancels = append(cancels, b.s.hub.On(topic, func([]byte) { tell() }))
		}
		return func() {
			for _, cancel := range cancels {
				cancel()
			}
		}
	}
}

// panelList is as much of a backend.List as the panels need.
type panelList struct {
	backend.List
	b       panelBackend
	ctx     context.Context
	scope   realtime.Scope
	changed func()

	query  backend.Query
	view   realtime.View
	status realtime.Status // without a view
	// drop lets go of view, and next of the one that is to replace it.
	drop, next context.CancelFunc
}

func (b panelBackend) OpenList(ctx context.Context, id cluster.ContextID, gvr string, q backend.Query, changed func()) backend.List {
	l := &panelList{b: b, ctx: ctx, scope: realtime.Scope{Context: string(id), GVR: gvr}, changed: changed}
	l.ask(q)
	return l
}

func (l *panelList) SetQuery(q backend.Query) {
	if !reflect.DeepEqual(q, l.query) {
		l.ask(q)
	}
}

func (l *panelList) ask(q backend.Query) {
	if l.next != nil {
		l.next()
	}
	ctx, cancel := context.WithCancel(l.ctx)
	l.query, l.next = q, cancel
	scope := l.scope
	scope.Namespaces = q.Namespaces
	view, release, err := l.b.s.deps.Realtime.Views.Acquire(l.b.s.ctx, realtime.Query{Scope: scope, Filter: q.Filter, Sort: q.Sort})
	if err != nil {
		l.b.deliver(ctx, func() { l.take(nil, refused(err)) })
		return
	}
	context.AfterFunc(ctx, release)
	taken := false
	l.b.follow(ctx, view.Subscribe, func() {
		switch {
		case taken:
			l.changed()
		case l.view == nil || view.Version() != 0:
			taken = true
			l.take(view, realtime.Status{})
		}
	})
}

func (l *panelList) take(view realtime.View, status realtime.Status) {
	if l.drop != nil {
		l.drop()
	}
	l.view, l.status, l.drop, l.next = view, status, l.next, nil
	l.changed()
}

func (l *panelList) Pending() bool { return l.next != nil }

func (l *panelList) Descriptor() *resource.Descriptor { return nil }

func (l *panelList) Status() realtime.Status {
	if l.view == nil {
		return l.status
	}
	return l.view.Status()
}

func (l *panelList) Window(req realtime.WindowRequest) realtime.WindowResult {
	if l.view == nil {
		return realtime.WindowResult{}
	}
	return l.view.Window(req)
}

func refused(err error) realtime.Status {
	return realtime.Status{State: realtime.StateInvalidQuery, Message: err.Error()}
}

// askPanel reads from a cluster, and gives then the answer.
func askPanel[T any](ctx context.Context, b panelBackend, id string, read func(ctx context.Context, id string) (T, error), then func(T, error)) {
	go func() {
		v, err := services.Ask(cluster.ReadsOnly(ctx), b.s.deps.App, cluster.Request{Context: id}, read)
		b.deliver(ctx, func() { then(v, err) })
	}()
}
