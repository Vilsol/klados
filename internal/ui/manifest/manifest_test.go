package manifest_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	. "github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// writer is somebody with a Draft for cluster a.
type writer struct {
	*uitest.Loop
	*Draft
	t      *testing.T
	a      *uitest.Cluster
	made   *Item
	locked string
}

func write(t *testing.T, allowed bool, opt Options) *writer {
	t.Helper()
	cfg := uitest.Pods(3)
	cfg.Count[synthetic.GVRDeployments] = 2
	cfg.Count["core.v1.secrets"], cfg.BareKinds = 2, 1
	m := uitest.New(t, map[string]synthetic.Config{"a": cfg})
	m.AllowWrites = allowed
	svc := m.Boot(t)
	svc.App.ClusterManager().QuickMonitorForTest()
	w := &writer{Loop: uitest.NewLoop(), t: t, a: m.Clusters["a"]}
	be := inproc.New(svc, w.Post)
	ctx, end := context.WithCancel(context.Background())
	t.Cleanup(func() { end(); be.Close(); svc.Close() })
	be.Connect(w.a.ID)
	be.Activate(w.a.ID)
	opt.Backend, opt.Post, opt.Window, opt.Context = be, w.Post, ctx, w.a.ID
	opt.Changed, opt.Recheck = func() {}, func() {}
	opt.Locked = func() string { return w.locked }
	opt.Cluster = "prod"
	opt.Made = func(i *Item) { w.made = i }
	if opt.Namespace == "" {
		opt.Namespace = "ns-000"
	}
	w.Draft = Open(ctx, opt)
	w.Until(t, "what the cluster serves", w.Knows)
	return w
}

func (w *writer) types(text string) {
	w.Session.Doc.SelectAll()
	w.Session.Doc.Paste(text)
}

// problems are those of the Linter, by line.
func (w *writer) problems() (out []string) {
	w.t.Helper()
	found, err := w.Lint(w.Text())
	testza.AssertNoError(w.t, err)
	for _, p := range found {
		out = append(out, strings.TrimSpace(w.Session.Doc.Text().Line(w.Session.Doc.Text().LineOf(p.From)))+": "+p.Message)
	}
	return out
}

func (w *writer) checked() {
	w.t.Helper()
	w.Check()
	w.Until(w.t, "the check", func() bool { return w.Stage == Asking })
}

func (w *writer) sent() {
	w.t.Helper()
	w.Send()
	w.Until(w.t, "the end", func() bool { return w.Stage == Done })
}

func (w *writer) says() (out []string) {
	for _, i := range w.Items {
		out = append(out, i.Title()+" "+i.Says())
	}
	return out
}

const several = `# a comment
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: app-0000000
  namespace: ns-000
spec:
  replicas: 9
---
apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: Pod
    metadata:
      name: fresh
    spec:
      priority: 1
  - apiVersion: v1
    kind: Node
    metadata:
      name: n
      namespace: ns-000
      managedFields: []
`

const (
	theDeployment = "/apis/apps/v1/namespaces/ns-000/deployments/app-0000000"
	thePod        = "/api/v1/namespaces/ns-000/pods/fresh"
	theNode       = "/api/v1/nodes/n"
)

// A check that comes before it is known what the cluster serves waits for that.
func TestCheck_Early(t *testing.T) {
	w := write(t, true, Options{})
	again := w.Forget()
	w.types(several)
	w.Check()
	testza.AssertEqual(t, Trying, w.Stage)
	again()
	w.Until(t, "the check", func() bool { return w.Stage == Asking })
	testza.AssertEqual(t, "2 new, 1 changed", w.Summary())
}

