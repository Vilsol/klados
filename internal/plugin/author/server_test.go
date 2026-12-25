package author

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

var page = fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}

const twoNodes = `
{apiVersion: v1, kind: Node, metadata: {name: n1, labels: {a: b}}, spec: {unschedulable: true}, status: {capacity: {cpu: 1500m}}}
---
{apiVersion: v1, kind: Node, metadata: {name: n2}, status: {capacity: {cpu: "4"}}}
`

// serving is the preview of dir over objects, on a server of the test.
func serving(t *testing.T, dir, objects string) (*Server, func(path string, body any) (int, string)) {
	t.Helper()
	s, err := NewServer(page, func() (*Preview, *plugin.Report, error) {
		report, err := plugin.Check(t.Context(), dir)
		testza.AssertNoError(t, err)
		p, err := Open(dir)
		if err != nil {
			return nil, report, err
		}
		found, err := Objects([]byte(objects))
		return NewPreview(p, PreviewOptions{Objects: found, Now: now}), report, err
	})
	testza.AssertNoError(t, err)
	web := httptest.NewUnstartedServer(nil)
	web.Config.Handler = s.Handler(web.Listener.Addr())
	web.Start()
	t.Cleanup(func() { web.Close(); s.Close() })
	return s, func(path string, body any) (int, string) {
		t.Helper()
		method, sent := http.MethodGet, ""
		if body != nil {
			js, err := json.Marshal(body)
			testza.AssertNoError(t, err)
			method, sent = http.MethodPost, string(js)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, web.URL+path, strings.NewReader(sent))
		testza.AssertNoError(t, err)
		return do(t, req)
	}
}

func do(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	testza.AssertNoError(t, err)
	return resp.StatusCode, string(body)
}

func TestServer(t *testing.T) {
	dir := folder(t, map[string]string{"manifest.json": nodesManifest, "ui/nodes.yaml": nodesPage})
	s, ask := serving(t, dir, twoNodes)
	_, body := ask("/api/about", nil)
	var about About
	testza.AssertNoError(t, json.Unmarshal([]byte(body), &about))
	testza.AssertEqual(t, []Shown{{Template: "page/nodes", Slot: "page", Label: "Nodes", Subjects: []string{anySubject}}}, about.Templates)

	at := Look{Template: "page/nodes", Subject: anySubject}
	_, body = ask("/api/look", at)
	var seen Print
	testza.AssertNoError(t, json.Unmarshal([]byte(body), &seen))
	testza.AssertContains(t, seen.Outline, `field "Cordoned": 1 of 2`)
	var model struct {
		Blocks []struct {
			View *struct{ Query map[string]any }
		}
	}
	testza.AssertNoError(t, json.Unmarshal(seen.Model, &model))

	_, body = ask("/api/rows", map[string]any{"template": at.Template, "subject": at.Subject, "query": model.Blocks[1].View.Query, "ids": []string{"cel:metadata.name", "cel:spec.?unschedulable.orValue(false)"}})
	var rows []Row
	testza.AssertNoError(t, json.Unmarshal([]byte(body), &rows))
	testza.AssertEqual(t, 2, len(rows))
	testza.AssertEqual(t, `{"s":"n1"}`, string(rows[0].Cells[0]))
	testza.AssertEqual(t, `{"b":true}`, string(rows[0].Cells[1]))

	_, body = ask("/api/action", map[string]any{"template": at.Template, "subject": at.Subject, "key": "1:row:uncordon", "uid": rows[1].UID})
	testza.AssertContains(t, body, `"row":"Node n2"`)
	testza.AssertContains(t, body, `"toast":"n2 is back"`)
	_, body = ask("/api/around", at)
	testza.AssertContains(t, body, `"core.v1.nodes":[{`)

	code, body := ask("/api/look", Look{Template: "page/nothing"})
	testza.AssertEqual(t, http.StatusUnprocessableEntity, code)
	testza.AssertContains(t, body, "no template page/nothing loaded")

	// A page hears of each reload, and a plugin that does not load any more says why.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+hostOf(t, s)+"/api/changes", nil)
	testza.AssertNoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	next := func() string {
		for lines.Scan() {
			if lines.Text() != "" {
				return lines.Text()
			}
		}
		return ""
	}
	testza.AssertEqual(t, "data: 1", next())
	write(t, filepath.Join(dir, "manifest.json"), "{")
	s.Reload()
	testza.AssertEqual(t, "data: 2", next())
	_, body = ask("/api/about", nil)
	testza.AssertContains(t, body, `"error":"parsing manifest.json`)
	_, body = ask("/api/look", at)
	testza.AssertContains(t, body, "parsing manifest.json")
}

