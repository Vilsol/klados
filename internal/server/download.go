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

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/logs"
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

func (s *Server) downloadLogs(w http.ResponseWriter, r *http.Request, src logOpener) {
	req, err := parseLogRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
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
	req, err := parseLogRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.saveAs(w, r, desktop, req.filename(), func() (io.ReadCloser, error) {
		return src.OpenLogs(r.Context(), req.ctxName, req.ns, req.pod, req.opts)
	})
}

func (s *Server) saveText(w http.ResponseWriter, r *http.Request, desktop Desktop) {
	if desktop == nil {
		http.Error(w, errDesktopOnly.Error(), http.StatusNotImplemented)
		return
	}
	s.saveAs(w, r, desktop, filepath.Base(r.URL.Query().Get("filename")), func() (io.ReadCloser, error) {
		return r.Body, nil
	})
}

// saveAs asks where to save, then writes open's content there, removing the
// file again if the content cannot be read in full.
func (s *Server) saveAs(w http.ResponseWriter, r *http.Request, desktop Desktop, suggestedName string, open func() (io.ReadCloser, error)) {
	path, err := desktop.SaveFile(suggestedName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	rc, err := open()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer rc.Close()

	f, err := os.Create(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, copyErr := io.Copy(f, rc)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		_ = os.Remove(path)
		slox.Warn(s.ctx, "saving file failed", "path", path, "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"path": path})
}
