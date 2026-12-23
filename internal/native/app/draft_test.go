package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/desktop/portal/portaltest"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/manifest"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const twoObjects = `apiVersion: v1
kind: Pod
metadata:
  name: fresh
  namespace: ns-000
spec:
  terminationGracePeriodSeconds: 5
---
apiVersion: v1
kind: Pod
metadata:
  name: pod-0000000
  namespace: ns-000
spec:
  terminationGracePeriodSeconds: 60
`

const (
	freshPod = "PATCH /api/v1/namespaces/ns-000/pods/fresh"
	oldPod   = "PATCH /api/v1/namespaces/ns-000/pods/pod-0000000"
)

func (u *user) manifest() string { return u.client.draft.m.Session.Doc.Text().String() }

// Pasted, looked at, asked about and applied, by the keyboard.
func TestApply(t *testing.T) {
	u, prod := writer(t, two())
	u.desk.clipboard = twoObjects
	u.press("Ctrl+K")
	u.types("apply a manifest")
	u.press("Enter")
	u.sees("dialog", "Apply a manifest to prod")
	u.isAt("textarea", "Apply a manifest to prod")
	u.off("button", "Check, and see what would change")
	u.client.shot("apply-empty", 1)
	u.press("Ctrl+V")
	u.client.shot("apply-text", 1)
	testza.AssertEqual(t, twoObjects, u.manifest())
	u.press("Ctrl+Enter")
	u.sees("group", "Apply 2 objects to prod?")
	u.sees("text", "1 new, 1 changed")
	u.reads("item", "Pod ns-000/fresh", "would be created")
	u.reads("item", "Pod ns-000/pod-0000000", "would be changed")
	testza.AssertLen(t, prod.Writes(), 0)
	testza.AssertLen(t, prod.Tries(), 2)
	u.isAt("group", "Objects")
	u.press("Down")
	u.reads("textarea", "Changes of Pod ns-000/pod-0000000", "1 added, 1 removed")
	u.client.shot("apply-asks", 1)
	u.press("Ctrl+Enter")
	testza.AssertLen(t, prod.Writes(), 0, "that key never sends anything")

	u.click("button", "Apply 2 objects")
	u.sees("group", "Applied in prod")
	u.reads("item", "Pod ns-000/fresh", "created")
	u.reads("item", "Pod ns-000/pod-0000000", "changed")
	testza.AssertEqual(t, []string{freshPod, oldPod}, prod.Writes())
	u.client.shot("apply-done", 1)
	u.press("Escape")
	u.misses("dialog", "…")
	u.isAt("grid", "Pods")
	testza.AssertLen(t, prod.Writes(), 2)
}

// What is wrong is said at its line before the cluster is asked, and what was
// typed is not lost without a question.
func TestApply_ProblemsAndLeaving(t *testing.T) {
	u, prod := writer(t, two())
	u.press("Ctrl+O")
	u.isAt("textarea", "Apply a manifest to prod")
	u.types("kind: Pod")
	u.sees("text", "Line 1: apiVersion is missing")
	u.press("Enter")
	u.types("  x: 1")
	u.sees("text", "Line 2: mapping values are not allowed in this context")
	u.press("Ctrl+Enter")
	u.sees("group", "This cannot be read: line 2: …")
	typed := u.manifest()

	u.press("Escape", "Tab", "Escape")
	u.sees("text", "Discard what you wrote?")
	u.isAt("button", "Go on")
	u.press("Escape")
	u.isAt("textarea", "Apply a manifest to prod")
	testza.AssertEqual(t, typed, u.manifest())
	u.click("button", "Cancel")
	u.press("Enter")
	u.client.quit(u.w) // the window is closed
	u.click("button", "Discard")
	u.misses("dialog", "…")
	testza.AssertLen(t, slices.Concat(prod.Writes(), prod.Tries()), 0)

	// With nothing in it nothing is asked.
	u.press("Ctrl+O")
	testza.AssertEqual(t, "", u.manifest())
	u.press("Escape", "Escape")
	u.misses("dialog", "…")
}

const widget = `apiVersion: example.com/v1
kind: Widget
metadata:
  name: w
  namespace: ns-000
spec:
  size: 1
`

