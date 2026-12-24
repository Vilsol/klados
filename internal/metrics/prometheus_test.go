package metrics_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/MarvinJWendt/testza"
	"github.com/Vilsol/klados/internal/metrics"
	"time"
)

func newTestPrometheus(handler http.Handler) (*metrics.PrometheusProvider, *httptest.Server) {
	srv := httptest.NewServer(handler)
	provider, _ := metrics.NewPrometheusProvider(srv.URL, nil)
	return provider, srv
}

func TestAvailable_Ready(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/-/ready" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	testza.AssertTrue(t, provider.Available())
}

func TestAvailable_FallbackToConfig(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/status/config" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	testza.AssertTrue(t, provider.Available())
}

func TestAvailable_Unreachable(t *testing.T) {
	provider, _ := metrics.NewPrometheusProvider("http://127.0.0.1:1", nil)
	testza.AssertFalse(t, provider.Available())
}

func TestQueryRange_ParsesMatrixResponse(t *testing.T) {
	var receivedQuery, receivedStart, receivedEnd, receivedStep string

	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedQuery = r.URL.Query().Get("query")
		receivedStart = r.URL.Query().Get("start")
		receivedEnd = r.URL.Query().Get("end")
		receivedStep = r.URL.Query().Get("step")

		resp := map[string]interface{}{
			"status": "success",
			"data": map[string]interface{}{
				"resultType": "matrix",
				"result": []map[string]interface{}{
					{
						"metric": map[string]string{"container": "nginx"},
						"values": [][]interface{}{
							{1700000000.0, "0.5"},
							{1700000015.0, "0.7"},
						},
					},
					{
						"metric": map[string]string{"container": "sidecar"},
						"values": [][]interface{}{
							{1700000000.0, "0.1"},
						},
					},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	start := time.Unix(1700000000, 0)
	end := time.Unix(1700000060, 0)
	step := 15 * time.Second

	series, err := provider.QueryRange(context.Background(), "test_query", start, end, step)
	testza.AssertNoError(t, err)
	testza.AssertLen(t, series, 2)

	testza.AssertEqual(t, "1700000000", receivedStart)
	testza.AssertEqual(t, "1700000060", receivedEnd)
	testza.AssertEqual(t, "15", receivedStep)
	testza.AssertEqual(t, "test_query", receivedQuery)

	testza.AssertEqual(t, "nginx", series[0].Labels["container"])
	testza.AssertLen(t, series[0].Points, 2)
	testza.AssertEqual(t, int64(1700000000), series[0].Points[0].Timestamp)
	testza.AssertEqual(t, 0.5, series[0].Points[0].Value)
	testza.AssertEqual(t, int64(1700000015), series[0].Points[1].Timestamp)
	testza.AssertEqual(t, 0.7, series[0].Points[1].Value)

	testza.AssertEqual(t, "sidecar", series[1].Labels["container"])
	testza.AssertLen(t, series[1].Points, 1)
	testza.AssertEqual(t, 0.1, series[1].Points[0].Value)
}

func TestQueryInstant_ParsesVectorResponse(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]interface{}{
			"status": "success",
			"data": map[string]interface{}{
				"resultType": "vector",
				"result": []map[string]interface{}{
					{
						"metric": map[string]string{"container": "app"},
						"value":  []interface{}{1700000000.0, "0.25"},
					},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	results, err := provider.QueryBuiltinInstant(context.Background(), "core.v1.pods", metrics.PodVars("default", "my-pod"))
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, len(results) > 0)
	testza.AssertEqual(t, 0.25, results[0].Series[0].Points[0].Value)
}

func TestQueryRange_ErrorOnNon200(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{
			"status":    "error",
			"errorType": "bad_data",
			"error":     "invalid query",
		})
	}))
	defer srv.Close()

	_, err := provider.QueryRange(context.Background(), "bad", time.Now(), time.Now(), time.Second)
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "bad_data")
	testza.AssertContains(t, err.Error(), "invalid query")
}

func TestQueryRange_ErrorOnMalformedJSON(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not json"))
	}))
	defer srv.Close()

	_, err := provider.QueryRange(context.Background(), "q", time.Now(), time.Now(), time.Second)
	testza.AssertNotNil(t, err)
}