// Nothing is changed by the check, and then each object goes out once.
func TestApply(t *testing.T) {
	w := write(t, true, Options{})
	testza.AssertEqual(t, "there is nothing in it yet", w.Unready())
	testza.AssertFalse(t, w.Unsent())
	w.types(several)
	testza.AssertTrue(t, w.Unsent())
	testza.AssertLen(t, w.problems(), 0)
	w.checked()
	testza.AssertEqual(t, []string{"Deployment ns-000/app-0000000 would be changed", "Pod ns-000/fresh would be created", "Node n would be created"}, w.says())
	testza.AssertEqual(t, "2 new, 1 changed", w.Summary())
	testza.AssertLen(t, w.a.Writes(), 0)
	tries := w.a.Tries()
	slices.Sort(tries)
	testza.AssertEqual(t, []string{"PATCH " + thePod + " (dry run)", "PATCH " + theNode + " (dry run)", "PATCH " + theDeployment + " (dry run)"}, tries)
	w.sent()
	testza.AssertEqual(t, "2 created, 1 changed", w.Summary())
	testza.AssertEqual(t, []string{"PATCH " + theDeployment, "PATCH " + thePod, "PATCH " + theNode}, w.a.Writes())
	testza.AssertTrue(t, w.Complete())
	testza.AssertFalse(t, w.Unsent(), "nothing is lost with it")
	w.Send()
	testza.AssertEqual(t, Done, w.Stage)

	// Applied once more, nothing changes.
	w.Back()
	w.checked()
	testza.AssertEqual(t, "3 as they are", w.Summary())
	w.sent()
	testza.AssertEqual(t, "3 unchanged", w.Summary())
}

// What is wrong is found before the cluster is asked, with its line.
func TestProblems(t *testing.T) {
	w := write(t, true, Options{})
	w.types("apiVersion: v1\nkind: Pod\n  name: x\n")
	testza.AssertEqual(t, []string{"name: x: mapping values are not allowed in this context"}, w.problems())
	w.Check()
	w.Until(t, "the check", func() bool { return w.Stage == Writing })
	testza.AssertEqual(t, "This cannot be read: line 3: mapping values are not allowed in this context", w.Trouble)
	w.types("# nothing\n---\n")
	w.Check()
	w.Until(t, "the check", func() bool { return w.Stage == Writing })
	testza.AssertEqual(t, "This cannot be read: there is no object in it", w.Trouble)

	w.types(`kind: Pod
---
apiVersion: example.org/v1
kind: Foo
metadata: {name: x}
---
apiVersion: v1
kind: Pod
metadata:
  name: x
  namespace: nowhere
---
apiVersion: v1
kind: Pod
metadata:
  labels: {}
---
apiVersion: v1
kind: Pod
metadata:
  name: twice
---
apiVersion: v1
kind: Pod
metadata:
  name: twice
  namespace: ns-000
`)
	want := []string{
		"kind: Pod: apiVersion is missing",
		"kind: Foo: the cluster has no Foo in example.org/v1",
		"namespace: nowhere: there is no namespace nowhere in the cluster",
		"metadata:: metadata.name is missing",
		"apiVersion: v1: it is the same object as that of line 18",
	}
	testza.AssertLen(t, w.problems(), 4, "the cluster is only asked about Foo now")
	w.Until(t, "the answer", func() bool { return len(w.problems()) > 4 })
	testza.AssertEqual(t, want, w.problems())
	w.checked()
	testza.AssertEqual(t, "1 new, 5 refused", w.Summary())
	testza.AssertEqual(t, []string{"PATCH /api/v1/namespaces/ns-000/pods/twice (dry run)"}, w.a.Tries())
	testza.AssertLen(t, w.Sendable(), 1)
}

// An object whose namespace comes with it cannot be tried, and goes out after it.
func TestApply_WithItsNamespace(t *testing.T) {
	w := write(t, true, Options{})
	w.types("apiVersion: v1\nkind: Pod\nmetadata: {name: x, namespace: ours}\n---\napiVersion: v1\nkind: Namespace\nmetadata: {name: ours}\n")
	testza.AssertLen(t, w.problems(), 0)
	w.checked()
	testza.AssertEqual(t, []string{"Namespace ours would be created", "Pod ours/x not tried: its namespace is made with it"}, w.says())
	testza.AssertContains(t, shown(w.Items[1]), "|kind: Pod|")
	w.sent()
	testza.AssertEqual(t, []string{"PATCH /api/v1/namespaces/ours", "PATCH /api/v1/namespaces/ours/pods/x"}, w.a.Writes())
}

