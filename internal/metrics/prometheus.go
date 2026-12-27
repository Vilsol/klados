package metrics

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"k8s.io/client-go/rest"
)

type PrometheusProvider struct {
	baseURL    string
	httpClient *http.Client
	// shared: the transport is client-go's.
	shared bool
}

// NewPrometheusProvider uses the cluster's credentials only when baseURL is on
// the API server (the service-proxy form); any other URL gets a plain transport.
// baseURL may include the /api/v1 of the query API. Close the provider when
// done with it.
func NewPrometheusProvider(baseURL string, restConfig *rest.Config) (*PrometheusProvider, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	baseURL = strings.TrimRight(strings.TrimSuffix(baseURL, "/api/v1"), "/")
	// The parse error would repeat the URL, and so its credentials.
	if u, err := url.Parse(baseURL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("not an http or https URL")
	}

	client := &http.Client{Timeout: 30 * time.Second}
	shared := restConfig != nil && onAPIServer(baseURL, restConfig.Host)
	if shared {
		t, err := rest.TransportFor(restConfig)
		if err != nil {
			return nil, fmt.Errorf("building transport from rest config: %w", err)
		}
		client.Transport = t
		client.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
			if !onAPIServer(req.URL.String(), restConfig.Host) {
				return fmt.Errorf("refusing redirect off the API server to %s", req.URL.Redacted())
			}
			return nil
		}
	} else {
		client.Transport = &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			DialContext:     (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
			IdleConnTimeout: 90 * time.Second,
		}
	}

	return &PrometheusProvider{baseURL: baseURL, httpClient: client, shared: shared}, nil
}

func onAPIServer(target, apiServer string) bool {
	t, err := url.Parse(target)
	if err != nil {
		return false
	}
	s, err := url.Parse(apiServer)
	if err != nil || s.Host == "" {
		return false
	}
	if !strings.EqualFold(t.Scheme, s.Scheme) || !strings.EqualFold(t.Host, s.Host) || t.User != nil {
		return false
	}
	prefix := strings.TrimRight(s.Path, "/")
	return t.Path == prefix || strings.HasPrefix(t.Path, prefix+"/")
}

func (p *PrometheusProvider) Name() string { return "prometheus" }

// Close drops the provider's idle connections. The transport to the API
// server is client-go's, shared with the cluster's other clients, and stays.
func (p *PrometheusProvider) Close() {
	if t, ok := p.httpClient.Transport.(*http.Transport); ok && !p.shared {
		t.CloseIdleConnections()
	}
}

func (p *PrometheusProvider) Available() bool {
	return p.probe(context.Background()) == nil
}

// probe checks whether the Prometheus endpoint is reachable and returns the
// reason if it is not. Tries /-/ready first, then /api/v1/status/config.
func (p *PrometheusProvider) probe(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/-/ready", nil)
	if err != nil {
		return fmt.Errorf("building request: %w", err)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("GET /-/ready: %w", withoutURL(err))
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	readyStatus := resp.StatusCode

	// Fall back to config endpoint
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/api/v1/status/config", nil)
	if err != nil {
		return fmt.Errorf("building fallback request: %w", err)
	}
	resp, err = p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("GET /api/v1/status/config: %w", withoutURL(err))
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	return fmt.Errorf("/-/ready returned HTTP %d, /api/v1/status/config returned HTTP %d", readyStatus, resp.StatusCode)
}

func (p *PrometheusProvider) QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]TimeSeries, error) {
	params := url.Values{
		"query": {query},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}

	body, err := p.doGet(ctx, "/api/v1/query_range", params)
	if err != nil {
		return nil, err
	}
	return parseMatrixResponse(body)
}

// QueryBuiltinRange runs the built-in queries of a resource type; PodVars,
// WorkloadVars and NodeVars make vars.
func (p *PrometheusProvider) QueryBuiltinRange(ctx context.Context, resourceType string, vars map[string]string, start, end time.Time, step time.Duration) ([]MetricResult, error) {
	return queryBuiltin(resourceType, vars, func(query string) ([]TimeSeries, error) {
		return p.QueryRange(ctx, query, start, end, step)
	})
}

// QueryBuiltinInstant is QueryBuiltinRange for the present moment.
func (p *PrometheusProvider) QueryBuiltinInstant(ctx context.Context, resourceType string, vars map[string]string) ([]MetricResult, error) {
	return queryBuiltin(resourceType, vars, func(query string) ([]TimeSeries, error) {
		return p.queryInstantRaw(ctx, query)
	})
}

