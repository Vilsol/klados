package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/author"
	"github.com/Vilsol/klados/internal/testenv"
)

const shopPod = "{apiVersion: v1, kind: Pod, metadata: {name: web, namespace: shop}, status: {phase: Running}}\n"

func TestPluginPreview(t *testing.T) {
	files := podPlugin(`"get"`)
	files["pod.yaml"] = shopPod
	dir := folder(t, files)
	object := filepath.Join(dir, "pod.yaml")

	out, status := run(t, newPluginPreviewCmd(), dir, "--object", object)
	testza.AssertEqual(t, 0, status, out)
	testza.AssertEqual(t, "── detailTab/pod, Pod shop/web\ndetailTab \"Pod\"\n  field \"Phase\": Running\n", out)
	out, status = run(t, newPluginPreviewCmd(), dir, "--object", object, "--state", "readOnly", "--json")
	testza.AssertEqual(t, 0, status, out)
	var prints []author.Print
	testza.AssertNoError(t, json.Unmarshal([]byte(out), &prints))
	testza.AssertContains(t, string(prints[0].Model), `"readOnly"`)

	out, status = run(t, newPluginPreviewCmd(), dir)
	testza.AssertEqual(t, 2, status)
	testza.AssertContains(t, out, "give objects of its kind with --object")
	_, status = run(t, newPluginPreviewCmd(), dir, "--object", filepath.Join(dir, "nothing.yaml"))
	testza.AssertEqual(t, 2, status)
	out, status = run(t, newPluginPreviewCmd(), dir, "--serve=0.0.0.0:0")
	testza.AssertNotEqual(t, 0, status, out)
}

// A preview has the first tab open and no dialog, but for --tab and --dialog.
func TestPluginPreview_TabAndDialog(t *testing.T) {
	files := podPlugin(`"get", "patch"`)
	files["pod.yaml"] = shopPod
	files["ui/pod.yaml"] = `schema: ui/1.0
slot: detailTab
id: pod
label: Pod
gvr: core.v1.pods
dialogs:
  mark: {title: Mark, form: {id: m, inputs: [{id: a, label: A, type: text}]}, submit: {label: Set, patch: {body: "{'metadata': {'labels': {'a': input.a}}}"}}}
blocks:
  - tabs:
      - {id: one, label: One, blocks: [{text: First}]}
      - {id: two, label: Two, blocks: [{text: Second}, {actions: [{label: Mark, dialog: mark}]}]}
`
	files["ui/name.yaml"] = "schema: ui/1.0\nslot: listColumn\nid: name\nlabel: Name\ngvr: core.v1.pods\nvalue: {text: metadata.name}\n"
	dir := folder(t, files)
	shown := func(args ...string) (string, int) {
		return run(t, newPluginPreviewCmd(), append([]string{dir, "--object", filepath.Join(dir, "pod.yaml")}, args...)...)
	}
	out, status := shown()
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, "text: First")
	out, status = shown("--tab", "two")
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, "text: Second")
	testza.AssertContains(t, out, `"Mark" would open a dialog: {"dialog":"mark"}`)
	testza.AssertFalse(t, strings.Contains(out, "listColumn"), out)
	out, status = shown("--dialog", "mark")
	testza.AssertEqual(t, 0, status, out)
	testza.AssertContains(t, out, "dialog \"Mark\"\n    input \"A\": text\n    button \"Set\": patch\n")
	out, status = shown("--template", "detailTab/pod", "--tab", "three")
	testza.AssertEqual(t, 2, status)
	testza.AssertContains(t, out, "detailTab/pod has no tab three; it has one, two")
}

func TestPluginPreview_Serve(t *testing.T) {
	webAssets = fstest.MapFS{"preview/index.html": {Data: []byte("the page")}}
	t.Cleanup(func() { webAssets = nil })
	files := podPlugin(`"get"`)
	files["pod.yaml"] = shopPod
	dir := folder(t, files)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- execute(ctx, newPluginPreviewCmd(), w, dir, "--serve=127.0.0.1:0", "--object", filepath.Join(dir, "pod.yaml"))
	}()
	line, err := bufio.NewReader(r).ReadString('\n')
	testza.AssertNoError(t, err)
	url := strings.Fields(line)[0]
	get := func(path string) string {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+path, nil)
		testza.AssertNoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		defer resp.Body.Close()
		testza.AssertContains(t, resp.Header.Get("Content-Security-Policy"), "script-src 'self'")
		body, err := io.ReadAll(resp.Body)
		testza.AssertNoError(t, err)
		return string(body)
	}
	testza.AssertEqual(t, "the page", get(""))
	testza.AssertContains(t, get("api/about"), `"revision":1`)

	// The change of a file comes as the next event.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"api/changes", nil)
	testza.AssertNoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	events := bufio.NewReader(resp.Body)
	event, err := events.ReadString('\n')
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "data: 1\n", event)
	write(t, filepath.Join(dir, "ui/pod.yaml"), strings.Replace(podTab, "label: Pod", "label: The pod", 1))
	for event == "data: 1\n" || event == "\n" {
		event, err = events.ReadString('\n')
		testza.AssertNoError(t, err)
	}
	testza.AssertContains(t, get("api/about"), `"label":"The pod"`)
	_ = resp.Body.Close()
	cancel()
	testza.AssertNoError(t, <-done)
}

// saves is somebody who saves a file as soon as they are told where the page is.
type saves struct {
	io.Writer
	file func()
}

func (s saves) Write(p []byte) (int, error) {
	s.file()
	return s.Writer.Write(p)
}

func TestPluginPreview_ServeMissesNoChange(t *testing.T) {
	webAssets = fstest.MapFS{"preview/index.html": {Data: []byte("the page")}}
	t.Cleanup(func() { webAssets = nil })
	dir := folder(t, podPlugin(`"get"`))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- execute(ctx, newPluginPreviewCmd(), saves{w, func() {
			write(t, filepath.Join(dir, "ui/pod.yaml"), strings.Replace(podTab, "label: Pod", "label: The pod", 1))
		}}, dir, "--serve=127.0.0.1:0")
	}()
	line, err := bufio.NewReader(r).ReadString('\n')
	testza.AssertNoError(t, err)
	testenv.Eventually(t, "the change", func() bool {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, strings.Fields(line)[0]+"api/about", nil)
		testza.AssertNoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		testza.AssertNoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		testza.AssertNoError(t, err)
		return strings.Contains(string(body), `"label":"The pod"`)
	})
	cancel()
	testza.AssertNoError(t, <-done)
}
