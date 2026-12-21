package cluster

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/client-go/util/flowcontrol"
)

// ProblemKind says what is wrong with a connection.
type ProblemKind string

const (
	// ProblemUnreachable: nothing answers at the API server's address.
	ProblemUnreachable ProblemKind = "unreachable"
	// ProblemCredentials: the credentials could not be obtained (yet), so no
	// call can be sent: a credential plugin runs or failed.
	ProblemCredentials ProblemKind = "credentials"
	// ProblemUnauthorized: the cluster answers, and rejects the credentials.
	ProblemUnauthorized ProblemKind = "unauthorized"
	// ProblemForbidden: the cluster answers, and the user lacks permission.
	ProblemForbidden ProblemKind = "forbidden"
	// ProblemServer: something answers with a server error.
	ProblemServer ProblemKind = "server"
)

// Problem is what is wrong with a connection, for the user. Message never
// holds credentials.
type Problem struct {
	Kind    ProblemKind `json:"kind"`
	Message string      `json:"message"`
}

func (p *Problem) equal(q *Problem) bool {
	return p == q || p != nil && q != nil && *p == *q
}

// UnavailableError is the answer to every call to a cluster that is known to
// be unreachable, or whose credentials are missing: the call was not sent.
type UnavailableError struct {
	Context ContextID
	// Cluster is the context's display name.
	Cluster string
	Problem Problem
}

func (e *UnavailableError) Error() string {
	if e.Problem.Kind == ProblemCredentials {
		return fmt.Sprintf("cluster %q has no credentials: %s", e.Cluster, e.Problem.Message)
	}
	return fmt.Sprintf("cluster %q is unreachable: %s", e.Cluster, e.Problem.Message)
}

// UserMessage is the message without what client-go wrapped around it
// (source.UserMessager).
func (e *UnavailableError) UserMessage() string { return e.Error() }

// phase is what a connection's link does with calls.
type phase int

const (
	// phaseChecking: no verdict on the cluster yet; calls wait for it.
	phaseChecking phase = iota
	// phaseReady: calls pass.
	phaseReady
	// phaseRefusing: calls fail at once with an UnavailableError.
	phaseRefusing
	// phaseClosed: disconnected; calls fail at once.
	phaseClosed
)

// linkState is one connection state: what calls do, and what the user sees.
type linkState struct {
	phase   phase
	status  ConnectionStatus
	problem *Problem
}

// link is the gate every call of a connection passes, and what the monitor
// (monitor.go) knows the cluster by. It sits in the connection's rest.Config
// twice, so that no service needs a check of its own: as the rate limiter,
// which every client-go request asks before anything else (before a
// credential plugin would start), and as the innermost transport wrapper,
// which also sees requests that skip the limiter (exec, port-forward).
//
// Invariants:
//   - The gate stops calls only before they are sent. A call that was sent
//     runs until it ends by itself or the connection closes: a failed probe
//     never cuts it.
//   - Only the monitor changes the phase, except that close ends it for good.
//   - A call waits at the gate only while there is no verdict
//     (phaseChecking), which the monitor bounds, or because its operation
//     asked for it (ThroughOutages).
//
// A nil link lets everything pass (connections built by tests).
type link struct {
	id   ContextID
	name func() string
	// conn is the connection's context, which ends every call with it.
	conn context.Context
	// quiet and outage are monitorTiming's.
	quiet, outage time.Duration

	mu    sync.Mutex
	state linkState
	// moved is closed and replaced at every phase change.
	moved chan struct{}
	// calls in flight, and the transports to drop connections of once a
	// closed link has none left.
	calls      int
	transports map[http.RoundTripper]struct{}

	epoch time.Time
	// When a call last heard from the cluster and last reached the wire:
	// nanoseconds since epoch, 0 for never.
	heardAt, sentAt atomic.Int64
	// accepted: a call succeeded since the last 401, so the credentials work
	// whatever the probe's own request says.
	accepted atomic.Bool

	// wake asks the monitor for a probe now; the flags say why.
	wake         chan struct{}
	recheckCreds atomic.Bool
	byUser       atomic.Bool
}

func newLink(id ContextID, name func() string, conn context.Context, t monitorTiming) *link {
	return &link{
		id: id, name: name, conn: conn, quiet: t.quiet, outage: t.outage,
		state:      linkState{phase: phaseChecking, status: StatusConnecting},
		moved:      make(chan struct{}),
		transports: map[http.RoundTripper]struct{}{},
		epoch:      time.Now().Add(-time.Nanosecond),
		wake:       make(chan struct{}, 1),
	}
}

func (l *link) now() int64 { return int64(time.Since(l.epoch)) }

func (l *link) snapshot() (linkState, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state, l.moved
}

// set applies a new state; false when nothing changed or the link is closed.
func (l *link) set(st linkState) (prev linkState, changed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	prev = l.state
	if prev.phase == phaseClosed || prev.phase == st.phase && prev.status == st.status && prev.problem.equal(st.problem) {
		return prev, false
	}
	l.state = st
	if prev.phase != st.phase {
		close(l.moved)
		l.moved = make(chan struct{})
	}
	return prev, true
}

