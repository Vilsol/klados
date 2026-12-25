// Package clustertest fakes the ways an API server can be out of reach, for
// tests: a proxy in front of a fake server that can refuse connections,
// accept them and never answer, or go silent on the ones it has.
package clustertest

import (
	"context"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// Outage is a proxy on loopback whose network can fail.
type Outage struct {
	t       testing.TB
	backend string
	addr    string

	mu     sync.Mutex
	ln     net.Listener
	silent bool
	// epoch counts the times the network forgot its connections.
	epoch int
	// speaks is closed when the network speaks again.
	speaks chan struct{}
	conns  map[net.Conn]struct{}
}

// Serve puts an Outage in front of h, served like an API server serves: over
// TLS and HTTP/2 (without TLS, client-go sends no credentials).
func Serve(t testing.TB, h http.Handler) *Outage { return ServeConns(t, h, nil) }

// ServeConns is Serve with an http.Server.ConnContext, for handlers that
// tell connections apart.
func ServeConns(t testing.TB, h http.Handler, conn func(context.Context, net.Conn) context.Context) *Outage {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ConnContext = conn
	srv.EnableHTTP2 = true
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	o := &Outage{t: t, backend: srv.Listener.Addr().String(), addr: ownAddr(), speaks: make(chan struct{}), conns: map[net.Conn]struct{}{}}
	close(o.speaks)
	o.listen()
	t.Cleanup(func() {
		o.Refuse()
		srv.CloseClientConnections()
		srv.Close()
	})
	return o
}

// ownAddr is on a loopback address of its own, where the system has more than
// one. While the network refuses connections its port is free: the server of a
// test in another process that got it would answer in place of the outage.
func ownAddr() string {
	if runtime.GOOS != "linux" {
		return "127.0.0.1:0"
	}
	return fmt.Sprintf("127.%d.%d.%d:0", 1+rand.IntN(254), rand.IntN(256), 1+rand.IntN(254))
}

// URL is the server's address, the same through every outage.
func (o *Outage) URL() string { return "https://" + o.addr }

func (o *Outage) listen() {
	ln, err := net.Listen("tcp", o.addr)
	testza.AssertNoError(o.t, err)
	o.addr = ln.Addr().String()
	o.mu.Lock()
	o.ln = ln
	o.mu.Unlock()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go o.proxy(ln, c)
		}
	}()
}

func (o *Outage) proxy(ln net.Listener, client net.Conn) {
	server, err := net.Dial("tcp", o.backend)
	if err != nil {
		_ = client.Close()
		return
	}
	o.mu.Lock()
	if o.ln != ln {
		// Refuse came between the accept and here, and did not see it.
		o.mu.Unlock()
		_, _ = client.Close(), server.Close()
		return
	}
	o.conns[client] = struct{}{}
	epoch := o.epoch
	o.mu.Unlock()
	go o.pipe(client, server, epoch, nil)
	o.pipe(server, client, epoch, func() {
		o.mu.Lock()
		delete(o.conns, client)
		o.mu.Unlock()
	})
}

// pipe copies what src sends to dst until src closes. While the network is
// silent it holds what it read, a close by the server included; closed, for
// the client's side, runs at once.
func (o *Outage) pipe(dst, src net.Conn, epoch int, closed func()) {
	held := make(chan []byte, 1024)
	go func() {
		defer close(held)
		defer src.Close()
		for {
			buf := make([]byte, 32<<10)
			n, err := src.Read(buf)
			if err != nil {
				if closed != nil {
					closed()
					_ = dst.Close()
				}
				return
			}
			held <- buf[:n]
		}
	}()
	defer dst.Close()
	for b := range held {
		o.passes()
		if o.forgot(epoch) {
			continue
		}
		if _, err := dst.Write(b); err != nil {
			_ = src.Close()
		}
	}
	o.passes()
}

func (o *Outage) forgot(epoch int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.epoch != epoch
}

// Forget makes the connections there are carry nothing more, without closing
// them, while new ones work: what a NAT or a VPN does over a suspend.
func (o *Outage) Forget() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.epoch++
}

// passes waits for the end of a silence.
func (o *Outage) passes() {
	o.mu.Lock()
	speaks := o.speaks
	o.mu.Unlock()
	<-speaks
}

// Silence keeps every connection, and accepts new ones, without passing a
// byte on.
func (o *Outage) Silence() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.silent {
		o.silent = true
		o.speaks = make(chan struct{})
	}
}

// Refuse drops every connection and refuses new ones.
func (o *Outage) Refuse() {
	o.mu.Lock()
	ln := o.ln
	o.ln = nil
	conns := make([]net.Conn, 0, len(o.conns))
	for c := range o.conns {
		conns = append(conns, c)
	}
	o.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	o.speak()
}

func (o *Outage) speak() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.silent {
		o.silent = false
		close(o.speaks)
	}
}

// Restore ends the outage; what silence held back is delivered.
func (o *Outage) Restore() {
	o.speak()
	o.mu.Lock()
	down := o.ln == nil
	o.mu.Unlock()
	if down {
		o.listen()
	}
}

// Connections is how many client connections are open.
func (o *Outage) Connections() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.conns)
}

// Kubeconfig writes a kubeconfig with one context per name, each of its own
// cluster at that URL, and returns its path. user is the YAML flow mapping
// of their user, "{}" for no credentials.
func Kubeconfig(t testing.TB, user string, urls map[string]string) string {
	t.Helper()
	out := "apiVersion: v1\nkind: Config\nusers:\n- name: user\n  user: " + user + "\nclusters:\n"
	for name, url := range urls {
		out += fmt.Sprintf("- name: %s\n  cluster: {server: %q, insecure-skip-tls-verify: true}\n", name, url)
	}
	out += "contexts:\n"
	for name := range urls {
		out += fmt.Sprintf("- name: %s\n  context: {cluster: %s, user: user}\n", name, name)
	}
	path := filepath.Join(t.TempDir(), "kubeconfig")
	testza.AssertNoError(t, os.WriteFile(path, []byte(out), 0o600))
	return path
}

// What a request for a shell or a port-forward wants its connection to become.
const (
	WebSocket = "websocket"
	SPDY      = "SPDY/3.1"
)

// OnUpgrade is a server, or a proxy, with an answer of its own for the requests that
// want to go on over protocol.
func OnUpgrade(protocol string, answer http.HandlerFunc, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == protocol {
			answer(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Without is a proxy that does not know protocol: it passes such a request on
// without what asks for it.
func Without(protocol string, next http.Handler) http.Handler {
	return OnUpgrade(protocol, func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		r.Header.Del("Upgrade")
		r.Header.Del("Connection")
		next.ServeHTTP(w, r)
	}, next)
}

// ForWebSockets is a proxy in front of h like an nginx that is set up for WebSockets
// alone: of any other request it leaves the Upgrade header out, as nginx does by default.
func ForWebSockets(t testing.TB, h http.Handler) http.Handler {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	at, err := url.Parse(srv.URL)
	testza.AssertNoError(t, err)
	return &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(at)
		if r.Out.Header.Get("Upgrade") != WebSocket {
			r.Out.Header.Del("Upgrade")
			r.Out.Header.Set("Connection", "close")
		}
	}}
}
