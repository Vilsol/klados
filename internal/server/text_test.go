package server_test

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"

	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/editor/schema"
)

// writer is an editor of the web app.
type writer struct {
	*applier
	seq int
}

func (a *applier) writes(of map[string]any) *writer {
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws/yaml", a.port), nil)
	testza.AssertNoError(a.T, err)
	a.Cleanup(func() { _ = conn.Close() })
	w := &writer{applier: &applier{T: a.T, conn: conn}}
	w.say(of)
	return w
}

// asks a question of the place §, or of all of a text without one, and gives the answers
// to it until one is what is wanted.
func (w *writer) asks(kind, text string, is func(schema.Answer) bool) {
	w.Helper()
	w.seq++
	before, after, _ := strings.Cut(text, "§")
	w.say(map[string]any{"type": kind, "seq": w.seq, "text": before, "rest": after})
	var last schema.Answer
	for {
		var f struct {
			Seq int
			schema.Answer
		}
		_ = w.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		if err := w.conn.ReadJSON(&f); err != nil {
			w.Fatalf("still another answer to %s %q: %+v, %v", kind, text, last, err)
		}
		w.say(map[string]any{"type": "taken"})
		if last = f.Answer; f.Seq == w.seq && is(last) {
			return
		}
	}
}

func (w *writer) offers(text string, want ...string) {
	w.Helper()
	w.asks("complete", text, func(a schema.Answer) bool {
		var got []string
		for _, o := range a.Offers {
			got = append(got, o.Label)
		}
		testza.AssertEqual(w.T, want, got, text)
		return true
	})
}

func (w *writer) says(text, want string) {
	w.Helper()
	w.asks("hover", text, func(a schema.Answer) bool {
		testza.AssertEqual(w.T, want, a.Says, text)
		return true
	})
}

func (w *writer) marks(text string, want ...string) {
	w.Helper()
	w.asks("lint", text, func(a schema.Answer) bool {
		var got []string
		for _, m := range a.Marks {
			got = append(got, fmt.Sprintf("%d:%d-%d %s", m.Line, m.From, m.To, m.Text))
		}
		return slices.Equal(want, got)
	})
}

const (
	configMaps = `{"openapi":"3.0.0","components":{"schemas":{"ConfigMap":{"type":"object","x-kubernetes-group-version-kind":[{"group":"","kind":"ConfigMap","version":"v1"}],"properties":{
		"apiVersion":{"type":"string"},"kind":{"type":"string"},"metadata":{"type":"object"},"immutable":{"type":"boolean","description":"Whether it stays as it is."},"data":{"type":"object","additionalProperties":{"type":"string"}}}}}}}`
	deployments = `{"openapi":"3.0.0","components":{"schemas":{"Deployment":{"type":"object","x-kubernetes-group-version-kind":[{"group":"apps","kind":"Deployment","version":"v1"}],"properties":{
		"apiVersion":{"type":"string"},"kind":{"type":"string"},"metadata":{"type":"object"},"spec":{"type":"object","properties":{"replicas":{"type":"integer"},"paused":{"type":"boolean"}}}}}}}}`
)

// schemas has the cluster describe two kinds, once late is closed.
func (a *applier) schemas(late <-chan struct{}) {
	a.c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body := map[string]string{"/openapi/v3/api/v1": configMaps, "/openapi/v3/apis/apps/v1": deployments}[r.URL.Path]
			if body == "" {
				api.ServeHTTP(w, r)
				return
			}
			<-late
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		})
	})
}

func now() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// While objects are written the browser is told what is wrong with the last text that it
// sent, and again once klados knows more of the cluster.
func TestText_Marks(t *testing.T) {
	a := newApplier(t)
	a.schemas(now())
	w := a.writes(map[string]any{"of": "objects", "context": a.c.ID, "namespace": "ns-000"})
	cm := "{apiVersion: v1, kind: ConfigMap, metadata: {name: a%s}}\n---\n"
	w.marks(fmt.Sprintf(cm, "")+fmt.Sprintf(cm, ", namespace: ns-000")+fmt.Sprintf(cm, ", namespace: nowhere")+"{apiVersion: v1, kind: Nothing, metadata: {name: x}}\n",
		"3:0-73 it is the same object as that of line 1", "5:0-74 there is no namespace nowhere in the cluster", "7:0-52 the cluster has no Nothing in v1")
	w.marks(fmt.Sprintf(cm, ""))
	w.marks("a: [", "1:0-4 did not find expected node content")
	w.marks("{apiVersion: v1, kind: Secret, metadata: {}, stringData: {password: hush}}", "1:0-74 metadata.name is missing")
	w.marks("apiVersion: v1\nkind: ConfigMap\nmetadata: {name: ž🐈, namespace: ns-000}\nimmutable: \"🐈\"\nmore: 1\n",
		"4:11-15 immutable: expected boolean, got string", `5:0-4 unknown field "more" in document`)
	testza.AssertLen(t, a.c.Writes(), 0)
}