func queryBuiltin(resourceType string, vars map[string]string, run func(query string) ([]TimeSeries, error)) ([]MetricResult, error) {
	queries, ok := BuiltinQueries[resourceType]
	if !ok {
		return nil, fmt.Errorf("no built-in queries for resource type %q", resourceType)
	}
	results := make([]MetricResult, 0, len(queries))
	for _, mq := range queries {
		series, err := run(SubstituteVars(mq.Query, vars))
		if err == nil && len(series) == 0 && mq.Fallback != "" {
			series, err = run(SubstituteVars(mq.Fallback, vars))
		}
		if err != nil {
			return nil, fmt.Errorf("query %q: %w", mq.Name, err)
		}
		results = append(results, MetricResult{Name: mq.Name, Unit: mq.Unit, Series: series})
	}
	return results, nil
}

func (p *PrometheusProvider) queryInstantRaw(ctx context.Context, query string) ([]TimeSeries, error) {
	params := url.Values{"query": {query}}
	body, err := p.doGet(ctx, "/api/v1/query", params)
	if err != nil {
		return nil, err
	}
	return parseVectorResponse(body)
}

// RawQueryInstant executes a raw PromQL instant query and returns the vector result.
func (p *PrometheusProvider) RawQueryInstant(ctx context.Context, query string) ([]TimeSeries, error) {
	return p.queryInstantRaw(ctx, query)
}

// UsageNow is what each pod of the namespaces, none for all, or each node uses now
// of what a column of UsageColumns is about.
func (p *PrometheusProvider) UsageNow(ctx context.Context, gvr, column string, namespaces []string) ([]TimeSeries, error) {
	for i, c := range UsageColumns {
		if c.ID == column {
			quoted := make([]string, len(namespaces))
			for j, ns := range namespaces {
				quoted[j] = regexp.QuoteMeta(ns)
			}
			vars := map[string]string{"namespaces": cmp.Or(strings.Join(quoted, "|"), ".+")}
			return p.queryInstantRaw(ctx, SubstituteVars(BuiltinQueries["sparkline:"+gvr][i].Query, vars))
		}
	}
	return nil, ErrNotSupported
}

// withoutURL drops the URL a failed request's error repeats: it may hold
// credentials.
func withoutURL(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}
	return err
}

// QueryError is Prometheus's refusal of a query.
type QueryError struct {
	Status int
	// Type is Prometheus's word for it (bad_data, execution, timeout), "" when
	// something before it refused.
	Type, Message string
}

