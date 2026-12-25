package server

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/Vilsol/slox"
	"github.com/gorilla/websocket"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/transport"
	"github.com/Vilsol/klados/internal/services"
)

// Options configures one server instance. The same server backs both
// deployment shapes: the hosted split (public addr, embedded SPA) and the
// desktop shell (loopback addr, webview pointed at the local URL).
type Options struct {
	// Addr to bind, e.g. ":8080". Empty binds 127.0.0.1:0 (desktop mode).
	Addr string
	// Assets is the built SPA (frontend/dist). Nil disables static serving
	// (dev mode, where Vite serves the frontend).
	Assets fs.FS
	// AllowedOrigins for CORS/WS upgrades. Same-origin requests always pass;
	// list the Vite dev origin here during development. "*" allows all.
	AllowedOrigins []string
	Capabilities   Capabilities
	// TLSCertFile/TLSKeyFile enable HTTPS. Browsers only negotiate HTTP/2
	// over TLS (ALPN), so this is what unlocks h2 for browser clients;
	// without it they fall back to HTTP/1.1 (which the app handles fine —
	// the frontend multiplexes all event subscriptions over one stream).
	TLSCertFile string
	TLSKeyFile  string
	// Desktop provides native integrations (dialogs, OS windows). Nil in
	// server mode.
	Desktop Desktop
	// DevServerURL, when set (wails3 dev exports FRONTEND_DEVSERVER_URL),
	// reverse-proxies non-API requests to the Vite dev server instead of
	// serving Assets — hot reload with the API staying same-origin.
	DevServerURL string
	// LoopbackOnly rejects every request whose Host is not 127.0.0.1 or
	// localhost on the bound port. Origin alone cannot stop DNS rebinding,
	// where Origin and Host both carry the attacker's domain.
	LoopbackOnly bool
	// KnownHostsOnly rejects every request whose Host is a name other than
	// localhost and the hosts of AllowedOrigins. Another site can point a name
	// of its own here, but neither an address nor localhost.
	KnownHostsOnly bool
	// AllowedHosts are more names to answer to, without port. With any of them it is
	// KnownHostsOnly.
	AllowedHosts []string
	// AuthToken, when set, is required on every request: as the TokenParam
	// query parameter on a window's first load, which stores it in a cookie,
	// or as that cookie on everything after.
	AuthToken string
}

// TokenParam is the query parameter a desktop window's URL carries AuthToken in.
const TokenParam = "token"

// Deps carries the service singletons the handlers adapt.
type Deps struct {
	App           *services.AppService
	Cluster       *services.ClusterService
	Config        *services.ConfigService
	Resource      *services.ResourceService
	Schema        *services.SchemaService
	Log           *services.LogService
	Exec          *services.ExecService
	PortForward   *services.PortForwardService
	VolumeBrowser *services.VolumeBrowserService
	Drain         *services.DrainService
	Metrics       *services.MetricsService
	Plugin        *services.PluginService
	Helm          *services.HelmService
	// Nil leaves the realtime Session without views and object watches.
	Realtime *Realtime
	// The panel manager (docs/PLUGIN_UI.md task T11) behind its gate
	// (GatePanels), for the Session and for a client in process. Nil until it
	// exists: the Session then has no "panels" feature. Tests set a scripted
	// one (realtimetest.Panels).
	Panels *PanelGate
	// Behind Panels, for Shutdown.
	panels *panel.Manager
}

type Server struct {
	hub  *Hub
	deps Deps
	opts Options
	ctx  context.Context

	httpSrv *http.Server
	port    int
	// closing ends with Stop, and with it the event streams, which end by nothing
	// else: Stop would wait for them.
	closing context.Context
	close   context.CancelFunc
}

func New(ctx context.Context, hub *Hub, deps Deps, opts Options) *Server {
	s := &Server{hub: hub, deps: deps, opts: opts, ctx: ctx}
	s.closing, s.close = context.WithCancel(context.WithoutCancel(ctx))
	return s
}

func (s *Server) Port() int { return s.port }

