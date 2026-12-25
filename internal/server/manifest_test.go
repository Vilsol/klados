package server_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/testenv"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

type draftItem struct {
	ID                int
	Title, Says, Sign string
	Line              int
	Asked             bool
	Answers           []struct{ Label, Off string }
}

// applier is what the dialogs of the web app that apply and create do with the messages.
type applier struct {
	*testing.T
	svc  *boot.Services
	m    *uitest.Machine
	c    *uitest.Cluster
	port int

	conn *websocket.Conn
	seq  int
	page struct {
		Stage, Trouble, Title, Summary, Send, Off, Why, Others, Untried, Filled string
		Complete                                                                bool
	}
	made *struct{ GVR, Namespace, Name, Says string }
	// choices are those that the messages have seen.
	choices int
	order   []int
	items   map[int]draftItem
	shown   struct {
		ID         int
		Diff, Says string
		Fields     []struct{ Field, Manager, From, To, Why string }
		Values     *struct {
			Shown bool
			Says  string
		}
	}
	frames strings.Builder
}

func newApplier(t *testing.T) *applier {
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Namespaces: 1}, "other": {Namespaces: 1}})
	m.WriteKubeconfig(t, "prod")
	m.AllowWrites = true
	svc := m.Boot(t)
	t.Cleanup(svc.Close)
	svc.App.ClusterManager().QuickMonitorForTest()
	srv := server.New(svc.App.Ctx(), svc.Hub, svc.Deps, server.Options{})
	testza.AssertNoError(t, srv.Start(t.Context()))
	t.Cleanup(func() { _ = srv.Stop() })
	a := &applier{T: t, svc: svc, m: m, c: m.Clusters["prod"], port: srv.Port()}
	testza.AssertNoError(t, svc.Cluster.Connect(string(a.c.ID)))
	testza.AssertNoError(t, svc.Cluster.Activate(string(a.c.ID)))
	testenv.Eventually(t, "the connection", func() bool {
		return svc.Cluster.ListContexts()[0].Status == cluster.StatusConnected
	})
	return a
}

// check begins with a text to be applied, on a connection of its own.
func (a *applier) check(text string) {
	a.Helper()
	a.checkTo(false, text)
}

func (a *applier) checkTo(create bool, text string) {
	a.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws/manifest", a.port), nil)
	testza.AssertNoError(a.T, err)
	a.Cleanup(func() { _ = conn.Close() })
	a.conn, a.seq, a.order, a.items, a.made = conn, 0, nil, map[int]draftItem{}, nil
	a.page.Stage = ""
	a.say(map[string]any{"context": a.c.ID, "namespace": "ns-000", "text": text, "create": create})
	a.until(func() bool { return a.page.Stage == "asking" || a.page.Stage == "writing" })
}

func (a *applier) say(msg map[string]any) {
	a.Helper()
	testza.AssertNoError(a.T, a.conn.WriteJSON(msg))
}

func (a *applier) until(is func() bool) {
	a.Helper()
	for !is() {
		var f struct {
			Seq, Choices int
			Page         json.RawMessage
			Order        []int
			Items        []draftItem
			Shown        json.RawMessage
			Made         *struct{ GVR, Namespace, Name, Says string }
		}
		_, data, err := a.conn.ReadMessage()
		testza.AssertNoError(a.T, err)
		a.frames.Write(data)
		testza.AssertNoError(a.T, json.Unmarshal(data, &f))
		testza.AssertEqual(a.T, a.seq+1, f.Seq)
		a.seq, a.choices = f.Seq, f.Choices
		if f.Made != nil {
			testza.AssertNil(a.T, a.made, "said twice")
			a.made = f.Made
		}
		if f.Page != nil {
			stage := a.page.Stage
			a.page = struct {
				Stage, Trouble, Title, Summary, Send, Off, Why, Others, Untried, Filled string
				Complete                                                                bool
			}{}
			testza.AssertNoError(a.T, json.Unmarshal(f.Page, &a.page), stage)
		}
		if f.Order != nil {
			a.order = f.Order
		}
		for _, item := range f.Items {
			a.items[item.ID] = item
		}
		if f.Shown != nil {
			a.shown.Fields, a.shown.Values, a.shown.Says, a.shown.Diff = nil, nil, "", ""
			testza.AssertNoError(a.T, json.Unmarshal(f.Shown, &a.shown))
		}
		a.say(map[string]any{"type": "taken"})
	}
}

