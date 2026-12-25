package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	"google.golang.org/protobuf/encoding/protojson"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/export"
)

// Log downloads stream server side instead of through the live-view socket:
// the browser saves GET /download/logs as an attachment, and the desktop app,
// whose webview cannot save downloads, POSTs to /save/* so the server asks
// where to save via a native dialog and writes the file itself.

type logOpener interface {
	OpenLogs(ctx context.Context, ctxName, ns, podName string, opts logs.LogOptions) (io.ReadCloser, error)
}

type logRequest struct {
	ctxName string
	ns      string
	pod     string
	opts    logs.LogOptions
}

func parseLogRequest(r *http.Request) (logRequest, error) {
	q := r.URL.Query()
	req := logRequest{
		ctxName: q.Get("context"),
		ns:      q.Get("namespace"),
		pod:     q.Get("pod"),
		opts: logs.LogOptions{
			Container:  q.Get("container"),
			Previous:   q.Get("previous") == "true",
			Timestamps: q.Get("timestamps") == "true",
		},
	}
	if req.ctxName == "" || req.ns == "" || req.pod == "" {
		return req, errors.New("context, namespace and pod are required")
	}
	return req, nil
}

func (req logRequest) filename() string {
	container := req.opts.Container
	if container == "" {
		container = "all"
	}
	return fmt.Sprintf("%s-%s-%s.log", req.ns, req.pod, container)
}

// logRequest parses a log download's query and resolves its context to the
// id; ok is false when it has already answered the request.
func (s *Server) logRequest(w http.ResponseWriter, r *http.Request) (logRequest, bool) {
	req, err := parseLogRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return req, false
	}
	id, ok := s.contextIDs().resolve(req.ctxName)
	if !ok {
		http.Error(w, contextNotLoaded(req.ctxName), http.StatusNotFound)
		return req, false
	}
	req.ctxName = id
	return req, true
}

func (s *Server) downloadLogs(w http.ResponseWriter, r *http.Request, src logOpener) {
	req, ok := s.logRequest(w, r)
	if !ok {
		return
	}
	rc, err := src.OpenLogs(r.Context(), req.ctxName, req.ns, req.pod, req.opts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": req.filename()}))
	if _, err := io.Copy(w, rc); err != nil {
		slox.Warn(s.ctx, "log download interrupted", "pod", req.pod, "container", req.opts.Container, "error", err)
		// Drop the connection without the final chunk so the browser marks
		// the download failed instead of saving a truncated file as complete.
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) saveLogs(w http.ResponseWriter, r *http.Request, src logOpener, desktop Desktop) {
	if desktop == nil {
		http.Error(w, errDesktopOnly.Error(), http.StatusNotImplemented)
		return
	}
	req, ok := s.logRequest(w, r)
	if !ok {
		return
	}
	if path, ok := saveAs(s.ctx, w, desktop, req.filename(), func() (io.ReadCloser, error) {
		return src.OpenLogs(r.Context(), req.ctxName, req.ns, req.pod, req.opts)
	}); ok {
		writeSaved(w, map[string]any{"path": path})
	}
}

func (s *Server) saveText(w http.ResponseWriter, r *http.Request, desktop Desktop) {
	if desktop == nil {
		http.Error(w, errDesktopOnly.Error(), http.StatusNotImplemented)
		return
	}
	if path, ok := saveAs(s.ctx, w, desktop, filepath.Base(r.URL.Query().Get("filename")), func() (io.ReadCloser, error) {
		return r.Body, nil
	}); ok {
		writeSaved(w, map[string]any{"path": path})
	}
}

// saveAs asks where to save, then writes open's content there, removing the
// file again if the content cannot be read in full. ok is false when it has
// already answered the request (cancelled or failed).
func saveAs(ctx context.Context, w http.ResponseWriter, desktop Desktop, suggestedName string, open func() (io.ReadCloser, error)) (string, bool) {
	path, err := desktop.SaveFile(suggestedName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return "", false
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent)
		return "", false
	}
	rc, err := open()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return "", false
	}
	defer rc.Close()

	f, err := os.Create(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return "", false
	}
	_, copyErr := io.Copy(f, rc)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		_ = os.Remove(path)
		slox.Warn(ctx, "saving file failed", "path", path, "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return "", false
	}
	return path, true
}

