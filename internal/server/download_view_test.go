package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"google.golang.org/protobuf/encoding/protojson"
	"sigs.k8s.io/yaml"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

func exportURL(path, format string, q *kladosv1.ViewQuery) string {
	raw, _ := protojson.Marshal(q)
	return path + "?" + url.Values{"format": {format}, "query": {string(raw)}}.Encode()
}

func podsQuery(terms ...*kladosv1.FilterTerm) *kladosv1.ViewQuery {
	return &kladosv1.ViewQuery{Context: "c", Gvr: "core.v1.pods", Filter: &kladosv1.Filter{Terms: terms}, ColumnIds: []string{"name"}}
}

// refExport is a ViewExport over the reference Stores and Views, with a live
// cluster-wide pod Store holding objs ([uid, namespace, name, rv]).
func refExport(t *testing.T, objs ...[4]string) (*ViewExport, realtime.Store) {
	f := realtimetest.NewViewsFixture(t, func(_ *testing.T, deps realtimetest.ViewsDeps) realtime.Views {
		return realtimetest.NewRefViews(deps)
	})
	store, _ := f.Acquire(realtimetest.Key(""))
	f.Live(realtimetest.Key(""), objs...)
	return NewViewExport(testLogCtx, f.Views, nil), store
}

var exportPods = [][4]string{
	{"u1", "a", "web-2", "1"},
	{"u2", "a", "db", "1"},
	{"u3", "b", "web-1", "1"},
	{"u4", "a", "web-10", "1"},
	{"u5", "b", "cache", "1"},
}

func TestViewExport_FilteredJSONIsTheStoredObjectsInViewOrder(t *testing.T) {
	e, store := refExport(t, exportPods...)
	q := podsQuery(&kladosv1.FilterTerm{Field: kladosv1.FilterTerm_FIELD_NAME, Value: "web"})
	want := realtimetest.Expect(store, []string{"u1", "u2", "u3", "u4", "u5"}, exportQuery(q), nil)
	testza.AssertEqual(t, []string{"u1", "u4", "u3"}, want)

	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", q), nil))

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "application/json", rec.Header().Get("Content-Type"))
	testza.AssertTrue(t, regexp.MustCompile(`^attachment; filename=core\.v1\.pods-\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d\.json$`).MatchString(rec.Header().Get("Content-Disposition")), rec.Header().Get("Content-Disposition"))
	testza.AssertEqual(t, "", rec.Header().Get(exportStateHeader))
	testza.AssertEqual(t, "0", rec.Result().Trailer.Get(exportSkippedHeader))
	testza.AssertTrue(t, strings.HasPrefix(rec.Body.String(), "[\n  {\n    \""), "two-space indented array")

	var got []json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	testza.AssertLen(t, got, len(want))
	for i, uid := range want {
		var compact bytes.Buffer
		testza.AssertNoError(t, json.Compact(&compact, got[i]))
		testza.AssertEqual(t, string(store.Get(uid).Object.JSON()), compact.String(), uid)
	}
}

func TestViewExport_FiltersByCell(t *testing.T) {
	q := exportQuery(podsQuery(&kladosv1.FilterTerm{Field: kladosv1.FilterTerm_FIELD_CELL, Key: "Status", Values: []string{"Running"}}))
	testza.AssertEqual(t, []realtime.FilterTerm{{Field: realtime.FilterCell, Key: "Status", Values: []string{"Running"}}}, q.Filter.Terms)
}

func TestViewExport_FilteredYAML(t *testing.T) {
	e, store := refExport(t, exportPods...)
	q := podsQuery(&kladosv1.FilterTerm{Field: kladosv1.FilterTerm_FIELD_NAME, Value: "web"})

	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", q), nil))

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "application/yaml", rec.Header().Get("Content-Type"))
	testza.AssertContains(t, rec.Header().Get("Content-Disposition"), ".yaml")
	docs := strings.Split(rec.Body.String(), "---\n")
	testza.AssertLen(t, docs, 3)
	for i, uid := range []string{"u1", "u4", "u3"} {
		var got, stored any
		testza.AssertNoError(t, yaml.Unmarshal([]byte(docs[i]), &got))
		testza.AssertNoError(t, json.Unmarshal(store.Get(uid).Object.JSON(), &stored))
		testza.AssertEqual(t, stored, got, uid)
	}
}

func TestViewExport_SkipsRowsOnlyRecords(t *testing.T) {
	views := realtimetest.NewViews()
	rowsOnly := realtimetest.Rec("u2", "b", 0, 1)
	rowsOnly.Object = realtime.Packed{}
	views.View("core.v1.pods").Set(realtimetest.Rec("u1", "a", 0, 1), rowsOnly, realtimetest.Rec("u3", "c", 0, 1))
	e := NewViewExport(testLogCtx, views, nil)

	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "1", rec.Result().Trailer.Get(exportSkippedHeader))
	var got []map[string]map[string]string
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	testza.AssertLen(t, got, 2)
	testza.AssertEqual(t, "u1", got[0]["metadata"]["uid"])
	testza.AssertEqual(t, "u3", got[1]["metadata"]["uid"])
	testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"), "the View is released")
}

func TestViewExport_EmptyJSONIsAnEmptyArray(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("core.v1.pods").Set()
	rec := httptest.NewRecorder()
	NewViewExport(testLogCtx, views, nil).Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "[]\n", rec.Body.String())
}

