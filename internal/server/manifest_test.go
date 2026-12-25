package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/gorilla/websocket"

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

// applier is what the Apply dialog of the web app does with the messages.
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
	order []int
	items map[int]draftItem
	shown struct {
		ID         int
		Diff, Says string
		Fields     []struct{ Field, Manager, From, To, Why string }
	}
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

// check begins with a text, on a connection of its own.
func (a *applier) check(text string) {
	a.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(fmt.Sprintf("ws://127.0.0.1:%d/ws/manifest", a.port), nil)
	testza.AssertNoError(a.T, err)
	a.Cleanup(func() { _ = conn.Close() })
	a.conn, a.seq, a.order, a.items = conn, 0, nil, map[int]draftItem{}
	a.page.Stage = ""
	a.say(map[string]any{"context": a.c.ID, "namespace": "ns-000", "text": text})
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
			Seq   int
			Page  json.RawMessage
			Order []int
			Items []draftItem
			Shown json.RawMessage
		}
		testza.AssertNoError(a.T, a.conn.ReadJSON(&f))
		testza.AssertEqual(a.T, a.seq+1, f.Seq)
		a.seq = f.Seq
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
			a.shown.Fields = nil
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