func (a *applier) says() (out []string) {
	for _, id := range a.order {
		out = append(out, a.items[id].Sign+" "+a.items[id].Title+" "+a.items[id].Says)
	}
	return out
}

func (a *applier) named(title string) draftItem {
	a.Helper()
	for _, item := range a.items {
		if item.Title == title {
			return item
		}
	}
	a.Fatalf("there is no %s: %v", title, a.says())
	return draftItem{}
}

func (a *applier) sent() {
	a.Helper()
	a.say(map[string]any{"type": "send", "seq": a.seq})
	a.until(func() bool { return a.page.Stage == "done" })
}

func (a *applier) others(name, data string, managers map[string]string) {
	a.c.Others(a.T, "/api/v1/namespaces/ns-000/configmaps/"+name, "{apiVersion: v1, kind: ConfigMap, metadata: {name: "+name+", namespace: ns-000}, data: {"+data+"}}", managers)
}

const manyObjects = `{apiVersion: v1, kind: ConfigMap, metadata: {name: shared}, data: {size: "3", mine: x}}
---
{apiVersion: v1, kind: Nothing, metadata: {name: x}}
---
{apiVersion: v1, kind: Pod, metadata: {name: inside, namespace: ours}}
---
apiVersion: v1
kind: List
items:
- {apiVersion: v1, kind: Secret, metadata: {name: s, namespace: ns-000}, stringData: {password: hush}}
- {apiVersion: v1, kind: Namespace, metadata: {name: ours}}
`

// The browser has the Drafts of the native client: a list is taken apart, a namespace
// goes out before what is in it, and nothing is sent before it was shown and chosen.
func TestManifest(t *testing.T) {
	a := newApplier(t)
	a.others("shared", `size: "5"`, map[string]string{"data.size": "hpa"})
	a.check(manyObjects)
	testza.AssertEqual(t, []string{
		"× Nothing x is left out: line 3: the cluster has no Nothing in v1",
		"! ConfigMap ns-000/shared is left out, as it would change what others manage: hpa: data.size",
		"+ Namespace ours would be created",
		"? Pod ours/inside not tried: its namespace is made with it",
		"+ Secret ns-000/s would be created",
	}, a.says())
	testza.AssertEqual(t, "Apply 3 objects to prod?", a.page.Title)
	testza.AssertEqual(t, "Apply 3 objects, 1 untried", a.page.Send)
	testza.AssertEqual(t, "", a.page.Filled, "the one that says none is left out")
	testza.AssertLen(t, a.c.Writes(), 0)

	shared := a.named("ConfigMap ns-000/shared")
	a.say(map[string]any{"type": "show", "id": shared.ID})
	a.until(func() bool { return a.shown.ID == shared.ID })
	testza.AssertEqual(t, `[{data.size hpa "5" "3" }]`, fmt.Sprint(a.shown.Fields))
	testza.AssertEqual(t, "Leave the object out", shared.Answers[0].Label)
	a.say(map[string]any{"type": "choose", "choice": 1, "ids": []int{shared.ID}})
	a.until(func() bool { return strings.Contains(a.shown.Diff, "+   mine: x") })
	testza.AssertFalse(t, strings.Contains(a.shown.Diff, `size: "3"`), a.shown.Diff)
	testza.AssertEqual(t, "1 object says no namespace, and goes to ns-000.", a.page.Filled)

	// What the user had not seen yet is not sent.
	a.say(map[string]any{"type": "send", "seq": a.seq - 1})
	secret := a.named("Secret ns-000/s")
	a.say(map[string]any{"type": "show", "id": secret.ID})
	a.until(func() bool { return a.shown.ID == secret.ID })
	testza.AssertEqual(t, "asking", a.page.Stage)
	testza.AssertLen(t, a.c.Writes(), 0)

	a.sent()
	testza.AssertEqual(t, []string{"PATCH /api/v1/namespaces/ours", "PATCH /api/v1/namespaces/ns-000/configmaps/shared", "PATCH /api/v1/namespaces/ours/pods/inside", "PATCH /api/v1/namespaces/ns-000/secrets/s"}, a.c.Writes())
	testza.AssertEqual(t, "Not all of it was done in prod", a.page.Title)
	testza.AssertEqual(t, "3 created, 1 changed, 1 refused", a.page.Summary)
	testza.AssertFalse(t, a.page.Complete)
}