func (e *QueryError) Error() string {
	if e.Type == "" {
		return fmt.Sprintf("prometheus HTTP %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("prometheus %s (HTTP %d): %s", e.Type, e.Status, e.Message)
}

// ErrTooLarge: the answer to a query is larger than whoever asked takes.
var ErrTooLarge = errors.New("the answer is too large")

// Bounds are what somebody else's query may take of Prometheus and of klados.
type Bounds struct {
	Time   time.Duration
	Series int
	Bytes  int64
}

// Ask runs a query of somebody else: over the last minutes in steps on a grid
// that stays, or for now with 0 minutes. There may be one series more than
// b.Series, which tells that there are more.
func (p *PrometheusProvider) Ask(ctx context.Context, query string, minutes int, b Bounds) ([]TimeSeries, error) {
	ctx, cancel := context.WithTimeout(ctx, b.Time)
	defer cancel()
	params := url.Values{
		"query":   {query},
		"timeout": {strconv.FormatFloat(b.Time.Seconds(), 'f', -1, 64) + "s"},
		"limit":   {strconv.Itoa(b.Series + 1)}, // which older ones do not know
	}
	path, parse := "/api/v1/query", parseInstantResponse
	if minutes > 0 {
		start, end, step := Window(minutes)
		path, parse = "/api/v1/query_range", parseMatrixResponse
		params.Set("start", strconv.FormatInt(start.Unix(), 10))
		params.Set("end", strconv.FormatInt(end.Unix(), 10))
		params.Set("step", strconv.FormatFloat(step.Seconds(), 'f', -1, 64))
	}
	body, err := p.get(ctx, path, params, b.Bytes)
	if err != nil {
		return nil, err
	}
	series, err := parse(body)
	return series[:min(len(series), b.Series+1)], err
}

// mostBytes is of the answer to a question of klados' own. A Service that calls
// itself Prometheus may answer it, without an end.
const mostBytes = 64 << 20

func (p *PrometheusProvider) doGet(ctx context.Context, path string, params url.Values) ([]byte, error) {
	return p.get(ctx, path, params, mostBytes)
}

func (p *PrometheusProvider) get(ctx context.Context, path string, params url.Values, most int64) ([]byte, error) {
	u := p.baseURL + path + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("executing request: %w", withoutURL(err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}
	if int64(len(body)) > most {
		return nil, ErrTooLarge
	}

	if resp.StatusCode != http.StatusOK {
		var promErr prometheusErrorResponse
		if json.Unmarshal(body, &promErr) == nil && promErr.Error != "" {
			return nil, &QueryError{resp.StatusCode, promErr.ErrorType, strings.ToValidUTF8(promErr.Error[:min(len(promErr.Error), 1000)], "")}
		}
		return nil, &QueryError{Status: resp.StatusCode, Message: strings.ToValidUTF8(string(body[:min(len(body), 1000)]), "")}
	}

	return body, nil
}

// Prometheus API response structures

type prometheusErrorResponse struct {
	Status    string `json:"status"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
}

type prometheusResponse struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
}

type prometheusData struct {
	ResultType string            `json:"resultType"`
	Result     []json.RawMessage `json:"result"`
}

type matrixResult struct {
	Metric map[string]string   `json:"metric"`
	Values [][]json.RawMessage `json:"values"`
}

type vectorResult struct {
	Metric map[string]string `json:"metric"`
	Value  []json.RawMessage `json:"value"`
}

func parseMatrixResponse(body []byte) ([]TimeSeries, error) {
	var resp prometheusResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parsing prometheus response: %w", err)
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("prometheus query failed: status=%s", resp.Status)
	}

	var data prometheusData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return nil, fmt.Errorf("parsing data field: %w", err)
	}
	if data.ResultType != "matrix" {
		return nil, fmt.Errorf("expected matrix result type, got %q", data.ResultType)
	}

	series := []TimeSeries{}
	for _, raw := range data.Result {
		var mr matrixResult
		if err := json.Unmarshal(raw, &mr); err != nil {
			return nil, fmt.Errorf("parsing matrix result: %w", err)
		}

		ts := TimeSeries{Labels: mr.Metric}
		for _, pair := range mr.Values {
			if len(pair) != 2 {
				continue
			}
			pt, err := parseSamplePair(pair[0], pair[1])
			if err != nil {
				return nil, err
			}
			if pt.finite() {
				ts.Points = append(ts.Points, pt)
			}
		}
		if len(ts.Points) > 0 {
			series = append(series, ts)
		}
	}
	return series, nil
}

// parseInstantResponse reads what any query gives at one time: a vector, or a
// number as a series without labels.
func parseInstantResponse(body []byte) ([]TimeSeries, error) {
	var resp struct {
		Data prometheusData `json:"data"`
	}
	if json.Unmarshal(body, &resp) != nil || resp.Data.ResultType != "scalar" || len(resp.Data.Result) != 2 {
		return parseVectorResponse(body)
	}
	pt, err := parseSamplePair(resp.Data.Result[0], resp.Data.Result[1])
	if err != nil || !pt.finite() {
		return nil, err
	}
	return []TimeSeries{{Points: []TimeSeriesPoint{pt}}}, nil
}

func parseVectorResponse(body []byte) ([]TimeSeries, error) {
	var resp prometheusResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("parsing prometheus response: %w", err)
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("prometheus query failed: status=%s", resp.Status)
	}

	var data prometheusData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return nil, fmt.Errorf("parsing data field: %w", err)
	}
	if data.ResultType != "vector" {
		return nil, fmt.Errorf("expected vector result type, got %q", data.ResultType)
	}

	series := []TimeSeries{}
	for _, raw := range data.Result {
		var vr vectorResult
		if err := json.Unmarshal(raw, &vr); err != nil {
			return nil, fmt.Errorf("parsing vector result: %w", err)
		}
		if len(vr.Value) != 2 {
			continue
		}
		pt, err := parseSamplePair(vr.Value[0], vr.Value[1])
		if err != nil {
			return nil, err
		}
		if pt.finite() {
			series = append(series, TimeSeries{
				Labels: vr.Metric,
				Points: []TimeSeriesPoint{pt},
			})
		}
	}
	return series, nil
}

// finite is false for NaN (0/0, "no value") and the infinities, which JSON
// cannot carry, and for a time that no date of JavaScript has, at which the web
// app's charts never come to an end: such a sample is a gap in its series.
func (p TimeSeriesPoint) finite() bool {
	const last = 8.64e12
	return !math.IsNaN(p.Value) && !math.IsInf(p.Value, 0) && -last <= p.Timestamp && p.Timestamp <= last
}

func parseSamplePair(tsRaw, valRaw json.RawMessage) (TimeSeriesPoint, error) {
	var ts float64
	if err := json.Unmarshal(tsRaw, &ts); err != nil {
		return TimeSeriesPoint{}, fmt.Errorf("parsing timestamp: %w", err)
	}

	var valStr string
	if err := json.Unmarshal(valRaw, &valStr); err != nil {
		return TimeSeriesPoint{}, fmt.Errorf("parsing value: %w", err)
	}
	val, err := strconv.ParseFloat(valStr, 64)
	if err != nil {
		return TimeSeriesPoint{}, fmt.Errorf("converting value %q to float: %w", valStr, err)
	}

	return TimeSeriesPoint{
		Timestamp: int64(ts),
		Value:     val,
	}, nil
}
