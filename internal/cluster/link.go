package cluster

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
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
	// ProblemCertificate: something answers there, and its certificate does not
	// show that it is the API server. Nothing was sent to it.
	ProblemCertificate ProblemKind = "certificate"
	// ProblemCredentials: the credentials could not be obtained (yet), so no
	// call can be sent: a credential plugin runs or failed.
	ProblemCredentials ProblemKind = "credentials"
	// ProblemUnauthorized: the cluster answers, and rejects the credentials.
	ProblemUnauthorized ProblemKind = "unauthorized"
	// ProblemForbidden: the cluster answers, and the user lacks permission.
	ProblemForbidden ProblemKind = "forbidden"
	// ProblemServer: something answers with a server error.
	ProblemServer ProblemKind = "server"
	// ProblemKubeconfig: the kubeconfig entry cannot be used, so there is no
	// connection. Set by services.ClusterService.
	ProblemKubeconfig ProblemKind = "kubeconfig"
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
	if e.Problem.Kind == ProblemCertificate {
		return fmt.Sprintf("klados does not trust cluster %q: %s", e.Cluster, e.Problem.Message)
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
	// heard: only traffic says so, on connections that may be older than the
	// outage. Calls pass, and a recovery waits for an answered question.
	heard bool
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
//     runs until it ends by itself, its TCP connection proves dead, or the
//     connection closes: a failed probe never cuts it.
//   - Only the monitor changes the phase, except that close ends it for good.
//   - A call waits at the gate while there is no verdict (phaseChecking),
//     which the monitor bounds. While the cluster is down it waits or is
//     refused by its manner (serve.go).
//   - A read whose connection broke is sent again after a new verdict, and
//     so is a write that never got a connection to go out on. A write is
//     never sent twice.
//
// A nil link lets everything pass (connections built by tests).
type link struct {
	id   ContextID
	name func() string
	// conn is the connection's context, which ends every call with it.
	conn context.Context
	// quiet and outage are monitorTiming's.
	quiet, outage time.Duration
	// readsOnly is Manager.RefuseWrites; set before the connection is used.
	readsOnly bool
	// server is the API server's address, and base its path, without a "/" at its end.
	server, base string
	// forbidden runs after the API server refused what a user did (403).
	forbidden func()

	mu    sync.Mutex
	state linkState
	// moved is closed and replaced at every phase change.
	moved chan struct{}
	// refused: calls were refused since a question was last answered, so that
	// a recovery is one whatever came between.
	refused bool
	// waiting are the calls that want a verdict asked for after they failed.
	waiting []chan struct{}
	// pool is what calls are sent on. pools also holds the older ones that
	// still carry some, and those the monitor tries.
	pool  *pool
	pools map[*pool]struct{}
	build func() (*pool, error)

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
	insist       atomic.Bool
}

func newLink(id ContextID, name func() string, conn context.Context, t monitorTiming) *link {
	return &link{
		id: id, name: name, conn: conn, quiet: t.quiet, outage: t.outage,
		state: linkState{phase: phaseChecking, status: StatusConnecting},
		moved: make(chan struct{}),
		pools: map[*pool]struct{}{},
		epoch: time.Now().Add(-time.Nanosecond),
		wake:  make(chan struct{}, 1),
	}
}

func (l *link) now() int64 { return int64(time.Since(l.epoch)) }

// at is t as now would have told it.
func (l *link) at(t time.Time) int64 { return int64(t.Sub(l.epoch)) }

func (l *link) snapshot() (linkState, <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state, l.moved
}

// set applies a new state; changed is false when nothing changed for calls or
// the user or the link is closed, recovered true when calls were refused and
// the cluster answers again.
func (l *link) set(st linkState) (prev linkState, changed, recovered bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	prev = l.state
	if prev.phase == phaseClosed {
		return prev, false, false
	}
	l.state = st
	if st.phase == phaseReady && !st.heard {
		// While the login was refused every call was answered, so what asks again
		// waits long by now.
		login := prev.problem != nil && prev.problem.Kind == ProblemUnauthorized && st.problem == nil
		recovered, l.refused = l.refused || login, false
	}
	if prev.phase == st.phase && prev.status == st.status && prev.problem.equal(st.problem) {
		return prev, false, recovered
	}
	if prev.phase != st.phase {
		close(l.moved)
		l.moved = make(chan struct{})
	}
	if st.phase == phaseRefusing {
		l.refused = true
	}
	return prev, true, recovered
}

// openedByTraffic: calls pass again, and no question was answered yet.
func (l *link) openedByTraffic() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state.phase == phaseReady && l.refused
}

