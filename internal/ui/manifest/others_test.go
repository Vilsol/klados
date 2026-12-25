package manifest_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	. "github.com/Vilsol/klados/internal/ui/manifest"
)

func configMap(name, data string) string {
	return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\n  namespace: ns-000\ndata: {" + data + "}\n"
}

func pathOf(name string) string { return "/api/v1/namespaces/ns-000/configmaps/" + name }

// has has others put data into a ConfigMap, whose keys they manage then, as in
// "size: hpa".
func (w *writer) has(name, data string, managers map[string]string) {
	w.t.Helper()
	all := map[string]string{}
	for key, who := range managers {
		all["data."+key] = who
	}
	w.a.Others(w.t, pathOf(name), configMap(name, data), all)
}

// chosen is the Item once the cluster was asked about the choice.
func (w *writer) chosen(c Choice, items ...*Item) {
	w.t.Helper()
	w.Choose(c, items...)
	w.Until(w.t, "the answer", func() bool { return w.Waits() == 0 })
}

// changes are the lines that would be other ones.
func changes(i *Item) (out []string) {
	for _, l := range i.Trial.Lines {
		switch text := strings.TrimSpace(l.Text); {
		case l.Same > 0, strings.Contains(text, synthetic.ManagersAnnotation):
		case l.Old == 0:
			out = append(out, "+"+text)
		case l.New == 0:
			out = append(out, "-"+text)
		}
	}
	return out
}

func fields(i *Item) (out []string) {
	for _, c := range i.Fields() {
		out = append(out, c.Manager+" "+c.Field+" "+c.From+" "+c.To)
	}
	return out
}

// An object with fields of others is left out until the user says what becomes of
// them, and what is shown is then what is sent.
func TestApply_FieldsOfOthers(t *testing.T) {
	text := configMap("web", "size: '3', mode: slow, mine: x") + "---\n" + configMap("new", "a: b")
	for choice, want := range map[Choice]struct {
		says, done string
		changes    []string
		writes     []string
		summary    string
	}{
		LeaveObject: {says: "is left out, as it would change what others manage: hpa: data.size", done: "is left out, as it would change what others manage: hpa: data.size", writes: []string{"PATCH " + pathOf("new")}, summary: "1 created, 1 left out"},
		LeaveFields: {says: "would be changed, without 1 field of others", done: "changed, without 1 field of others", changes: []string{"+mine: x"}, writes: []string{"PATCH " + pathOf("web"), "PATCH " + pathOf("new")}, summary: "1 created, 1 changed"},
		TakeFields:  {says: "would be changed, with 1 field taken over", done: "changed, with 1 field taken over", changes: []string{"+mine: x", `-size: "5"`, `+size: "3"`}, writes: []string{"PATCH " + pathOf("web"), "PATCH " + pathOf("new")}, summary: "1 created, 1 changed"},
	} {
		w := write(t, true, Options{})
		w.has("web", "size: '5', mode: slow", map[string]string{"size": "hpa", "mode": "admin"})
		w.types(text)
		w.checked()
		web := w.Items[0]
		testza.AssertEqual(t, "1 new, 1 left out", w.Summary())
		testza.AssertEqual(t, []string{`hpa data.size "5" "3"`}, fields(web))
		testza.AssertEqual(t, []*Item{web}, w.Asked())
		testza.AssertLen(t, w.Sendable(), 1)
		w.chosen(TakeFields, web) // and thought about once more
		w.chosen(LeaveFields, web)
		w.chosen(choice, web)
		testza.AssertEqual(t, "ConfigMap ns-000/web "+want.says, w.says()[0])
		if choice != LeaveObject {
			testza.AssertEqual(t, want.changes, changes(web))
		}
		w.sent()
		testza.AssertEqual(t, "ConfigMap ns-000/web "+want.done, w.says()[0])
		testza.AssertEqual(t, want.summary, w.Summary())
		testza.AssertEqual(t, choice != LeaveObject, w.Complete())
		testza.AssertEqual(t, want.writes, w.a.Writes())
		w.Back()
		w.types(configMap("web", "size: '3'"))
		w.checked()
		testza.AssertEqual(t, choice == TakeFields, len(w.Asked()) == 0, "others have it unless it was taken: %v %v", w.says(), fields(w.Items[0]))
	}
}