func (s *Server) Start(ctx context.Context) error {
	addr := s.opts.Addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	useTLS := s.opts.TLSCertFile != "" || s.opts.TLSKeyFile != ""
	if useTLS { // half a pair is no reason to serve without
		if _, err := tls.LoadX509KeyPair(s.opts.TLSCertFile, s.opts.TLSKeyFile); err != nil {
			return fmt.Errorf("TLS certificate and key: %w", err)
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", addr, err)
	}
	s.port = ln.Addr().(*net.TCPAddr).Port

	mux := http.NewServeMux()
	s.registerConnect(mux)
	s.registerStreams(mux)
	s.registerStatic(mux)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	// The page's console (main.ts), and what it did not catch.
	mux.HandleFunc("POST /log", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		var level slog.Level // info, whatever else it says
		_ = level.UnmarshalText([]byte(r.URL.Query().Get("level")))
		slox.From(s.ctx).Log(s.ctx, level, "frontend", "msg", string(body))
		w.WriteHeader(http.StatusNoContent)
	})

	handler := s.contained(s.cors(mux))
	if s.opts.AuthToken != "" {
		handler = s.requireToken(handler)
	}
	if s.opts.LoopbackOnly {
		handler = s.loopbackOnly(handler)
	}
	if s.opts.KnownHostsOnly || len(s.opts.AllowedHosts) > 0 {
		handler = s.knownHostsOnly(handler)
	}
	if useTLS {
		// net/http enables HTTP/2 automatically on TLS listeners (ALPN).
		s.httpSrv = &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
		}
	} else {
		// h2c lets proxies that terminate TLS upstream (or curl-style
		// clients) speak HTTP/2 without TLS at this hop. Browsers never do
		// h2c and use HTTP/1.1 here.
		h2s := &http2.Server{IdleTimeout: 5 * time.Minute}
		s.httpSrv = &http.Server{
			Handler:           h2c.NewHandler(handler, h2s),
			ReadHeaderTimeout: 10 * time.Second,
		}
	}

	slox.Info(s.ctx, "server started", "addr", ln.Addr().String(), "tls", useTLS)

	go func() {
		var err error
		if useTLS {
			err = s.httpSrv.ServeTLS(ln, s.opts.TLSCertFile, s.opts.TLSKeyFile)
		} else {
			err = s.httpSrv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slox.Error(s.ctx, "server error", "error", err)
		}
	}()
	go func() {
		<-ctx.Done()
		_ = s.Stop()
	}()
	// Not on the goroutine that panicked: that may hold a lock of the hub.
	caught.OnPanic(func(where string) { go s.hub.Emit("app:failed", where) })
	return nil
}

func (s *Server) Stop() error {
	if s.httpSrv == nil {
		return nil
	}
	caught.OnPanic(nil)
	s.close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.httpSrv.Shutdown(shutdownCtx); !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return s.httpSrv.Close()
}

func (s *Server) registerConnect(mux *http.ServeMux) {
	server := s.connectServer()
	connecthttp.Mount(transport.WithoutRealtime(mux), server, connecthttp.WithReadMaxBytes(0))
	transport.Mount(mux, server, s.opts.AllowedOrigins)
}

func (s *Server) connectServer() *connect.Server {
	var interceptors []connect.ServerInterceptor
	if s.deps.App != nil {
		interceptors = append(interceptors, clusterInterceptor(s.deps.App))
	}
	server := connect.NewServer(interceptors...)
	kladosv1connect.RegisterEventServiceHandler(server, NewEventHandler(s.closing, s.hub))
	kladosv1connect.RegisterAppServiceHandler(server, NewAppHandler(s.deps.App, s.opts.Capabilities, s.opts.Desktop))
	kladosv1connect.RegisterWindowServiceHandler(server, NewWindowHandler(s.opts.Desktop))
	kladosv1connect.RegisterClusterServiceHandler(server, NewClusterHandler(s.deps.Cluster))
	kladosv1connect.RegisterConfigServiceHandler(server, NewConfigHandler(s.deps.Config))
	kladosv1connect.RegisterResourceServiceHandler(server, NewResourceHandler(s.deps.Resource))
	kladosv1connect.RegisterLogServiceHandler(server, NewLogHandler(s.deps.Log))
	kladosv1connect.RegisterExecServiceHandler(server, NewExecHandler(s.deps.Exec))
	kladosv1connect.RegisterPortForwardServiceHandler(server, NewPortForwardHandler(s.deps.PortForward, s.opts.Capabilities.PortForwarding))
	kladosv1connect.RegisterVolumeBrowserServiceHandler(server, NewVolumeBrowserHandler(s.deps.VolumeBrowser))
	kladosv1connect.RegisterDrainServiceHandler(server, NewDrainHandler(s.deps.Drain))
	kladosv1connect.RegisterMetricsServiceHandler(server, NewMetricsHandler(s.deps.Metrics))
	kladosv1connect.RegisterPluginServiceHandler(server, NewPluginHandler(s.deps.Plugin, s.deps.panels))
	backend := realtime.Backend{Topics: hubTopics{s.hub}}
	if s.deps.Realtime != nil {
		backend = s.deps.Realtime.Backend(backend.Topics)
		if s.deps.Plugin != nil {
			backend.ObjectStreams = pluginStreams{svc: s.deps.Plugin}
		}
	}
	if s.deps.Panels != nil {
		backend.Panels = s.deps.Panels
	}
	kladosv1connect.RegisterRealtimeServiceHandler(server, session.NewHandler(s.ctx, backend, session.DefaultConfig()))
	return server
}