// close refuses every later call. The calls in flight end with the
// connection's context, and then the idle connections go.
func (l *link) close() {
	if l == nil {
		return
	}
	l.set(linkState{phase: phaseClosed, status: StatusDisconnected})
	l.dropIdle(50 * time.Millisecond)
}

// dropIdle closes the idle connections of a closed link without calls. An
// HTTP/2 connection counts as idle only a moment after its last call
// returned, and nothing says when, so it tries again for a few seconds.
func (l *link) dropIdle(again time.Duration) {
	l.mu.Lock()
	var drop []http.RoundTripper
	if l.state.phase == phaseClosed && l.calls == 0 {
		for rt := range l.transports {
			drop = append(drop, rt)
		}
	}
	l.mu.Unlock()
	for _, rt := range drop {
		utilnet.CloseIdleConnectionsFor(rt)
	}
	if len(drop) > 0 && again < 10*time.Second {
		time.AfterFunc(again, func() { l.dropIdle(2 * again) })
	}
}

func (l *link) begin() {
	l.mu.Lock()
	l.calls++
	l.mu.Unlock()
}

func (l *link) end() {
	l.mu.Lock()
	l.calls--
	last := l.calls == 0 && l.state.phase == phaseClosed
	l.mu.Unlock()
	if last {
		l.dropIdle(50 * time.Millisecond)
	}
}

func (l *link) refusal(st linkState) error {
	switch {
	case st.phase == phaseClosed:
		return fmt.Errorf("not connected to %q", l.name())
	case st.problem == nil:
		return &UnavailableError{Context: l.id, Cluster: l.name(), Problem: Problem{Kind: ProblemUnreachable}}
	}
	return &UnavailableError{Context: l.id, Cluster: l.name(), Problem: *st.problem}
}