// look shows another item. Its answer comes after all that was said before was done.
func (a *applier) look(id int) {
	a.Helper()
	a.say(map[string]any{"type": "show", "id": id})
	a.until(func() bool { return a.shown.ID == id })
}

const aSecretAndShared = aSecret + "---\n" + `{apiVersion: v1, kind: ConfigMap, metadata: {name: shared}, data: {size: "3", mine: x}}`

// Which item the browser looks at, and whether the values of a Secret are shown, change
// nothing of what is sent: a click that comes before the answer to that counts.
func TestManifest_SendRightAfterReveal(t *testing.T) {
	a := newApplier(t)
	a.check(aSecretAndShared)
	shared, secret := a.named("ConfigMap ns-000/shared").ID, a.named("Secret ns-000/one").ID
	for _, on := range []bool{true, false} {
		a.say(map[string]any{"type": "values", "id": secret, "on": on})
	}
	a.say(map[string]any{"type": "show", "id": secret})
	a.say(map[string]any{"type": "send", "seq": a.seq})
	a.look(shared)
	if a.page.Stage == "asking" {
		t.Fatal("the click was ignored")
	}
	a.until(func() bool { return a.page.Stage == "done" })
	testza.AssertEqual(t, "2 created", a.page.Summary)
}

// After a choice such a click does not count, and the browser is told when that is in what
// it has.
func TestManifest_SendRightAfterAChoice(t *testing.T) {
	a := newApplier(t)
	a.others("shared", `size: "5"`, map[string]string{"data.size": "hpa"})
	a.check(aSecretAndShared)
	shared, secret := a.named("ConfigMap ns-000/shared").ID, a.named("Secret ns-000/one").ID
	for n, choice := range []int{1, 2} {
		a.look(secret)
		testza.AssertEqual(t, n, a.choices)
		a.say(map[string]any{"type": "choose", "choice": choice, "ids": []int{shared}})
		a.say(map[string]any{"type": "send", "seq": a.seq})
		a.look(shared)
		testza.AssertEqual(t, "asking", a.page.Stage)
		testza.AssertEqual(t, n+1, a.choices)
		a.until(func() bool { return a.page.Off == "" })
	}
	testza.AssertLen(t, a.c.Writes(), 0)
	a.sent()
	testza.AssertEqual(t, "1 created, 1 changed", a.page.Summary)
}

// logged is all that klados logs.
type logged struct {
	mu  sync.Mutex
	all strings.Builder
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.all.Write(p)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.all.String()
}

func logs(t *testing.T) *logged {
	l, before := &logged{}, slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })
	return l
}