// The help with a place is that of the kind of the object there. It waits for the cluster.
func TestText_Help(t *testing.T) {
	a := newApplier(t)
	late := make(chan struct{})
	a.schemas(late)
	w := a.writes(map[string]any{"of": "objects", "context": a.c.ID, "namespace": "ns-000"})
	time.AfterFunc(100*time.Millisecond, func() { close(late) })
	two := "apiVersion: v1\nkind: ConfigMap\n---\napiVersion: apps/v1\nkind: Deployment\nspec:\n  "
	w.offers(two+"re§", "paused", "replicas")
	w.offers("im§\n"+two, "data", "immutable", "metadata")
	w.offers("kind: Nothing\napiVersion: v1\n§")
	w.says("apiVersion: v1\nkind: ConfigMap\n# 🐈\nimmu§table: true\n", "immutable (boolean)\nWhether it stays as it is.")
	w.says("apiVersion: v1\nkind: ConfigMap\nimmutable: tr§ue\n", "")

	// A new object does not have to say yet what the user chose.
	w = a.writes(map[string]any{"of": "objects", "context": a.c.ID, "namespace": "ns-000", "create": true, "gvr": "apps.v1.deployments"})
	w.offers("§", "apiVersion", "kind", "metadata", "spec")
	w.offers("apiVersion: v1\nkind: ConfigMap\nimmutable: §", "true", "false")

	w = a.writes(map[string]any{"of": "object", "context": a.c.ID, "gvr": "core.v1.configmaps", "kind": "ConfigMap"})
	w.offers("§", "apiVersion", "data", "immutable", "kind", "metadata")
	w.marks("kind: ConfigMap\nimmutable: 1\n---\na: b\n", "2:11-12 immutable: expected boolean, got integer", "4:0-4 a second object begins here, and only one can be saved")

	// A cluster that does not answer has no help, but the syntax is checked.
	w = a.writes(map[string]any{"of": "object", "context": a.m.Clusters["other"].ID, "gvr": "core.v1.configmaps", "kind": "ConfigMap"})
	w.offers("§")
	w.marks("a: [", "1:0-4 did not find expected node content")
	testza.AssertLen(t, a.c.Writes(), 0)
}

// An editor that was opened while the cluster did not answer has its help once that does.
func TestText_HelpAfterAnOutage(t *testing.T) {
	a := newApplier(t)
	var down atomic.Bool
	a.c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch path, is := strings.CutPrefix(r.URL.Path, "/openapi/v3"); {
			case is && down.Load(): // its list too, by which klados finds what it has on disk
				http.Error(w, "", http.StatusBadGateway)
			case is && path != "":
				_, _ = io.WriteString(w, configMaps)
			default:
				api.ServeHTTP(w, r)
			}
		})
	})
	for _, of := range []string{"object", "value"} {
		down.Store(true)
		w := a.writes(map[string]any{"of": of, "context": a.c.ID, "gvr": "core.v1.configmaps", "kind": "ConfigMap"})
		w.offers("im§")
		down.Store(false)
		testenv.Eventually(t, "the help with "+of, func() bool {
			offered := 0
			w.asks("complete", "im§", func(a schema.Answer) bool { offered = len(a.Offers); return true })
			return offered == 5
		})
		w.marks("immutable: 1\n", "1:11-12 immutable: expected boolean, got integer")
	}
}

// The value of an input of a plugin can be of any type, and has the schema that the plugin
// says, or that of a kind.
func TestText_Value(t *testing.T) {
	a := newApplier(t)
	a.schemas(now())
	list := map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"from"}, "properties": map[string]any{
		"from": map[string]any{"type": "string"}, "how": map[string]any{"type": "string", "enum": []string{"fast", "slow"}}}}}
	w := a.writes(map[string]any{"of": "value", "schema": list})
	w.offers("- §", "from", "how")
	w.offers("- from: a\n  how: §", "fast", "slow")
	w.marks("- from: a\n  how: x\n", `2:7-8 [0].how: "x" is not one of fast, slow`)
	w.marks("a: b\n", "1:0-1 document: expected array, got object")
	w.marks("a: b: c\n", "1:0-7 mapping values are not allowed in this context")
	w.marks("# none yet\n")

	w = a.writes(map[string]any{"of": "value", "context": a.c.ID, "gvr": "apps.v1.deployments"})
	w.offers("spec:\n  §", "paused", "replicas")
	w.marks("spec:\n  replicas: x\n", "2:12-13 spec.replicas: expected integer, got string")
}