// Several managers of a field are one field, and what is asked of several objects
// is answered at once.
func TestApply_ManyWithFieldsOfOthers(t *testing.T) {
	w := write(t, true, Options{})
	var text []string
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		w.has(name, "size: '5', mode: slow", map[string]string{"size": "hpa", "mode": "admin"})
		text = append(text, configMap(name, "size: '3', mode: fast, mine: "+name))
	}
	w.types(strings.Join(text, "---\n"))
	w.checked()
	testza.AssertLen(t, w.Asked(), 6)
	testza.AssertLen(t, w.Sendable(), 0)
	held, release := w.a.Hold(isDry)
	w.Choose(LeaveFields, w.Asked()...)
	for range AtOnce {
		<-held
	}
	testza.AssertEqual(t, 6, w.Waits())
	w.Send()
	testza.AssertEqual(t, Asking, w.Stage, "not while the cluster is asked")
	w.Choose(TakeFields, w.Items[0]) // which needs no answer, and wants none
	w.Choose(LeaveObject, w.Items[1])
	release()
	w.Until(t, "the answers", func() bool { return w.Waits() == 0 })
	testza.AssertEqual(t, "5 changed, 1 left out", w.Summary())
	testza.AssertEqual(t, "ConfigMap ns-000/a would be changed, with 2 fields taken over", w.says()[0])
	testza.AssertEqual(t, "ConfigMap ns-000/c would be changed, without 2 fields of others", w.says()[2])
	testza.AssertEqual(t, []string{"+mine: c"}, changes(w.Items[2]))
	w.sent()
	testza.AssertLen(t, w.a.Writes(), 5)
	testza.AssertLen(t, FieldNames([]services.FieldConflict{{Field: "x", Manager: "a"}, {Field: "x", Manager: "b"}}), 1)
}

// What others change after the question is asked about again, and only that: what
// was sent is not sent again, and what an answer left out stays so.
func TestApply_ChangedSinceTheQuestion(t *testing.T) {
	w := write(t, true, Options{})
	theirs := func(size, mode string, managers map[string]string) {
		w.has("web", "size: '"+size+"', mode: "+mode, managers)
	}
	for _, choice := range []Choice{TakeFields, LeaveFields} {
		theirs("5", "slow", map[string]string{"size": "hpa"})
		w.has("late", "mode: slow", nil)
		w.types(configMap("web", "size: '3', mode: fast") + "---\n" + configMap("late", "mode: fast") + "---\n" + configMap("new", "a: b"))
		w.checked()
		w.chosen(choice, w.Items[0])
		// One is taken that had nobody, and one of those that were asked about is
		// another value now.
		theirs("6", "slow", map[string]string{"size": "hpa", "mode": "admin"})
		w.has("late", "mode: slow", map[string]string{"mode": "admin"})
		before := len(w.a.Writes())
		w.Send()
		w.Until(t, "the question", func() bool { return w.Stage == Asking })
		web, late := w.Items[0], w.Items[1]
		testza.AssertEqual(t, []*Item{web, late}, w.Asked())
		testza.AssertEqual(t, 2, w.AskedAgain())
		testza.AssertEqual(t, LeaveObject, web.Choice, "an answer is good for what the user saw")
		testza.AssertEqual(t, []string{`admin data.mode "slow" "fast"`}, fields(late))
		want := []string{`admin data.mode "slow" "fast"`}
		if choice == TakeFields {
			want = append(want, `hpa data.size "6" "3"`)
		}
		testza.AssertEqual(t, want, fields(web))
		testza.AssertEqual(t, "ConfigMap ns-000/new created", strings.Replace(w.says()[2], "was so already", "created", 1))
		testza.AssertEqual(t, "PATCH "+pathOf("new"), w.a.Writes()[len(w.a.Writes())-1])

		w.chosen(LeaveFields, web)
		testza.AssertEqual(t, "ConfigMap ns-000/web stays as it is, without 2 fields of others", w.says()[0])
		w.chosen(TakeFields, web, late)
		is := map[Choice]string{TakeFields: "with 2 fields taken over", LeaveFields: "with 1 field taken over, without 1 field of others"}[choice]
		testza.AssertEqual(t, "ConfigMap ns-000/web would be changed, "+is, w.says()[0])
		sent := len(w.a.Writes())
		testza.AssertEqual(t, "PATCH "+pathOf("late"), w.a.Writes()[sent-2], "%d", before)
		w.sent()
		testza.AssertEqual(t, []string{"PATCH " + pathOf("web"), "PATCH " + pathOf("late")}, w.a.Writes()[sent:])
		testza.AssertTrue(t, w.Complete())
		w.Back()
		w.types(configMap("web", map[Choice]string{TakeFields: "size: '3', mode: fast", LeaveFields: "size: '6', mode: fast"}[choice]))
		w.checked()
		testza.AssertEqual(t, "1 as they are", w.Summary())
		w.Back()
	}
}

