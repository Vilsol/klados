package cluster

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Vilsol/slox"
	"k8s.io/client-go/rest"
)

// What a call does at the gate while the cluster is down depends on whom it
// serves. By default it waits for the cluster to be back, at most
// monitorTiming.outage: it may be a step of something longer, made by a
// library that knows nothing of the gate, and refusing it would leave that
// half done. Two marks on its context change this:
//
//   - FailFast: someone waits for the answer and can ask again. Refused at
//     once, always.
//   - ThroughOutages: a call of an operation. Refused at once until one of
//     the operation's calls was answered or sent a write; then it waits.
//
// Whatever its mark, no write is ever sent twice, and none is sent that was
// not named as one: by Request.Write, or by Writing. What only tries a write out
// (DryRuns) is none, and neither is what asks for the user's rights (isReview).
type manner struct {
	failFast bool
	op       *operation
	// reads: see ReadsOnly.
	reads bool
	// dryRuns: see DryRuns.
	dryRuns bool
	// writes and allowed: see Writing.
	writes  bool
	allowed func() error
	// streams: see asItComes.
	streams bool
}

type mannerKey struct{}

func mannerOf(ctx context.Context) manner {
	m, _ := ctx.Value(mannerKey{}).(manner)
	return m
}

func (m manner) mark(ctx context.Context) context.Context {
	return context.WithValue(ctx, mannerKey{}, m)
}

// FailFast returns the context of calls whose answer someone waits for and
// can ask for again, a poll or a page: they are refused at once while the
// cluster is down. Work that spans several calls must not use it, unless
// each of them stands on its own.
func FailFast(ctx context.Context) context.Context {
	m := mannerOf(ctx)
	m.failFast = true
	return m.mark(ctx)
}

// Writing returns the context of calls that change the cluster. The gate
// refuses the write of any other (WriteRefusedError), on every cluster, so
// that one that forgot to say so fails where it is tried first instead of
// slipping past the read-only check. allowed, if any, is asked again right
// before each write goes out, and its error is the answer.
//
// The gate knows nothing of read-only clusters: who calls this has asked, or
// is on the list of what is exempt (services/readonly.go). Most writes come
// through services.AppService.Serve instead, which does it for them.
func Writing(ctx context.Context, allowed func() error) context.Context {
	m := mannerOf(ctx)
	m.writes, m.allowed = true, allowed
	return m.mark(ctx)
}

// ReadsOnly returns the context of calls that must not change the cluster,
// not even with a write that is named inside them (Writing, Request.Write):
// what a frontend in process asks for as a read.
func ReadsOnly(ctx context.Context) context.Context {
	m := mannerOf(ctx)
	m.reads = true
	return m.mark(ctx)
}

// DryRuns returns the context of calls that ask the API server what a write would
// do (dryRun=All), which changes nothing: the gate lets those pass as reads,
// also after Manager.RefuseWrites and under ReadsOnly. One that lacks dryRun=All
// is a write as any other.
func DryRuns(ctx context.Context) context.Context {
	m := mannerOf(ctx)
	m.dryRuns = true
	return m.mark(ctx)
}

// asItComes is FailFast for reads whose caller goes on with an answer while it
// arrives, and by itself after one that breaks off: the realtime lists, which
// show their first rows early.
func asItComes(ctx context.Context) context.Context {
	m := mannerOf(ctx)
	m.failFast, m.streams = true, true
	return m.mark(ctx)
}

// ThroughOutages returns the context of an operation of several calls on one
// cluster: the first is refused while the cluster is down, and once the
// operation has begun, later ones wait for the cluster. Cancelling ctx or
// disconnecting ends a wait at once; monitorTiming.outage ends it with the
// cause. Give each operation its own.
func ThroughOutages(ctx context.Context) context.Context {
	m := mannerOf(ctx)
	m.failFast, m.op = false, &operation{}
	return m.mark(ctx)
}

// operation is what is known of the calls made with one ThroughOutages
// context.
type operation struct {
	// link is the one of a Request that writes.
	link *link

	mu sync.Mutex
	// answered: a call was.
	answered bool
	// writes counts those handed to the network, without the ones that are
	// known not to have got there.
	writes int
	// onWire: a write got to the network. lost: one got there, and its
	// connection broke before the answer.
	onWire, lost bool
	// abandoned is the refusal of every later call.
	abandoned error
}

func (o *operation) read(fn func()) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	fn()
}

func (o *operation) hasBegun() (begun bool) {
	o.read(func() { begun = o.answered || o.writes > 0 })
	return begun
}

// write lets a write out to l unless the operation was abandoned, or l is of another
// server than the operation began with: the kubeconfig changed since.
func (o *operation) write(l *link) (err error) {
	o.read(func() {
		if err = o.abandoned; err == nil && o.link != nil && o.link.server != l.server {
			err = fmt.Errorf("the kubeconfig has another address for %q since this began, so nothing more was sent", l.name())
		}
		if err == nil {
			o.writes++
		}
	})
	return err
}

