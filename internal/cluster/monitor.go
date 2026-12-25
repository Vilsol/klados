package cluster

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Vilsol/slox"
	"k8s.io/client-go/rest"
)

// monitorTiming is how the monitor paces itself. Tests shorten it.
type monitorTiming struct {
	// first is how long a cluster that never answered may stay silent before
	// it is reported unreachable (the probe goes on: a late answer counts).
	first time.Duration
	// silence is the same for a cluster that answered before. It grows with
	// the slowest answer seen, so a slow cluster keeps its own pace.
	silence time.Duration
	// confirm is the pause before asking again after a failed answer from a
	// cluster that was fine: one failure is not an outage.
	confirm time.Duration
	// attempt and patient bound one request: every other round while nothing
	// answers is patient, which finds a cluster slower than attempt.
	attempt, patient time.Duration
	// interval separates the probes of a cluster that answers; retryMin
	// doubles to retryMax while it does not. All have jitter.
	interval, retryMin, retryMax time.Duration
	// quiet is how long a call may wait for its answer, with nothing heard
	// from the cluster meanwhile, before the monitor asks whether it is there.
	quiet time.Duration
	// outage is how long a call of an operation that lasts through outages
	// waits for the cluster (ThroughOutages).
	outage time.Duration
	// spacing keeps failing calls from asking for probes back to back.
	spacing time.Duration
	// credentials is how long a credential plugin may take before calls stop
	// waiting for it; pluginMin doubles to pluginMax between starts of one
	// that fails.
	credentials, pluginMin, pluginMax time.Duration
}

var defaultMonitorTiming = monitorTiming{
	first:       5 * time.Second,
	silence:     10 * time.Second,
	confirm:     time.Second,
	attempt:     10 * time.Second,
	patient:     30 * time.Second,
	interval:    15 * time.Second,
	retryMin:    time.Second,
	retryMax:    10 * time.Second,
	quiet:       3 * time.Second,
	outage:      5 * time.Minute,
	spacing:     2 * time.Second,
	credentials: 5 * time.Second,
	pluginMin:   30 * time.Second,
	pluginMax:   10 * time.Minute,
}

// jitter spreads d by a quarter to either side, so that the probes of many
// clusters (and of many windows after a wake-up) do not line up.
func jitter(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.75 + rand.Float64()/2))
}

func doubled(d, limit time.Duration, times int) time.Duration {
	for ; times > 0 && d < limit; times-- {
		d *= 2
	}
	return min(d, limit)
}

// answer is what one probe request found out.
type answer struct {
	// err is a failure to get an HTTP response; sent says the request got as
	// far as the network.
	err  error
	sent bool
	// status is 0 when the cluster was heard from without a response to the
	// probe itself.
	status  int
	version string
	took    time.Duration
	// heard: a call heard from the cluster; the probe itself was not answered.
	heard bool
	// met: a question without credentials failed, and the other side had
	// taken the TCP connection.
	met bool
}

func (a answer) ok() bool { return a.err == nil }

// monitor keeps the state of one connection, from Connect to its close,
// whether or not the cluster is on screen. It asks for /version, which needs
// no permission of its own and costs the server nothing:
//
//   - with the connection's credentials, over the connections its calls use,
//     so that an answer means that calls work; or
//   - for credentials from an exec plugin, without them. The plugin may wait
//     for a browser login, runs again for every request while it fails, and
//     cannot be interrupted, so periodic probes never go near it. A request
//     with credentials (checkCredentials) is made once per connection, again
//     when calls fail, get a 401 or stay unanswered, and with a long backoff
//     after the plugin failed. At most one is under way.
//
// State changes: a cluster that never answered is unreachable after one
// failure or `first` of silence. One that answered before needs two failed
// questions, the second on a connection of its own, or `silence` with both
// open and no byte received by any call. If only the second is answered, the
// old TCP connections are dead and not the cluster: calls move to the new
// one, and nothing is refused. One answer, however late, or anything a call
// receives, makes the cluster reachable again at once. A cluster that only
// traffic speaks for stays reachable while there is some every `silence`, and
// has recovered when it answers a question (linkState.heard).
type monitor struct {
	conn *Connection
	link *link
	t    monitorTiming
	// report applies a state (Manager.setLinkState); reportVersion takes the
	// server's version.
	report        func(linkState)
	reportVersion func(string)

	base *url.URL
	// client sends with the connection's credentials, on the link's pools.
	client http.RoundTripper
	// anonymous is the configuration without credentials, set for exec
	// plugins; nil once it is known to be of no use.
	anonymous *rest.Config
	plugin    string
	// insisted is the answer to a request with credentials that came while
	// questions without them failed. If the next one fails too, they are of
	// no use here; if not, the cluster was down and is back.
	insisted *answer

	failures int
	// slowest is the slowest recent answer.
	slowest time.Duration

	creds credentialCheck
}

