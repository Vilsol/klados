package author

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
)

// Server is the preview in the browser: a page of klados' own (frontend/preview)
// draws the models with the web renderer. Nothing of the plugin but its models
// gets there.
type Server struct {
	page fs.FS
	load func() (*Preview, *plugin.Report, error)

	mu       sync.RWMutex
	preview  *Preview
	says     About
	revision int
	changed  chan struct{} // closed at the next Reload
}

// About is what the page shows around the panel.
type About struct {
	Revision  int          `json:"revision"`
	Name      string       `json:"name"`
	Version   string       `json:"version"`
	Problems  []ui.Problem `json:"problems"`
	Templates []Shown      `json:"templates"`
	States    []string     `json:"states"`
	// Error is why there is nothing to show.
	Error string `json:"error,omitempty"`
}

// NewServer makes the server of what load gives, now and at each Reload. page is
// the built page.
func NewServer(page fs.FS, load func() (*Preview, *plugin.Report, error)) (*Server, error) {
	if _, err := fs.Stat(page, "index.html"); err != nil {
		return nil, errors.New("this klados was built without its frontend, which draws the preview")
	}
	s := &Server{page: page, load: load, changed: make(chan struct{})}
	s.Reload()
	return s, nil
}

// Reload reads the plugin again and has every page look anew.
func (s *Server) Reload() {
	preview, report, err := s.load()
	says := About{Problems: []ui.Problem{}, Templates: []Shown{}, States: States}
	if report != nil {
		says.Name, says.Version, says.Problems = report.Name, report.Version, report.Problems
	}
	if err == nil {
		says.Templates, err = preview.Templates()
	}
	if err != nil {
		says.Error = err.Error()
	}
	s.mu.Lock()
	was := s.preview
	s.revision++
	says.Revision = s.revision
	s.preview, s.says = preview, says
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	if was != nil {
		was.Close()
	}
}

func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.preview != nil {
		s.preview.Close()
		s.preview = nil
	}
}

// Listen opens the address of a preview, which must be of this computer alone.
func Listen(ctx context.Context, addr string) (net.Listener, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%s is no address: %w", addr, err)
	}
	if host == "" || host == "localhost" {
		host = "127.0.0.1"
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("a preview is for this computer only: %s is not on loopback", host)
	}
	var lc net.ListenConfig
	return lc.Listen(ctx, "tcp", net.JoinHostPort(host, port))
}

const (
	maxRequest  = 16 << 20
	lookTimeout = 30 * time.Second
	policy      = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; worker-src 'self' blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

// Handler serves the page and what it asks, to pages of addr only: another site
// could point its own name here.
func (s *Server) Handler(addr net.Addr) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(s.page))
	mux.HandleFunc("GET /api/about", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		defer s.mu.RUnlock()
		answer(w, s.says, nil)
	})
	mux.HandleFunc("GET /api/changes", s.changes)
	mux.HandleFunc("POST /api/look", func(w http.ResponseWriter, r *http.Request) {
		var l Look
		s.with(w, r, &l, &l, func(ctx context.Context, p *Panel) (any, error) { return p.Print(ctx, l) })
	})
	mux.HandleFunc("POST /api/around", func(w http.ResponseWriter, r *http.Request) {
		var l Look
		s.with(w, r, &l, &l, func(_ context.Context, p *Panel) (any, error) {
			return p.Around(s.preview.plugin.Manifest.Permissions), nil
		})
	})
	mux.HandleFunc("POST /api/action", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Look
			Key string `json:"key"`
			UID string `json:"uid"`
			Row string `json:"row"`
		}
		s.with(w, r, &req, &req.Look, func(ctx context.Context, p *Panel) (any, error) { return p.Does(ctx, req.Key, req.UID, req.Row), nil })
	})
	mux.HandleFunc("POST /api/rows", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Look
			Query map[string]any `json:"query"`
			IDs   []string       `json:"ids"`
		}
		s.with(w, r, &req, &req.Look, func(ctx context.Context, p *Panel) (any, error) { return p.Rows(ctx, req.Query, req.IDs) })
	})
	mux.HandleFunc("POST /api/help", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			schema.Question
			Schema map[string]any `json:"schema"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest)).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		of := schema.New(req.Schema)
		answer(w, req.Of(&schema.Completer{Default: of}, of.LintValue), nil)
	})
	_, port, _ := net.SplitHostPort(addr.String())
	hosts := []string{addr.String(), "localhost:" + port}
	same := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.ContainsFunc(hosts, func(h string) bool { return strings.EqualFold(h, r.Host) }) {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		same.Handler(mux).ServeHTTP(w, r)
	})
}

func (s *Server) with(w http.ResponseWriter, r *http.Request, req any, l *Look, fn func(context.Context, *Panel) (any, error)) {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest)).Decode(req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), lookTimeout)
	defer cancel()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.preview == nil {
		answer(w, nil, errors.New(s.says.Error))
		return
	}
	var out any
	err := s.preview.With(ctx, *l, func(p *Panel) (err error) {
		out, err = fn(ctx, p)
		return err
	})
	answer(w, out, err)
}

func answer(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		v = map[string]string{"error": err.Error()}
	}
	_ = json.NewEncoder(w).Encode(v)
}

// changes tells a page of each Reload.
func (s *Server) changes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	out := http.NewResponseController(w)
	for {
		s.mu.RLock()
		revision, changed := s.revision, s.changed
		s.mu.RUnlock()
		if _, err := fmt.Fprintf(w, "data: %d\n\n", revision); err != nil || out.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		}
	}
}