// hostOf serves s once more, and gives the address.
func hostOf(t *testing.T, s *Server) string {
	t.Helper()
	web := httptest.NewUnstartedServer(nil)
	web.Config.Handler = s.Handler(web.Listener.Addr())
	web.Start()
	t.Cleanup(web.CloseClientConnections)
	return web.Listener.Addr().String()
}

// Another site can neither read the preview under a name of its own nor send to it.
func TestServer_KeepsOthersOut(t *testing.T) {
	dir := folder(t, map[string]string{"manifest.json": nodesManifest, "ui/nodes.yaml": nodesPage})
	s, _ := serving(t, dir, twoNodes)
	host := hostOf(t, s)
	send := func(method, path string, change func(*http.Request)) int {
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+host+path, strings.NewReader("{}"))
		testza.AssertNoError(t, err)
		change(req)
		code, _ := do(t, req)
		return code
	}
	testza.AssertEqual(t, 200, send(http.MethodGet, "/api/about", func(*http.Request) {}))
	testza.AssertEqual(t, 403, send(http.MethodGet, "/api/about", func(r *http.Request) { r.Host = "evil.example" }))
	testza.AssertEqual(t, 403, send(http.MethodPost, "/api/look", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }))

	for _, addr := range []string{"0.0.0.0:0", "192.168.0.1:80", "example.com:80", "nothing"} {
		_, err := Listen(t.Context(), addr)
		testza.AssertNotNil(t, err, addr)
	}
	l, err := Listen(t.Context(), ":0")
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, strings.HasPrefix(l.Addr().String(), "127.0.0.1:"))
	testza.AssertNoError(t, l.Close())
	_, err = NewServer(fstest.MapFS{}, func() (*Preview, *plugin.Report, error) { return nil, nil, errors.New("not asked") })
	testza.AssertContains(t, err.Error(), "without its frontend")
}

const statesTab = `schema: ui/1.0
slot: detailTab
id: node
gvr: core.v1.nodes
label: Node
views:
  nodes: {gvr: core.v1.nodes}
data:
  other: {lookup: {gvr: core.v1.nodes, name: "'n2'"}}
  all: {lookupAll: {gvr: core.v1.nodes}}
blocks:
  - fields:
      items:
        - {label: CPU, value: {text: "status.?capacity.cpu.orValue('')"}}
        - {label: Other, value: {text: "data.other == null ? 'gone' : data.other.metadata.name"}}
        - {label: Nodes, value: {number: "size(data.all)"}}
        - {label: Counted, value: {number: views.nodes.count}}
  - actions:
      - {label: Mark, patch: {body: "{'metadata': {'labels': {'a': 'b'}}}"}}
`