// credentialCheck is the request with credentials of an exec plugin
// connection.
type credentialCheck struct {
	// done delivers the result while one is under way, since since.
	done  chan answer
	since time.Time
	mark  *probeMark
	// cancel ends the request, not the plugin.
	cancel context.CancelFunc
	// last is the result of the last one; settled that it needs no other.
	last     *answer
	settled  bool
	failures int
	nextAt   time.Time
}

func newMonitor(conn *Connection, t monitorTiming) (*monitor, error) {
	mo := &monitor{conn: conn, link: conn.link, t: t}
	base, _, err := rest.DefaultServerUrlFor(conn.Config)
	if err != nil {
		return nil, err
	}
	mo.base = base.JoinPath("version")
	if mo.client, err = rest.TransportFor(conn.Config); err != nil {
		return nil, err
	}
	if p := conn.Config.ExecProvider; p != nil {
		mo.plugin = filepath.Base(p.Command)
		mo.anonymous = rest.AnonymousClientConfig(conn.Config)
	}
	return mo, nil
}

// run has no net (internal/caught): a panic ends klados. Everything goes by the state
// that it keeps. Without it, a cluster that has gone would stay connected and its lists
// live, or one that is back be refused for ever, and nobody would say so. Nor could it
// begin anew: it may have panicked in report, under the locks of the Manager.
func (mo *monitor) run(ctx context.Context) {
	for {
		waiting := mo.link.takeWaiting()
		began := time.Now()
		a := mo.round(ctx)
		if ctx.Err() != nil {
			// Our own cancellation says nothing about the cluster.
			return
		}
		if mo.insisted != nil && a.met {
			mo.anonymous, a = nil, *mo.insisted
		}
		mo.insisted = nil
		ended := time.Now()
		wait := jitter(mo.t.interval)
		if a.ok() {
			mo.failures = 0
			mo.slowest = max(a.took, mo.slowest*3/4)
			if a.version != "" {
				mo.reportVersion(a.version)
			}
			if a.heard {
				wait = mo.t.spacing
			}
		} else {
			// A round that waited long for an answer needs no pause after it.
			wait = max(0, jitter(doubled(mo.t.retryMin, mo.t.retryMax, mo.failures))-ended.Sub(began))
			mo.failures++
			slox.Debug(ctx, "cluster probe failed", "context", mo.conn.Name, "id", mo.conn.ID, "failures", mo.failures, "error", mo.cause(a.err))
		}
		if !mo.pause(ctx, a, ended, wait, waiting) {
			return
		}
	}
}

// pause publishes a and waits for the next round: the wait, or a poke. What
// the credential check does meanwhile is published as it happens. waiting are
// the calls that wait for a's publication.
func (mo *monitor) pause(ctx context.Context, a answer, ended time.Time, wait time.Duration, waiting []chan struct{}) bool {
	next := time.NewTimer(wait)
	defer next.Stop()
	due := ended.Add(wait)
	for {
		// A gateway may drop whoever comes without credentials: the user may
		// insist on a request with them.
		insist := !a.ok() && a.met && mo.link.insist.Load()
		if a.ok() || insist {
			mo.checkCredentials(ctx)
		}
		mo.publish(a)
		for _, done := range waiting {
			close(done)
		}
		waiting = nil
		var change <-chan time.Time
		if at := mo.creds.nextChange(mo); a.ok() && !at.IsZero() {
			change = time.After(time.Until(at))
		}
		select {
		case <-ctx.Done():
			return false
		case <-next.C:
			return true
		case <-change:
		case r := <-mo.creds.done:
			mo.credentialsChecked(r)
			mo.link.insist.Store(false)
			if !a.ok() && r.ok() {
				mo.insisted, a, ended = &r, r, time.Now()
				mo.failures = 0
				next.Reset(0)
			}
		case <-mo.link.wake:
			if mo.link.byUser.Swap(false) {
				mo.startOver()
				return true
			}
			if !a.ok() && a.sent && mo.link.heardAt.Load() > mo.link.at(ended) {
				a, mo.failures = answer{heard: true, took: mo.slowest}, 0
			}
			if soon := ended.Add(mo.t.spacing); soon.Before(due) {
				due = soon
				next.Reset(time.Until(soon))
			}
		}
	}
}