func TestQueryRange_ErrorOnHTTP500(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("internal error"))
	}))
	defer srv.Close()

	_, err := provider.QueryRange(context.Background(), "q", time.Now(), time.Now(), time.Second)
	testza.AssertNotNil(t, err)
	testza.AssertContains(t, err.Error(), "500")
}

func vector(value string) string {
	return `{"metric":{"container":"app"},"value":[1700000000,"` + value + `"]}`
}

// 0/0 is NaN: the CPU throttling of a container that did not run.
func TestSamplesWithoutAValueAreGaps(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/query" {
			fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s,%s]}}`, vector("NaN"), vector("0.5"))
			return
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"container":"app"},"values":[[60,"1"],[120,"NaN"],[180,"+Inf"],[240,"-Inf"],[300,"2"],[1e15,"3"],[-1e300,"4"]]},
			{"metric":{"container":"idle"},"values":[[60,"NaN"],[120,"NaN"]]}]}}`)
	}))
	defer srv.Close()

	series, err := provider.QueryRange(context.Background(), "q", time.Unix(60, 0), time.Unix(300, 0), time.Minute)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []metrics.TimeSeries{{
		Labels: map[string]string{"container": "app"},
		Points: []metrics.TimeSeriesPoint{{Timestamp: 60, Value: 1}, {Timestamp: 300, Value: 2}},
	}}, series)
	_, err = json.Marshal(series)
	testza.AssertNoError(t, err)

	series, err = provider.RawQueryInstant(context.Background(), "q")
	testza.AssertNoError(t, err)
	testza.AssertLen(t, series, 1)
	testza.AssertEqual(t, 0.5, series[0].Points[0].Value)
}

func TestNoSeriesIsAnEmptyList(t *testing.T) {
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	defer srv.Close()

	results, err := provider.QueryBuiltinRange(context.Background(), "core.v1.pods", metrics.PodVars("a", "b"), time.Unix(0, 0), time.Unix(60, 0), time.Minute)
	testza.AssertNoError(t, err)
	raw, err := json.Marshal(results)
	testza.AssertNoError(t, err)
	testza.AssertNotContains(t, string(raw), "null")
}

func TestNewPrometheusProvider_URL(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
	}))
	defer srv.Close()
	// The settings page's own example ends in /api/v1.
	for _, u := range []string{srv.URL, srv.URL + "/", srv.URL + "/api/v1", " " + srv.URL + "/api/v1/ "} {
		provider, err := metrics.NewPrometheusProvider(u, nil)
		testza.AssertNoError(t, err)
		_, err = provider.RawQueryInstant(context.Background(), "up")
		testza.AssertNoError(t, err)
	}
	testza.AssertEqual(t, []string{"/api/v1/query", "/api/v1/query", "/api/v1/query", "/api/v1/query"}, paths)

	for _, u := range []string{"", "prometheus:9090", "/prometheus", "ftp://prometheus", "http://user:secret @host"} {
		_, err := metrics.NewPrometheusProvider(u, nil)
		testza.AssertNotNil(t, err, u)
		testza.AssertNotContains(t, err.Error(), "secret")
	}
}

func TestPrometheusErrorsKeepCredentialsOut(t *testing.T) {
	provider, err := metrics.NewPrometheusProvider("http://token:secret@127.0.0.1:1", nil)
	testza.AssertNoError(t, err)
	_, err = provider.RawQueryInstant(context.Background(), "up")
	testza.AssertNotNil(t, err)
	testza.AssertNotContains(t, err.Error(), "secret")
	testza.AssertNotContains(t, err.Error(), "token")

	raw, err := json.Marshal(metrics.MetricsCapability{HasPrometheus: true, PrometheusURL: "https://token:secret@prom.example/p?key=secret"})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `{"hasMetricsServer":false,"hasPrometheus":true,"prometheusUrl":"https://prom.example/p","hasKsm":false}`, string(raw))
}

func TestClose_DropsIdleConnections(t *testing.T) {
	closed := make(chan struct{}, 1)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	srv.Start()
	defer srv.Close()
	provider, err := metrics.NewPrometheusProvider(srv.URL, nil)
	testza.AssertNoError(t, err)
	_, err = provider.RawQueryInstant(context.Background(), "up")
	testza.AssertNoError(t, err)
	select {
	case <-closed:
		t.Fatal("the connection is kept for the next query")
	default:
	}
	provider.Close()
	<-closed
}

