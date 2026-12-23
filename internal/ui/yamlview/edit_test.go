package yamlview

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/uitest"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// desk is a user who edits pod 1 of a cluster.
type desk struct {
	*uitest.Loop
	testing.TB
	*View
	c     *uitest.Cluster
	svc   *boot.Services
	close context.CancelFunc
	// locked is what Options.Locked says.
	locked string
	// late has what became of saves after the view had ended.
	late []error

	mu sync.Mutex
	// refuse, if set, answers writes in place of the cluster.
	refuse   http.HandlerFunc
	bodies   []string
	rechecks int
}

// answer has fn answer writes in place of the cluster, or, if nil, the cluster.
func (d *desk) answer(fn http.HandlerFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refuse = fn
}

// sent has the bodies of the writes.
func (d *desk) sent() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.bodies)
}

func sit(t *testing.T) *desk {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(3)})
	m.AllowWrites = true
	d := &desk{Loop: uitest.NewLoop(), TB: t, c: m.Clusters["a"], svc: m.Boot(t)}
	d.svc.App.ClusterManager().QuickMonitorForTest()
	be := inproc.New(d.svc, d.Post)
	window, end := context.WithCancel(context.Background())
	t.Cleanup(func() { end(); be.Close(); d.svc.Close() })
	d.c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPut {
				api.ServeHTTP(w, r)
				return
			}
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			d.mu.Lock()
			d.bodies = append(d.bodies, string(body))
			refuse := d.refuse
			d.mu.Unlock()
			if refuse != nil {
				refuse(w, r)
				return
			}
			api.ServeHTTP(w, r)
		})
	})
	be.Connect(d.c.ID)
	ref := realtime.ObjectRef{
		Context: string(d.c.ID), GVR: synthetic.GVRPods,
		Namespace: d.c.API.Namespace(synthetic.GVRPods, 1), Name: d.c.API.Name(synthetic.GVRPods, 1),
	}
	ctx, closeView := context.WithCancel(window)
	d.close = closeView
	d.View = Open(ctx, be, ref, Options{
		Changed: func() {}, Recheck: func() { d.rechecks++ }, Kind: "Pod", Locked: func() string { return d.locked }, Window: window, Late: func(err error) { d.late = append(d.late, err) },
	})
	d.Until(t, "the object", func() bool { return d.Session != nil && d.there() })
	return d
}

// put replaces the first old in the text, as typing it does.
func (d *desk) put(old, now string) {
	d.Helper()
	i := strings.Index(d.text(), old)
	testza.AssertTrue(d, i >= 0, "no %q", old)
	d.Session.Doc.Replace(i, i+len(old), now, "type")
}

func (d *desk) says(tone Tone, part string) {
	d.Helper()
	d.Until(d, part, func() bool { return strings.Contains(d.Notice().Text, part) })
	testza.AssertEqual(d, tone, d.Notice().Tone, part)
}

func (d *desk) save() {
	d.Helper()
	d.Save()
	testza.AssertTrue(d, d.Saving())
	d.Until(d, "the save", func() bool { return !d.Saving() })
}

// inCluster is the object as the cluster has it.
func (d *desk) inCluster() map[string]any {
	d.Helper()
	r, err := d.svc.Resource.GetResourceRaw(d.ref.Context, d.ref.GVR, d.ref.Namespace, d.ref.Name)
	testza.AssertNoError(d, err)
	return r
}

// others change the object: a new image in its first container.
func (d *desk) others() { testza.AssertNoError(d, d.c.API.Update(synthetic.GVRPods, 1)) }

func grace(obj map[string]any) any {
	return obj["spec"].(map[string]any)["terminationGracePeriodSeconds"]
}

const thirty, sixty = "terminationGracePeriodSeconds: 30", "terminationGracePeriodSeconds: 60"

func TestEdit_Saves(t *testing.T) {
	d := sit(t)
	base, session := d.read, d.Session
	d.Save()
	testza.AssertFalse(t, d.Saving(), "it is only read")
	d.Edit()
	testza.AssertTrue(t, d.Editing())
	testza.AssertFalse(t, d.Unsaved())
	d.says(Quiet, "Editing the version of ")
	d.put(thirty, sixty+" # why")
	testza.AssertTrue(t, d.Unsaved())
	d.Save()
	d.Save()
	d.says(Quiet, "Saving…")
	d.Until(t, "the end of the edit", func() bool { return !d.Editing() })
	d.says(Quiet, "Saved at ")
	testza.AssertFalse(t, d.Unsaved())
	testza.AssertEqual(t, session, d.Session)
	testza.AssertContains(t, d.text(), sixty+"\n", "it is the cluster's now, without the comment")
	testza.AssertEqual(t, int64(60), grace(d.inCluster()))
	testza.AssertLen(t, d.sent(), 1)
	testza.AssertContains(t, d.sent()[0], `"resourceVersion":"`+base.ResourceVersion+`"`)

	// The next edit is of what was saved.
	d.Edit()
	d.Session.Doc.Undo()
	testza.AssertContains(t, d.text(), sixty+"\n", "nothing from before the save comes back")
	d.put(sixty, thirty)
	d.save()
	testza.AssertEqual(t, int64(30), grace(d.inCluster()))
	testza.AssertLen(t, d.sent(), 2)
}