// startOver is the user asking to try again: nothing known so far delays it.
func (mo *monitor) startOver() {
	c := &mo.creds
	mo.failures, c.failures, c.nextAt = 0, 0, time.Time{}
	if c.done != nil && c.mark.sent.Load() {
		c.cancel()
	}
}

// question is one request for /version.
type question struct {
	mark *probeMark
	at   time.Time
}

func (mo *monitor) question(p *pool) *question {
	return &question{mark: &probeMark{pool: p}, at: time.Now()}
}

// answeredOn moves the connection's calls to the pool an answer came on, and
// ends the pools of the questions that are open. When one of those was asked
// on the connections that calls use, its TCP connection delivers nothing at
// all, and it is dead, that is closed, so that the calls it carries fail
// (reads are then sent again).
func (mo *monitor) answeredOn(q *question, open []*question) {
	used := mo.link.currentPool()
	if q.mark.pool != nil && q.mark.pool != used {
		mo.link.adopt(q.mark.pool)
	}
	for _, o := range open {
		switch o.mark.pool {
		case nil, q.mark.pool:
		case used:
			time.AfterFunc(max(mo.t.quiet, mo.t.silence-time.Since(o.at)), func() {
				if c := o.mark.conn.Load(); c != nil && c.readAt.Load() < o.at.UnixNano() {
					_ = c.Close()
				}
			})
		default:
			mo.link.drop(o.mark.pool)
		}
	}
}

// round asks until there is an answer or no hope of one.
func (mo *monitor) round(conn context.Context) answer {
	st, _ := mo.link.snapshot()
	for fresh := st.phase == phaseRefusing; ; fresh = true {
		a, again := mo.askTwice(conn, st.phase == phaseReady, fresh)
		if !again {
			return a
		}
		mo.startOver()
	}
}

// askTwice is one round. It publishes that the cluster is unreachable as
// soon as it has been silent for too long, without giving up on the
// questions. again is true when the user asked to start over. fine: the
// cluster was reachable until now. fresh: the first question does not trust
// the connections there are.
func (mo *monitor) askTwice(conn context.Context, fine, fresh bool) (_ answer, again bool) {
	silence := mo.t.first
	if fine {
		silence = mo.t.silence
	}
	silence = mo.patience(silence)
	limit := max(mo.t.attempt, silence)
	if mo.failures%2 == 0 && (mo.failures > 0 || mo.slowest == 0) {
		limit = max(limit, mo.t.patient)
	}
	ctx, cancel := context.WithTimeout(conn, limit)
	defer cancel()

	type reply struct {
		q *question
		answer
	}
	start := mo.link.now()
	if mo.link.openedByTraffic() {
		start -= int64(mo.t.silence)
	}
	// Room for every question the round has time for.
	replies := make(chan reply, 3+int(limit/mo.t.attempt))
	var asked, open []*question
	ask := func(p *pool) {
		q, anonymous := mo.question(p), mo.anonymous
		asked, open = append(asked, q), append(open, q)
		// Without a net, like run: a question that ends without a reply is one that the
		// cluster did not answer, and every call to it would be refused.
		go func() { replies <- reply{q, mo.ask(ctx, q, anonymous)} }()
	}
	pool := func(fresh bool) *pool {
		switch {
		case mo.anonymous != nil:
			// Each question without credentials has a connection of its own.
			return nil
		case fresh:
			return mo.link.newPool()
		}
		return mo.link.currentPool()
	}
	dropped := func() {
		for _, q := range asked {
			if q.mark.pool != nil {
				mo.link.drop(q.mark.pool)
			}
		}
	}
	heard := answer{heard: true, took: mo.slowest}

	ask(pool(fresh))
	second := time.NewTimer(silence / 2)
	defer second.Stop()
	silent := time.NewTimer(silence)
	defer silent.Stop()
	for {
		select {
		case <-conn.Done():
			return answer{err: conn.Err()}, false
		case <-mo.link.wake:
			if mo.link.byUser.Swap(false) {
				dropped()
				return answer{}, true
			}
			if !fine && mo.link.heardAt.Load() >= start {
				dropped()
				return heard, false
			}
			// For the next round.
			defer mo.link.poke()
		case a := <-replies:
			open = slices.DeleteFunc(open, func(q *question) bool { return q == a.q })
			if a.ok() {
				mo.answeredOn(a.q, open)
				return a.answer, false
			}
			if mo.link.heardAt.Load() >= start {
				// A call got something while the probe did not.
				dropped()
				heard.met = a.met
				return heard, false
			}
			if len(open) > 0 {
				continue
			}
			if fine && len(asked) < 2 {
				second.Reset(mo.t.confirm)
				continue
			}
			dropped()
			return a.answer, false
		case <-second.C:
			if len(asked) < 2 || !fine && len(replies) == 0 && len(asked) < cap(replies) {
				ask(pool(true))
			}
			if !fine {
				// The questions so far may be lost for good, and the network
				// back: keep asking anew.
				second.Reset(mo.t.attempt)
			}
		case <-silent.C:
			if ctx.Err() == nil && mo.link.heardAt.Load() < start && mo.insisted == nil {
				mo.publish(answer{err: context.DeadlineExceeded, sent: true})
				fine = false
				second.Reset(mo.t.attempt)
			}
		}
	}
}