// contextIDs resolves context references for the paths that carry one
// outside a request's context field.
func (s *Server) contextIDs() contextIDs {
	if s.deps.App == nil {
		return nil
	}
	return s.deps.App.ContextID
}

// streamRequestSize bounds a message of the browser: what somebody pastes into a
// shell comes in one.
const streamRequestSize = 16 << 20

func (s *Server) registerStreams(mux *http.ServeMux) {
	upgrader := websocket.Upgrader{
		ReadBufferSize:    4096,
		WriteBufferSize:   4096,
		EnableCompression: true,
		CheckOrigin:       func(r *http.Request) bool { return s.originAllowed(r) },
	}

	mux.HandleFunc("GET /ws/logs/{streamID}", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetReadLimit(streamRequestSize)
		if streamer := s.deps.App.LogStreamer(); streamer != nil {
			streamer.HandleConn(r.PathValue("streamID"), conn)
		}
	})

	mux.HandleFunc("GET /ws/podlogs", func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r, nil); err == nil {
			defer conn.Close()
			s.servePodLogs(conn)
		}
	})

	mux.HandleFunc("GET /ws/events", func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r, nil); err == nil {
			defer conn.Close()
			s.serveEvents(conn)
		}
	})

	mux.HandleFunc("GET /ws/manifest", func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r, nil); err == nil {
			defer conn.Close()
			s.serveManifest(conn)
		}
	})

	mux.HandleFunc("GET /ws/yaml", func(w http.ResponseWriter, r *http.Request) {
		if conn, err := upgrader.Upgrade(w, r, nil); err == nil {
			defer conn.Close()
			s.serveText(conn)
		}
	})

	withLogs := func(handle func(http.ResponseWriter, *http.Request, logOpener)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			streamer := s.deps.App.LogStreamer()
			if streamer == nil {
				http.Error(w, "log streaming unavailable", http.StatusServiceUnavailable)
				return
			}
			handle(w, r, streamer)
		}
	}
	mux.HandleFunc("GET /download/logs", withLogs(s.downloadLogs))
	mux.HandleFunc("POST /save/logs", withLogs(func(w http.ResponseWriter, r *http.Request, src logOpener) {
		s.saveLogs(w, r, src, s.opts.Desktop)
	}))
	mux.HandleFunc("POST /save/text", func(w http.ResponseWriter, r *http.Request) {
		s.saveText(w, r, s.opts.Desktop)
	})

	var views realtime.Views
	if s.deps.Realtime != nil {
		views = s.deps.Realtime.Views
	}
	export := NewViewExport(s.ctx, views, s.opts.Desktop)
	mux.HandleFunc("GET /download/view", export.Download)
	mux.HandleFunc("POST /save/view", export.Save)
	mux.Handle("POST /bulk/{op}", NewBulkHandler(services.NewBulkForApp(s.deps.App), s.contextIDs()))

	mux.HandleFunc("GET /ws/exec/{sessionID}", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetReadLimit(streamRequestSize)
		if mgr := s.deps.App.ExecManager(); mgr != nil {
			mgr.HandleConn(r.PathValue("sessionID"), conn)
		}
	})

	// Plugin JS modules, dynamically import()ed by the frontend: only those of a
	// plugin that the user trusts with the whole of klados.
	mux.HandleFunc("GET /plugins/{name}/{file...}", func(w http.ResponseWriter, r *http.Request) {
		var dir string
		ok := false
		if s.deps.Plugin != nil {
			dir, ok = s.deps.Plugin.ComponentsDir(r.PathValue("name"))
		}
		file := r.PathValue("file")
		// It is not in what the user trusts (plugin.ComponentsDigest), and macOS and
		// Windows find it by any case.
		unseen := func(folder string) bool { return strings.EqualFold(folder, "node_modules") }
		if !ok || slices.ContainsFunc(strings.Split(file, "/"), unseen) {
			http.NotFound(w, r)
			return
		}
		switch ext := path.Ext(file); {
		case plugin.IsScript(file):
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		case ext == ".map":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		case strings.Contains(mime.TypeByExtension(ext), "script"):
			// The trust is in what IsScript finds.
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		// Opened by itself, as a link can, a page or an SVG of a plugin would run
		// its scripts in klados' origin. Imports and images do not look at this.
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFileFS(w, r, os.DirFS(dir), file)
	})
}