// hidden answers as an API server that does not say who serves what.
func hidden(api http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/apis/apiregistration.k8s.io/") || strings.HasPrefix(r.URL.Path, "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"you may not"}`)
			return
		}
		api.ServeHTTP(w, r)
	})
}

func withWidgets() map[string]synthetic.Config {
	prod := uitest.Pods(30)
	prod.BareKinds = 1
	return map[string]synthetic.Config{"prod": prod}
}

// What cannot be tried is not, and the question says so and shows it.
func TestApply_Untried(t *testing.T) {
	const why = "not tried: klados may not read whether the cluster's own API server serves example.com/v1, and asking another one might already write"
	u, prod := writer(t, withWidgets())
	prod.Wrap(hidden)
	u.desk.clipboard = widget + "---\n" + twoObjects
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	u.sees("group", "Apply 3 objects to prod?")
	u.reads("item", "Widget ns-000/w", why)
	u.sees("group", "1 object was not tried, so nobody checked what it changes. It would be sent as it is shown.")
	u.sees("group", "Widget ns-000/w "+why)
	u.sees("textarea", "What would be sent of Widget ns-000/w")
	testza.AssertLen(t, prod.Writes(), 0)
	testza.AssertLen(t, prod.Tries(), 2)
	u.client.shot("apply-untried", 1)
	u.press("Ctrl+Enter", "Enter")
	testza.AssertLen(t, prod.Writes(), 0)
	u.click("button", "Apply 3 objects, 1 untried")
	u.sees("group", "Applied in prod")
	u.reads("item", "Widget ns-000/w", "created")
	testza.AssertLen(t, prod.Writes(), 3)
}

// The same is said on a read-only cluster, and to who creates an object.
func TestCreate_Untried(t *testing.T) {
	m := uitest.New(t, withWidgets())
	u, prod := start(t, m), m.Clusters["prod"]
	prod.Wrap(hidden)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Ctrl+N")
	u.types("widget")
	u.press("Enter")
	u.until("the template", func() bool { u.look(); return strings.Contains(u.manifest(), "kind: Widget") })
	u.client.draft.put(u.w, widget)
	u.press("Ctrl+Enter")
	u.sees("group", "Create 1 object in prod?")
	u.sees("group", "1 object was not tried, …")
	u.off("button", "Create 1 object, untried")
	testza.AssertLen(t, prod.Tries(), 0)
	testza.AssertLen(t, prod.Writes(), 0)
}

// Without --allow-writes all is there but the last step.
func TestApply_ReadOnly(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Ctrl+O")
	u.sees("text", "It can be checked, but not sent: "+readOnly+".")
	u.desk.clipboard = twoObjects
	u.click("button", "Paste in place of the text")
	u.press("Ctrl+Enter")
	u.sees("text", "1 new, 1 changed")
	u.sees("text", "Nothing can be sent: "+readOnly+".")
	u.off("button", "Apply 2 objects")
	testza.AssertLen(t, m.Clusters["prod"].Tries(), 2)
	testza.AssertLen(t, m.Clusters["prod"].Writes(), 0)
}

// A manifest is opened from a file: by the portal, or by the toolkit where there
// is none.
func TestApply_AFile(t *testing.T) {
	m := uitest.New(t, two())
	path := filepath.Join(t.TempDir(), "a manifest.yaml")
	must(t, os.WriteFile(path, []byte(strings.ReplaceAll(twoObjects, "\n", "\r\n")), 0o600))
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Ctrl+O")
	u.desk.openFrom = path
	u.click("button", "Open a file…")
	u.until("the file", func() bool { u.look(); return u.manifest() == twoObjects })
	u.sees("dialog", "Apply a manifest to prod")
	u.isAt("textarea", "Apply a manifest to prod")
	u.press("Escape", "Tab", "Escape")
	u.misses("dialog", "…") // the file still has it

	bus := portaltest.Bus(t)
	portal := &portaltest.Portal{URIs: []string{"file://" + strings.ReplaceAll(path, " ", "%20")}}
	portaltest.Serve(t, bus, true, portal)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", bus)
	u.desk.openFrom = "/nowhere"
	u.press("Ctrl+O")
	u.click("button", "Open a file…")
	u.until("the file", func() bool { u.look(); return u.manifest() == twoObjects })
}

// A new object begins as a template in the namespace of the selection, and is
// opened once it is there.
func TestCreate(t *testing.T) {
	u, prod := writer(t, two())
	must(t, prod.API.Delete(synthetic.GVRPods, 1))
	u.types("/ns:ns-001 ")
	u.press("Escape", "Escape")
	u.client.sh.SelectNamespaces("ns-001")
	u.click("button", "Create an object of this kind")
	u.sees("dialog", "New Pod in prod")
	u.isAt("textarea", "New Pod in prod")
	u.until("the template", func() bool { u.look(); return strings.Contains(u.manifest(), "  namespace: ns-001\n") })
	doc := u.client.draft.m.Session.Doc
	from := strings.Index(u.manifest(), `""`)
	doc.SelectRange(from, from+2)
	u.types("pod-0000001")
	u.press("Ctrl+Enter")
	u.sees("group", "Create 1 object in prod?")
	u.reads("item", "Pod ns-001/pod-0000001", "would be created")
	u.click("button", "Create 1 object")
	u.misses("dialog", "…")
	u.sees("group", "Pod pod-0000001")
	u.sees("group", "Created Pod ns-001/pod-0000001")
	testza.AssertEqual(t, []string{"POST /api/v1/namespaces/ns-001/pods"}, prod.Writes())
	testza.AssertEqual(t, []string{"POST /api/v1/namespaces/ns-001/pods (dry run)"}, prod.Tries())
}

// Any kind of the cluster can be chosen, and those with several templates offer
// them.
func TestCreate_AnyKind(t *testing.T) {
	cluster := two()
	cluster["prod"].Count[synthetic.GVRDeployments] = 1
	u, prod := writer(t, cluster)
	u.press("Ctrl+N")
	u.isAt("textbox", "Create an object of the kind")
	u.types("deploym")
	u.press("Enter")
	u.sees("dialog", "New Deployment in prod")
	u.sees("button", "Template Basic Deployment")
	u.until("the template", func() bool { u.look(); return strings.Contains(u.manifest(), "kind: Deployment") })
	basic := u.manifest()
	u.types("# mine")
	u.click("button", "Template Worker Deployment")
	testza.AssertNotContains(t, u.manifest(), "# mine")
	u.press("Ctrl+Z")
	testza.AssertEqual(t, "# mine"+basic, u.manifest())
	u.press("Escape", "Tab", "Escape")
	u.click("button", "Discard")
	u.misses("dialog", "…")
	testza.AssertLen(t, slices.Concat(prod.Writes(), prod.Tries()), 0)
}

// managed answers as an API server whose Deployments have their replicas from
// somebody else, and which has a schema for them.
func managed(api http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		says := func(code int, body string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
		switch {
		case r.URL.Path == "/openapi/v3/apis/apps/v1":
			says(200, `{"openapi":"3.0.0","components":{"schemas":{"io.k8s.api.apps.v1.Deployment":{"type":"object","properties":{"apiVersion":{"type":"string"},"kind":{"type":"string"},"metadata":{"type":"object","description":"Standard object's metadata.","properties":{"name":{"type":"string"},"namespace":{"type":"string"},"labels":{"type":"object","additionalProperties":{"type":"string"}}}},"spec":{"type":"object","description":"Specification of the desired behavior of the Deployment.","required":["selector","template"],"properties":{"replicas":{"type":"integer","description":"Number of desired pods. This is a pointer to distinguish between explicit zero and not specified. Defaults to 1."},"revisionHistoryLimit":{"type":"integer","description":"The number of old ReplicaSets to retain to allow rollback."},"minReadySeconds":{"type":"integer","description":"Minimum number of seconds for which a newly created pod should be ready."},"selector":{"type":"object","description":"Label selector for pods."},"template":{"type":"object","description":"Template describes the pods that will be created."}}}},"x-kubernetes-group-version-kind":[{"group":"apps","kind":"Deployment","version":"v1"}]}}}}`)
		case r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/deployments/") && r.URL.Query().Get("force") != "true":
			says(409, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Conflict","code":409,"message":"Apply failed with 1 conflict","details":{"causes":[{"reason":"FieldManagerConflict","message":"conflict with \"kube-controller-manager\" using apps/v1","field":".spec.replicas"}]}}`)
		default:
			api.ServeHTTP(w, r)
		}
	})
}