func writeSaved(w http.ResponseWriter, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// ViewExport serves every object of a realtime view query from the server-side
// cache: GET /download/view streams an attachment, POST /save/view writes the
// file chosen in the desktop save dialog. Objects are the stored, stripped
// ones, without klados-injected fields; Secret and ConfigMap binary values
// are blanked, and the objects that had any are counted.
type ViewExport struct {
	ctx     context.Context
	views   realtime.Views
	desktop Desktop
	// The wait for the View to finish syncing and loading details ends
	// after Timeout without progress (rows or details), and after MaxWait
	// in all.
	Timeout time.Duration
	MaxWait time.Duration
}

const (
	exportStateHeader   = "X-Klados-Export-State"
	exportSkippedHeader = "X-Klados-Export-Skipped"
	// Objects written as metadata only (a final metadata step, or details
	// that could not load), and why details did not load.
	exportPartialHeader = "X-Klados-Export-Partial"
	exportDetailsHeader = "X-Klados-Export-Details"
	// Objects written with blanked values (realtime.Redacted).
	exportRedactedHeader = "X-Klados-Export-Redacted"
)

func NewViewExport(ctx context.Context, views realtime.Views, desktop Desktop) *ViewExport {
	return &ViewExport{ctx: ctx, views: views, desktop: desktop, Timeout: 30 * time.Second, MaxWait: 10 * time.Minute}
}

type exportRequest struct {
	format string
	query  *kladosv1.ViewQuery
}

func parseExportRequest(r *http.Request) (exportRequest, error) {
	q := r.URL.Query()
	req := exportRequest{format: q.Get("format"), query: &kladosv1.ViewQuery{}}
	if req.format != "yaml" && req.format != "json" {
		return req, errors.New("format must be yaml or json")
	}
	if err := protojson.Unmarshal([]byte(q.Get("query")), req.query); err != nil {
		return req, fmt.Errorf("invalid query: %w", err)
	}
	if req.query.GetContext() == "" || req.query.GetGvr() == "" {
		return req, errors.New("query.context and query.gvr are required")
	}
	return req, nil
}

func (req exportRequest) filename() string {
	return export.FileName(req.query.GetGvr(), req.format)
}

func (req exportRequest) contentType() string {
	if req.format == "json" {
		return "application/json"
	}
	return "application/yaml"
}

// exportQuery mirrors session.toQuery, which is unexported.
func exportQuery(q *kladosv1.ViewQuery) realtime.Query {
	out := realtime.Query{
		Scope: realtime.Scope{
			Context:       q.GetContext(),
			GVR:           q.GetGvr(),
			Namespaces:    q.GetNamespaces(),
			FieldSelector: q.GetFieldSelector(),
		},
		Filter: realtime.Filter{CEL: q.GetFilter().GetCel()},
		Sort:   realtime.Sort{ColumnID: q.GetSort().GetColumnId(), Descending: q.GetSort().GetDescending()},
	}
	for _, t := range q.GetFilter().GetTerms() {
		out.Filter.Terms = append(out.Filter.Terms, realtime.FilterTerm{
			Field:   realtime.FilterField(t.GetField()),
			Value:   t.GetValue(),
			Negated: t.GetNegated(),
			Key:     t.GetKey(),
			Values:  t.GetValues(),
		})
	}
	return out
}

func exportCode(st realtime.Status, err error) int {
	switch {
	case errors.Is(err, export.ErrNotLoaded):
		return http.StatusGatewayTimeout
	case realtime.CodeOf(err) == realtime.CodeInvalidArgument:
		return http.StatusBadRequest
	}
	switch st.State {
	case realtime.StateForbidden:
		return http.StatusForbidden
	case realtime.StateUnsupported:
		return http.StatusNotFound
	case realtime.StateInvalidQuery:
		return http.StatusBadRequest
	case realtime.StateTooLarge:
		return http.StatusServiceUnavailable
	case realtime.StateError:
		return http.StatusBadGateway
	}
	return http.StatusInternalServerError
}

func stateName(s realtime.SourceState) string {
	return strings.TrimPrefix(kladosv1.SourceState(s).String(), "SOURCE_STATE_")
}

// open acquires the View and waits for it to settle. A nil View means it has
// already answered the request.
func (e *ViewExport) open(w http.ResponseWriter, r *http.Request, req exportRequest) (realtime.View, func()) {
	if e.views == nil {
		http.Error(w, "realtime engine not available", http.StatusServiceUnavailable)
		return nil, nil
	}
	slox.Debug(e.ctx, "rt.view.upgrade", "reason", "export", "context", req.query.GetContext(), "gvr", req.query.GetGvr())
	view, release, st, err := export.Export{Views: e.views, Timeout: e.Timeout, MaxWait: e.MaxWait}.Open(r.Context(), e.ctx, exportQuery(req.query))
	if err != nil {
		http.Error(w, err.Error(), exportCode(st, err))
		return nil, nil
	}
	if st.State == realtime.StatePartial || st.State == realtime.StateDisconnected {
		w.Header().Set(exportStateHeader, stateName(st.State))
	}
	if st.Details.State != realtime.StateUnspecified {
		w.Header().Set(exportDetailsHeader, stateName(st.Details.State))
	}
	return view, release
}

func (e *ViewExport) Download(w http.ResponseWriter, r *http.Request) {
	req, err := parseExportRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	view, release := e.open(w, r, req)
	if view == nil {
		return
	}
	defer release()

	w.Header().Set("Content-Type", req.contentType())
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": req.filename()}))
	w.Header().Set("Trailer", exportSkippedHeader+", "+exportPartialHeader+", "+exportRedactedHeader)
	n, err := export.Write(w, view, req.format, req.query.GetGvr())
	if err != nil {
		slox.Warn(e.ctx, "view export interrupted", "gvr", req.query.GetGvr(), "error", err)
		panic(http.ErrAbortHandler)
	}
	w.Header().Set(exportSkippedHeader, strconv.Itoa(n.Skipped))
	w.Header().Set(exportPartialHeader, strconv.Itoa(n.Partial))
	w.Header().Set(exportRedactedHeader, strconv.Itoa(n.Redacted))
}

func (e *ViewExport) Save(w http.ResponseWriter, r *http.Request) {
	if e.desktop == nil {
		http.Error(w, errDesktopOnly.Error(), http.StatusNotImplemented)
		return
	}
	req, err := parseExportRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	view, release := e.open(w, r, req)
	if view == nil {
		return
	}
	defer release()

	var counts export.Counts
	var done chan struct{}
	path, ok := saveAs(e.ctx, w, e.desktop, req.filename(), func() (io.ReadCloser, error) {
		pr, pw := io.Pipe()
		done = make(chan struct{})
		go func() {
			defer close(done)
			n, err := caught.Do(e.ctx, "exporting a list", func() (export.Counts, error) {
				return export.Write(pw, view, req.format, req.query.GetGvr())
			})
			counts = n
			_ = pw.CloseWithError(err)
		}()
		return pr, nil
	})
	// saveAs closed the pipe, so the writer is finishing or failing.
	if done != nil {
		<-done
	}
	if !ok {
		return
	}
	res := map[string]any{"path": path, "skipped": counts.Skipped, "partial": counts.Partial, "redacted": counts.Redacted}
	if state := w.Header().Get(exportStateHeader); state != "" {
		res["state"] = state
	}
	if state := w.Header().Get(exportDetailsHeader); state != "" {
		res["details"] = state
	}
	writeSaved(w, res)
}