func (s *Server) registerStatic(mux *http.ServeMux) {
	if s.opts.DevServerURL != "" {
		target, err := url.Parse(s.opts.DevServerURL)
		if err != nil {
			slox.Error(s.ctx, "invalid dev server url", "url", s.opts.DevServerURL, "error", err)
			return
		}
		// Everything that isn't an API route goes to Vite — including its
		// HMR websocket, which httputil.ReverseProxy upgrades transparently.
		proxy := httputil.NewSingleHostReverseProxy(target)
		mux.Handle("/", proxy)
		slox.Info(s.ctx, "proxying frontend to dev server", "url", s.opts.DevServerURL)
		return
	}
	if s.opts.Assets == nil {
		return
	}
	fileServer := http.FileServerFS(s.opts.Assets)
	// Registered without a method so it stays strictly less specific than the
	// Connect service patterns ("/klados.v1.X/"), which ServeMux requires.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// In a frame of another site a user would click in klados unseen.
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(s.opts.Assets, p); err == nil {
				if strings.HasPrefix(p, "assets/") { // Vite names them by their content
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		// SPA fallback: any unknown extension-less path serves index.html so
		// client-side routes deep-link correctly.
		if path.Ext(p) != "" {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileServer.ServeHTTP(w, r2)
	})
}

func (s *Server) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // non-browser or same-origin fetch without Origin
	}
	host := r.Host
	if strings.EqualFold(strings.TrimPrefix(strings.TrimPrefix(origin, "http://"), "https://"), host) {
		return true
	}
	for _, allowed := range s.opts.AllowedOrigins {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

func (s *Server) loopbackOnly(next http.Handler) http.Handler {
	allowed := []string{fmt.Sprintf("127.0.0.1:%d", s.port), fmt.Sprintf("localhost:%d", s.port)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.ContainsFunc(allowed, func(h string) bool { return strings.EqualFold(h, r.Host) }) {
			slox.Warn(s.ctx, "rejected request for foreign host", "host", r.Host, "path", r.URL.Path)
			http.Error(w, "host not allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) knownHostsOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostKnown(r.Host) {
			slox.Warn(s.ctx, "rejected request for unknown host", "host", r.Host, "path", r.URL.Path)
			http.Error(w, "host not allowed: klados does not answer to this name; name the address of a proxy with --allowed-origin, or another name of this klados with --allowed-host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostKnown(hostport string) bool {
	host := (&url.URL{Host: hostport}).Hostname()
	is := func(name string) bool { return strings.EqualFold(name, host) }
	if net.ParseIP(host) != nil || is("localhost") || slices.ContainsFunc(s.opts.AllowedHosts, is) {
		return true
	}
	return slices.ContainsFunc(s.opts.AllowedOrigins, func(allowed string) bool {
		if allowed == "*" {
			return true
		}
		u, err := url.Parse(allowed)
		return err == nil && u.Hostname() != "" && is(u.Hostname())
	})
}

// requireToken keys the cookie by port because cookies ignore ports, and two
// running instances share a cookie jar on some webview backends.
func (s *Server) requireToken(next http.Handler) http.Handler {
	name := fmt.Sprintf("klados_token_%d", s.port)
	valid := func(v string) bool {
		return subtle.ConstantTimeCompare([]byte(v), []byte(s.opts.AuthToken)) == 1
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if valid(r.URL.Query().Get(TokenParam)) {
			http.SetCookie(w, &http.Cookie{
				Name:     name,
				Value:    s.opts.AuthToken,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			// The window's address goes on without it: WebKit shows that above every
			// question of the page.
			q := r.URL.Query()
			q.Del(TokenParam)
			to := *r.URL
			to.RawQuery = q.Encode()
			http.Redirect(w, r, to.RequestURI(), http.StatusSeeOther)
			return
		}
		if c, err := r.Cookie(name); err == nil && valid(c.Value) {
			next.ServeHTTP(w, r)
			return
		}
		slox.Warn(s.ctx, "rejected request without auth token", "path", r.URL.Path)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

// cors handles preflights and reflects allowed origins so a cross-origin dev
// frontend (Vite) can call Connect endpoints and POST /log.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && s.originAllowed(r) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Connect-Protocol-Version, Connect-Timeout-Ms, Accept-Encoding")
				w.Header().Set("Access-Control-Expose-Headers", "Connect-Protocol-Version")
				w.Header().Set("Access-Control-Max-Age", "86400")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		} else if origin != "" && !s.originAllowed(r) {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// contained logs a panic of a request as klados does, since net/http would log its
// value, which may quote an object. The connection ends.
func (s *Server) contained(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				if p != any(http.ErrAbortHandler) {
					caught.Log(s.ctx, "answering a request", p)
				}
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