// patience is d, or as long as a cluster this slow needs.
func (mo *monitor) patience(d time.Duration) time.Duration {
	return max(d, min(3*mo.slowest, 2*mo.t.patient))
}

// ask puts a question.
func (mo *monitor) ask(ctx context.Context, q *question, anonymous *rest.Config) answer {
	if anonymous == nil {
		return mo.get(ctx, mo.client, q.mark)
	}
	p, err := newPool(ctx, anonymous)
	if err != nil {
		return answer{err: err, sent: true}
	}
	defer p.close()
	var handshake atomic.Int64
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{TLSHandshakeStart: func() { handshake.Store(time.Now().UnixNano()) }})
	a := mo.get(ctx, p.rt, q.mark)
	a.sent, a.met = true, a.err != nil && handshake.Load() > 0
	if a.met && p.readAt.Load() > handshake.Load() && wantsMore(a.err) {
		return answer{took: a.took}
	}
	return a
}

// wantsMore: err ended a TLS handshake or request that the other side had
// taken part in, without credentials. A gateway that demands a client
// certificate does that, with a TLS alert or by hanging up. It is there;
// whether calls work, the check with credentials says. Not so for silence,
// or a certificate that we reject.
func wantsMore(err error) bool {
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return false
	}
	var timeout net.Error
	return !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) &&
		!(errors.As(err, &timeout) && timeout.Timeout())
}

func (mo *monitor) get(ctx context.Context, rt http.RoundTripper, mark *probeMark) answer {
	start := time.Now()
	ctx = httptrace.WithClientTrace(context.WithValue(ctx, probeKey{}, mark), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) {
		mark.conn.Store(pooledConnOf(i.Conn))
	}})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mo.base.String(), nil)
	if err != nil {
		return answer{err: err}
	}
	// A plain client: rest.Request would retry a 503 by itself for minutes.
	client := &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	a := answer{sent: mark.sent.Load(), took: time.Since(start)}
	if err != nil {
		a.err = err
		return a
	}
	defer resp.Body.Close()
	a.status = resp.StatusCode
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err == nil && a.status == http.StatusOK {
		var v struct {
			GitVersion string `json:"gitVersion"`
		}
		if json.Unmarshal(body, &v) == nil {
			a.version = v.GitVersion
		}
	}
	return a
}

// checkCredentials starts the request with an exec plugin's credentials when
// one is due and none is under way. Not even a disconnect interrupts a
// running plugin (client-go waits for it, and killing it could lose a
// login); the goroutine ends with it, and nobody takes the result.
func (mo *monitor) checkCredentials(ctx context.Context) {
	c := &mo.creds
	if mo.anonymous == nil || c.done != nil {
		return
	}
	if mo.link.recheckCreds.Swap(false) {
		c.settled = false
	}
	if c.settled || time.Now().Before(c.nextAt) {
		return
	}
	sending, cancel := context.WithCancel(ctx)
	p := mo.link.currentPool()
	if st, _ := mo.link.snapshot(); st.phase == phaseRefusing {
		p = mo.link.newPool()
	}
	// The plugin has no deadline; the request it is for does.
	sent := make(chan struct{})
	first := mo.question(p)
	first.mark.onSent = func() {
		close(sent)
		time.AfterFunc(mo.t.patient, cancel)
	}
	done := make(chan answer, 1)
	c.done, c.since, c.mark, c.cancel = done, first.at, first.mark, cancel
	half := mo.patience(mo.t.silence) / 2
	go func() {
		defer cancel()
		a := mo.askWithCredentials(sending, first, sent, half)
		if sending.Err() != nil && ctx.Err() == nil && a.err != nil {
			a.err = context.DeadlineExceeded
		}
		done <- a
	}()
}