// admit lets a call pass, waits for the first verdict, or refuses. The
// monitor's own requests always pass.
func (l *link) admit(ctx context.Context) error {
	if l == nil || probeOf(ctx) != nil {
		return nil
	}
	op, _ := ctx.Value(operationKey{}).(*atomic.Bool)
	var over <-chan time.Time
	gaveUp := false
	for {
		st, moved := l.snapshot()
		switch st.phase {
		case phaseReady:
			if op != nil {
				op.Store(true)
			}
			return nil
		case phaseRefusing:
			if op == nil || !op.Load() || gaveUp {
				return l.refusal(st)
			}
			if over == nil {
				t := time.NewTimer(l.outage)
				defer t.Stop()
				over = t.C
			}
		case phaseClosed:
			return l.refusal(st)
		}
		select {
		case <-moved:
		case <-over:
			gaveUp = true
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type operationKey struct{}

// ThroughOutages returns the context of a long operation of many calls (a
// drain) on one cluster, which an outage must not end: once a call made with
// it, or with a context derived from it, went through, later ones wait for
// the cluster to be back instead of being refused. The first is refused like
// any other. Cancelling ctx or disconnecting ends a wait at once; otherwise
// a call waits for monitorTiming.outage and is then refused with the cause,
// so that an operation without a timeout ends too. Give each operation its
// own, and never use it for an RPC the user waits for.
func ThroughOutages(ctx context.Context) context.Context {
	return context.WithValue(ctx, operationKey{}, new(atomic.Bool))
}

// refused is what a call gets now, nil while calls pass or wait.
func (l *link) refused() error {
	if l == nil {
		return nil
	}
	if st, _ := l.snapshot(); st.phase == phaseRefusing || st.phase == phaseClosed {
		return l.refusal(st)
	}
	return nil
}

func (l *link) ready() bool {
	if l == nil {
		return true
	}
	st, _ := l.snapshot()
	return st.phase == phaseReady
}

// awaitReady waits until calls pass; it fails only when ctx ends or the
// connection closes.
func (l *link) awaitReady(ctx context.Context) error {
	if l == nil {
		return ctx.Err()
	}
	for {
		st, moved := l.snapshot()
		switch st.phase {
		case phaseReady:
			return ctx.Err()
		case phaseClosed:
			return l.refusal(st)
		}
		select {
		case <-moved:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// awaitRefusal waits for calls to be refused from now on, and returns the
// refusal; nil when ctx ends first or the connection closes. A link that
// refuses already is no change: the caller's own calls are refused.
func (l *link) awaitRefusal(ctx context.Context) error {
	if l == nil {
		<-ctx.Done()
		return nil
	}
	first, moved := l.snapshot()
	for prev := first.phase; ; {
		select {
		case <-ctx.Done():
			return nil
		case <-moved:
		}
		var st linkState
		st, moved = l.snapshot()
		switch {
		case st.phase == phaseClosed:
			return nil
		case st.phase == phaseRefusing && prev != phaseRefusing:
			return l.refusal(st)
		}
		prev = st.phase
	}
}

// poke asks the monitor for a probe now.
func (l *link) poke() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// retry is the user asking to try again now.
func (l *link) retry() {
	if l == nil {
		return
	}
	l.byUser.Store(true)
	l.recheckCreds.Store(true)
	l.poke()
}

// doubt has the monitor check a cluster whose calls fail or stay unanswered.
func (l *link) doubt() {
	if st, _ := l.snapshot(); st.phase == phaseReady {
		l.recheckCreds.Store(true)
		l.poke()
	}
}

func (l *link) doubtCredentials() {
	l.recheckCreds.Store(true)
	l.poke()
}

func (l *link) heard() { l.heardAt.Store(l.now()) }

// transportWrapper is the rest.Config wrapper of the link.
func (l *link) transportWrapper(rt http.RoundTripper) http.RoundTripper {
	if closesIdle(rt) {
		l.mu.Lock()
		l.transports[rt] = struct{}{}
		l.mu.Unlock()
	}
	return &linkTransport{link: l, rt: rt}
}

// closesIdle reports whether rt pools connections (an upgrade round tripper,
// made anew for every shell, does not).
func closesIdle(rt http.RoundTripper) bool {
	for {
		if _, ok := rt.(interface{ CloseIdleConnections() }); ok {
			return true
		}
		w, ok := rt.(utilnet.RoundTripperWrapper)
		if !ok {
			return false
		}
		rt = w.WrappedRoundTripper()
	}
}

type linkTransport struct {
	link *link
	rt   http.RoundTripper
}

var _ utilnet.RoundTripperWrapper = (*linkTransport)(nil)

func (t *linkTransport) WrappedRoundTripper() http.RoundTripper { return t.rt }

func (t *linkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	l := t.link
	if err := l.admit(req.Context()); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	probe := probeOf(req.Context())
	if probe != nil {
		probe.reached()
	} else {
		l.sentAt.Store(l.now())
	}

	l.begin()
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(l.conn, cancel)
	release := sync.OnceFunc(func() {
		stop()
		l.end()
	})

	if probe == nil {
		start := l.now()
		quiet := time.AfterFunc(l.quiet, func() {
			if l.heardAt.Load() < start {
				l.doubt()
			}
		})
		defer quiet.Stop()
	}
	resp, err := t.rt.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		release()
		if probe == nil && req.Context().Err() == nil {
			l.doubt()
		}
		return nil, err
	}
	l.heard()
	if probe == nil {
		l.judge(resp.StatusCode)
	}
	// An upgraded connection (a shell, a port-forward) belongs to its owner
	// from here on, who closes it.
	if resp.StatusCode == http.StatusSwitchingProtocols || resp.Body == nil {
		release()
		return resp, nil
	}
	resp.Body = &linkBody{ReadCloser: resp.Body, link: l, done: func() {
		cancel()
		release()
	}}
	return resp, nil
}

// judge takes a real call's status as evidence on the credentials.
func (l *link) judge(status int) {
	switch {
	case status == http.StatusUnauthorized:
		l.accepted.Store(false)
		l.doubtCredentials()
	case status < 300:
		l.accepted.Store(true)
		if st, _ := l.snapshot(); st.problem != nil && (st.problem.Kind == ProblemUnauthorized || st.problem.Kind == ProblemForbidden) {
			l.doubtCredentials()
		}
	}
}

// linkBody counts what a response streams (a watch, a log, a big list) as
// hearing from the cluster.
type linkBody struct {
	io.ReadCloser
	link *link
	done func()
}

func (b *linkBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.link.heard()
	}
	return n, err
}

func (b *linkBody) Close() error {
	err := b.ReadCloser.Close()
	b.done()
	return err
}

// linkLimiter puts the gate in front of the connection's rate limiter.
type linkLimiter struct {
	flowcontrol.RateLimiter
	link *link
	// plugin: the connection's credentials come from a plugin, which a call
	// that passed the limiter may be waiting for.
	plugin bool
}

func (r *linkLimiter) Wait(ctx context.Context) error {
	if err := r.link.admit(ctx); err != nil {
		return err
	}
	if err := r.RateLimiter.Wait(ctx); err != nil {
		return err
	}
	if l := r.link; r.plugin {
		at := l.now()
		time.AfterFunc(l.quiet, func() {
			if l.sentAt.Load() < at {
				l.doubtCredentials()
			}
		})
	}
	return nil
}

type probeKey struct{}

// probeMark is carried by the monitor's own requests: they pass the gate,
// and sent tells a failure to get credentials (the request never reached
// the wire) from a failure of the network.
type probeMark struct {
	sent   atomic.Bool
	onSent func()
}

func (p *probeMark) reached() {
	if !p.sent.Swap(true) && p.onSent != nil {
		p.onSent()
	}
}

func probeOf(ctx context.Context) *probeMark {
	mark, _ := ctx.Value(probeKey{}).(*probeMark)
	return mark
}

// Unavailable is the UnavailableError in err's chain, if any.
func Unavailable(err error) (*UnavailableError, bool) {
	return errors.AsType[*UnavailableError](err)
}

// Usable returns nil when calls on the connection pass now, and otherwise why
// they do not; it never waits.
func (c *Connection) Usable() error {
	if c.link.ready() {
		return nil
	}
	if err := c.link.refused(); err != nil {
		return err
	}
	return fmt.Errorf("still connecting to %q", c.link.name())
}