// The values of a Secret are in no frame before the user asks for those of that one, nor
// after they hid them: not in what changes, nor in the fields of others, nor in what the
// cluster says. In the log they never are.
func TestManifest_ValuesOfSecrets(t *testing.T) {
	const kept, theirs, ours, note = "pl4nted-kept", "pl4nted-theirs", "pl4nted-ours", "pl4nted-note"
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	secret := func(name, more string) string {
		return "apiVersion: v1\nkind: Secret\nmetadata:\n  name: " + name + "\n  namespace: ns-000\n" + more
	}
	applied := func(value string) string {
		return "  annotations:\n    kubectl.kubernetes.io/last-applied-configuration: '{\"stringData\":{\"note\":\"" + value + "\"}}'\n"
	}
	const path = "/api/v1/namespaces/ns-000/secrets/"
	log := logs(t)
	a := newApplier(t)
	a.c.Others(t, path+"db", secret("db", applied(note)+"data: {kept: "+b64(kept)+", password: "+b64(theirs)+"}\n"), map[string]string{"data.password": "vault"})
	a.c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPatch || r.URL.Path != path+"refused" {
				api.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Invalid","code":422,"message":"no `+ours+`","details":{"causes":[{"reason":"FieldValueInvalid","message":"Invalid value: \"`+ours+`\": too short","field":"data[password]"}]}}`)
		})
	})
	nothing := func(what string) {
		t.Helper()
		for _, value := range []string{kept, theirs, ours, note} {
			for _, value := range []string{value, b64(value)} {
				testza.AssertNotContains(t, a.frames.String(), value, what)
				testza.AssertNotContains(t, log.String(), value, what)
			}
		}
	}
	look := func(name string) {
		t.Helper()
		id := a.named("Secret ns-000/" + name).ID
		a.say(map[string]any{"type": "show", "id": id})
		a.until(func() bool { return a.shown.ID == id })
	}
	values := func(name string, on bool) {
		t.Helper()
		a.say(map[string]any{"type": "values", "id": a.named("Secret ns-000/" + name).ID, "on": on})
		a.until(func() bool { return a.shown.Values != nil && a.shown.Values.Shown == on })
	}

	a.check(secret("db", applied(note+"-2")+"data: {kept: "+b64(kept)+"}\nstringData: {password: "+ours+", added: "+ours+"}\n") +
		"---\n" + secret("refused", "stringData: {password: "+ours+"}\n") + "---\n" + secret("fresh", "stringData: {password: "+ours+"}\n"))
	testza.AssertEqual(t, []string{
		"× Secret ns-000/refused is left out: data[password]: what the cluster said of this is hidden, as it may quote a value",
		"! Secret ns-000/db is left out, as it would change what others manage: vault: data.password",
		"+ Secret ns-000/fresh would be created",
	}, a.says())
	look("db")
	testza.AssertEqual(t, "They differ. The values are not shown.", a.shown.Fields[0].Why)
	values("db", true)
	testza.AssertEqual(t, `"`+b64(theirs)+`" "`+b64(ours)+`"`, a.shown.Fields[0].From+" "+a.shown.Fields[0].To)
	a.frames.Reset()
	values("db", false)
	a.say(map[string]any{"type": "choose", "choice": 2, "ids": []int{a.named("Secret ns-000/db").ID}})
	a.until(func() bool { return a.shown.Diff != "" })
	for _, line := range []string{"+     kubectl.kubernetes.io/last-applied-configuration: (hidden, changed)", "+   added: (hidden)", "    kept: (hidden)", "-   password: (hidden)", "+   password: (hidden, changed)"} {
		testza.AssertContains(t, strings.Split(a.shown.Diff, "\n"), line, a.shown.Diff)
	}
	look("fresh")
	testza.AssertContains(t, a.shown.Diff, "+   password: (hidden)")
	look("refused")
	testza.AssertEqual(t, a.named("Secret ns-000/refused").Says, strings.TrimPrefix(a.shown.Says, "Secret ns-000/refused "))
	nothing("before the user asks")

	look("db")
	values("db", true)
	testza.AssertContains(t, a.shown.Diff, "-   password: "+b64(theirs)+"\n+   password: "+b64(ours))
	a.frames.Reset()
	look("fresh")
	testza.AssertContains(t, a.shown.Diff, "+   password: (hidden)", "it was the other one that was asked for")
	look("refused")
	values("refused", true)
	testza.AssertEqual(t, `Secret ns-000/refused is left out: data[password]: Invalid value: "`+ours+`": too short`, a.shown.Says)
	a.frames.Reset()
	values("refused", false)
	nothing("after it was hidden")
	look("db")
	a.frames.Reset()
	values("db", false)
	a.sent()
	testza.AssertEqual(t, "1 created, 1 changed, 1 refused", a.page.Summary)
	a.check(secret("db", "stringData: {password: "+theirs+"}\n"))
	look("db")
	testza.AssertContains(t, a.shown.Diff, "password: (hidden, changed)", "another check begins anew")
	nothing("after they were hidden")
}

const twoMaps = "{apiVersion: v1, kind: ConfigMap, metadata: {name: one, namespace: ns-000}}\n---\n{apiVersion: v1, kind: ConfigMap, metadata: {name: two, namespace: ns-000}}\n"

// A read-only cluster answers what would change, and the button follows the setting.
func TestManifest_ReadOnly(t *testing.T) {
	a := newApplier(t)
	readOnly := func(on bool) {
		testza.AssertNoError(t, a.svc.App.SetReadOnly(t.Context(), on))
	}
	readOnly(true)
	a.check(twoMaps)
	const why = "cluster prod is read-only in your settings"
	testza.AssertEqual(t, "2 new", a.page.Summary)
	testza.AssertEqual(t, why, a.page.Off)
	a.say(map[string]any{"type": "send", "seq": a.seq})
	a.say(map[string]any{"type": "show", "id": a.order[1]})
	a.until(func() bool { return a.shown.ID == a.order[1] }) // so the other was heard while it was read-only
	readOnly(false)
	a.until(func() bool { return a.page.Off == "" })
	testza.AssertEqual(t, "asking", a.page.Stage)
	testza.AssertLen(t, a.c.Writes(), 0)

	// It is turned on again while they are sent.
	held, release := a.c.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch && r.URL.Query().Get("dryRun") == "" })
	a.say(map[string]any{"type": "send", "seq": a.seq})
	<-held
	testza.AssertNoError(t, a.svc.App.Config().Update(func(c *config.Config) { c.ReadOnly = true }))
	release()
	a.until(func() bool { return a.page.Stage == "done" })
	testza.AssertEqual(t, "1 created, 1 not sent", a.page.Summary)
	testza.AssertContains(t, a.says()[0], "read-only")
	testza.AssertLen(t, a.c.Writes(), 1)
}

// When the browser is gone, what is on its way is the last that is sent.
func TestManifest_BrowserGoes(t *testing.T) {
	a := newApplier(t)
	a.check(twoMaps)
	held, release := a.c.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch && r.URL.Query().Get("dryRun") == "" })
	a.say(map[string]any{"type": "send", "seq": a.seq})
	<-held
	testza.AssertNoError(t, a.conn.Close())
	release()
	testenv.Eventually(t, "the first one", func() bool { return len(a.c.Writes()) == 1 })
	a.check(twoMaps)
	says := a.says()
	slices.Sort(says)
	testza.AssertEqual(t, []string{"+ ConfigMap ns-000/two would be created", "= ConfigMap ns-000/one stays as it is"}, says)
}

const aSecret = "{apiVersion: v1, kind: Secret, metadata: {name: one}, stringData: {password: hush}}\n"

// The dialog that creates has the same Drafts, which make an object and change none.
func TestManifest_Create(t *testing.T) {
	a := newApplier(t)
	const secrets = "/api/v1/namespaces/ns-000/secrets"
	a.checkTo(true, aSecret)
	testza.AssertEqual(t, []string{"+ Secret ns-000/one would be created"}, a.says())
	testza.AssertEqual(t, "Create 1 object in prod?", a.page.Title)
	testza.AssertEqual(t, []string{"POST " + secrets + " (dry run)"}, a.c.Tries())
	testza.AssertLen(t, a.c.Writes(), 0)
	a.sent()
	testza.AssertEqual(t, "{core.v1.secrets ns-000 one Created Secret ns-000/one}", fmt.Sprint(*a.made))
	testza.AssertTrue(t, a.page.Complete)
	a.say(map[string]any{"type": "send", "seq": a.seq})

	// One that is there is refused, and stays as it is; the others can still be made.
	a.checkTo(true, aSecret+"---\n"+twoMaps)
	testza.AssertContains(t, a.says()[0], "× Secret ns-000/one is left out: ")
	testza.AssertContains(t, a.says()[0], "already exists")
	testza.AssertEqual(t, "Create 2 objects", a.page.Send)
	a.sent()
	testza.AssertNil(t, a.made)
	testza.AssertEqual(t, "2 created, 1 refused", a.page.Summary)
	const maps = "POST /api/v1/namespaces/ns-000/configmaps"
	testza.AssertEqual(t, []string{"POST " + secrets, maps, maps}, a.c.Writes())
}

// Whoever creates on a read-only cluster sees all but the end.
func TestManifest_CreateReadOnly(t *testing.T) {
	a := newApplier(t)
	testza.AssertNoError(t, a.svc.App.SetReadOnly(t.Context(), true))
	a.checkTo(true, aSecret)
	testza.AssertEqual(t, []string{"+ Secret ns-000/one would be created"}, a.says())
	testza.AssertEqual(t, "Nothing can be sent: cluster prod is read-only in your settings.", a.page.Why)
	a.say(map[string]any{"type": "send", "seq": a.seq})
	a.say(map[string]any{"type": "show", "id": 0})
	a.until(func() bool { return a.shown.Diff != "" })
	testza.AssertEqual(t, "asking", a.page.Stage)
	testza.AssertLen(t, a.c.Writes(), 0)
}

// A creation without an answer is not sent again, and the next check says what became of it.
func TestManifest_CreateUnsure(t *testing.T) {
	a := newApplier(t)
	a.checkTo(true, twoMaps)
	held, release := a.c.Hold(func(r *http.Request) bool { return r.Method == http.MethodPost && r.URL.Query().Get("dryRun") == "" })
	a.say(map[string]any{"type": "send", "seq": a.seq})
	<-held
	defer release()
	a.c.Net.Refuse()
	a.until(func() bool { return a.page.Stage == "done" })
	testza.AssertContains(t, a.says()[0], "! ConfigMap ns-000/one it is not known whether it took effect: ")
	testza.AssertEqual(t, "1 uncertain, 1 not sent", a.page.Summary)
	testza.AssertNil(t, a.made)
	testza.AssertFalse(t, a.page.Complete)
}

// A template comes with its kind and the namespace, where it has none of its own.
func TestTemplates(t *testing.T) {
	a := newApplier(t)
	c := kladosv1connect.NewResourceServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, fmt.Sprintf("http://127.0.0.1:%d", a.port))))
	first := func(gvr string) string {
		r, err := c.GetTemplates(t.Context(), &kladosv1.GetTemplatesRequest{Context: string(a.c.ID), Gvr: gvr, Namespace: "shop"})
		testza.AssertNoError(t, err)
		var all []struct{ Content string }
		testza.AssertNoError(t, json.Unmarshal(r.GetResultJson(), &all))
		return all[0].Content
	}
	testza.AssertContains(t, first("core.v1.pods"), "\n  namespace: shop\n")
	testza.AssertNotContains(t, first("core.v1.nodes"), "namespace")
}

func TestManifest_Unreadable(t *testing.T) {
	a := newApplier(t)
	a.check("apiVersion: v1\nkind: Pod\n  name: x\n")
	testza.AssertEqual(t, "This cannot be read: line 3: mapping values are not allowed in this context", a.page.Trouble)
	a.check("  \n")
	testza.AssertEqual(t, "This cannot be read: there is nothing in it yet", a.page.Trouble)
}

// It is never on screen without a connection for long, but a check then ends too.
func TestManifest_NotConnected(t *testing.T) {
	a := newApplier(t)
	testza.AssertNoError(t, a.svc.Cluster.Disconnect(string(a.c.ID)))
	a.check(twoMaps)
	testza.AssertEqual(t, "writing", a.page.Stage)
	testza.AssertContains(t, a.page.Trouble, "The cluster could not be asked: ")
}

// A namespace that is there already is no reason to send something untried, and one that
// is not there is said before anything is sent.
func TestManifest_NamespacesOfTheCluster(t *testing.T) {
	a := newApplier(t)
	a.check("{apiVersion: v1, kind: Namespace, metadata: {name: ns-000}}\n---\n" + twoMaps + "---\n{apiVersion: v1, kind: ConfigMap, metadata: {name: three, namespace: nowhere}}\n")
	testza.AssertEqual(t, "2 new, 1 as they are, 1 refused", a.page.Summary)
	testza.AssertEqual(t, "", a.page.Untried)
	testza.AssertEqual(t, "× ConfigMap nowhere/three is left out: line 7: there is no namespace nowhere in the cluster", a.says()[0])
}

// What was shown is about the cluster that was asked. Once the kubeconfig has another
// one in its place, nothing goes there.
func TestManifest_AnotherClusterInItsPlace(t *testing.T) {
	a := newApplier(t)
	a.check(twoMaps)
	other := a.m.Clusters["other"]
	a.m.Clusters["prod"] = other
	a.m.WriteKubeconfig(t, "prod")
	mgr := a.svc.App.ClusterManager()
	testenv.Eventually(t, "the connection to the other one", func() bool {
		conn, err := mgr.GetConnection(string(a.c.ID))
		status, _ := mgr.ConnectionState(string(a.c.ID))
		return err == nil && conn.Config.Host == other.Net.URL() && status == cluster.StatusConnected
	})
	a.say(map[string]any{"type": "send", "seq": a.seq})
	a.until(func() bool { return a.page.Off != "" || a.page.Stage == "done" })
	testza.AssertEqual(t, "asking", a.page.Stage)
	testza.AssertContains(t, a.page.Off, "another address")
	testza.AssertLen(t, other.Writes(), 0)
}

// A client that says nothing cannot keep its connection.
func TestPanels_WaitForTheFirstMessageOnlySoLong(t *testing.T) {
	server.PanelAsks(t, 50*time.Millisecond)
	a := newApplier(t)
	for _, path := range []string{"/ws/podlogs", "/ws/manifest", "/ws/events"} {
		conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d%s", a.port, path), nil)
		testza.AssertNoError(t, err)
		defer conn.Close()
		testza.AssertNoError(t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))
		_, _, err = conn.ReadMessage()
		testza.AssertTrue(t, websocket.IsUnexpectedCloseError(err), "%s: %v", path, err)
	}
}