func TestAsk_IsBounded(t *testing.T) {
	var got []string
	answer := `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"pod":"a"},"value":[1700000000,"1"]},{"metric":{"pod":"b"},"value":[1700000000,"2"]},{"metric":{"pod":"c"},"value":[1700000000,"3"]}]}}`
	status := http.StatusOK
	provider, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		got = append(got, r.Method+" "+r.URL.Path+" "+q.Get("query")+" "+q.Get("timeout")+" "+q.Get("limit")+" "+q.Get("step"))
		w.WriteHeader(status)
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	bounds := metrics.Bounds{Time: 10 * time.Second, Series: 1, Bytes: 1 << 10}

	series, err := provider.Ask(t.Context(), `up{a="&start=1"}`, 0, bounds)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 2, len(series), "one more says that there are more")

	answer = `{"status":"success","data":{"resultType":"scalar","result":[1700000000,"5"]}}`
	series, err = provider.Ask(t.Context(), "5", 0, bounds)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []metrics.TimeSeries{{Points: []metrics.TimeSeriesPoint{{Timestamp: 1700000000, Value: 5}}}}, series)

	answer = `{"status":"success","data":{"resultType":"matrix","result":[]}}`
	_, err = provider.Ask(t.Context(), "up", 60, bounds)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{`GET /api/v1/query up{a="&start=1"} 10s 2 `, "GET /api/v1/query 5 10s 2 ", "GET /api/v1/query_range up 10s 2 15"}, got)

	answer = `{"status":"success","data":{"resultType":"matrix","result":[` + fmt.Sprintf("%2000s", "") + `]}}`
	_, err = provider.Ask(t.Context(), "up", 60, bounds)
	testza.AssertErrorIs(t, err, metrics.ErrTooLarge)

	status, answer = http.StatusBadRequest, `{"status":"error","errorType":"bad_data","error":"1:3: parse error"}`
	_, err = provider.Ask(t.Context(), "up(", 0, bounds)
	var refused *metrics.QueryError
	testza.AssertTrue(t, errors.As(err, &refused))
	testza.AssertEqual(t, metrics.QueryError{Status: 400, Type: "bad_data", Message: "1:3: parse error"}, *refused)
}

func TestTotal_AddsWhatThereIsAtEachTime(t *testing.T) {
	results := []metrics.MetricResult{
		{Name: "Memory Usage", Unit: "bytes", Series: []metrics.TimeSeries{{Points: []metrics.TimeSeriesPoint{{Timestamp: 1, Value: 7}}}}},
		{Name: "CPU Usage", Unit: "cores", Series: []metrics.TimeSeries{
			{Points: []metrics.TimeSeriesPoint{{Timestamp: 1, Value: 1}, {Timestamp: 2, Value: 1}}}, {Points: []metrics.TimeSeriesPoint{{Timestamp: 2, Value: 2}}},
		}},
	}
	total := metrics.Usage(results, "cpu", "")
	testza.AssertEqual(t, []metrics.TimeSeriesPoint{{Timestamp: 1, Value: 1}, {Timestamp: 2, Value: 3}}, total[0].Points)
	testza.AssertEqual(t, 0, len(metrics.Usage(results[:1], "cpu", "")))
}

// Whoever may make a Service called prometheus in the namespace "default" answers
// klados' own questions, too.
func TestEndlessAnswers(t *testing.T) {
	chunk := make([]byte, 1<<20)
	for i := range chunk {
		chunk[i] = ' '
	}
	status := http.StatusOK
	p, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		for range 200 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	_, err := p.QueryRange(context.Background(), "up", time.Now().Add(-time.Hour), time.Now(), time.Minute)
	testza.AssertTrue(t, errors.Is(err, metrics.ErrTooLarge))
}

func TestAnErrorIsNoPage(t *testing.T) {
	p, srv := newTestPrometheus(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(strings.Repeat("ä", 1<<20)))
	}))
	defer srv.Close()
	_, err := p.RawQueryInstant(context.Background(), "up")
	testza.AssertNotNil(t, err)
	testza.AssertTrue(t, len(err.Error()) < 2000)
	testza.AssertTrue(t, utf8.ValidString(err.Error()))
}