// close refuses every later call, and ends the ones in flight with their
// TCP connections.
func (l *link) close() {
	if l == nil {
		return
	}
	l.set(linkState{phase: phaseClosed, status: StatusDisconnected})
	l.mu.Lock()
	pools := l.pools
	l.pools = nil
	l.mu.Unlock()
	for p := range pools {
		p.close()
	}
}

// newPool makes a pool without connections for the monitor to try; adopt or
// drop it. It is the current one when none can be made.
func (l *link) newPool() *pool {
	p, err := l.build()
	l.mu.Lock()
	defer l.mu.Unlock()
	if err != nil {
		return l.pool
	}
	if l.pools == nil {
		p.close()
		return p
	}
	l.pools[p] = struct{}{}
	return p
}

// adopt sends calls on p from now on. The ones in flight stay where they
// are.
func (l *link) adopt(p *pool) {
	l.mu.Lock()
	old := l.pool
	l.pool = p
	for q := range l.pools {
		if q != p && q != old && q.empty() {
			delete(l.pools, q)
		}
	}
	l.mu.Unlock()
	if old != nil && old != p {
		utilnet.CloseIdleConnectionsFor(old.rt)
	}
}

// drop ends a pool that was tried and not adopted.
func (l *link) drop(p *pool) {
	l.mu.Lock()
	current := l.pool == p
	if !current {
		delete(l.pools, p)
	}
	l.mu.Unlock()
	if !current {
		p.close()
	}
}

func (l *link) currentPool() *pool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pool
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