func TestViewExport_StatusCodes(t *testing.T) {
	for state, code := range map[realtime.SourceState]int{
		realtime.StateForbidden:    http.StatusForbidden,
		realtime.StateUnsupported:  http.StatusNotFound,
		realtime.StateInvalidQuery: http.StatusBadRequest,
		realtime.StateTooLarge:     http.StatusServiceUnavailable,
	} {
		views := realtimetest.NewViews()
		views.View("core.v1.pods").SetStatus(realtime.Status{State: state, Message: "nope " + stateName(state)})
		rec := httptest.NewRecorder()
		NewViewExport(testLogCtx, views, nil).Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
		testza.AssertEqual(t, code, rec.Code, stateName(state))
		testza.AssertEqual(t, "nope "+stateName(state)+"\n", rec.Body.String())
		testza.AssertEqual(t, "", rec.Header().Get("Content-Disposition"))
		testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"))
	}
}

func TestViewExport_PartialIsExportedWithItsState(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("core.v1.pods").Set(realtimetest.Rec("u1", "a", 0, 1))
	views.View("core.v1.pods").SetStatus(realtime.Status{State: realtime.StatePartial, Message: "3 of 40 namespaces"})
	rec := httptest.NewRecorder()
	NewViewExport(testLogCtx, views, nil).Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "PARTIAL", rec.Header().Get(exportStateHeader))
	testza.AssertContains(t, rec.Body.String(), "uid: u1")
}

func TestViewExport_WaitsForSyncThenTimesOut(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("core.v1.pods")
	view.SetStatus(realtime.Status{State: realtime.StateSyncing, Message: "12 objects so far"})
	e := NewViewExport(testLogCtx, views, nil)
	e.Timeout = 50 * time.Millisecond

	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusGatewayTimeout, rec.Code)
	testza.AssertContains(t, rec.Body.String(), "12 objects so far")
	testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"))
	testza.AssertEqual(t, 0, view.Subscribers())

	e.Timeout = 5 * time.Second
	go func() {
		time.Sleep(20 * time.Millisecond)
		view.Set(realtimetest.Rec("u1", "a", 0, 1))
		view.SetStatus(realtime.Status{State: realtime.StateLive})
	}()
	rec = httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertContains(t, rec.Body.String(), "uid: u1")
}

func TestViewExport_BadRequests(t *testing.T) {
	e := NewViewExport(testLogCtx, realtimetest.NewViews(), nil)
	for name, target := range map[string]string{
		"no gvr":        exportURL("/download/view", "yaml", &kladosv1.ViewQuery{Context: "c"}),
		"no context":    exportURL("/download/view", "yaml", &kladosv1.ViewQuery{Gvr: "core.v1.pods"}),
		"bad format":    exportURL("/download/view", "xml", podsQuery()),
		"not protojson": "/download/view?format=yaml&query=%7Bnope",
	} {
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, target, nil))
		testza.AssertEqual(t, http.StatusBadRequest, rec.Code, name)
	}
}

func TestViewExport_NilViews(t *testing.T) {
	rec := httptest.NewRecorder()
	NewViewExport(testLogCtx, nil, nil).Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusServiceUnavailable, rec.Code)
	testza.AssertEqual(t, "realtime engine not available\n", rec.Body.String())

	rec = httptest.NewRecorder()
	NewViewExport(testLogCtx, nil, &fakeDesktop{}).Save(rec, httptest.NewRequest(http.MethodPost, exportURL("/save/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusServiceUnavailable, rec.Code)
}

func TestViewExport_SaveWritesChosenFile(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("core.v1.pods").Set(realtimetest.Rec("u1", "a", 0, 1), realtimetest.Rec("u2", "b", 0, 2))
	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "pods.json")}

	rec := httptest.NewRecorder()
	NewViewExport(testLogCtx, views, desktop).Save(rec, httptest.NewRequest(http.MethodPost, exportURL("/save/view", "json", podsQuery()), nil))

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertTrue(t, regexp.MustCompile(`^core\.v1\.pods-\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d\.json$`).MatchString(desktop.suggested), desktop.suggested)
	var res struct {
		Path    string
		Skipped int
	}
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	testza.AssertEqual(t, desktop.savePath, res.Path)
	got, err := os.ReadFile(desktop.savePath)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "[\n  {\n    \"metadata\": {\n      \"name\": \"a\",\n      \"uid\": \"u1\"\n    }\n  },\n  {\n    \"metadata\": {\n      \"name\": \"b\",\n      \"uid\": \"u2\"\n    }\n  }\n]\n", string(got))
	testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"))
}

func TestViewExport_SaveCancelledAndWithoutDesktop(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("core.v1.pods").Set(realtimetest.Rec("u1", "a", 0, 1))

	rec := httptest.NewRecorder()
	NewViewExport(testLogCtx, views, &fakeDesktop{}).Save(rec, httptest.NewRequest(http.MethodPost, exportURL("/save/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusNoContent, rec.Code)
	testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"))

	rec = httptest.NewRecorder()
	NewViewExport(testLogCtx, views, nil).Save(rec, httptest.NewRequest(http.MethodPost, exportURL("/save/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusNotImplemented, rec.Code)
}