func TestEdit_NothingToSave(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	d.put(sixty, thirty)
	testza.AssertFalse(t, d.Unsaved())
	d.Save()
	testza.AssertFalse(t, d.Editing())
	testza.AssertLen(t, d.sent(), 0)

	d.Edit()
	d.put(thirty, sixty)
	d.Cancel()
	testza.AssertFalse(t, d.Editing())
	testza.AssertContains(t, d.text(), thirty)
	testza.AssertLen(t, d.sent(), 0)
}

func TestEdit_Locked(t *testing.T) {
	d := sit(t)
	d.locked = "it is read-only"
	d.Edit()
	testza.AssertFalse(t, d.Editing())
	d.locked = ""
	d.Edit()
	d.put(thirty, sixty)
	d.locked = "it is read-only"
	d.says(Warn, "It cannot be saved: it is read-only")
	d.Save()
	testza.AssertFalse(t, d.Saving())
	testza.AssertTrue(t, d.Unsaved())
	testza.AssertLen(t, d.sent(), 0)
}

// The object changes while it is edited: the user hears of it as they type, and
// puts their edit on top.
func TestEdit_Rebase(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	mine := d.text()
	d.others()
	d.says(Warn, "Changed in the cluster while you edited it: ")
	testza.AssertTrue(t, d.Newer())
	testza.AssertEqual(t, mine, d.text(), "the text stays")
	theirs := d.Theirs()
	testza.AssertTrue(t, len(theirs) > 0)

	// Nothing keeps the user from trying: the cluster refuses it.
	d.save()
	d.says(Warn, "Not saved. Changed in the cluster while you edited it: ")
	testza.AssertEqual(t, mine, d.text())
	testza.AssertEqual(t, int64(30), grace(d.inCluster()))

	d.Rebase()
	testza.AssertFalse(t, d.Newer())
	d.says(Quiet, "On top of the version of ")
	testza.AssertContains(t, d.text(), sixty)
	for _, l := range d.Mine() {
		if l.Old == 0 && l.New != 0 {
			testza.AssertContains(t, l.Text, sixty, "only this is the user's")
		}
	}
	for _, l := range theirs {
		if l.Old == 0 && l.New != 0 {
			testza.AssertContains(t, d.text(), l.Text+"\n", "and this is there too")
		}
	}

	// Undone, it is an edit of the old version again, and cannot be saved.
	d.Session.Doc.Undo()
	testza.AssertEqual(t, mine, d.text())
	testza.AssertTrue(t, d.Newer())
	d.save()
	testza.AssertEqual(t, int64(30), grace(d.inCluster()))
	d.Session.Doc.Redo()
	testza.AssertFalse(t, d.Newer())
	d.save()
	testza.AssertFalse(t, d.Editing())
	testza.AssertEqual(t, int64(60), grace(d.inCluster()))
	testza.AssertLen(t, d.sent(), 3)
}

func TestEdit_SameLine(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.others()
	d.Until(t, "the new version", d.Newer)
	i := slices.IndexFunc(d.Theirs(), func(l yamledit.Line) bool {
		return l.New == 0 && l.Old > 0 && !strings.Contains(l.Text, "resourceVersion")
	})
	line := d.Theirs()[i].Text
	d.put(line, line+"-mine")
	d.Rebase()
	d.says(Warn, "Where both changed the same lines (1), yours stay")
	testza.AssertContains(t, d.text(), line+"-mine")
	d.put(line+"-mine", line)
	testza.AssertEqual(t, Quiet, d.Notice().Tone, "it was looked at")
}

func TestEdit_Take(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	mine := d.text()
	d.others()
	d.Until(t, "the new version", d.Newer)
	d.Take()
	testza.AssertContains(t, d.text(), thirty)
	testza.AssertFalse(t, d.Unsaved())
	testza.AssertTrue(t, d.Editing())
	d.Session.Doc.Undo()
	testza.AssertEqual(t, mine, d.text(), "nothing typed is lost")
	testza.AssertTrue(t, d.Newer())
	d.Cancel()
	testza.AssertFalse(t, d.Editing())
	testza.AssertContains(t, d.text(), thirty)
	testza.AssertFalse(t, d.outdated(d.read), "the newest is shown")
}

