package cluster

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/transport"
)

// pool is one generation of a connection's TCP connections. A link has its
// own pools instead of client-go's process-wide ones, so that all clients of
// a connection share one, a dead one can be replaced while the cluster is
// fine (a suspend, a VPN or a NAT change), and a disconnect closes them all.
type pool struct {
	rt http.RoundTripper
	// traced: rt is net/http's transport, which tells a request's trace of
	// every connection before it writes to it (wireTrace).
	traced bool
	*pooledConns
}

// pooledConns are the TCP connections of a pool. They must not refer to its
// transport: client-go stops watching a transport's certificate files once
// nothing refers to it, and the watcher itself refers to what dials.
type pooledConns struct {
	// readAt is when any of its connections last delivered something, in
	// Unix nanoseconds.
	readAt atomic.Int64

	mu     sync.Mutex
	conns  map[*pooledConn]struct{}
	closed bool
}

// pooledConn notes when the network last delivered something on it.
type pooledConn struct {
	net.Conn
	pool   *pooledConns
	readAt atomic.Int64
}

func (c *pooledConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		now := time.Now().UnixNano()
		c.readAt.Store(now)
		c.pool.readAt.Store(now)
	}
	return n, err
}

func (c *pooledConn) Close() error {
	c.pool.mu.Lock()
	delete(c.pool.conns, c)
	c.pool.mu.Unlock()
	return c.Conn.Close()
}

// newPool builds the bare transport of cfg, without its credentials wrappers
// (those are the clients'), the way client-go would. ctx ends dials.
func newPool(ctx context.Context, cfg *rest.Config) (*pool, error) {
	conns := &pooledConns{conns: map[*pooledConn]struct{}{}}
	p := &pool{pooledConns: conns}
	tc, err := cfg.TransportConfig()
	if err != nil {
		return nil, err
	}
	tc.WrapTransport, tc.UserAgent = nil, ""
	tc.Username, tc.Password, tc.BearerToken, tc.BearerTokenFile = "", "", "", ""
	tc.Impersonate = transport.ImpersonationConfig{}
	if tc.Transport != nil {
		p.rt = tc.Transport
		return p, nil
	}
	dial := (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	if tc.DialHolder != nil {
		// An exec plugin's: it closes its connections when it rotates a
		// client certificate.
		dial = tc.DialHolder.Dial
	}
	tc.DialHolder = &transport.DialHolder{Dial: func(dialCtx context.Context, network, address string) (net.Conn, error) {
		dialCtx, cancel := context.WithCancel(dialCtx)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		c, err := dial(dialCtx, network, address)
		if err != nil {
			return nil, err
		}
		return conns.add(c)
	}}
	if tc.Proxy == nil {
		// client-go's default, given as a function: it caches no transport
		// that has one, and a pool is not to be shared.
		tc.Proxy = http.ProxyFromEnvironment
	}
	p.traced = true
	p.rt, err = transport.New(tc)
	return p, err
}

func (p *pooledConns) add(c net.Conn) (net.Conn, error) {
	pc := &pooledConn{Conn: c, pool: p}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		_ = c.Close()
		return nil, net.ErrClosed
	}
	p.conns[pc] = struct{}{}
	return pc, nil
}

// close ends the pool's connections, whatever they carry.
func (p *pooledConns) close() {
	p.mu.Lock()
	p.closed = true
	conns := make([]*pooledConn, 0, len(p.conns))
	for c := range p.conns {
		conns = append(conns, c)
	}
	p.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (p *pooledConns) empty() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.conns) == 0
}

// pooledConnOf finds the pooledConn under a connection as net/http shows it.
func pooledConnOf(c net.Conn) *pooledConn {
	for c != nil {
		if pc, ok := c.(*pooledConn); ok {
			return pc
		}
		u, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			return nil
		}
		c = u.NetConn()
	}
	return nil
}