// admit lets a call pass, waits, or refuses: for the first verdict every call
// waits, and while the cluster is down the call's manner decides (serve.go).
// The monitor's own requests always pass.
func (l *link) admit(ctx context.Context) error {
	if l == nil || probeOf(ctx) != nil {
		return nil
	}
	how := mannerOf(ctx)
	var over <-chan time.Time
	gaveUp := false
	for {
		st, moved := l.snapshot()
		switch st.phase {
		case phaseReady:
			return nil
		case phaseClosed:
			return l.refusal(st)
		case phaseRefusing:
			if how.failFast || gaveUp || how.op != nil && !how.op.hasBegun() {
				return l.refusal(st)
			}
			if over == nil {
				t := time.NewTimer(l.outage)
				defer t.Stop()
				over = t.C
			}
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

// refusing is what a call that fails fast gets now, nil while calls pass or
// wait for the first verdict.
func (l *link) refusing() error {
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

// awaitRefusal waits until calls are refused and returns the refusal; nil
// when ctx ends first or the connection closes.
func (l *link) awaitRefusal(ctx context.Context) error {
	for {
		st, moved := l.snapshot()
		switch st.phase {
		case phaseClosed:
			return nil
		case phaseRefusing:
			return l.refusal(st)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-moved:
		}
	}
}

// verdict waits for the answer to a question asked from now on, so that a
// call whose connection broke knows whether the cluster is there; false when
// none came.
func (l *link) verdict(ctx context.Context) bool {
	l.mu.Lock()
	if l.state.phase != phaseReady {
		l.mu.Unlock()
		return true
	}
	done := make(chan struct{})
	l.waiting = append(l.waiting, done)
	l.mu.Unlock()
	l.doubt()
	t := time.NewTimer(l.outage)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
	case <-ctx.Done():
	case <-l.conn.Done():
	}
	return false
}

func (l *link) takeWaiting() []chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.waiting
	l.waiting = nil
	return w
}

// poke asks the monitor for a probe now.
func (l *link) poke() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// retry is the user asking to try again now; insist, by name and not by
// opening the cluster.
func (l *link) retry(insist bool) {
	if l == nil {
		return
	}
	if insist {
		l.insist.Store(true)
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

// heard: a call got something from the cluster, so it is there. While calls
// are refused that ends the refusal at once.
func (l *link) heard() {
	l.heardAt.Store(l.now())
	if st, _ := l.snapshot(); st.phase == phaseRefusing && st.problem != nil && (st.problem.Kind == ProblemUnreachable || st.problem.Kind == ProblemCertificate) {
		l.poke()
	}
}

// transportWrapper is the rest.Config wrapper of the link. Clients send on
// the link's pool instead of the transport client-go gave them, except an
// upgrade's (a shell, a port-forward), which has a connection of its own.
func (l *link) transportWrapper(rt http.RoundTripper) http.RoundTripper {
	return &linkTransport{link: l, rt: rt, pooled: pools(rt)}
}

// pools reports whether rt pools connections.
func pools(rt http.RoundTripper) bool {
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
	link   *link
	rt     http.RoundTripper
	pooled bool
}

var _ utilnet.RoundTripperWrapper = (*linkTransport)(nil)

func (t *linkTransport) WrappedRoundTripper() http.RoundTripper { return t.rt }

// A call is tried at most this often.
const callAttempts = 3

func (t *linkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	l, ctx := t.link, req.Context()
	if mark := probeOf(ctx); mark != nil {
		mark.reached()
		p := mark.pool
		if p == nil {
			p = l.currentPool()
		}
		return t.send(req, p, true)
	}

	how := mannerOf(ctx)
	op, write := how.op, (isWrite(req, l.base) || opensTunnel(req)) && !(how.dryRuns && isDryRun(req))
	if write && (l.readsOnly || how.reads || !how.writes) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, &WriteRefusedError{Method: req.Method, Path: req.URL.Path}
	}
	for attempt := 1; ; attempt++ {
		err := l.admit(ctx)
		if err == nil && write && how.allowed != nil {
			err = how.allowed()
		}
		if err == nil && write {
			err = op.write(l)
		}
		if err != nil {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, err
		}
		p, try := l.currentPool(), req
		var wire wireTrace
		if write {
			try = req.WithContext(wire.on(ctx, op))
		}
		resp, err := t.send(try, p, false)
		if err == nil && t.pooled && !how.streams && endsByItself(req) {
			err = l.whole(ctx, resp)
		}
		if err == nil {
			op.read(func() { op.answered = true })
			if resp.StatusCode == http.StatusForbidden && l.forbidden != nil && (write || readsLog(req)) {
				l.forbidden()
			}
			// client-go sends again whatever is answered with this header. A write
			// that a server or a proxy failed at may have been done; one that got a
			// 429 was not begun.
			if write && resp.StatusCode >= http.StatusInternalServerError {
				resp.Header.Del("Retry-After")
			}
			return resp, nil
		}
		again := req.Method == http.MethodGet || req.Method == http.MethodHead
		if write {
			if again = t.pooled && p.traced && !wire.conn.Load(); again {
				op.read(func() { op.writes-- })
			} else {
				op.read(func() { op.lost = op.lost || wire.headers.Load() })
			}
		}
		if !again || !t.pooled || attempt == callAttempts || ctx.Err() != nil || !l.verdict(ctx) {
			return nil, err
		}
		if req, err = rewound(req, err); err != nil {
			return nil, err
		}
	}
}

// maxWhole is up to which size an answer is read before a call gets it: more
// than any object, and than the list of a node's pods.
const maxWhole = 4 << 20

// endsByItself: a read that is no stream (a watch, a log, or whatever a proxied
// server answers).
func endsByItself(req *http.Request) bool {
	return req.Method == http.MethodGet && !opensTunnel(req) && !req.URL.Query().Has("watch") && !readsLog(req) && !slices.Contains(strings.Split(req.URL.Path, "/"), "proxy")
}

func readsLog(req *http.Request) bool {
	s := strings.Split(req.URL.Path, "/")
	return len(s) > 3 && s[len(s)-1] == "log" && s[len(s)-3] == "pods"
}

// whole reads the body of an answer, so that a connection that breaks in the
// middle of it fails the attempt and not the caller, which cannot send the
// read again. A longer answer than maxWhole is passed on as it comes.
func (l *link) whole(ctx context.Context, resp *http.Response) error {
	if resp.Body == nil || resp.ContentLength > maxWhole {
		return nil
	}
	var read bytes.Buffer
	n, err := io.CopyN(&read, resp.Body, maxWhole)
	if n == maxWhole {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(&read, resp.Body), resp.Body}
		return nil
	}
	_ = resp.Body.Close()
	if err != io.EOF {
		if ctx.Err() == nil {
			l.doubt()
		}
		return err
	}
	resp.Body = io.NopCloser(&read)
	return nil
}

// rewound is req with its body from the start, for another attempt after
// one failed with cause; cause when there is no way back.
func rewound(req *http.Request, cause error) (*http.Request, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return req, nil
	}
	if req.GetBody == nil {
		return nil, cause
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, cause
	}
	req = req.WithContext(req.Context())
	req.Body = body
	return req, nil
}

// send is one attempt of a request.
func (t *linkTransport) send(req *http.Request, p *pool, probe bool) (*http.Response, error) {
	l, rt := t.link, t.rt
	if t.pooled {
		rt = p.rt
	}
	start := l.now()
	if !probe {
		l.sentAt.Store(start)
		quiet := time.AfterFunc(l.quiet, func() {
			if l.heardAt.Load() < start {
				l.doubt()
			}
		})
		defer quiet.Stop()
	}
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(l.conn, cancel)
	resp, err := rt.RoundTrip(req.WithContext(ctx))
	if err != nil {
		stop()
		cancel()
		if !probe && req.Context().Err() == nil {
			l.doubt()
		}
		return nil, err
	}
	if !probe {
		l.heard()
		l.judge(resp.StatusCode)
		if strings.Contains(req.URL.Path, "/secrets") {
			resp.Header.Del("Warning") // client-go logs it, and a policy may quote a value in it
		}
	}
	if resp.StatusCode == http.StatusSwitchingProtocols {
		// The upgraded connection belongs to its owner from here on.
		stop()
		if rw, ok := resp.Body.(io.ReadWriteCloser); ok {
			resp.Body = &linkUpgrade{ReadWriteCloser: rw, link: l}
		} else if resp.Body != nil {
			resp.Body = &linkBody{ReadCloser: resp.Body, link: l, done: func() {}}
		}
		return resp, nil
	}
	if resp.Body != nil {
		resp.Body = &linkBody{ReadCloser: resp.Body, link: l, probe: probe, done: func() {
			stop()
			cancel()
		}}
	}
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
	link  *link
	probe bool
	done  func()
}

func (b *linkBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && !b.probe {
		b.link.heard()
	}
	return n, err
}

// linkUpgrade is the same for a connection that was upgraded.
type linkUpgrade struct {
	io.ReadWriteCloser
	link *link
}

func (u *linkUpgrade) Read(p []byte) (int, error) {
	n, err := u.ReadWriteCloser.Read(p)
	if n > 0 {
		u.link.heard()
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
	// mark is put on calls without a manner (Connection.markedConfig).
	mark func(context.Context) context.Context
}

func (r *linkLimiter) Wait(ctx context.Context) error {
	ctx = marked(ctx, r.mark)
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
	// pool to send on, nil for the current one.
	pool   *pool
	sent   atomic.Bool
	onSent func()
	// conn is the TCP connection the request went out on.
	conn atomic.Pointer[pooledConn]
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
	if err := c.link.refusing(); err != nil {
		return err
	}
	return fmt.Errorf("still connecting to %q", c.link.name())
}

// Heard tells the connection that something arrived from its cluster over a
// connection the caller holds by itself (a shell, a port-forward).
func (c *Connection) Heard() {
	if c.link != nil {
		c.link.heard()
	}
}
