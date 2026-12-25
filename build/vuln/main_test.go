package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

// What a line of allowed.txt lets pass fails again after its day.
func TestJudge(t *testing.T) {
	waits, err := parseAllowed("# why\n\nGO-1 2027-01-31  no fix  yet\n")
	testza.AssertNoError(t, err)
	all := []found{{id: "GO-1", part: "server"}, {id: "GO-1", part: "desktop"}}
	for day, want := range map[string]int{"2027-01-30": 0, "2027-01-31": 0, "2027-02-01": 1} {
		now, _ := time.Parse(time.DateOnly, day)
		report, bad := judge(all, waits, now.Add(23*time.Hour))
		testza.AssertEqual(t, want, bad, day)
		testza.AssertEqual(t, want == 0, strings.Contains(report, "GO-1 in server, desktop: waits until 2027-01-31 (no fix  yet)"), report)
	}
	_, bad := judge([]found{{id: "GO-2"}}, waits, time.Time{})
	testza.AssertEqual(t, 1, bad)

	for _, line := range []string{"GO-1", "GO-1 2027-01-31", "GO-1 soon it is fixed", "GO-1 31.01.2027 no fix"} {
		_, err := parseAllowed(line)
		testza.AssertNotNil(t, err, line)
	}
}

func TestCalled_CountsWhatIsReached(t *testing.T) {
	got, err := called("server", strings.NewReader(`
{"config": {"protocol_version": "v1.0.0"}}
{"osv": {"id": "GO-1", "summary": "bad"}}
{"finding": {"osv": "GO-1", "fixed_version": "v1.2.4", "trace": [{"module": "a.io/m", "version": "v1.2.3"}]}}
{"finding": {"osv": "GO-1", "trace": [{"module": "a.io/m", "version": "v1.2.3", "package": "a.io/m/p"}]}}`))
	testza.AssertNoError(t, err)
	testza.AssertLen(t, got, 0)

	got, err = called("server", strings.NewReader(`
{"osv": {"id": "GO-1", "summary": "bad"}}
{"finding": {"osv": "GO-1", "fixed_version": "v1.2.4", "trace": [
  {"module": "a.io/m", "version": "v1.2.3", "package": "a.io/m/p", "function": "Read", "receiver": "*T"},
  {"module": "github.com/Vilsol/klados", "package": "github.com/Vilsol/klados/cmd", "function": "main"}]}}
{"finding": {"osv": "GO-1", "trace": [{"module": "a.io/m", "package": "a.io/m/p", "function": "Other"}]}}`))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []found{{id: "GO-1", part: "server", what: "bad: a.io/m@v1.2.3", fix: "v1.2.4", how: "cmd.main → a.io/m/p.T.Read, https://pkg.go.dev/vuln/GO-1"}}, got)

	_, err = called("server", strings.NewReader("govulncheck: no such package"))
	testza.AssertNotNil(t, err)
}

// The registry gets names and versions, and nothing else.
func TestAdvisories(t *testing.T) {
	status, asked := http.StatusOK, ""
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + r.URL.String() + " " + string(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"a": [{"id": 7, "url": "https://github.com/advisories/GHSA-1", "title": "bad", "severity": "high", "vulnerable_versions": "<2.0.0"}]}`)
	}))
	defer registry.Close()

	var workspace []tree
	testza.AssertNoError(t, json.Unmarshal([]byte(`[
		{"name": "frontend", "version": "0.0.0", "path": "/home/me/klados/frontend", "dependencies": {
			"a": {"version": "1.0.0", "resolved": "https://registry.npmjs.org/a", "dependencies": {"b": {"version": "3.1.0"}}},
			"@klados/ui": {"version": "link:../packages/ui", "dependencies": {"a": {"version": "1.1.0"}}}}},
		{"name": "ui", "optionalDependencies": {"a": {"version": "1.0.0"}}}]`), &workspace))
	packages := map[string][]string{}
	workspace[0].addTo(packages)
	workspace[1].addTo(packages)
	testza.AssertLen(t, packages["a"], 2)
	packages["a"] = []string{"1.0.0", "1.1.0"}

	got, err := advisories(context.Background(), registry.URL, packages)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `POST /-/npm/v1/security/advisories/bulk {"a":["1.0.0","1.1.0"],"b":["3.1.0"]}`, asked)
	testza.AssertEqual(t, []found{{
		id: "GHSA-1", part: "web", what: "bad (high): a@1.0.0, 1.1.0", fix: "a version outside of <2.0.0", how: "https://github.com/advisories/GHSA-1",
	}}, got)

	// One that refuses is no missing network, which passes outside of CI.
	status = http.StatusGone
	_, err = advisories(context.Background(), registry.URL, packages)
	testza.AssertNotNil(t, err)
	testza.AssertFalse(t, errors.As(err, new(offline)))
	registry.Close()
	_, err = advisories(context.Background(), registry.URL, packages)
	testza.AssertTrue(t, errors.As(err, new(offline)))
}
