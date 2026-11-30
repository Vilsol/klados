package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

func metadataRec(uid, name string, version uint64) *realtime.Record {
	r := realtimetest.Rec(uid, name, 0, version)
	r.MetadataOnly = true
	return r
}

// An export is demand (section 22.9): it upgrades the View and waits for
// details, so it writes whole objects.
func TestViewExport_IsDemandAndWaitsForDetails(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("core.v1.pods")
	view.Set(metadataRec("u1", "a", 1), metadataRec("u2", "b", 1))
	view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 2, OnDemand: true}})
	e := NewViewExport(testLogCtx, views, nil)
	e.Timeout = 5 * time.Second

	go func() {
		for view.Upgrades() == 0 {
			time.Sleep(time.Millisecond)
		}
		view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1, Loaded: 1}})
		time.Sleep(20 * time.Millisecond)
		view.Set(realtimetest.Rec("u1", "a", 0, 2), realtimetest.Rec("u2", "b", 0, 2))
		view.SetStatus(realtime.Status{State: realtime.StateLive})
	}()
	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))

	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, int64(1), view.Upgrades())
	testza.AssertEqual(t, "0", rec.Result().Trailer.Get(exportPartialHeader))
	testza.AssertEqual(t, "0", rec.Result().Trailer.Get(exportSkippedHeader))
	testza.AssertEqual(t, "", rec.Header().Get(exportDetailsHeader))
	var got []json.RawMessage
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	testza.AssertLen(t, got, 2)
}

// Records of a final metadata step (Helm release Secrets) are written as
// their metadata object and counted, like rows-only Records are skipped and
// counted.
func TestViewExport_CountsMetadataOnlyRecords(t *testing.T) {
	views := realtimetest.NewViews()
	rowsOnly := realtimetest.Rec("u3", "c", 0, 1)
	rowsOnly.Object = nil
	views.View("core.v1.pods").Set(realtimetest.Rec("u1", "a", 0, 1), metadataRec("u2", "b", 1), rowsOnly)

	rec := httptest.NewRecorder()
	NewViewExport(testLogCtx, views, nil).Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "1", rec.Result().Trailer.Get(exportSkippedHeader))
	testza.AssertEqual(t, "1", rec.Result().Trailer.Get(exportPartialHeader))
	var got []map[string]map[string]string
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	testza.AssertLen(t, got, 2)
	testza.AssertEqual(t, "u2", got[1]["metadata"]["uid"])

	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "pods.json")}
	rec = httptest.NewRecorder()
	NewViewExport(testLogCtx, views, desktop).Save(rec, httptest.NewRequest(http.MethodPost, exportURL("/save/view", "json", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	var res struct {
		Skipped int
		Partial int
	}
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	testza.AssertEqual(t, 1, res.Skipped)
	testza.AssertEqual(t, 1, res.Partial)
}

// Details that cannot load end the wait at once: the export holds what the
// Stores have, its metadata objects counted, with the reason in a header.
func TestViewExport_FailingDetailsEndTheWait(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("core.v1.pods")
	view.Set(realtimetest.Rec("u1", "a", 0, 1), metadataRec("u2", "b", 1))
	view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1, Loaded: 1, State: realtime.StateError, Message: "list refused"}})
	e := NewViewExport(testLogCtx, views, nil)
	e.Timeout = 5 * time.Second

	start := time.Now()
	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
	testza.AssertTrue(t, time.Since(start) < time.Second, "no wait for the timeout")
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	testza.AssertEqual(t, "ERROR", rec.Header().Get(exportDetailsHeader))
	testza.AssertEqual(t, "1", rec.Result().Trailer.Get(exportPartialHeader))
	testza.AssertContains(t, rec.Body.String(), "uid: u2")

	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "pods.yaml")}
	rec = httptest.NewRecorder()
	NewViewExport(testLogCtx, views, desktop).Save(rec, httptest.NewRequest(http.MethodPost, exportURL("/save/view", "yaml", podsQuery()), nil))
	var res map[string]any
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	testza.AssertEqual(t, "ERROR", res["details"])
	testza.AssertEqual(t, 1.0, res["partial"])
}

// Only complete rows wait for details: a refused list answers at once.
func TestViewExport_RefusedRowsDoNotWaitForDetails(t *testing.T) {
	views := realtimetest.NewViews()
	views.View("core.v1.pods").SetStatus(realtime.Status{State: realtime.StateForbidden, Message: "nope", Details: realtime.Details{Pending: 3}})
	e := NewViewExport(testLogCtx, views, nil)
	e.Timeout = 5 * time.Second
	start := time.Now()
	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusForbidden, rec.Code)
	testza.AssertTrue(t, time.Since(start) < time.Second)
}

func TestViewExport_DetailsTimeOut(t *testing.T) {
	views := realtimetest.NewViews()
	view := views.View("core.v1.pods")
	view.Set(metadataRec("u1", "a", 1))
	view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1200, Loaded: 300}})
	e := NewViewExport(testLogCtx, views, nil)
	e.Timeout = 50 * time.Millisecond

	rec := httptest.NewRecorder()
	e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
	testza.AssertEqual(t, http.StatusGatewayTimeout, rec.Code)
	testza.AssertEqual(t, "view did not finish loading details: 1200 of 1500 pending\n", rec.Body.String())
	testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"))
	testza.AssertEqual(t, 0, view.Subscribers())
}