// Edit begins with the version there is, not with the one on screen.
func TestEdit_BeginsWithTheNewest(t *testing.T) {
	d := sit(t)
	d.others()
	d.says(Info, "Changed since")
	d.Edit()
	d.Until(t, "the edit", d.Editing)
	testza.AssertFalse(t, d.Newer())
	d.put(thirty, sixty)
	d.save()
	testza.AssertFalse(t, d.Editing())
}

func TestEdit_Deleted(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	mine := d.text()
	testza.AssertNoError(t, d.c.API.Delete(synthetic.GVRPods, 1))
	d.says(Bad, "Deleted from the cluster while you edited it")
	testza.AssertEqual(t, "it was deleted from the cluster", d.Blocked())
	testza.AssertTrue(t, d.Unsaved())
	testza.AssertEqual(t, mine, d.text())

	testza.AssertNoError(t, d.c.API.Create(synthetic.GVRPods, 1))
	d.says(Warn, "Deleted and created again while you edited it")
	d.Rebase()
	testza.AssertContains(t, d.text(), sixty)
	d.save()
	testza.AssertFalse(t, d.Editing())
	testza.AssertEqual(t, int64(60), grace(d.inCluster()))
}

func TestEdit_ClusterDown(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	mine := d.text()
	d.c.Net.Refuse()
	d.says(Warn, "Cluster unreachable.")
	d.Until(t, "to be blocked", func() bool { return d.Blocked() == "the cluster is unreachable" })
	d.Save()
	testza.AssertFalse(t, d.Saving())
	testza.AssertEqual(t, mine, d.text())
	d.c.Net.Restore()
	d.Until(t, "the cluster", func() bool { return d.Blocked() == "" })
	d.says(Quiet, "Editing the version of ")
	d.save()
	testza.AssertFalse(t, d.Editing())
	testza.AssertLen(t, d.sent(), 1)
}

// An outage in the middle of a save: whether it took effect shows once the
// cluster is back, and it is never sent twice.
func TestEdit_Uncertain(t *testing.T) {
	for name, arrives := range map[string]bool{"it took effect": true, "it did not": false} {
		t.Run(name, func(t *testing.T) {
			d := sit(t)
			d.Edit()
			d.put(thirty, sixty)
			mine := d.text()
			d.answer(func(w http.ResponseWriter, r *http.Request) {
				if arrives {
					d.c.API.Handler().ServeHTTP(noAnswer{}, r)
				}
				d.c.Net.Refuse()
				<-r.Context().Done()
			})
			d.save()
			d.says(Warn, "It is not known whether this was saved: ")
			testza.AssertEqual(t, mine, d.text())
			testza.AssertTrue(t, d.Unsaved())
			d.answer(nil)
			d.c.Net.Restore()
			if arrives {
				d.says(Info, "The cluster has all that you changed")
				testza.AssertFalse(t, d.Unsaved())
				testza.AssertLen(t, d.sent(), 1)
				d.Cancel()
				testza.AssertContains(t, d.text(), sixty)
				return
			}
			d.says(Bad, "Not saved: the cluster did not get it. Save again")
			d.save()
			testza.AssertFalse(t, d.Editing())
			testza.AssertEqual(t, int64(60), grace(d.inCluster()))
		})
	}
}

type noAnswer struct{}

func (noAnswer) Header() http.Header         { return http.Header{} }
func (noAnswer) Write(b []byte) (int, error) { return len(b), nil }
func (noAnswer) WriteHeader(int)             {}

func TestEdit_Refused(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	line := 1 + strings.Count(d.text()[:strings.Index(d.text(), sixty)], "\n")
	d.answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: 422, Reason: metav1.StatusReasonInvalid,
			Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{{Field: "spec.terminationGracePeriodSeconds", Message: "too long"}}}})
	})
	d.save()
	d.says(Bad, "Not saved: line ")
	testza.AssertContains(t, d.Notice().Text, "spec.terminationGracePeriodSeconds: too long")
	at := d.Session.Problems()
	testza.AssertLen(t, at, 1)
	testza.AssertEqual(t, line-1, d.Session.Doc.Text().LineOf(at[0].From))

	d.answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: "Failure", Code: 403, Reason: metav1.StatusReasonForbidden, Message: "exceeded quota: mem"})
	})
	d.save()
	d.says(Bad, "Not saved: exceeded quota: mem")
	testza.AssertLen(t, d.Session.Problems(), 0)

	d.answer(nil)
	d.put("spec:", "spec: x:")
	d.save()
	d.says(Bad, "Not saved: line ")
	testza.AssertLen(t, d.Session.Problems(), 1)
	testza.AssertLen(t, d.sent(), 2, "it was not sent")
}