// The object is asked about once more without the fields: what is wrong with that
// is said, and another choice is still there.
func TestApply_LeftOutWithTrouble(t *testing.T) {
	w := write(t, true, Options{})
	w.has("web", "size: '5'", map[string]string{"size": "hpa"})
	w.types(configMap("web", "size: '3', mine: x"))
	w.checked()
	web := w.Items[0]
	refuses := true
	w.status(422, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Invalid","code":422,"message":"it is invalid","details":{"causes":[{"reason":"FieldValueInvalid","message":"must have a size","field":"data"}]}}`, func(r *http.Request) bool {
		return refuses && r.Method == http.MethodPatch
	})
	w.chosen(LeaveFields, web)
	testza.AssertEqual(t, "ConfigMap ns-000/web is left out: line 6: data: must have a size", w.says()[0])
	testza.AssertEqual(t, "1 refused", w.Summary())
	testza.AssertLen(t, w.Sendable(), 0)
	w.chosen(TakeFields, web)
	testza.AssertLen(t, w.Sendable(), 1)
	refuses = false
	w.chosen(LeaveFields, web)
	testza.AssertEqual(t, "1 changed", w.Summary())

	// The cluster goes away: the choices of the others stay.
	w.chosen(TakeFields, web)
	w.a.Net.Refuse()
	w.Until(t, "the outage", func() bool {
		w.chosen(LeaveFields, web)
		if web.Err == nil {
			w.chosen(TakeFields, web)
		}
		return web.Err != nil
	})
	testza.AssertEqual(t, Asking, w.Stage)
	testza.AssertEqual(t, "1 refused", w.Summary())
	testza.AssertLen(t, w.a.Writes(), 0)
}

// An object that somebody deleted since is not made again without the fields that
// were left out: neither when it is sent, nor when the cluster is asked again.
func TestApply_LeftOutOfWhatIsGone(t *testing.T) {
	w := write(t, true, Options{})
	w.has("web", "size: '5'", map[string]string{"size": "hpa"})
	w.types(configMap("web", "size: '3', mine: x"))
	w.checked()
	web := w.Items[0]
	w.chosen(LeaveFields, web)
	rec := httptest.NewRecorder()
	w.a.API.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, pathOf("web"), nil))
	testza.AssertEqual(t, http.StatusOK, rec.Code)

	w.sent()
	testza.AssertEqual(t, "ConfigMap ns-000/web failed: "+services.ErrGone.Error(), w.says()[0])
	testza.AssertLen(t, w.a.Writes(), 0)

	w.has("web", "size: '5'", map[string]string{"size": "hpa"})
	w.Back()
	w.checked()
	web = w.Items[0]
	w.a.API.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, pathOf("web"), nil))
	w.chosen(LeaveFields, web)
	testza.AssertEqual(t, "ConfigMap ns-000/web is left out: "+services.ErrGone.Error(), w.says()[0])
	testza.AssertLen(t, w.Sendable(), 0)
}