const scaled = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: app-0000000
  namespace: ns-000
spec:
  replicas: 9
`

// The fields that others manage are named, and are taken over only if the user
// says so.
func TestApply_FieldsOfOthers(t *testing.T) {
	cluster := two()
	cluster["prod"].Count[synthetic.GVRDeployments] = 1
	u, prod := writer(t, cluster)
	prod.Wrap(managed)
	u.desk.clipboard = scaled + "---\n" + twoObjects
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	u.reads("item", "Deployment ns-000/app-0000000", "would change what others manage: kube-controller-manager: spec.replicas")
	u.sees("group", "Apply 2 objects to prod?")
	u.sees("group", "Managed by others: kube-controller-manager: spec.replicas")
	u.click("checkbox", "Take over a field that another manages")
	u.click("button", "Apply 3 objects")
	u.reads("item", "Deployment ns-000/app-0000000", "changed")
	u.sees("group", "Applied in prod")
	testza.AssertLen(t, prod.Writes(), 3)
}

// What the user stops is not sent, and what is on its way is not forgotten.
func TestApply_Stopped(t *testing.T) {
	u, prod := writer(t, two())
	u.desk.clipboard = twoObjects
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch && r.URL.Query().Get("dryRun") == "" })
	u.click("button", "Apply 2 objects")
	<-held
	u.isAt("button", "Stop: send no more of them")
	u.client.quit(u.w) // the window is closed
	u.sees("text", "Leave now?")
	u.press("Enter") // Go on
	u.press("Escape")
	release()
	u.sees("group", "Not all of it was done in prod")
	u.reads("item", "Pod ns-000/fresh", "created")
	u.reads("item", "Pod ns-000/pod-0000000", "not sent")
	testza.AssertEqual(t, []string{freshPod}, prod.Writes())
	u.click("button", "Back to the text")
	testza.AssertEqual(t, twoObjects, u.manifest())
}

// Who leaves while something is on its way sends no more than that.
func TestApply_LeftWhileSending(t *testing.T) {
	u, prod := writer(t, two())
	u.desk.clipboard = twoObjects
	u.press("Ctrl+O", "Ctrl+V", "Ctrl+Enter")
	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch && r.URL.Query().Get("dryRun") == "" })
	u.click("button", "Apply 2 objects")
	<-held
	left := false
	u.client.leaveDraft(u.w, func() { left = true })
	u.sees("text", "Leave now?")
	draft := u.client.draft.m
	u.click("button", "Leave")
	testza.AssertTrue(t, left)
	u.misses("dialog", "…")
	release()
	u.until("the answer", func() bool { u.look(); return draft.Stage == manifest.Done })
	testza.AssertEqual(t, []string{freshPod}, prod.Writes())
}

// The schema of the cluster completes what is typed, and explains it.
func TestCreate_Completes(t *testing.T) {
	cluster := two()
	cluster["prod"].Count[synthetic.GVRDeployments] = 1
	u, prod := writer(t, cluster)
	prod.Wrap(managed)
	u.desk.clipboard = scaled
	u.press("Ctrl+O", "Ctrl+V")
	u.types("  ")
	u.until("the schema", func() bool {
		u.press("Ctrl+Space")
		return u.client.draft.text.Offers() > 0
	})
	u.sees("item", "selector")
	u.types("rev")
	u.press("Tab")
	testza.AssertContains(t, u.manifest(), "\n  revisionHistoryLimit: ")
	u.types("x")
	u.sees("text", "Line 8: spec.revisionHistoryLimit: …")
}

// So it does while the YAML of an object is edited.
func TestEdit_Completes(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	u.client.m.Clusters["prod"].Wrap(managed)
	u.click("tab", "YAML")
	u.sees("textarea", "YAML of Deployment "+u.name())
	u.press("Ctrl+E")
	u.sees("text", "Editing the version of…")
	doc := u.client.yaml.Model.Session.Doc
	doc.SetCursor(strings.Index(u.yaml(), "\nspec:\n")+len("\nspec:\n"), false)
	doc.Paste("  minR\n")
	doc.SetCursor(strings.Index(u.yaml(), "minR")+4, false)
	u.until("the schema", func() bool {
		u.press("Ctrl+Space")
		return u.count("Completions") > 0
	})
	u.press("Enter")
	testza.AssertContains(t, u.yaml(), "\nspec:\n  minReadySeconds: \n")
}

// What is wrong in the YAML of an object is all said, each at its line, by the
// syntax and by the schema.
func TestEdit_Checks(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	u.client.m.Clusters["prod"].Wrap(managed)
	u.click("tab", "YAML")
	u.sees("textarea", "YAML of Deployment "+u.name())
	u.press("Ctrl+E")
	u.sees("text", "Editing the version of…")
	u.desk.clipboard = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: x: y\nspec:\n  replicas: many\n  selektor: {}\n  template: \"{\nstatus: @a\n"
	u.press("Ctrl+A", "Ctrl+V", "Ctrl+Home")
	u.sees("text", "Line 4: mapping values are not allowed in this context")
	u.sees("text", "Next of 5")
	u.client.shot("yaml-checks", 1)
	for _, next := range []string{
		"Line 4: mapping values are not allowed in this context",
		"Line 6: spec.replicas: expected integer, got string", `Line 7: unknown field "selektor" in spec`,
		"Line 8: found unexpected end of stream", "Line 9: found character that cannot start any token",
	} {
		u.press("F8")
		u.sees("text", next)
	}
	u.press("Ctrl+A")
	u.types("kind: Deployment")
	u.press("Enter")
	u.types("spec: {}")
	u.sees("text", `Line 2: spec: missing required field "selector"`)
}

const untidy = "# mine\napiVersion:   v1\nkind: Pod\nmetadata:\n    name: x   # not y\nspec:\n    containers:\n    - name: a\n      args: [a,  b]\n    big: 12345678901234567890\n    text: |\n       one\n         two\n"

const tidy = "# mine\napiVersion: v1\nkind: Pod\nmetadata:\n  name: x   # not y\nspec:\n  containers:\n    - name: a\n      args: [a,  b]\n  big: 12345678901234567890\n  text: |\n    one\n      two\n"

// The YAML is formatted by a key, the palette and the menu, and one undo takes it
// back. A text with an error stays as it is.
func TestEdit_Formats(t *testing.T) {
	u, _, _ := editor(t)
	u.desk.clipboard = untidy
	u.press("Ctrl+A", "Ctrl+V")
	u.client.shot("format-before", 1)
	u.press("Alt+Shift+F")
	u.until("the format", func() bool { return u.yaml() == tidy })
	u.client.shot("format-after", 1)
	u.press("Ctrl+Z")
	testza.AssertEqual(t, untidy, u.yaml())
	u.press("Ctrl+K")
	u.types("format the")
	u.press("Enter")
	u.until("the format", func() bool { return u.yaml() == tidy })

	u.press("Ctrl+Home")
	u.types("a: b: c")
	u.press("Enter")
	was := u.yaml()
	u.press("Alt+Shift+F")
	u.sees("text", "Not formatted: line 1: mapping values are not allowed in this context")
	testza.AssertEqual(t, was, u.yaml())
}

func TestApply_Formats(t *testing.T) {
	u, _ := writer(t, two())
	u.press("Ctrl+O")
	u.desk.clipboard = untidy + "---\n" + untidy
	u.press("Ctrl+V", "Alt+Shift+F")
	u.until("the format", func() bool { return u.manifest() == tidy+"---\n"+tidy })
	u.press("Ctrl+Z")
	testza.AssertEqual(t, untidy+"---\n"+untidy, u.manifest())
	u.types("a: @")
	u.press("Alt+Shift+F")
	u.sees("group", "Not formatted: line …")
}

func TestScreensOfDraft(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("needs NATIVE_SCREENSHOTS")
	}
	for _, c := range []struct {
		theme         string
		width, height int
		light         bool
	}{{"dark", 1280, 800, false}, {"light", 1280, 800, true}, {"narrow", 520, 640, true}} {
		cluster := two()
		cluster["prod"].Count[synthetic.GVRDeployments] = 1
		u, prod := writer(t, cluster)
		prod.Wrap(managed)
		u.client.resize(c.width, c.height)
		if c.light {
			u.w.SetTheme(look.ThemeLight)
		}
		_, err := soft.NewRenderer(u.w, 1)
		must(t, err)
		u.press("Ctrl+N")
		u.types("deploym")
		u.press("Enter")
		u.until("the template", func() bool { u.look(); return strings.Contains(u.manifest(), "kind: Deployment") })
		doc := u.client.draft.m.Session.Doc
		doc.SetCursor(strings.Index(u.manifest(), "  replicas"), false)
		u.types("  ")
		u.until("the schema", func() bool {
			u.press("Ctrl+Space")
			return u.client.draft.text.Offers() > 0
		})
		u.client.shot("create-"+c.theme, 1)
		u.press("Escape", "Escape", "Tab", "Escape")
		u.client.shot("leave-"+c.theme, 1)
		u.click("button", "Discard")
		u.misses("dialog", "…")
		u.desk.clipboard = scaled + "---\n" + strings.Replace(twoObjects, "name: pod-0000000\n  namespace: ns-000", "name: other\n  namespace: nowhere", 1)
		u.press("Ctrl+O", "Ctrl+V")
		u.sees("text", "Line 21: there is no namespace nowhere in the cluster")
		u.client.shot("problem-"+c.theme, 1)
		u.press("Ctrl+Enter")
		u.sees("group", "Apply 1 object to prod?")
		u.client.shot("asks-"+c.theme, 1)
		u.client.close()
	}
}
