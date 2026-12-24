package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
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
	rowsOnly.Object = realtime.Packed{}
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

func objRec(uid, name, object string) *realtime.Record {
	r := realtimetest.Rec(uid, name, 0, 1)
	r.Object = realtime.Plain([]byte(object))
	return r
}

// Stored Secrets and ConfigMaps hold blanked values (decision 3): the export
// says how many of its objects had values redacted, next to the other counts.
func TestViewExport_CountsObjectsWithRedactedValues(t *testing.T) {
	views := realtimetest.NewViews()
	helm := metadataRec("u3", "sh.helm.release.v1.web.v1", 1)
	rowsOnly := realtimetest.Rec("u4", "gone", 0, 1)
	rowsOnly.Object = realtime.Packed{}
	views.View("core.v1.secrets").Set(
		objRec("u1", "token", `{"kind":"Secret","metadata":{"name":"token","uid":"u1"},"data":{"a":"","b":""},"stringData":{"c":""}}`),
		objRec("u2", "empty", `{"kind":"Secret","metadata":{"name":"empty","uid":"u2"},"data":{}}`),
		helm,
		rowsOnly,
		objRec("u5", "plain", `{"kind":"Secret","metadata":{"name":"plain","uid":"u5"},"stringData":{"d":""}}`),
	)
	views.View("core.v1.configmaps").Set(
		objRec("c1", "bin", `{"kind":"ConfigMap","metadata":{"name":"bin","uid":"c1"},"binaryData":{"x":""}}`),
		objRec("c2", "text", `{"kind":"ConfigMap","metadata":{"name":"text","uid":"c2"},"data":{"y":"z"}}`),
	)
	views.View("core.v1.pods").Set(objRec("p1", "pod", `{"kind":"Pod","metadata":{"name":"pod","uid":"p1"},"data":{"k":""}}`))
	query := func(gvr string) *kladosv1.ViewQuery { return &kladosv1.ViewQuery{Context: "c", Gvr: gvr} }

	for _, tc := range []struct {
		gvr      string
		redacted string
	}{{"core.v1.secrets", "2"}, {"core.v1.configmaps", "1"}, {"core.v1.pods", "0"}} {
		rec := httptest.NewRecorder()
		NewViewExport(testLogCtx, views, nil).Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", query(tc.gvr)), nil))
		testza.AssertEqual(t, http.StatusOK, rec.Code, tc.gvr)
		testza.AssertEqual(t, tc.redacted, rec.Result().Trailer.Get(exportRedactedHeader), tc.gvr)
	}

	desktop := &fakeDesktop{savePath: filepath.Join(t.TempDir(), "secrets.json")}
	rec := httptest.NewRecorder()
	NewViewExport(testLogCtx, views, desktop).Save(rec, httptest.NewRequest(http.MethodPost, exportURL("/save/view", "json", query("core.v1.secrets")), nil))
	testza.AssertEqual(t, http.StatusOK, rec.Code)
	var res struct {
		Skipped  int
		Partial  int
		Redacted int
	}
	testza.AssertNoError(t, json.Unmarshal(rec.Body.Bytes(), &res))
	testza.AssertEqual(t, 1, res.Skipped)
	testza.AssertEqual(t, 1, res.Partial)
	testza.AssertEqual(t, 2, res.Redacted)
	written, err := os.ReadFile(desktop.savePath)
	testza.AssertNoError(t, err)
	testza.AssertContains(t, string(written), `"a": ""`)
}

// Details that cannot load end the wait at once: the export holds what the
// Stores have, its metadata objects counted, with the reason in a header.
func TestViewExport_FailingDetailsEndTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		views := realtimetest.NewViews()
		view := views.View("core.v1.pods")
		view.Set(realtimetest.Rec("u1", "a", 0, 1), metadataRec("u2", "b", 1))
		view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1, Loaded: 1, State: realtime.StateError, Message: "list refused"}})
		e := NewViewExport(testLogCtx, views, nil)
		e.Timeout = 5 * time.Second

		start := time.Now()
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
		testza.AssertEqual(t, time.Duration(0), time.Since(start), "no wait for the timeout")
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
	})
}

// Only complete rows wait for details: a refused list answers at once.
func TestViewExport_RefusedRowsDoNotWaitForDetails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		views := realtimetest.NewViews()
		views.View("core.v1.pods").SetStatus(realtime.Status{State: realtime.StateForbidden, Message: "nope", Details: realtime.Details{Pending: 3}})
		e := NewViewExport(testLogCtx, views, nil)
		e.Timeout = 5 * time.Second
		start := time.Now()
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "yaml", podsQuery()), nil))
		testza.AssertEqual(t, http.StatusForbidden, rec.Code)
		testza.AssertEqual(t, time.Duration(0), time.Since(start))
	})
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
	testza.AssertEqual(t, "the list's details are still loading (1200 of 1500 objects of this kind pending)\n", rec.Body.String())
	testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"))
	testza.AssertEqual(t, 0, view.Subscribers())
}