// askWithCredentials puts first and, when it stays unanswered for half after
// it was sent, a second question on a connection of its own. (Before it is
// sent the plugin runs; a second would wait for the same one.)
func (mo *monitor) askWithCredentials(ctx context.Context, first *question, sent <-chan struct{}, half time.Duration) answer {
	type reply struct {
		q *question
		answer
	}
	replies := make(chan reply, 2)
	// Without a net, as in askTwice: calls would wait for this reply, and then be refused.
	ask := func(q *question) { go func() { replies <- reply{q, mo.get(ctx, mo.client, q.mark)} }() }
	ask(first)
	var second *question
	var late <-chan time.Time
	for open := 1; ; {
		select {
		case <-sent:
			sent, first.at = nil, time.Now()
			late = time.After(half)
		case <-late:
			second = mo.question(mo.link.newPool())
			open++
			ask(second)
		case a := <-replies:
			open--
			if a.ok() {
				var other []*question
				if open > 0 && a.q == second {
					other = []*question{first}
				} else if open > 0 {
					other = []*question{second}
				}
				mo.answeredOn(a.q, other)
				return a.answer
			}
			if open > 0 {
				continue
			}
			mo.link.drop(first.mark.pool)
			if second != nil {
				mo.link.drop(second.mark.pool)
			}
			return a.answer
		}
	}
}

// slow reports how long the check under way may last before calls stop
// waiting for it: a request already sent gets the patience of a probe.
func (c *credentialCheck) slow(mo *monitor) time.Duration {
	if c.mark.sent.Load() {
		return mo.patience(mo.t.silence)
	}
	return mo.t.credentials
}

// nextChange is when, with no event, the check's part of the state changes
// or the next check is due; zero for never.
func (c *credentialCheck) nextChange(mo *monitor) time.Time {
	now := time.Now()
	switch {
	case mo.anonymous == nil:
		return time.Time{}
	case c.done != nil:
		for _, d := range []time.Duration{mo.t.credentials, mo.patience(mo.t.silence)} {
			if at := c.since.Add(d); at.After(now) {
				return at
			}
		}
		return time.Time{}
	case !c.settled:
		return c.nextAt
	}
	return time.Time{}
}

func (mo *monitor) credentialsChecked(a answer) {
	c := &mo.creds
	c.done, c.last = nil, &a
	c.settled = a.ok() && a.status != http.StatusUnauthorized
	if c.settled {
		c.failures, c.nextAt = 0, time.Time{}
		return
	}
	lo, hi := mo.t.pluginMin, mo.t.pluginMax
	if !a.ok() && a.sent {
		// The plugin did its part; the network did not.
		lo, hi = mo.t.retryMin, mo.t.retryMax
	}
	c.nextAt = time.Now().Add(jitter(doubled(lo, hi, c.failures)))
	c.failures++
}

// publish makes a, with what is known of the credentials, the connection's
// state.
func (mo *monitor) publish(a answer) {
	st := mo.state(a)
	st.heard = a.heard
	mo.report(st)
}