// status answers requests that match with a failure.
func (w *writer) status(code int, body string, match func(*http.Request) bool) {
	w.a.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if !match(r) {
				api.ServeHTTP(rw, r)
				return
			}
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(code)
			_, _ = io.WriteString(rw, body)
		})
	})
}

func isDry(r *http.Request) bool { return r.URL.Query().Get("dryRun") != "" }

// What the cluster refuses is left out, at its line; the rest can go.
func TestApply_Refused(t *testing.T) {
	w := write(t, true, Options{})
	w.status(422, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Invalid","code":422,"message":"it is invalid","details":{"causes":[{"reason":"FieldValueInvalid","message":"must be positive","field":"spec.priority"}]}}`, func(r *http.Request) bool {
		return r.Method == http.MethodPatch && r.URL.Path == thePod
	})
	w.types(several)
	w.checked()
	testza.AssertEqual(t, "Pod ns-000/fresh is left out: line 19: spec.priority: must be positive", w.says()[0], "what is wrong is on top")
	testza.AssertEqual(t, 19, w.Items[0].LineOfTrouble())
	w.Back()
	testza.AssertEqual(t, "spec.priority: must be positive", w.Session.Problems()[0].Message)
	w.checked()
	w.sent()
	testza.AssertEqual(t, "1 created, 1 changed, 1 refused", w.Summary())
	testza.AssertEqual(t, "Not all of it was done in prod", w.Page().Title)
	testza.AssertEqual(t, "Pod ns-000/fresh is left out: line 19: spec.priority: must be positive", w.says()[0])
	testza.AssertTrue(t, w.Unsent(), "what was refused is still to be sent")
	testza.AssertEqual(t, []string{"PATCH " + theDeployment, "PATCH " + theNode}, w.a.Writes())
}

func TestApply_StopAndOutage(t *testing.T) {
	w := write(t, true, Options{})
	w.types(several)
	w.checked()
	held, release := w.a.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch && !isDry(r) })
	w.Send()
	<-held
	testza.AssertTrue(t, w.Unsent())
	w.Back()
	testza.AssertEqual(t, Sending, w.Stage, "not while something is on its way")
	w.Stop()
	release()
	w.Until(t, "the end", func() bool { return w.Stage == Done })
	testza.AssertEqual(t, "1 changed, 2 not sent", w.Summary())
	testza.AssertLen(t, w.a.Writes(), 1)

	// The cluster goes away with an object on its way: that one may be there.
	w.Back()
	w.checked()
	held, release = w.a.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch && !isDry(r) })
	defer release()
	w.Send()
	<-held
	w.a.Net.Refuse()
	w.Until(t, "the end", func() bool { return w.Stage == Done })
	testza.AssertEqual(t, "1 uncertain, 2 not sent", w.Summary())
	testza.AssertLen(t, w.a.Writes(), 2, "none is sent twice")
	w.Back()
	w.Check()
	w.Until(t, "the check", func() bool { return w.Stage == Writing })
	testza.AssertContains(t, w.Trouble, "The cluster could not be asked: ")
	testza.AssertEqual(t, several, w.Text())
}

// Where nothing may be written all but the last step is there.
func TestApply_ReadOnly(t *testing.T) {
	w := write(t, false, Options{})
	w.locked = "it is read-only"
	w.types(several)
	w.checked()
	testza.AssertEqual(t, "2 new, 1 changed", w.Summary())
	w.Send()
	testza.AssertEqual(t, Asking, w.Stage)
	w.locked = "" // the services still know
	w.sent()
	testza.AssertEqual(t, "3 not sent", w.Summary())
	testza.AssertContains(t, w.says()[0], "is read-only")
	testza.AssertLen(t, w.a.Writes(), 0)
}

const widget = "apiVersion: example.com/v1\nkind: Widget\nmetadata:\n  name: w\nspec:\n  size: 1\n"