// What is typed while a save is on its way is an edit of what it leaves.
func TestEdit_TypedWhileSaving(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	held, release := d.c.Hold(func(r *http.Request) bool { return r.Method == http.MethodPut })
	d.Save()
	<-held
	d.put("dnsPolicy: ClusterFirst", "dnsPolicy: Default")
	release()
	d.Until(t, "the save", func() bool { return !d.Saving() })
	testza.AssertTrue(t, d.Editing())
	testza.AssertTrue(t, d.Unsaved())
	testza.AssertFalse(t, d.Newer())
	testza.AssertContains(t, d.text(), sixty)
	d.save()
	testza.AssertFalse(t, d.Editing())
	testza.AssertEqual(t, "Default", d.inCluster()["spec"].(map[string]any)["dnsPolicy"])
}

func TestEdit_LeftWhileSaving(t *testing.T) {
	d := sit(t)
	d.Edit()
	d.put(thirty, sixty)
	held, release := d.c.Hold(func(r *http.Request) bool { return r.Method == http.MethodPut })
	d.Save()
	<-held
	testza.AssertTrue(t, d.Unsaved())
	d.close()
	release()
	d.Until(t, "the outcome", func() bool { return len(d.late) == 1 })
	testza.AssertNil(t, d.late[0])
	testza.AssertEqual(t, int64(60), grace(d.inCluster()))
}

const podSchema = `{"openapi":"3.0.0","components":{"schemas":{"io.k8s.api.core.v1.Pod":{"type":"object","properties":{
"apiVersion":{"type":"string"},"kind":{"type":"string"},"metadata":{"type":"object"},"status":{"type":"object"},
"spec":{"type":"object","properties":{"terminationGracePeriodSeconds":{"type":"integer","description":"Seconds that it has."},"containers":{"type":"array","items":{"$ref":"#/components/schemas/Loop"}},"nodeName":{"type":"string"}}}},
"x-kubernetes-group-version-kind":[{"group":"","kind":"Pod","version":"v1"}]},
"Loop":{"type":"object","required":["name"],"properties":{"name":{"type":"string"},"image":{"type":"string"},"again":{"$ref":"#/components/schemas/Loop"}}}}}}`

// problems are those of the Linter, by line.
func (d *desk) problems() (out []string) {
	found, err := d.lint(d.text())
	testza.AssertNoError(d, err)
	r := d.Session.Doc.Text()
	for _, p := range found {
		out = append(out, strings.TrimSpace(r.Line(r.LineOf(p.From)))+": "+p.Message)
	}
	return out
}

// Every error of the syntax is found, and what does not go with the schema, which
// is read when the edit begins.
func TestEdit_Lint(t *testing.T) {
	d := sit(t)
	d.c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/openapi/v3/api/v1" {
				api.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, podSchema)
		})
	})
	d.Edit()
	testza.AssertLen(t, d.problems(), 0)
	d.put(d.text(), "kind: Pod\nspec:\n  terminationGracePeriodSeconds: long\n  nodeNam: x\n  containers:\n  - image: a: b\n  - again: {name: x, again: {}}\n")
	testza.AssertEqual(t, []string{"- image: a: b: mapping values are not allowed in this context"}, d.problems())
	d.Until(t, "the schema", func() bool { return d.rechecks > 0 })
	testza.AssertEqual(t, []string{
		"terminationGracePeriodSeconds: long: spec.terminationGracePeriodSeconds: expected integer, got string",
		`nodeNam: x: unknown field "nodeNam" in spec`,
		"- image: a: b: mapping values are not allowed in this context",
	}, d.problems())
	d.put("a: b", "ab")
	testza.AssertEqual(t, []string{
		`- image: ab: spec.containers[0]: missing required field "name"`,
		`- again: {name: x, again: {}}: spec.containers[1]: missing required field "name"`,
		`- again: {name: x, again: {}}: spec.containers[1].again.again: missing required field "name"`,
	}, d.problems()[2:])

	d.put(d.text(), "# nothing\n")
	testza.AssertEqual(t, []string{"# nothing: there is no object in it"}, d.problems())
	d.put("# nothing", "a: 1\n---\nb: 2")
	testza.AssertEqual(t, []string{`a: 1: unknown field "a" in document`, "b: 2: a second object begins here, and only one can be saved"}, d.problems())
}