func (mo *monitor) state(a answer) linkState {
	refuse := func(status ConnectionStatus, kind ProblemKind, msg string) linkState {
		return linkState{phase: phaseRefusing, status: status, problem: &Problem{Kind: kind, Message: msg}}
	}
	ready := func(p *Problem) linkState {
		return linkState{phase: phaseReady, status: StatusConnected, problem: p}
	}
	switch {
	case !a.ok() && !a.sent:
		return refuse(StatusError, ProblemCredentials, mo.cause(a.err))
	case !a.ok():
		return refuse(StatusError, unanswered(a.err), mo.cause(a.err))
	case mo.anonymous == nil:
		return ready(mo.complaint(a.status))
	}

	c := &mo.creds
	if c.done != nil {
		if took := time.Since(c.since); took >= c.slow(mo) {
			if !c.mark.sent.Load() {
				return refuse(StatusConnecting, ProblemCredentials, fmt.Sprintf("waiting for the credential plugin %q", mo.plugin))
			}
			if time.Duration(mo.link.now()-mo.link.heardAt.Load()) >= took {
				return refuse(StatusError, ProblemUnreachable, mo.cause(context.DeadlineExceeded))
			}
		}
		if c.last == nil {
			return linkState{phase: phaseChecking, status: StatusConnecting}
		}
		// The first seconds of a renewal change nothing.
		st, _ := mo.link.snapshot()
		return st
	}
	switch {
	case c.last == nil:
		return linkState{phase: phaseChecking, status: StatusConnecting}
	case !c.last.ok() && !c.last.sent:
		return refuse(StatusError, ProblemCredentials, mo.cause(c.last.err))
	case !c.last.ok():
		return refuse(StatusError, unanswered(c.last.err), mo.cause(c.last.err))
	}
	if p := mo.complaint(c.last.status); p != nil {
		return ready(p)
	}
	return ready(serverProblem(a.status))
}

// unanswered is what is wrong when a request got no answer because of err.
func unanswered(err error) ProblemKind {
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return ProblemCertificate
	}
	return ProblemUnreachable
}

// complaint is what an HTTP status to a request with credentials says about
// them or the server.
func (mo *monitor) complaint(status int) *Problem {
	switch status {
	case http.StatusUnauthorized:
		mo.link.accepted.Store(false)
		return &Problem{Kind: ProblemUnauthorized, Message: "the cluster rejected the credentials of this context (401 Unauthorized)"}
	case http.StatusForbidden:
		if mo.link.accepted.Load() {
			return nil
		}
		return &Problem{Kind: ProblemForbidden, Message: "the cluster answers, but its user may not read /version (403 Forbidden)"}
	}
	return serverProblem(status)
}

func serverProblem(status int) *Problem {
	switch {
	case status >= 500:
		return &Problem{Kind: ProblemServer, Message: fmt.Sprintf("the API server's address answers with HTTP %d %s", status, http.StatusText(status))}
	case status >= 300 && status < 400:
		return &Problem{Kind: ProblemServer, Message: fmt.Sprintf("the API server's address answers with a redirect (HTTP %d)", status)}
	}
	return nil
}

// cause says in a few words why err happened. It is stable from one attempt
// to the next (no local ports, no durations), so that a cluster that stays
// down is reported once.
func (mo *monitor) cause(err error) string { return cause(mo.base.Host+": ", err) }

// Cause is why a call to a cluster failed, for the user: without the address and the
// parameters of the request, which client-go puts in front of it.
func Cause(err error) string {
	if down, ok := Unavailable(err); ok {
		return down.Error()
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return "the cluster cannot be reached: " + cause("", err)
	}
	if _, ok := errors.AsType[*net.OpError](err); ok || errors.Is(err, io.ErrUnexpectedEOF) {
		return "the connection to the cluster was lost"
	}
	return err.Error()
}

// cause has at in front of what came from there.
func cause(at string, err error) string {
	if u, ok := errors.AsType[*url.Error](err); ok {
		err = u.Err
	}
	if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "proxyconnect" {
		// The proxy is what does not answer.
		at = "proxy: "
		if inner, ok := errors.AsType[*net.OpError](op.Err); ok && inner.Addr != nil {
			at = fmt.Sprintf("proxy %s: ", inner.Addr)
		}
		err = op.Err
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok {
		if dns.IsNotFound {
			return fmt.Sprintf("host name %q not found", dns.Name)
		}
		return fmt.Sprintf("looking up host name %q failed", dns.Name)
	}
	if c, ok := errors.AsType[x509.CertificateInvalidError](err); ok && c.Reason == x509.Expired {
		return at + "its certificate has expired or is not valid yet"
	}
	if v, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return at + "its certificate is not trusted: " + v.Err.Error()
	}
	if t, ok := errors.AsType[net.Error](err); errors.Is(err, context.DeadlineExceeded) || ok && t.Timeout() {
		return at + "no answer"
	}
	if op, ok := errors.AsType[*net.OpError](err); ok {
		if op.Op == "remote error" {
			return at + "it refused the TLS connection: " + op.Err.Error()
		}
		if errno, ok := errors.AsType[syscall.Errno](op.Err); ok {
			return at + errno.Error()
		}
		return at + op.Err.Error()
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return at + "it closed the connection without an answer"
	}
	return err.Error()
}