// theirs has another API server than the cluster's own serve the Widgets.
func (w *writer) theirs() {
	w.status(200, `{"apiVersion":"apiregistration.k8s.io/v1","kind":"APIService","metadata":{"name":"v1.example.com"},"spec":{"service":{"name":"s","namespace":"n"}}}`,
		func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/apiservices/v1.example.com") })
}

// What cannot be tried says why, with all that would be sent, and can be sent.
func TestApply_Untried(t *testing.T) {
	w := write(t, true, Options{})
	w.theirs()
	w.types(several + "---\n" + widget)
	w.checked()
	const all = "Widget ns-000/w not tried: another API server than the cluster's own serves example.com/v1, and asking that one might already write"
	testza.AssertEqual(t, all, w.says()[3])
	testza.AssertEqual(t, "2 new, 1 changed, 1 not tried", w.Summary())
	testza.AssertEqual(t, 1, w.Untried())
	testza.AssertEqual(t, 3, len(w.a.Tries()), "%v", w.a.Tries())
	testza.AssertEqual(t, "apiVersion: example.com/v1|kind: Widget|metadata:|  name: w|  namespace: ns-000|spec:|  size: 1", shown(w.Items[3]))
	w.sent()
	testza.AssertEqual(t, "PATCH /apis/example.com/v1/namespaces/ns-000/widgets/w", w.a.Writes()[3])
	testza.AssertEqual(t, "3 created, 1 changed", w.Summary())

	// The one that is there now is read, and that is all.
	w.Back()
	w.types(widget)
	w.checked()
	testza.AssertContains(t, w.says()[0], "Widget ns-000/w not tried, and there is one already: ")
	testza.AssertEqual(t, 4, len(w.a.Writes()))
}

func shown(i *Item) string {
	var out []string
	for _, l := range i.Trial.Lines {
		out = append(out, l.Text)
	}
	return strings.Join(out, "|")
}

func TestCreate(t *testing.T) {
	kind := backend.Kind{GVR: synthetic.GVRDeployments, Kind: "Deployment", Namespaced: true}
	w := write(t, true, Options{Create: true, Kind: kind, Namespace: "ns-001"})
	w.Until(t, "the templates", func() bool { return w.Templates != nil })
	testza.AssertContains(t, w.Text(), "metadata:\n  name: \"\"\n  namespace: ns-001\n")
	testza.AssertFalse(t, w.Unsent(), "nobody typed it")
	testza.AssertEqual(t, []string{`name: "": metadata.name is missing`}, w.problems())

	doc := w.Session.Doc
	at := strings.Index(w.Text(), `name: ""`) + len(`name: "`)
	doc.SetCursor(at, false)
	doc.Type("web")
	testza.AssertTrue(t, w.Unsent())
	typed := w.Text()
	w.Use(1)
	testza.AssertFalse(t, w.Unsent())
	testza.AssertEqual(t, 1, w.Template)
	doc.Undo()
	testza.AssertEqual(t, typed, w.Text(), "what was typed can be brought back")
	w.checked()
	testza.AssertEqual(t, []string{"Deployment ns-001/web would be created"}, w.says())
	w.sent()
	testza.AssertEqual(t, "Created Deployment ns-001/web", w.made.Told())
	const all = "POST /apis/apps/v1/namespaces/ns-001/deployments"
	testza.AssertEqual(t, []string{all}, w.a.Writes())
	testza.AssertEqual(t, []string{all + " (dry run)"}, w.a.Tries())

	w.Back()
	w.checked()
	testza.AssertContains(t, w.says()[0], "is left out: ")
	testza.AssertContains(t, w.says()[0], "already exists")
}

// A text may have several objects. Two whose names the cluster makes up are not the same.
func TestCreate_Several(t *testing.T) {
	w := write(t, true, Options{Create: true, Kind: backend.Kind{GVR: synthetic.GVRPods, Kind: "Pod", Namespaced: true}})
	one := "apiVersion: v1\nkind: Pod\nmetadata:\n  generateName: web-\n"
	w.types(one + "---\n" + one + "---\n" + configMap("cm", "a: b"))
	testza.AssertLen(t, w.problems(), 0)
	w.checked()
	testza.AssertEqual(t, []string{"Pod ns-000/web- would be created", "Pod ns-000/web- would be created", "ConfigMap ns-000/cm would be created"}, w.says())
	testza.AssertEqual(t, "Create 3 objects", w.Page().Send)
	w.sent()
	testza.AssertLen(t, w.a.Writes(), 3)
	testza.AssertTrue(t, w.Complete())
	testza.AssertNil(t, w.made, "there is no telling which one to open")
}

func TestFilled(t *testing.T) {
	bare := "apiVersion: \"\"\nkind: \"\"\nmetadata:\n  name: \"\"\nspec: {}\n"
	testza.AssertEqual(t, "apiVersion: example.org/v1\nkind: Foo\nmetadata:\n  name: \"\"\n  namespace: shop\nspec: {}\n",
		Filled(bare, backend.Kind{GVR: "example.org.v1.foos", Kind: "Foo", Namespaced: true}, "shop"))
	testza.AssertEqual(t, "apiVersion: v1\nkind: Node\nmetadata:\n  name: \"\"\nspec: {}\n", Filled(bare, backend.Kind{GVR: "core.v1.nodes", Kind: "Node"}, "shop"))
}

const openAPI = `{"openapi":"3.0.0","components":{"schemas":{"io.k8s.api.apps.v1.Deployment":{"type":"object","description":"A Deployment.","properties":{"apiVersion":{"type":"string"},"kind":{"type":"string"},"metadata":{"type":"object","properties":{"name":{"type":"string"},"namespace":{"type":"string"}}},"spec":{"type":"object","properties":{"replicas":{"type":"integer","description":"How many pods there are to be."}}}},"x-kubernetes-group-version-kind":[{"group":"apps","kind":"Deployment","version":"v1"}]}}}}`

// The schema of the cluster checks the text, completes it and explains it.
func TestSchema(t *testing.T) {
	w := write(t, true, Options{})
	w.status(200, openAPI, func(r *http.Request) bool { return r.URL.Path == "/openapi/v3/apis/apps/v1" })
	w.types("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: x\nspec:\n  replicas: many\n  \n")
	w.problems()
	w.Until(t, "the schema", func() bool { return w.Schemas() != nil })
	testza.AssertLen(t, w.problems(), 1)
	testza.AssertContains(t, w.problems()[0], "replicas: many: ")
	text := w.Text()
	help := w.Help()
	testza.AssertContains(t, help.Hover(w.Session, strings.Index(text, "replicas")), "How many pods there are to be.")
	w.types("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: x\nspec:\n  ")
	list := help.Complete(w.Session, len(w.Text()))
	testza.AssertEqual(t, "replicas", list.Items[0].Label)
}

const (
	gadgets = "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: gadgets.shop.org\nspec:\n  group: shop.org\n  scope: Namespaced\n  names: {plural: gadgets, kind: Gadget}\n  versions:\n  - {name: v1, served: true, storage: true}\n  - {name: v0, served: false, storage: false}\n"
	gadget  = "apiVersion: shop.org/v1\nkind: Gadget\nmetadata:\n  name: g\n"
)

// served answers for kinds of shop.org, whatever the cluster has.
type served struct {
	Backend
	asked []backend.KindName
	kind  func() backend.Found
}

func (s *served) FindKinds(ctx context.Context, id cluster.ContextID, names []backend.KindName, fn func(Known, error)) {
	s.Backend.FindKinds(ctx, id, names, func(found Known, err error) {
		for _, name := range names {
			if s.asked = append(s.asked, name); strings.HasPrefix(name.APIVersion, "shop.org/") {
				found[name] = s.kind()
			}
		}
		fn(found, err)
	})
}

func (w *writer) serves(kind func() backend.Found) (s *served) {
	w.SetBackend(func(b Backend) Backend {
		s = &served{Backend: b, kind: kind}
		return s
	})
	return s
}

// The definition of a kind goes out before the objects of it, wherever it stands, and
// they wait until the cluster serves it.
func TestApply_WithItsDefinition(t *testing.T) {
	w := write(t, true, Options{})
	is := backend.Found{}
	s := w.serves(func() backend.Found { return is })
	w.types(gadget + "---\n" + strings.Replace(gadget, "v1", "v0", 1) + "---\n" + gadgets)
	w.checked()
	testza.AssertEqual(t, []string{
		"Gadget g is left out: line 7: the cluster has no Gadget in shop.org/v0",
		"CustomResourceDefinition gadgets.shop.org would be created",
		"Gadget ns-000/g not tried: its kind is made with it",
	}, w.says())
	testza.AssertEqual(t, "1 object says no namespace, and goes to ns-000.", w.Page().Filled)
	s.asked = nil
	w.Send()
	w.Until(t, "the question whether it is served", func() bool { return len(s.asked) > 2 })
	testza.AssertEqual(t, []string{"PATCH /apis/apiextensions.k8s.io/v1/customresourcedefinitions/gadgets.shop.org"}, w.a.Writes())
	is.Kind = backend.Kind{GVR: "shop.org.v1.gadgets", Kind: "Gadget", Namespaced: true}
	w.Until(t, "the end", func() bool { return w.Stage == Done })
	testza.AssertEqual(t, "PATCH /apis/shop.org/v1/namespaces/ns-000/gadgets/g", w.a.Writes()[1])

	// Without the definition nothing is sent of what needs it.
	w.Back()
	is = backend.Found{}
	w.status(403, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"no"}`, func(r *http.Request) bool {
		return r.Method == http.MethodPatch && !isDry(r) && strings.Contains(r.URL.Path, "/customresourcedefinitions/")
	})
	w.types(gadget + "---\n" + strings.Replace(gadgets, "scope", "preserveUnknownFields: false\n  scope", 1))
	w.checked()
	before := len(w.a.Writes())
	w.sent()
	testza.AssertEqual(t, []string{"CustomResourceDefinition gadgets.shop.org failed: no", "Gadget ns-000/g not sent: the definition of its kind was not applied"}, w.says())
	testza.AssertEqual(t, before+1, len(w.a.Writes()))
}

func TestApply_StoppedBeforeItsKindIsServed(t *testing.T) {
	w := write(t, true, Options{})
	s := w.serves(func() backend.Found { return backend.Found{} })
	w.types(gadget + "---\n" + gadgets)
	w.checked()
	s.asked = nil
	w.Send()
	w.Until(t, "the question whether it is served", func() bool { return len(s.asked) > 0 })
	w.Stop()
	w.Until(t, "the end", func() bool { return w.Stage == Done })
	testza.AssertEqual(t, "1 created, 1 not sent", w.Summary())
}

// The cluster is asked about a kind that it does not list, such as an older version of
// one, and once.
func TestCheck_KindsOfOtherVersions(t *testing.T) {
	w := write(t, true, Options{})
	found := backend.Found{Kind: backend.Kind{GVR: "shop.org.v1.gadgets", Kind: "Gadget", Namespaced: true}}
	s := w.serves(func() backend.Found { return found })
	w.types(gadget + "---\n" + several)
	testza.AssertLen(t, w.problems(), 0, "it is not known yet")
	w.Until(t, "the answer", func() bool { return len(s.asked) > 0 })
	w.checked()
	testza.AssertEqual(t, []backend.KindName{{APIVersion: "shop.org/v1", Kind: "Gadget"}}, s.asked)
	testza.AssertEqual(t, "Gadget ns-000/g", w.Items[0].Title())
	w.Back()

	found = backend.Found{Err: errors.New("the server is busy")}
	w.types(strings.Replace(gadget, "v1", "v2", 1))
	w.checked()
	testza.AssertEqual(t, "Gadget g is left out: line 2: it is not known whether the cluster has Gadget in shop.org/v2: the server is busy", w.says()[0])
}

// A check of a cluster that never said what it serves, and does not answer, ends.
func TestCheck_NothingKnownAndNoAnswer(t *testing.T) {
	w := write(t, true, Options{})
	w.types(several)
	w.a.Net.Refuse()
	w.Until(t, "the outage", func() bool {
		if w.Trouble != "" {
			return true
		}
		if w.Stage == Asking {
			w.Back()
		}
		w.Check()
		return false
	})
	w.Forget()
	w.Check()
	testza.AssertEqual(t, "", w.Trouble)
	w.Until(t, "the answer", func() bool { return w.Trouble != "" })
	testza.AssertEqual(t, Writing, w.Stage)
	testza.AssertContains(t, w.Trouble, "The cluster could not be asked: ")
}