// What goes wrong with the second look is said, and nothing is asked in vain.
func TestApply_ChangedSinceWithTrouble(t *testing.T) {
	w := write(t, true, Options{})
	w.has("web", "size: '5'", nil)
	w.types(configMap("web", "size: '3'") + "---\n" + configMap("new", "a: b"))
	w.checked()
	w.has("web", "size: '5'", map[string]string{"size": "hpa"})
	w.status(500, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"InternalError","code":500,"message":"it broke"}`, isDry)
	w.Send()
	w.Until(t, "the question", func() bool { return w.Stage == Asking })
	testza.AssertEqual(t, []string{"ConfigMap ns-000/web is left out: it broke", "ConfigMap ns-000/new created"}, w.says())
	testza.AssertLen(t, w.Asked(), 0)
	w.Send()
	testza.AssertEqual(t, Asking, w.Stage)
	testza.AssertTrue(t, w.Unsent())
}

// An object that cannot be tried is asked about once the cluster refused it.
func TestApply_UntriedWithFieldsOfOthers(t *testing.T) {
	for _, choice := range []Choice{TakeFields, LeaveFields} {
		w := write(t, true, Options{})
		w.theirs()
		w.a.Others(t, "/apis/example.com/v1/namespaces/ns-000/widgets/w", widget, map[string]string{"spec.size": "sizer"})
		w.types(strings.Replace(widget, "size: 1", "size: 2\n  mine: 1", 1))
		w.checked()
		testza.AssertEqual(t, "1 not tried", w.Summary())
		w.Send()
		w.Until(t, "the question", func() bool { return w.Stage == Asking })
		testza.AssertEqual(t, []string{"sizer spec.size 1 2"}, fields(w.Items[0]))
		w.chosen(choice, w.Items[0])
		testza.AssertEqual(t, choice == TakeFields, strings.Contains(shown(w.Items[0]), "size: 2"))
		testza.AssertEqual(t, 1, w.Untried())
		w.sent()
		testza.AssertEqual(t, "1 changed", w.Summary())
		testza.AssertLen(t, w.a.Tries(), 0)
	}
}

// Who stops it is not asked again: it was not sent, and why is said.
func TestApply_StoppedWithFieldsOfOthers(t *testing.T) {
	w := write(t, true, Options{})
	w.has("web", "size: '5'", nil)
	w.types(configMap("web", "size: '3'") + "---\n" + configMap("new", "a: b"))
	w.checked()
	w.has("web", "size: '5'", map[string]string{"size": "h\u202epa"})
	w.Send()
	w.Stop()
	w.Until(t, "the end", func() bool { return w.Stage == Done })
	testza.AssertEqual(t, []string{`ConfigMap ns-000/web not sent: it would change fields that others manage: h\u202epa: data.size`, "ConfigMap ns-000/new not sent"}, w.says())
	testza.AssertEqual(t, 1, len(w.a.Writes()))
}

// The values of a Secret are in no question, and its text counts as what it is
// kept as.
func TestApply_SecretOfOthers(t *testing.T) {
	const path = "/api/v1/namespaces/ns-000/secrets/s"
	w := write(t, true, Options{})
	secret := "apiVersion: v1\nkind: Secret\nmetadata:\n  name: s\n  namespace: ns-000\ntype: Opaque\n"
	w.a.Others(t, path, secret+"data: {password: dGhlaXJz}\n", map[string]string{"data.password": "vault"})
	w.types(secret + "stringData: {password: ours, mine: x}\n")
	w.checked()
	testza.AssertEqual(t, []services.FieldConflict{{Field: "data.password", Manager: "vault", Hidden: true}}, w.Items[0].Fields())
	w.chosen(LeaveFields, w.Items[0])
	testza.AssertEqual(t, []string{"+mine: (hidden)"}, changes(w.Items[0]))
	testza.AssertEqual(t, []services.FieldConflict{{Field: "data.password", Manager: "vault", Hidden: true}}, w.Detail(w.Items[0]).Fields)
	w.Reveal(w.Items[0], true)
	testza.AssertEqual(t, []services.FieldConflict{{Field: "data.password", Manager: "vault", From: `"dGhlaXJz"`, To: `"b3Vycw=="`}}, w.Detail(w.Items[0]).Fields)
	w.sent()
	testza.AssertEqual(t, "1 changed", w.Summary())
}

// What was read from a file and did not get through is not done.
func TestComplete_AFile(t *testing.T) {
	w := write(t, true, Options{})
	w.has("web", "size: '5'", map[string]string{"size": "hpa"})
	w.Put(configMap("web", "size: '3'") + "---\n" + configMap("new", "a: b"))
	w.checked()
	w.sent()
	testza.AssertFalse(t, w.Complete())
	testza.AssertFalse(t, w.Unsent(), "the file has it")
}