// Every state is one that the evaluator knows from the app.
func TestPreview_States(t *testing.T) {
	p := open(t, folder(t, map[string]string{"manifest.json": nodesManifest, "ui/node.yaml": statesTab}))
	objects, err := Objects([]byte(twoNodes))
	testza.AssertNoError(t, err)
	v := NewPreview(p, PreviewOptions{Objects: objects, Now: now})
	templates, err := v.Templates()
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"Node n1", "Node n2"}, templates[0].Subjects)
	outline := func(state string) (out string, r *ui.Result) {
		t.Helper()
		testza.AssertNoError(t, v.With(t.Context(), Look{Template: "detailTab/node", Subject: "Node n1", State: state}, func(p *Panel) (err error) {
			out, err = p.Outline(t.Context())
			r = p.Result
			return err
		}))
		return out, r
	}
	is := func(state, want string) {
		t.Helper()
		got, _ := outline(state)
		testza.AssertEqual(t, "detailTab \"Node\"\n"+want, got)
	}
	is("", "  field \"CPU\": 1500m\n  field \"Other\": n2\n  field \"Nodes\": 2\n  field \"Counted\": 2\n  button \"Mark\": patch\n")
	is("loading", "  field \"CPU\": 1500m\n  field \"Other\": (loading)\n  field \"Nodes\": (loading)\n  field \"Counted\": (loading)\n  button \"Mark\": patch\n")
	is("empty", "  field \"CPU\": —\n  field \"Other\": gone\n  field \"Nodes\": 1\n  field \"Counted\": 1\n  button \"Mark\": patch\n")
	is("readOnly", "  read-only: Read-only mode is on for test\n  field \"CPU\": 1500m\n  field \"Other\": n2\n  field \"Nodes\": 2\n  field \"Counted\": 2\n  button \"Mark\": patch, disabled Read-only mode is on for test\n")
	failed, _ := outline("error")
	testza.AssertContains(t, failed, `field "Other": (error: data source other failed: the preview shows it so)`)
	stale, r := outline("stale")
	testza.AssertContains(t, string(r.JSON), `"state":"stale"`)
	testza.AssertContains(t, stale, `field "Other": n2 (out of date)`)
	testza.AssertNotNil(t, v.With(t.Context(), Look{Template: "detailTab/node", Subject: "Node n1", State: "no"}, func(*Panel) error { return nil }))
	testza.AssertNotNil(t, v.With(t.Context(), Look{Template: "detailTab/node", Subject: "Node n3"}, func(*Panel) error { return nil }))
}

// The tab that a case opens is only the first: what somebody clicks then is shown.
func TestPreview_TabOfACase(t *testing.T) {
	v := NewPreview(open(t, folder(t, map[string]string{
		"manifest.json": nodesManifest,
		"ui/nodes.yaml": "schema: ui/1.0\nslot: page\nid: nodes\nlabel: Nodes\nblocks:\n  - tabs:\n      - {id: one, label: One, blocks: [{text: first}]}\n      - {id: two, label: Two, blocks: [{text: second}]}\n",
		"testdata/ui/page/nodes/late/inputs.yaml": "tab: two\n",
	})), PreviewOptions{Now: now})
	for want, chosen := range map[string]map[string]string{"two": nil, "one": {"0": "one"}} {
		testza.AssertNoError(t, v.With(t.Context(), Look{Template: "page/nodes", Subject: "case late", Tabs: chosen}, func(p *Panel) error {
			got, err := p.Print(t.Context(), Look{Tabs: chosen})
			testza.AssertEqual(t, map[string]string{"0": want}, got.Tabs)
			testza.AssertContains(t, got.Outline, strings.ToUpper(want[:1])+want[1:]+"\": open")
			return err
		}))
	}
}

func TestFakeObjects(t *testing.T) {
	objects, err := FakeObjects(t.Context(), "pods=3,nodes=2")
	testza.AssertNoError(t, err)
	n := map[string]int{}
	for _, o := range objects {
		n[str(o, "kind")]++
	}
	testza.AssertEqual(t, 3, n["Pod"])
	testza.AssertEqual(t, 2, n["Node"])
	_, err = FakeObjects(t.Context(), "pods=100000")
	testza.AssertContains(t, err.Error(), "at most 5000 objects")
}

// A code input is helped as in klados, without a cluster.
func TestServer_Help(t *testing.T) {
	dir := folder(t, map[string]string{"manifest.json": nodesManifest, "ui/nodes.yaml": nodesPage})
	_, ask := serving(t, dir, twoNodes)
	of := map[string]any{"type": "object", "properties": map[string]any{"size": map[string]any{"type": "integer", "description": "How large."}}}
	for _, c := range []struct{ kind, text, rest, want string }{
		{"complete", "si", "", `{"before":"si","offers":[{"label":"size","detail":"integer","doc":"How large.","insert":"size: "}]}`},
		{"hover", "si", "ze: 1", `{"says":"size (integer)\nHow large."}`},
		{"lint", "size: a", "", `{"marks":[{"line":1,"from":6,"to":7,"text":"size: expected integer, got string"}]}`},
	} {
		code, body := ask("/api/help", map[string]any{"type": c.kind, "text": c.text, "rest": c.rest, "schema": of})
		testza.AssertEqual(t, http.StatusOK, code)
		testza.AssertEqual(t, c.want, strings.TrimSpace(body))
	}
}
