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
	"net/url"
	"path/filepath"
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
	retryMax:    15 * time.Second,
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
}

func (a answer) ok() bool { return a.err == nil }

// monitor keeps the state of one connection, from Connect to its close,
// whether or not the cluster is on screen. It asks for /version, which needs
// no permission of its own and costs the server nothing:
//
//   - with the connection's credentials, over the transport its calls use, so
//     that an answer means that calls work; or
//   - for credentials from an exec plugin, without them. The plugin may wait
//     for a browser login, runs again for every request while it fails, and
//     cannot be interrupted, so periodic probes never go near it. A request
//     with credentials (checkCredentials) is made once per connection, again
//     when calls fail, get a 401 or stay unanswered, and with a long backoff
//     after the plugin failed. At most one is under way.
//
// State changes: a cluster that never answered is unreachable after one
// failure or `first` of silence. One that answered before needs two failed
// questions, or `silence` with two questions open and no byte received by
// any call. One answer, however late, makes it reachable again.
type monitor struct {
	conn *Connection
	link *link
	t    monitorTiming
	// report applies a state (Manager.setLinkState); reportVersion takes the
	// server's version.
	report        func(linkState)
	reportVersion func(string)

	base *url.URL
	// client sends with the connection's credentials; anonymous is set for
	// exec plugins.
	client, anonymous *http.Client
	plugin            string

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
	if mo.client, err = probeClient(conn.Config); err != nil {
		return nil, err
	}
	if p := conn.Config.ExecProvider; p != nil {
		mo.plugin = filepath.Base(p.Command)
		if mo.anonymous, err = probeClient(rest.AnonymousClientConfig(conn.Config)); err != nil {
			return nil, err
		}
		if closesIdle(mo.anonymous.Transport) {
			mo.link.mu.Lock()
			mo.link.transports[mo.anonymous.Transport] = struct{}{}
			mo.link.mu.Unlock()
		}
	}
	return mo, nil
}

// probeClient is a plain HTTP client over cfg: rest.Request would retry a
// 503 by itself for minutes.
func probeClient(cfg *rest.Config) (*http.Client, error) {
	rt, err := rest.TransportFor(cfg)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func (mo *monitor) run(ctx context.Context) {
	for {
		a := mo.round(ctx)
		if ctx.Err() != nil {
			// Our own cancellation says nothing about the cluster.
			return
		}
		ended := time.Now()
		wait := jitter(mo.t.interval)
		if a.ok() {
			mo.failures = 0
			mo.slowest = max(a.took, mo.slowest*3/4)
			if a.version != "" {
				mo.reportVersion(a.version)
			}
		} else {
			wait = jitter(doubled(mo.t.retryMin, mo.t.retryMax, mo.failures))
			mo.failures++
			slox.Debug(ctx, "cluster probe failed", "context", mo.conn.Name, "id", mo.conn.ID, "failures", mo.failures, "error", mo.cause(a.err))
		}
		if !mo.pause(ctx, a, ended, wait) {
			return
		}
	}
}

// pause publishes a and waits for the next round: the wait, or a poke. What
// the credential check does meanwhile is published as it happens.
func (mo *monitor) pause(ctx context.Context, a answer, ended time.Time, wait time.Duration) bool {
	next := time.NewTimer(wait)
	defer next.Stop()
	due := ended.Add(wait)
	for {
		if a.ok() {
			mo.checkCredentials(ctx)
		}
		mo.publish(a)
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
		case <-mo.link.wake:
			if mo.link.byUser.Swap(false) {
				mo.failures, mo.creds.failures, mo.creds.nextAt = 0, 0, time.Time{}
				return true
			}
			if soon := ended.Add(mo.t.spacing); soon.Before(due) {
				due = soon
				next.Reset(time.Until(soon))
			}
		}
	}
}

// round asks until there is an answer or no hope of one, and publishes that
// the cluster is unreachable as soon as it has been silent for too long,
// without giving up on the question.
func (mo *monitor) round(conn context.Context) answer {
	st, _ := mo.link.snapshot()
	fine := st.phase == phaseReady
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

	start := mo.link.now()
	answers := make(chan answer, 2)
	asked, open := 0, 0
	ask := func() {
		asked++
		open++
		go func() { answers <- mo.ask(ctx) }()
	}
	ask()
	again := time.NewTimer(silence / 2)
	defer again.Stop()
	silent := time.NewTimer(silence)
	defer silent.Stop()
	for {
		select {
		case <-conn.Done():
			return answer{err: conn.Err()}
		case a := <-answers:
			open--
			if a.ok() {
				return a
			}
			if mo.link.heardAt.Load() >= start {
				// A call got bytes while the probe did not: it is there.
				return answer{took: mo.slowest}
			}
			if open > 0 {
				continue
			}
			if fine && asked < 2 {
				again.Reset(mo.t.confirm)
				continue
			}
			return a
		case <-again.C:
			if asked < 2 {
				ask()
			}
		case <-silent.C:
			if ctx.Err() == nil && mo.link.heardAt.Load() < start {
				mo.publish(answer{err: context.DeadlineExceeded, sent: true})
			}
		}
	}
}

// patience is d, or as long as a cluster this slow needs.
func (mo *monitor) patience(d time.Duration) time.Duration {
	return max(d, min(3*mo.slowest, 2*mo.t.patient))
}

// ask puts the question once.
func (mo *monitor) ask(ctx context.Context) answer {
	if mo.anonymous == nil {
		return mo.get(ctx, mo.client)
	}
	a := mo.get(ctx, mo.anonymous)
	if !a.ok() && refusedAnonymous(a.err) {
		return answer{took: a.took}
	}
	a.sent = true
	return a
}

// refusedAnonymous: a server or proxy that demands a client certificate ends
// the TLS handshake of a request without one. It is there.
func refusedAnonymous(err error) bool {
	op, ok := errors.AsType[*net.OpError](err)
	return ok && op.Op == "remote error"
}

func (mo *monitor) get(ctx context.Context, client *http.Client) answer {
	mark := &probeMark{}
	return mo.getMarked(ctx, client, mark)
}

func (mo *monitor) getMarked(ctx context.Context, client *http.Client, mark *probeMark) answer {
	start := time.Now()
	ctx = context.WithValue(ctx, probeKey{}, mark)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mo.base.String(), nil)
	if err != nil {
		return answer{err: err}
	}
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
	// The plugin has no deadline; the request it is for does.
	mark := &probeMark{onSent: func() { time.AfterFunc(mo.t.patient, cancel) }}
	done := make(chan answer, 1)
	c.done, c.since, c.mark = done, time.Now(), mark
	go func() {
		defer cancel()
		a := mo.getMarked(sending, mo.client, mark)
		if sending.Err() != nil && ctx.Err() == nil && a.err != nil {
			a.err = context.DeadlineExceeded
		}
		done <- a
	}()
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
	mo.report(mo.state(a))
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
		return refuse(StatusError, ProblemUnreachable, mo.cause(a.err))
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
		return refuse(StatusError, ProblemUnreachable, mo.cause(c.last.err))
	}
	if p := mo.complaint(c.last.status); p != nil {
		return ready(p)
	}
	return ready(serverProblem(a.status))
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
func (mo *monitor) cause(err error) string {
	if u, ok := errors.AsType[*url.Error](err); ok {
		err = u.Err
	}
	at := mo.base.Host + ": "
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
	if t, ok := err.(net.Error); errors.Is(err, context.DeadlineExceeded) || ok && t.Timeout() {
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