// abandon ends an operation that has not written: no write of it goes out
// after this returned true.
func (o *operation) abandon(refusal error) (unwritten bool) {
	o.read(func() {
		if o.writes == 0 {
			o.abandoned, unwritten = refusal, true
		}
	})
	return unwritten
}

func isWrite(req *http.Request, base string) bool {
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, "":
		return false
	}
	return !isReview(req, base)
}

// isDryRun: the API server is told to store nothing. What only passes through it
// may not know of that: a request for a pod, a service or a node (proxy). For a
// DELETE with a body the server goes by that and not by the query.
func isDryRun(req *http.Request) bool {
	return req.Method != http.MethodDelete && slices.Equal(req.URL.Query()["dryRun"], []string{"All"}) &&
		!opensTunnel(req) && !slices.Contains(strings.Split(req.URL.Path, "/"), "proxy")
}

// opensTunnel: a shell, an attach or a port-forward, which is a GET when it
// goes over a WebSocket.
func opensTunnel(req *http.Request) bool {
	// .../namespaces/{namespace}/pods/{name}/{subresource}
	s := strings.Split(req.URL.Path, "/")
	n := len(s)
	if n < 5 || s[n-5] != "namespaces" || s[n-3] != "pods" {
		return false
	}
	return s[n-1] == "exec" || s[n-1] == "attach" || s[n-1] == "portforward"
}

// WriteRefusedError is the gate's refusal of a write that nobody named, or
// that came after Manager.RefuseWrites or under ReadsOnly. A user sees
// services.ReadOnlyError, which comes earlier; this one means that something
// went past AppService.Serve, or did not tell it that it writes.
type WriteRefusedError struct{ Method, Path string }

func (e *WriteRefusedError) Error() string {
	return fmt.Sprintf("%s %s refused: only reads are allowed here", e.Method, e.Path)
}

// wireTrace is how far one attempt of a write got. net/http reports the
// connection it is about to use before it writes to it, for HTTP/1 and
// HTTP/2 and for each of its own retries. So a write that failed without a
// connection (the dial, the proxy or the TLS handshake failed) was not sent,
// not a byte of it; that is the only proof. Once there was a connection it
// counts as sent, whatever the error says.
type wireTrace struct {
	conn, headers atomic.Bool
}

// on has the trace also note on op when the write reaches the network.
func (w *wireTrace) on(ctx context.Context, op *operation) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { w.conn.Store(true) },
		WroteHeaders: func() {
			w.headers.Store(true)
			op.read(func() { op.onWire = true })
		},
	})
}

// markedConfig is conn's configuration for a client that cannot pass a
// context: a call that brings no mark gets the one mark puts on.
func (c *Connection) markedConfig(mark func(context.Context) context.Context) *rest.Config {
	cfg := rest.CopyConfig(c.Config)
	if l, ok := cfg.RateLimiter.(*linkLimiter); ok {
		marked := *l
		marked.mark = mark
		cfg.RateLimiter = &marked
	}
	cfg.Wrap(func(rt http.RoundTripper) http.RoundTripper { return markTransport{rt, mark} })
	return cfg
}

type markTransport struct {
	rt   http.RoundTripper
	mark func(context.Context) context.Context
}

func (t markTransport) WrappedRoundTripper() http.RoundTripper { return t.rt }

func (t markTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.rt.RoundTrip(req.WithContext(marked(req.Context(), t.mark)))
}

func marked(ctx context.Context, mark func(context.Context) context.Context) context.Context {
	if mark == nil || ctx.Value(mannerKey{}) != nil {
		return ctx
	}
	return mark(ctx)
}

// UncertainWriteError is the failure of a write that may have taken effect
// all the same.
type UncertainWriteError struct {
	// Action is what the write does, "deleting a resource".
	Action string
	// Sent: it reached the network, for certain.
	Sent bool
	Err  error
}

// Note is what the user must know besides the failure.
func (e *UncertainWriteError) Note() string {
	if e.Sent {
		return e.Action + " was already sent and may still take effect"
	}
	return e.Action + " may still take effect"
}

func (e *UncertainWriteError) Error() string { return e.Err.Error() + "; " + e.Note() }
func (e *UncertainWriteError) Unwrap() error { return e.Err }

// Request is something a user asked for and waits to be answered.
type Request struct {
	// Context is the id of the context it is for.
	Context string
	// Write is what it changes on the cluster, for its messages ("deleting a
	// resource"); empty for a read, whose writes the gate refuses.
	Write string
	// Local: klados answers it by itself, with the cluster's help at most, so
	// it is not refused beforehand.
	Local bool
	// NoWait: it does not wait for the first verdict on the cluster either.
	NoWait bool
	// Detach, when set, is asked before an early answer, and must cut fn off
	// from the caller; false if fn has begun to answer.
	Detach func() bool
}

