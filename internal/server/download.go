package server

import (
	"bytes"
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
	"sigs.k8s.io/yaml"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/realtime"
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
	exportChunk         = 1000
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
	return fmt.Sprintf("%s-%s.%s", req.query.GetGvr(), time.Now().UTC().Format("2006-01-02T15-04-05"), req.format)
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
	view, release, err := e.views.Acquire(e.ctx, exportQuery(req.query))
	if err != nil {
		code := http.StatusInternalServerError
		if realtime.CodeOf(err) == realtime.CodeInvalidArgument {
			code = http.StatusBadRequest
		}
		http.Error(w, err.Error(), code)
		return nil, nil
	}
	// An export is demand for details (section 22.9).
	slox.Debug(e.ctx, "rt.view.upgrade", "reason", "export", "context", req.query.GetContext(), "gvr", req.query.GetGvr())
	view.Upgrade()
	st, err := e.settle(r.Context(), view)
	if err != nil {
		release()
		if loading(st.State) {
			http.Error(w, "view did not finish syncing: "+st.Message, http.StatusGatewayTimeout)
		} else {
			http.Error(w, fmt.Sprintf("the list's details are still loading (%d of %d objects of this kind pending)", st.Details.Pending, st.Details.Pending+st.Details.Loaded), http.StatusGatewayTimeout)
		}
		return nil, nil
	}
	code := 0
	switch st.State {
	case realtime.StateForbidden:
		code = http.StatusForbidden
	case realtime.StateUnsupported:
		code = http.StatusNotFound
	case realtime.StateInvalidQuery:
		code = http.StatusBadRequest
	case realtime.StateTooLarge:
		code = http.StatusServiceUnavailable
	case realtime.StateError:
		code = http.StatusBadGateway
	}
	if code != 0 {
		release()
		http.Error(w, st.Message, code)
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

func loading(s realtime.SourceState) bool {
	return s == realtime.StateSyncing || s == realtime.StateRelisting || s == realtime.StateUnspecified
}

// settle waits until the View has loaded and, when its rows are complete,
// its details are no longer pending or have stopped loading (Details.State:
// the export then holds metadata objects, counted).
func (e *ViewExport) settle(ctx context.Context, view realtime.View) (realtime.Status, error) {
	changed := make(chan struct{}, 1)
	cancel := view.Subscribe(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer cancel()
	idle := time.NewTimer(e.Timeout)
	defer idle.Stop()
	capped := time.NewTimer(e.MaxWait)
	defer capped.Stop()
	best := view.Status()
	for {
		st := view.Status()
		complete := st.State == realtime.StateLive || st.State == realtime.StatePartial || st.State == realtime.StatePolling
		detailsLoading := st.Details.Pending > 0 && st.Details.State == realtime.StateUnspecified
		if !loading(st.State) && !(complete && detailsLoading) {
			return st, nil
		}
		var moved bool
		if best, moved = advance(best, st); moved {
			idle.Reset(e.Timeout)
		}
		select {
		case <-changed:
		case <-idle.C:
			return st, context.DeadlineExceeded
		case <-capped.C:
			return st, context.DeadlineExceeded
		case <-ctx.Done():
			return st, ctx.Err()
		}
	}
}

// advance folds st into best, the marks of progress so far, and reports
// whether st is progress: another state, or a count past its mark (more
// synced, loaded or details loaded, fewer details pending). Counts going
// back and forth are not progress.
func advance(best, st realtime.Status) (realtime.Status, bool) {
	moved := st.State != best.State || st.Synced > best.Synced || st.Loaded > best.Loaded ||
		st.Details.Loaded > best.Details.Loaded || st.Details.Pending < best.Details.Pending
	best.State = st.State
	best.Synced = max(best.Synced, st.Synced)
	best.Loaded = max(best.Loaded, st.Loaded)
	best.Details.Loaded = max(best.Details.Loaded, st.Details.Loaded)
	best.Details.Pending = min(best.Details.Pending, st.Details.Pending)
	return best, moved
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
	n, err := writeExport(w, view, req.format, realtime.Redacted(req.query.GetGvr()))
	if err != nil {
		slox.Warn(e.ctx, "view export interrupted", "gvr", req.query.GetGvr(), "error", err)
		panic(http.ErrAbortHandler)
	}
	w.Header().Set(exportSkippedHeader, strconv.Itoa(n.skipped))
	w.Header().Set(exportPartialHeader, strconv.Itoa(n.partial))
	w.Header().Set(exportRedactedHeader, strconv.Itoa(n.redacted))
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

	var counts exportCounts
	var done chan struct{}
	path, ok := saveAs(e.ctx, w, e.desktop, req.filename(), func() (io.ReadCloser, error) {
		pr, pw := io.Pipe()
		done = make(chan struct{})
		go func() {
			defer close(done)
			n, err := writeExport(pw, view, req.format, realtime.Redacted(req.query.GetGvr()))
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
	res := map[string]any{"path": path, "skipped": counts.skipped, "partial": counts.partial, "redacted": counts.redacted}
	if state := w.Header().Get(exportStateHeader); state != "" {
		res["state"] = state
	}
	if state := w.Header().Get(exportDetailsHeader); state != "" {
		res["details"] = state
	}
	writeSaved(w, res)
}

type exportCounts struct {
	// Records without a stored object (rows-only Stores), left out.
	skipped int
	// Metadata-only Records, written as their metadata object.
	partial int
	// Objects written with a non-empty redacted field (its values blanked).
	redacted int
}

// hasRedactedValues reports whether object holds a key in one of the
// top-level fields whose values the Stores blank.
func hasRedactedValues(object []byte, fields []string) bool {
	var top map[string]json.RawMessage
	if json.Unmarshal(object, &top) != nil {
		return false
	}
	for _, f := range fields {
		var values map[string]json.RawMessage
		if raw, ok := top[f]; ok && json.Unmarshal(raw, &values) == nil && len(values) > 0 {
			return true
		}
	}
	return false
}

// writeExport writes view's objects in order, exportChunk keys per write.
// Records gone since Keys are dropped. redacted names the GVR's blanked
// fields (realtime.Redacted).
func writeExport(w io.Writer, view realtime.View, format string, redacted []string) (n exportCounts, err error) {
	keys, _, _ := view.Keys(0, 0)
	var buf bytes.Buffer
	written := 0
	if format == "json" {
		buf.WriteString("[")
	}
	for i, k := range keys {
		rec := view.Get(k.UID)
		if rec != nil && rec.Object != nil {
			if rec.MetadataOnly {
				n.partial++
			} else if len(redacted) > 0 && hasRedactedValues(rec.Object, redacted) {
				n.redacted++
			}
		}
		switch {
		case rec == nil:
		case rec.Object == nil:
			n.skipped++
		case format == "json":
			if written > 0 {
				buf.WriteString(",")
			}
			buf.WriteString("\n  ")
			if err := json.Indent(&buf, rec.Object, "  ", "  "); err != nil {
				return n, fmt.Errorf("object %s/%s: %w", k.Namespace, k.Name, err)
			}
			written++
		default:
			y, err := yaml.JSONToYAML(rec.Object)
			if err != nil {
				return n, fmt.Errorf("object %s/%s: %w", k.Namespace, k.Name, err)
			}
			if written > 0 {
				buf.WriteString("---\n")
			}
			buf.Write(y)
			written++
		}
		if (i+1)%exportChunk == 0 {
			if _, err := w.Write(buf.Bytes()); err != nil {
				return n, err
			}
			buf.Reset()
		}
	}
	if format == "json" {
		if written > 0 {
			buf.WriteString("\n")
		}
		buf.WriteString("]\n")
	}
	_, err = w.Write(buf.Bytes())
	return n, err
}
