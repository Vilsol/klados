package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/logs/logstest"
)

const multibyteLog = "line one → ✓\nline two 🚀\n"

var (
	testLogCtx = slox.Into(context.Background(), slog.Default())
	testServer = &Server{ctx: testLogCtx}
)

func testStreamer(t *testing.T, containers map[string]logstest.Container) *logs.Streamer {
	t.Helper()
	return logs.NewStreamer(logstest.Provider{Conn: logstest.Connection(t, containers)}, testLogCtx)
}

// splitChunks cuts s into two-byte chunks so most runes straddle a read.
func splitChunks(s string) [][]byte {
	var out [][]byte
	for b := []byte(s); len(b) > 0; {
		n := min(2, len(b))
		out = append(out, b[:n])
		b = b[n:]
	}
	return out
}

func logQuery(container string, extra url.Values) string {
	q := url.Values{
		"context":   {"ctx"},
		"namespace": {logstest.Namespace},
		"pod":       {logstest.Pod},
		"container": {container},
	}
	for k, v := range extra {
		q[k] = v
	}
	return q.Encode()
}

func TestDownloadLogs_StreamsCompleteAttachment(t *testing.T) {
	streamer := testStreamer(t, map[string]logstest.Container{"app": {Chunks: splitChunks(multibyteLog)}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testServer.downloadLogs(w, r, streamer)
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/download/logs?" + logQuery("app", nil))
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	testza.AssertNoError(t, err)

	testza.AssertEqual(t, http.StatusOK, resp.StatusCode)
	testza.AssertEqual(t, `attachment; filename=ns-pod-app.log`, resp.Header.Get("Content-Disposition"))
	testza.AssertEqual(t, multibyteLog, string(body))
}

func TestDownloadLogs_TruncatedUpstreamFailsTheDownload(t *testing.T) {
	streamer := testStreamer(t, map[string]logstest.Container{"app": {Chunks: [][]byte{[]byte("partial\n")}, Truncate: true}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		testServer.downloadLogs(w, r, streamer)
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/download/logs?" + logQuery("app", nil))
	if err == nil {
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
	}
	testza.AssertNotNil(t, err, "a truncated log must not look like a complete download")
}

func TestDownloadLogs_OpenErrorIsAnHTTPError(t *testing.T) {
	streamer := testStreamer(t, map[string]logstest.Container{"app": {}})
	rec := httptest.NewRecorder()
	testServer.downloadLogs(rec, httptest.NewRequest(http.MethodGet, "/download/logs?"+logQuery("app", nil), nil), streamer)

	testza.AssertEqual(t, http.StatusBadGateway, rec.Code)
	testza.AssertEqual(t, "", rec.Header().Get("Content-Disposition"))
}

func TestDownloadLogs_RequiresPod(t *testing.T) {
	rec := httptest.NewRecorder()
	testServer.downloadLogs(rec, httptest.NewRequest(http.MethodGet, "/download/logs?context=ctx", nil), testStreamer(t, nil))
	testza.AssertEqual(t, http.StatusBadRequest, rec.Code)
}

func TestSaveLogs_WritesChosenFile(t *testing.T) {
	streamer := testStreamer(t, map[string]logstest.Container{
		"app": {Chunks: [][]byte{[]byte("current\n")}, Previous: splitChunks(multibyteLog)},
	})
	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "chosen.log")}
	rec := httptest.NewRecorder()
	testServer.saveLogs(rec, httptest.NewRequest(http.MethodPost, "/save/logs?"+logQuery("app", url.Values{"previous": {"true"}}), nil), streamer, desktop)

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "ns-pod-app.log", desktop.suggested)
	var res struct{ Path string }
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	testza.AssertEqual(t, desktop.savePath, res.Path)
	got, err := os.ReadFile(desktop.savePath)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, multibyteLog, string(got))
}

func TestSaveLogs_AllContainers(t *testing.T) {
	streamer := testStreamer(t, map[string]logstest.Container{
		"a": {Chunks: [][]byte{[]byte("one\n")}},
		"b": {Chunks: [][]byte{[]byte("two\n")}},
	})
	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "all.log")}
	rec := httptest.NewRecorder()
	testServer.saveLogs(rec, httptest.NewRequest(http.MethodPost, "/save/logs?"+logQuery("", nil), nil), streamer, desktop)

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "ns-pod-all.log", desktop.suggested)
	got, err := os.ReadFile(desktop.savePath)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "[a] one\n[b] two\n", string(got))
}

func TestSaveLogs_TruncatedUpstreamLeavesNoFile(t *testing.T) {
	streamer := testStreamer(t, map[string]logstest.Container{"app": {Chunks: [][]byte{[]byte("partial\n")}, Truncate: true}})
	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "chosen.log")}
	rec := httptest.NewRecorder()
	testServer.saveLogs(rec, httptest.NewRequest(http.MethodPost, "/save/logs?"+logQuery("app", nil), nil), streamer, desktop)

	testza.AssertEqual(t, http.StatusInternalServerError, rec.Code)
	_, err := os.Stat(desktop.savePath)
	testza.AssertTrue(t, os.IsNotExist(err))
}

func TestSaveLogs_Cancelled(t *testing.T) {
	streamer := testStreamer(t, map[string]logstest.Container{"app": {Chunks: [][]byte{[]byte("x\n")}}})
	rec := httptest.NewRecorder()
	testServer.saveLogs(rec, httptest.NewRequest(http.MethodPost, "/save/logs?"+logQuery("app", nil), nil), streamer, &fakeDesktop{})
	testza.AssertEqual(t, http.StatusNoContent, rec.Code)
}

func TestSave_UnimplementedWithoutDesktop(t *testing.T) {
	rec := httptest.NewRecorder()
	testServer.saveLogs(rec, httptest.NewRequest(http.MethodPost, "/save/logs?"+logQuery("app", nil), nil), testStreamer(t, nil), nil)
	testza.AssertEqual(t, http.StatusNotImplemented, rec.Code)

	rec = httptest.NewRecorder()
	testServer.saveText(rec, httptest.NewRequest(http.MethodPost, "/save/text?filename=x.log", strings.NewReader("x")), nil)
	testza.AssertEqual(t, http.StatusNotImplemented, rec.Code)
}

func TestSaveText_WritesBody(t *testing.T) {
	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "visible.log")}
	rec := httptest.NewRecorder()
	testServer.saveText(rec, httptest.NewRequest(http.MethodPost, "/save/text?filename=ns-pod-app.log", strings.NewReader(multibyteLog)), desktop)

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "ns-pod-app.log", desktop.suggested)
	got, err := os.ReadFile(desktop.savePath)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, multibyteLog, string(got))
}