// progress sets a details status every step until stop closes, Loaded rising
// by 10 each time.
func progress(view *realtimetest.View, step time.Duration, stop <-chan struct{}) {
	for i := int64(1); ; i++ {
		select {
		case <-stop:
			return
		case <-time.After(step):
		}
		view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1_000_000 - 10*i, Loaded: 10 * i}})
	}
}

// Timeout is the longest wait without progress, not for the whole load
// (review S1): details arriving steadily keep the export waiting.
func TestViewExport_WaitsWhileDetailsProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		views := realtimetest.NewViews()
		view := views.View("core.v1.pods")
		view.Set(metadataRec("u1", "a", 1))
		view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1000}})
		e := NewViewExport(testLogCtx, views, nil)
		e.Timeout = 200 * time.Millisecond

		go func() {
			for i := 1; i <= 10; i++ {
				time.Sleep(50 * time.Millisecond)
				view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: int64(1000 - 100*i), Loaded: int64(100 * i)}})
			}
			view.Set(realtimetest.Rec("u1", "a", 0, 2))
			view.SetStatus(realtime.Status{State: realtime.StateLive})
		}()
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))
		testza.AssertEqual(t, http.StatusOK, rec.Code, rec.Body.String())
		testza.AssertEqual(t, "0", rec.Result().Trailer.Get(exportPartialHeader))
	})
}

func TestViewExport_SyncProgressKeepsTheExportWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		views := realtimetest.NewViews()
		view := views.View("core.v1.pods")
		view.SetStatus(realtime.Status{State: realtime.StateSyncing})
		e := NewViewExport(testLogCtx, views, nil)
		e.Timeout = 200 * time.Millisecond

		go func() {
			for i := int64(1); i <= 10; i++ {
				time.Sleep(50 * time.Millisecond)
				view.SetStatus(realtime.Status{State: realtime.StateSyncing, Synced: int(100 * i), Loaded: 100 * i})
			}
			view.Set(realtimetest.Rec("u1", "a", 0, 1))
			view.SetStatus(realtime.Status{State: realtime.StateLive})
		}()
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))
		testza.AssertEqual(t, http.StatusOK, rec.Code, rec.Body.String())
	})
}

// Changes that are not progress (a count going back) do not keep it waiting.
func TestViewExport_StatusChurnIsNotProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		views := realtimetest.NewViews()
		view := views.View("core.v1.pods")
		view.Set(metadataRec("u1", "a", 1))
		view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 10, Loaded: 5}})
		e := NewViewExport(testLogCtx, views, nil)
		e.Timeout = 150 * time.Millisecond

		stop := make(chan struct{})
		defer close(stop)
		go func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
				view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 10 + int64(i%2), Loaded: 5 - int64(i%2)}})
			}
		}()
		start := time.Now()
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))
		testza.AssertEqual(t, http.StatusGatewayTimeout, rec.Code)
		testza.AssertEqual(t, e.Timeout, time.Since(start))
	})
}

func TestViewExport_MaxWaitCapsAProgressingWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		testza.AssertEqual(t, 30*time.Second, NewViewExport(testLogCtx, nil, nil).Timeout)
		testza.AssertEqual(t, 10*time.Minute, NewViewExport(testLogCtx, nil, nil).MaxWait)

		views := realtimetest.NewViews()
		view := views.View("core.v1.pods")
		view.Set(metadataRec("u1", "a", 1))
		view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1_000_000}})
		e := NewViewExport(testLogCtx, views, nil)
		e.Timeout = 200 * time.Millisecond
		e.MaxWait = 400 * time.Millisecond

		stop := make(chan struct{})
		defer close(stop)
		go progress(view, 20*time.Millisecond, stop)
		start := time.Now()
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil))
		took := time.Since(start)
		testza.AssertEqual(t, http.StatusGatewayTimeout, rec.Code)
		testza.AssertContains(t, rec.Body.String(), "the list's details are still loading")
		testza.AssertEqual(t, e.MaxWait, took)
	})
}

// The client going away ends the wait, however much progress is made.
func TestViewExport_WaitEndsWhenTheClientGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		views := realtimetest.NewViews()
		view := views.View("core.v1.pods")
		view.Set(metadataRec("u1", "a", 1))
		view.SetStatus(realtime.Status{State: realtime.StateLive, Details: realtime.Details{Pending: 1_000_000}})
		e := NewViewExport(testLogCtx, views, nil)
		e.Timeout = 5 * time.Second

		stop := make(chan struct{})
		defer close(stop)
		go progress(view, 20*time.Millisecond, stop)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		rec := httptest.NewRecorder()
		e.Download(rec, httptest.NewRequest(http.MethodGet, exportURL("/download/view", "json", podsQuery()), nil).WithContext(ctx))
		testza.AssertEqual(t, 100*time.Millisecond, time.Since(start))
		testza.AssertNotEqual(t, http.StatusOK, rec.Code)
		testza.AssertEqual(t, 0, views.Acquired("core.v1.pods"))
	})
}