// Serve runs fn for a request, so that a cluster that is down never holds up
// the user: the request is refused before it starts, and answered as soon as
// its cluster turns unavailable while it runs. Frontends come through
// services.AppService.Serve.
//
// fn must use the context it is given for its calls. It decides what happens
// to them (see manner), and an early answer cancels it for a read. A write
// that has not sent anything yet is abandoned instead; one that has goes on
// to its end, even when ctx ends with the answer, and its answer says that
// it may take effect. So fn may still run when Serve returns. A write inside
// another one on the same cluster is part of it.
func (m *Manager) Serve(ctx context.Context, r Request, fn func(context.Context) error) error {
	conn, err := m.GetConnection(r.Context)
	if err != nil || conn.link == nil {
		return fn(ctx)
	}
	l := conn.link
	if op := mannerOf(ctx).op; r.Write != "" && op != nil && op.link == l {
		return fn(ctx) // a step of a write that is being served
	}
	watching := true
	switch {
	case r.Local:
		watching = l.refusing() == nil
	case r.NoWait:
		err = conn.Usable()
	default:
		err = l.admit(FailFast(ctx))
	}
	if err == nil && r.Write != "" {
		err = ctx.Err() // fn's own context outlives ctx
	}
	if err != nil {
		return err
	}

	var op *operation
	var callCtx context.Context
	var cancel context.CancelFunc
	if r.Write == "" {
		callCtx, cancel = context.WithCancel(FailFast(ctx))
	} else {
		op = &operation{link: l}
		how := manner{op: op, reads: mannerOf(ctx).reads, writes: true}
		callCtx, cancel = context.WithCancel(how.mark(context.WithoutCancel(ctx)))
		// The caller leaving ends a write; an early answer does not.
		defer context.AfterFunc(ctx, cancel)()
	}

	type outcome struct {
		err      error
		panicked any
	}
	result := make(chan outcome, 1)
	go func() {
		defer cancel()
		var o outcome
		defer func() {
			if o.panicked = recover(); o.panicked != nil {
				slox.Error(ctx, "request panicked", "context", r.Context, "write", r.Write, "panic", o.panicked, "stack", string(debug.Stack()))
			}
			result <- o
		}()
		o.err = fn(callCtx)
	}()

	var refused chan error
	if watching {
		watch, stop := context.WithCancel(ctx)
		defer stop()
		refused = make(chan error, 1)
		go func() { refused <- l.awaitRefusal(watch) }()
	}
	for {
		select {
		case o := <-result:
			if o.panicked != nil {
				panic(o.panicked)
			}
			return r.failed(op, o.err)
		case err := <-refused:
			if err == nil || r.Detach != nil && !r.Detach() {
				// The caller left, the connection closed, or the answer is on
				// its way: fn ends by itself.
				refused = nil
				continue
			}
			answer := r.interrupted(op, err)
			if answer == err {
				// A read, or nothing was written and nothing will be.
				cancel()
			}
			return answer
		}
	}
}

// interrupted is the answer to a request whose cluster turned unavailable:
// the refusal itself when nothing can come of the request any more.
func (r Request) interrupted(op *operation, refusal error) error {
	if op == nil {
		return refusal
	}
	if op.abandon(refusal) {
		return refusal
	}
	var onWire bool
	op.read(func() { onWire = op.onWire })
	return &UncertainWriteError{Action: r.Write, Sent: onWire, Err: refusal}
}

// failed adds to a write's error that the answer to one of its calls was
// lost.
func (r Request) failed(op *operation, err error) error {
	var lost bool
	op.read(func() { lost = op.lost })
	if err == nil || !lost {
		return err
	}
	return &UncertainWriteError{Action: r.Write, Sent: true, Err: err}
}

// Ask is Serve for a request with a result, for callers in process: the
// result of fn, or the zero value when the answer came early.
func Ask[T any](ctx context.Context, m *Manager, r Request, fn func(context.Context) (T, error)) (T, error) {
	var mu sync.Mutex
	var out T
	done, detached, detach := false, false, r.Detach
	r.Detach = func() bool {
		if detach != nil && !detach() {
			return false
		}
		mu.Lock()
		defer mu.Unlock()
		detached = !done
		return detached
	}
	err := m.Serve(ctx, r, func(ctx context.Context) error {
		v, err := fn(ctx)
		mu.Lock()
		defer mu.Unlock()
		if !detached {
			out, done = v, true
		}
		return err
	})
	mu.Lock()
	defer mu.Unlock()
	return out, err
}
