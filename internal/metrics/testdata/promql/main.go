// Command promql evaluates PromQL with Prometheus's own engine for the tests
// of internal/metrics, which record its answers (promql_test.go). It is its
// own module so that Prometheus stays out of klados's go.mod.
//
// It reads requests as a JSON list from stdin and writes one Prometheus API
// response body per request to stdout, as a JSON list.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/promqltest"
)

type request struct {
	Load    string `json:"load"` // promqltest "load" block
	Query   string `json:"query"`
	Start   int64  `json:"start"` // unix seconds
	End     int64  `json:"end"`
	Step    int64  `json:"step"` // seconds
	Instant bool   `json:"instant"`
}

// fataler satisfies the testing interface promqltest's storage wants.
type fataler struct{}

func (fataler) Helper()                      {}
func (fataler) Fatal(args ...any)            { fail(fmt.Sprint(args...)) }
func (fataler) Fatalf(f string, args ...any) { fail(fmt.Sprintf(f, args...)) }
func (fataler) Errorf(f string, args ...any) { fail(fmt.Sprintf(f, args...)) }
func (fataler) FailNow()                     { fail("failed") }
func (fataler) Cleanup(func())               {}
func (fataler) TempDir() string {
	dir, err := os.MkdirTemp("", "promql-")
	if err != nil {
		fail(err.Error())
	}
	return dir
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}

func main() {
	var reqs []request
	if err := json.NewDecoder(os.Stdin).Decode(&reqs); err != nil {
		fail(err.Error())
	}
	out := make([]json.RawMessage, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, eval(r))
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		fail(err.Error())
	}
}

func eval(r request) json.RawMessage {
	store := promqltest.LoadedStorage(fataler{}, r.Load)
	defer func() { _ = store.Close() }()
	engine := promql.NewEngine(promql.EngineOpts{MaxSamples: 1e6, Timeout: time.Minute})

	ctx := context.Background()
	var q promql.Query
	var err error
	if r.Instant {
		q, err = engine.NewInstantQuery(ctx, store, nil, r.Query, time.Unix(r.End, 0))
	} else {
		q, err = engine.NewRangeQuery(ctx, store, nil, r.Query, time.Unix(r.Start, 0), time.Unix(r.End, 0), time.Duration(r.Step)*time.Second)
	}
	if err != nil {
		fail(r.Query + ": " + err.Error())
	}
	res := q.Exec(ctx)
	if res.Err != nil {
		fail(r.Query + ": " + res.Err.Error())
	}
	body, err := json.Marshal(map[string]any{
		"status": "success",
		"data":   map[string]any{"resultType": res.Value.Type(), "result": res.Value},
	})
	if err != nil {
		fail(err.Error())
	}
	return body
}
