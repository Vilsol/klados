package inproc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/server"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/boot"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// client is a Backend on the machine m, with its UI goroutine. refs counts the
// Views and object watches that were not let go of.
type client struct {
	*Backend
	*uitest.Loop
	t        *testing.T
	m        *uitest.Machine
	svc      *boot.Services
	refs     atomic.Int32
	contexts []cluster.KubeContext
}

type countedViews struct {
	realtime.Views
	refs *atomic.Int32
}

func (c countedViews) Acquire(ctx context.Context, q realtime.Query) (realtime.View, func(), error) {
	v, release, err := c.Views.Acquire(ctx, q)
	if err != nil {
		return v, release, err
	}
	c.refs.Add(1)
	return v, func() { release(); c.refs.Add(-1) }, nil
}

type countedObjects struct {
	realtime.Objects
	refs *atomic.Int32
}

func (c countedObjects) Watch(ctx context.Context, ref realtime.ObjectRef, need realtime.Fidelity, ids []string) (realtime.ObjectWatch, func(), error) {
	w, release, err := c.Objects.Watch(ctx, ref, need, ids)
	if err != nil {
		return w, release, err
	}
	c.refs.Add(1)
	return w, func() { release(); c.refs.Add(-1) }, nil
}

func start(t *testing.T, m *uitest.Machine) *client {
	t.Helper()
	c := &client{t: t, m: m, svc: m.Boot(t), Loop: uitest.NewLoop()}
	c.svc.App.ClusterManager().QuickMonitorForTest()
	c.Backend = New(c.svc, c.Post)
	c.views, c.objects = countedViews{c.views, &c.refs}, countedObjects{c.objects, &c.refs}
	t.Cleanup(c.stop)
	c.WatchContexts(context.Background(), func(list []cluster.KubeContext) { c.contexts = list })
	c.Until(t, "the contexts", func() bool { return len(c.contexts) > 0 })
	return c
}

func (c *client) stop() {
	if c.svc != nil {
		c.Backend.Close()
		testza.AssertEqual(c.t, int32(0), c.refs.Load(), "Close let go of every View and watch")
		c.svc.Close()
		c.svc = nil
	}
}

func (c *client) id(name string) cluster.ContextID { return c.m.Clusters[name].ID }

func (c *client) context(name string) cluster.KubeContext {
	for _, kc := range c.contexts {
		if kc.Name == name {
			return kc
		}
	}
	return cluster.KubeContext{}
}

func (c *client) status(name string, want cluster.ConnectionStatus) {
	c.t.Helper()
	c.Until(c.t, name+" to be "+want.String(), func() bool { return c.context(name).Status == want })
}

// connected connects the named contexts.
func (c *client) connected(names ...string) {
	c.t.Helper()
	for _, name := range names {
		c.Connect(c.id(name))
	}
	for _, name := range names {
		c.status(name, cluster.StatusConnected)
	}
}

func (c *client) onScreen(name string) {
	c.t.Helper()
	c.connected(name)
	c.Activate(c.id(name))
}

func (c *client) open(ctx context.Context, name, gvr string, q backend.Query) backend.List {
	return c.OpenList(ctx, c.id(name), gvr, q, func() {})
}

func (c *client) live(l backend.List, total int) {
	c.t.Helper()
	c.Until(c.t, "the list to be live", func() bool {
		return !l.Pending() && l.Status().State == realtime.StateLive && l.Window(realtime.WindowRequest{}).Total == total
	})
}

func names(l backend.List, limit int) []string {
	var out []string
	for _, r := range l.Window(realtime.WindowRequest{Limit: limit}).Records {
		out = append(out, r.Name)
	}
	return out
}

func pod(c *client, name string, i int) realtime.ObjectRef {
	api := c.m.Clusters[name].API
	return realtime.ObjectRef{Context: string(c.id(name)), GVR: synthetic.GVRPods, Namespace: api.Namespace(synthetic.GVRPods, i), Name: api.Name(synthetic.GVRPods, i)}
}

func two() map[string]synthetic.Config {
	return map[string]synthetic.Config{"a": uitest.Pods(30), "b": uitest.Pods(7)}
}

func TestContexts_FollowTheConnections(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	testza.AssertEqual(t, "a", c.context("a").DisplayName)
	testza.AssertEqual(t, cluster.StatusDisconnected, c.context("a").Status)

	// A dead cluster beside a live one.
	c.m.Clusters["b"].Net.Refuse()
	c.Connect(c.id("a"))
	c.Connect(c.id("b"))
	c.status("a", cluster.StatusConnected)
	c.status("b", cluster.StatusError)
	testza.AssertEqual(t, cluster.ProblemUnreachable, c.context("b").Problem.Kind)
	testza.AssertNil(t, c.context("a").Problem)
	c.Until(t, "the version", func() bool { return c.context("a").ServerVersion == synthetic.ServerVersion })

	// Retry now, then the end of it.
	c.m.Clusters["b"].Net.Restore()
	c.Connect(c.id("b"))
	c.status("b", cluster.StatusConnected)
	testza.AssertNil(t, c.context("b").Problem)
	c.Disconnect(c.id("b"))
	c.status("b", cluster.StatusDisconnected)
	testza.AssertEqual(t, cluster.StatusConnected, c.context("a").Status)
}

// However fast they come, the last of the calls for a context counts.
func TestConnect_TheLastCallCounts(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	for range 20 {
		c.Connect(c.id("a"))
		c.Disconnect(c.id("a"))
		c.Disconnect(c.id("b"))
		c.Connect(c.id("b"))
	}
	settled := func() bool {
		c.connections.mu.Lock()
		defer c.connections.mu.Unlock()
		return len(c.connections.asked) == 0
	}
	c.Until(t, "b to be connected and nothing to be under way", func() bool { return c.context("b").Status == cluster.StatusConnected && settled() })
	c.status("a", cluster.StatusDisconnected)
	_, err := c.svc.App.ClusterManager().GetConnection(string(c.id("a")))
	testza.AssertNotNil(t, err)
}

// What was asked for by name holds, whatever place the user goes to meanwhile.
func TestVisit_IsLessThanAWord(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("b")
	c.Disconnect(c.id("b"))
	c.Visit(c.id("b"))
	c.Until(t, "b to be left", func() bool { return c.context("b").Status == cluster.StatusDisconnected && c.context("b").ByHand })
	c.Visit(c.id("b"))
	c.Connect(c.id("b"))
	c.status("b", cluster.StatusConnected)
}

// A kubeconfig entry that cannot be used is a problem of its context, until
// the user asks again or the file changes.
func TestConnect_UnusableEntry(t *testing.T) {
	m := uitest.New(t, two())
	data, err := os.ReadFile(m.Kubeconfig)
	testza.AssertNoError(t, err)
	broken := strings.Replace(string(data), "- name: a\n  cluster: {", "- name: a\n  cluster: {certificate-authority: /nonexistent, ", 1)
	broken = strings.Replace(broken, "certificate-authority: /nonexistent, server", "certificate-authority: /nonexistent, x: 0, server", 1)
	broken = strings.Replace(broken, "insecure-skip-tls-verify: true", "insecure-skip-tls-verify: false", 2)
	testza.AssertNoError(t, os.WriteFile(m.Kubeconfig, []byte(broken), 0o600))
	c := start(t, m)
	c.Connect(c.id("a"))
	c.status("a", cluster.StatusError)
	testza.AssertEqual(t, cluster.ProblemKubeconfig, c.context("a").Problem.Kind)
	testza.AssertContains(t, c.context("a").Problem.Message, "/nonexistent")
	testza.AssertEqual(t, cluster.StatusDisconnected, c.context("b").Status)

	m.WriteKubeconfig(t, "a", "b")
	c.status("a", cluster.StatusDisconnected)
	c.Visit(c.id("a"))
	c.status("a", cluster.StatusConnected)
}

// Of rapid switches the last counts, and one context at most is active, also
// when klados activated another by itself.
func TestActivate_OnlyTheLast(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a")
	mgr := c.svc.App.ClusterManager()
	testza.AssertNoError(t, mgr.Activate(context.Background(), string(c.id("a"))))
	for range 20 {
		c.Activate(c.id("a"))
		c.Activate(c.id("b"))
	}
	// b is active before it has a connection, and gets its kinds once it does.
	var kinds []backend.Kind
	c.WatchKinds(context.Background(), c.id("b"), func(k []backend.Kind) { kinds = k })
	c.connected("b")
	c.Until(t, "b's kinds", func() bool { return len(kinds) > 0 })
	testza.AssertContains(t, kinds, backend.Kind{GVR: synthetic.GVRPods, Kind: "Pod", Namespaced: true})
	testza.AssertTrue(t, mgr.IsActivated(string(c.id("b"))))
	testza.AssertFalse(t, mgr.IsActivated(string(c.id("a"))))

	// A new connection of the active context is activated too.
	c.Disconnect(c.id("b"))
	c.status("b", cluster.StatusDisconnected)
	c.connected("b")
	c.Until(t, "b to be active again", func() bool { return mgr.IsActivated(string(c.id("b"))) })
}

// klados reconnects the last context at the start by itself. Ending that before
// the client says what is on screen would have the cluster asked everything
// twice.
func TestActivate_LeavesTheStartAlone(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a")
	mgr := c.svc.App.ClusterManager()
	testza.AssertNoError(t, mgr.Activate(context.Background(), string(c.id("a"))))
	c.connected("b")
	c.Disconnect(c.id("b"))
	c.status("b", cluster.StatusDisconnected)
	testza.AssertTrue(t, mgr.IsActivated(string(c.id("a"))))
}

func TestKubeconfigReload_RemovesAContext(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a", "b")
	c.Activate(c.id("a"))
	l := c.open(context.Background(), "a", synthetic.GVRPods, backend.Query{})
	c.live(l, 30)

	c.m.WriteKubeconfig(t, "b")
	c.Until(t, "a to be gone", func() bool { return len(c.contexts) == 1 })
	testza.AssertEqual(t, cluster.StatusConnected, c.context("b").Status)
	c.Until(t, "a's list to say so", func() bool { return l.Status().State != realtime.StateLive })

	var got error
	c.ReadYAML(context.Background(), pod(c, "a", 0), false, func(_ backend.YAML, err error) { got = err })
	c.Until(t, "the answer", func() bool { return got != nil })
	_, unknown := errors.AsType[*services.UnknownContextError](got)
	testza.AssertTrue(t, unknown, "%v", got)
}

func TestNamespaces(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.onScreen("a")
	var ns backend.Namespaces
	c.WatchNamespaces(context.Background(), c.id("a"), func(n backend.Namespaces) { ns = n })
	c.Until(t, "the namespaces", func() bool { return ns.Status.State == realtime.StateLive })
	testza.AssertEqual(t, []string{"ns-000", "ns-001", "ns-002"}, ns.Names)
}

func TestList(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.onScreen("a")
	ctx, cancel := context.WithCancel(context.Background())
	changes := 0
	l := c.OpenList(ctx, c.id("a"), synthetic.GVRPods, backend.Query{}, func() { changes++ })
	testza.AssertTrue(t, l.Pending())
	testza.AssertEqual(t, 0, l.Window(realtime.WindowRequest{Limit: 5}).Total)
	c.live(l, 30)
	testza.AssertGreater(t, changes, 0)

	// The columns, as the web app shows them.
	c.Until(t, "the columns", func() bool { return l.Descriptor() != nil })
	d := l.Descriptor()
	testza.AssertEqual(t, "Pod", d.Kind)
	owner := slices.IndexFunc(d.Columns, func(c resource.Column) bool { return c.RenderType == resource.RenderControlledBy })
	testza.AssertEqual(t, "Age", d.Columns[owner+1].Name)
	rec := l.Window(realtime.WindowRequest{Limit: 1}).Records[0]
	for _, col := range d.Columns {
		_, ok := rec.Cell(col.ColumnID())
		testza.AssertTrue(t, ok, "a cell for %s", col.ColumnID())
	}

	// Sorted and filtered, with the rows of before until the answer is there.
	q := backend.Query{Sort: realtime.Sort{ColumnID: "Name", Descending: true}}
	l.SetQuery(q)
	testza.AssertEqual(t, q, l.Query())
	testza.AssertTrue(t, l.Pending())
	testza.AssertEqual(t, 30, l.Window(realtime.WindowRequest{}).Total)
	c.live(l, 30)
	testza.AssertEqual(t, "pod-0000029", names(l, 1)[0])
	q.Filter.Terms = []realtime.FilterTerm{{Field: realtime.FilterName, Value: "pod-000001"}}
	for i := range 10 {
		q.Filter.Terms[0].Value = "pod-000001"[:10-i%2]
		l.SetQuery(q)
	}
	q.Filter.Terms[0].Value = "pod-0000012"
	l.SetQuery(q)
	c.live(l, 1)
	testza.AssertEqual(t, []string{"pod-0000012"}, names(l, 5))
	l.SetQuery(backend.Query{Namespaces: []string{"ns-001"}})
	c.live(l, 10)
	l.SetQuery(backend.Query{Filter: realtime.Filter{CEL: "nope("}})
	c.Until(t, "the refusal", func() bool { return !l.Pending() })
	testza.AssertEqual(t, realtime.StateInvalidQuery, l.Status().State)

	// Its end, on the UI goroutine, is at once and final.
	l.SetQuery(backend.Query{})
	cancel()
	seen := changes
	testza.AssertEqual(t, realtime.WindowResult{}, l.Window(realtime.WindowRequest{Limit: 5}))
	testza.AssertFalse(t, l.Pending())
	c.stop()
	c.Drain()
	testza.AssertEqual(t, seen, changes)
}

func TestList_FollowsItsObjects(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.onScreen("a")
	l := c.open(context.Background(), "a", synthetic.GVRPods, backend.Query{Sort: realtime.Sort{ColumnID: "Name"}})
	c.live(l, 30)
	first := l.Window(realtime.WindowRequest{Limit: 1}).Records[0]
	testza.AssertNoError(t, c.m.Clusters["a"].API.Update(synthetic.GVRPods, 0))
	c.Until(t, "the update", func() bool { return l.Window(realtime.WindowRequest{Limit: 1}).Records[0].Version > first.Version })
}

// A kind that is not there: a list says so, and so does one whose GVR is none.
func TestList_OfNothing(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.onScreen("a")
	unknown := c.open(context.Background(), "a", "example.com.v1.widgets", backend.Query{})
	c.Until(t, "the state", func() bool { return unknown.Status().State == realtime.StateUnsupported })
	c.Until(t, "the columns", func() bool { return unknown.Descriptor() != nil })
	testza.AssertLen(t, unknown.Descriptor().Columns, 4)
	invalid := c.open(context.Background(), "a", "pods", backend.Query{})
	c.Until(t, "the refusal", func() bool { return !invalid.Pending() && invalid.Status().State != realtime.StateUnspecified })
	testza.AssertNotEqual(t, "", invalid.Status().Message)
}

func TestList_LoadDetails(t *testing.T) {
	m := uitest.New(t, two())
	settings := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "klados", "config.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(settings), 0o700))
	testza.AssertNoError(t, os.WriteFile(settings, []byte(`{"realtime":{"loading":{"metadataFirst":true,"fullSweep":"onDemand"}}}`), 0o600))
	c := start(t, m)
	c.onScreen("a")
	l := c.open(context.Background(), "a", synthetic.GVRPods, backend.Query{})
	c.live(l, 30)
	c.Until(t, "the offer", func() bool { return l.Status().Details.OnDemand })
	testza.AssertEqual(t, int64(30), l.Status().Details.Pending)
	l.LoadDetails()
	c.Until(t, "the details", func() bool { d := l.Status().Details; return !d.OnDemand && d.Pending == 0 })
}

func TestList_Facets(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.onScreen("a")
	ctx, cancel := context.WithCancel(context.Background())
	l := c.open(ctx, "a", synthetic.GVRPods, backend.Query{Filter: realtime.Filter{Terms: []realtime.FilterTerm{{Field: realtime.FilterName, Value: "none"}}}})
	c.live(l, 0)
	var got []realtime.FacetResult
	overtaken := false
	ask := []realtime.FacetRequest{{Kind: realtime.FacetNamespace, Limit: 10}}
	l.Facets(ask, func([]realtime.FacetResult) { overtaken = true })
	l.Facets(ask, func(r []realtime.FacetResult) { got = r })
	c.Until(t, "the facets", func() bool { return got != nil })
	testza.AssertFalse(t, overtaken)
	testza.AssertLen(t, got[0].Values, 3)
	testza.AssertEqual(t, 10, got[0].Values[0].Count)

	late := false
	l.Facets(ask, func([]realtime.FacetResult) { late = true })
	cancel()
	c.stop()
	c.Drain()
	testza.AssertFalse(t, late)
}

func TestObject(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a")
	ref := pod(c, "a", 3)
	var got backend.Object
	c.WatchObject(context.Background(), ref, func(o backend.Object) { got = o })
	c.Until(t, "the object", func() bool { return got.Record != nil })
	testza.AssertEqual(t, realtime.FidelityFull, got.Record.Fidelity())
	version := got.Record.Version
	api := c.m.Clusters["a"].API
	testza.AssertNoError(t, api.Update(synthetic.GVRPods, 3))
	c.Until(t, "its update", func() bool { return got.Record.Version > version })
	testza.AssertNoError(t, api.Delete(synthetic.GVRPods, 3))
	c.Until(t, "its end", func() bool { return got.Record == nil })
}

func TestReadYAML(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a")
	type answer struct {
		backend.YAML
		err error
	}
	ask := func(ref realtime.ObjectRef) answer {
		t.Helper()
		var got *answer
		c.ReadYAML(context.Background(), ref, false, func(y backend.YAML, err error) { got = &answer{y, err} })
		c.Until(t, "the answer", func() bool { return got != nil })
		return *got
	}
	ref := pod(c, "a", 3)
	got := ask(ref)
	testza.AssertNoError(t, got.err)
	testza.AssertContains(t, got.Text, "kind: Pod\n")
	testza.AssertContains(t, got.Text, "name: "+ref.Name+"\n")

	// It is told apart from the versions a watch gives.
	var seen backend.Object
	c.WatchObject(context.Background(), ref, func(o backend.Object) { seen = o })
	c.Until(t, "the object", func() bool { return seen.Record != nil })
	testza.AssertEqual(t, seen.Record.UID, got.UID)
	testza.AssertEqual(t, seen.Record.ResourceVersion, got.ResourceVersion)

	missing := ref
	missing.Name = "none"
	testza.AssertTrue(t, apierrors.IsNotFound(ask(missing).err), "a screen can tell that it is gone")
	missing.Context = "a"
	_, unknown := errors.AsType[*services.UnknownContextError](ask(missing).err)
	testza.AssertTrue(t, unknown, "a context's name is no reference")

	c.m.Clusters["a"].Net.Refuse()
	c.status("a", cluster.StatusError)
	_, down := errors.AsType[*cluster.UnavailableError](ask(ref).err)
	testza.AssertTrue(t, down)
}

func TestToYAML(t *testing.T) {
	obj := map[string]any{
		"kind": "Thing",
		"metadata": map[string]any{
			"uid": "u", "resourceVersion": "7", "managedFields": []any{map[string]any{"manager": "m"}},
			"annotations": map[string]any{"long": strings.Repeat("many words ", 30), "script": "a\nb\n"},
		},
		"spec": map[string]any{
			"items": []any{map[string]any{"port": int64(8080), "on": "yes"}}, "big": int64(1 << 40), "share": 0.5, "text": "1.0",
			"at": time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), // not JSON's
		},
	}
	want := `kind: Thing
metadata:
  annotations:
    long: ` + "'" + strings.Repeat("many words ", 30) + "'" + `
    script: |
      a
      b
  resourceVersion: "7"
  uid: u
spec:
  at: "2026-01-02T03:04:05Z"
  big: 1099511627776
  items:
    - "on": "yes"
      port: 8080
  share: 0.5
  text: "1.0"
`
	got, err := toYAML(obj, false)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, backend.YAML{Text: want, UID: "u", ResourceVersion: "7"}, got)
	got, err = toYAML(obj, true)
	testza.AssertNoError(t, err)
	testza.AssertContains(t, got.Text, "  managedFields:\n    - manager: m\n")
}

// What was asked for one object does not arrive once the user went on, and the
// request ends with it. (TestTopics has what was posted already.)
func TestReadYAML_NotWhenLate(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	c.connected("a")
	held, release := c.m.Clusters["a"].Hold(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/pod-0000001") })
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	c.ReadYAML(ctx, pod(c, "a", 1), false, func(backend.YAML, error) { t.Error("a late answer arrived") })
	<-held
	cancel()
	// Close waits for the request, which the cluster still holds.
	c.stop()
	c.Drain()
}

func TestTopics(t *testing.T) {
	c := start(t, uitest.New(t, two()))
	ctx, cancel := context.WithCancel(context.Background())
	var got []string
	c.OnTopics(ctx, []string{"app:notice", "x"}, func(e realtime.TopicEvent) { got = append(got, e.Name+string(e.Payload)) })
	c.svc.Hub.Emit("app:notice", 1)
	c.svc.Hub.Emit("app:notice", 2)
	c.svc.Hub.Emit("x", nil)
	c.svc.Hub.Emit("other", nil)
	c.Drain()
	testza.AssertEqual(t, []string{"app:notice1", "app:notice2", "x"}, got)
	c.svc.Hub.Emit("x", nil)
	cancel()
	c.svc.Hub.Emit("x", nil)
	c.Drain()
	testza.AssertLen(t, got, 3)
}

func TestSaved_SurvivesARestart(t *testing.T) {
	m := uitest.New(t, two())
	c := start(t, m)
	testza.AssertEqual(t, backend.Saved{Namespaces: map[cluster.ContextID][]string{}, Left: map[cluster.ContextID]backend.Left{}, Recent: map[cluster.ContextID][]string{}}, c.Saved())
	c.connected("a", "b")
	a, b := c.id("a"), c.id("b")
	c.SaveActive(a)
	c.SaveActive(b)
	c.SaveNamespaces(a, []string{"ns-000", "ns-002"})
	c.SaveNamespaces(b, []string{"ns-001"})
	c.SaveActive("a") // a name, not an id
	c.SaveNamespaces("a", []string{"x"})
	c.SaveLeft(a, backend.Left{GVR: "core.v1.secrets"})
	c.SaveLeft(b, backend.Left{GVR: "core.v1.nodes"})
	full := backend.Left{GVR: "apps.v1.deployments", Filter: "app=web ", Top: 360, Object: realtime.ObjectRef{GVR: "core.v1.pods", Namespace: "ns-000", Name: "web"}, Tab: "yaml", Full: true}
	c.SaveLeft(a, full)
	c.SaveLeft("a", backend.Left{GVR: "core.v1.events"})
	c.stop()

	next := m.Boot(t)
	defer next.Close()
	again := New(next, uitest.NewLoop().Post)
	defer again.Close()
	testza.AssertEqual(t, backend.Saved{Active: b, Recent: map[cluster.ContextID][]string{}, Namespaces: map[cluster.ContextID][]string{a: {"ns-000", "ns-002"}, b: {"ns-001"}},
		Left: map[cluster.ContextID]backend.Left{a: full, b: {GVR: "core.v1.nodes"}}}, again.Saved())
}

// What the user changes of the columns and rows lies over config.json, which
// stays as it is.
func TestSaveColumns_SurvivesARestart(t *testing.T) {
	const pods, nodes = synthetic.GVRPods, "core.v1.nodes"
	m := uitest.New(t, two())
	a, b := ids(t, m)
	off := false
	mine := &config.GVRColumnPrefs{Order: []string{"Name", "Age"}, Pinned: []string{"Name"}}
	path, before := configured(t, func(cfg *config.Config) {
		cfg.ColumnPrefs = map[string]*config.GVRColumnPrefs{pods: {Order: []string{"Age"}}, nodes: {Order: []string{"Name"}}}
		cfg.Clusters = map[string]*config.ClusterPrefs{string(b): {CompactRows: &off}}
	})
	c := start(t, m)
	c.SaveColumns(a, pods, mine)
	c.SaveColumns(a, nodes, nil)
	c.SaveColumns("a", nodes, mine) // a name, not an id
	c.SaveCompactRows(a, true)
	holds := func(b2 *Backend) {
		t.Helper()
		testza.AssertEqual(t, mine, b2.Settings(a).ColumnPrefs[pods])
		testza.AssertNil(t, b2.Settings(a).ColumnPrefs[nodes])
		testza.AssertTrue(t, b2.Settings(a).CompactRows)
		testza.AssertFalse(t, b2.Settings(b).CompactRows, "it has a setting of its own")
	}
	holds(c.Backend)
	testza.AssertEqual(t, []string{"Age"}, c.Settings(b).ColumnPrefs[pods].Order, "another cluster")
	c.stop()
	again := start(t, m)
	holds(again.Backend)
	again.SaveCompactRows(b, true)
	testza.AssertTrue(t, again.Settings(b).CompactRows)
	again.ResetSetting(b, "compactRows")
	testza.AssertFalse(t, again.Settings(b).CompactRows)
	again.stop()
	after, err := os.ReadFile(path)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, string(before), string(after), "config.json is not written")
}

// The columns that the user added in config.json come last, each once, with
// their cells.
func TestList_ColumnsOfTheUser(t *testing.T) {
	m := uitest.New(t, two())
	configured(t, func(cfg *config.Config) {
		cfg.Realtime.UserColumns = map[string][]config.UserColumn{synthetic.GVRPods: {
			{Name: "Name", Expr: "metadata.uid"},
			{ID: "mine", Name: "In capitals", Expr: "metadata.name.upperAscii()", RenderType: "badge"},
		}}
	})
	c := start(t, m)
	c.onScreen("a")
	l := c.OpenList(t.Context(), c.id("a"), synthetic.GVRPods, backend.Query{Sort: realtime.Sort{ColumnID: "mine"}}, func() {})
	c.live(l, 30)
	c.Until(t, "the columns", func() bool { return l.Descriptor() != nil })
	columns := l.Descriptor().Columns
	testza.AssertEqual(t, "In capitals", columns[len(columns)-1].Name)
	testza.AssertEqual(t, 0, slices.IndexFunc(columns, func(c resource.Column) bool { return c.Name == "Name" }))
	testza.AssertEqual(t, -1, slices.IndexFunc(columns[1:], func(c resource.Column) bool { return c.Name == "Name" }))
	cell, ok := l.Window(realtime.WindowRequest{Limit: 1}).Records[0].Cell("mine")
	testza.AssertTrue(t, ok)
	testza.AssertEqual(t, "POD-0000000", cell.Str())
}

// ids are those of the two clusters.
func ids(t *testing.T, m *uitest.Machine) (a, b cluster.ContextID) {
	t.Helper()
	c := start(t, m)
	c.stop()
	return c.id("a"), c.id("b")
}

// configured writes a config.json.
func configured(t *testing.T, change func(*config.Config)) (path string, text []byte) {
	t.Helper()
	cfg := config.DefaultConfig()
	change(cfg)
	text, err := json.Marshal(cfg)
	testza.AssertNoError(t, err)
	path = filepath.Join(xdg.ConfigHome, "klados", "config.json")
	testza.AssertNoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testza.AssertNoError(t, os.WriteFile(path, text, 0o600))
	return path, text
}

func TestFilters_OfTheSettingsAndTheUsersOwn(t *testing.T) {
	const pods = synthetic.GVRPods
	m := uitest.New(t, two())
	a, b := ids(t, m)
	named := func(names ...string) []config.SavedFilter {
		var out []config.SavedFilter
		for _, n := range names {
			out = append(out, config.SavedFilter{Name: n, Search: n})
		}
		return out
	}
	configured(t, func(cfg *config.Config) {
		cfg.SavedFilters = map[string][]config.SavedFilter{pods: named("everywhere")}
		cfg.Clusters = map[string]*config.ClusterPrefs{string(a): {SavedFilters: map[string][]config.SavedFilter{pods: named("here")}, FavoriteNS: []string{"theirs"}}}
	})
	c := start(t, m)
	c.SaveFilters("", pods, named("mine"))
	c.SaveFilters(a, pods, named("mine, here", "another"))
	c.SaveFilters(a, pods, named("mine, here"))
	c.SaveFavorites(a, []string{"ns-002"})
	c.SaveRecent(b, []string{"ns-001", "ns-000"})
	names := func(b2 *Backend, id cluster.ContextID) []string {
		var out []string
		for _, f := range b2.Filters(id, pods) {
			out = append(out, fmt.Sprint(f.Name, " ", f.Own, " ", f.Everywhere))
		}
		return out
	}
	holds := func(b2 *Backend) {
		t.Helper()
		testza.AssertEqual(t, []string{"everywhere false true", "here false false", "mine true true", "mine, here true false"}, names(b2, a))
		testza.AssertEqual(t, []string{"everywhere false true", "mine true true"}, names(b2, b))
		testza.AssertLen(t, b2.Filters(a, "core.v1.nodes"), 0)
		testza.AssertEqual(t, []string{"ns-002"}, b2.Settings(a).FavoriteNS)
	}
	holds(c.Backend)
	c.stop()

	again := start(t, m)
	holds(again.Backend)
	testza.AssertEqual(t, []string{"ns-001", "ns-000"}, again.Saved().Recent[b])
}

func TestWatchIssues(t *testing.T) {
	m := uitest.New(t, two())
	good, err := os.ReadFile(m.Kubeconfig)
	testza.AssertNoError(t, err)
	c := start(t, m)
	var errs []cluster.SourceError
	c.WatchIssues(t.Context(), func(i services.KubeconfigIssues) { errs = i.Errors })
	testza.AssertNoError(t, os.WriteFile(m.Kubeconfig, []byte("contexts: ["), 0o600))
	c.Until(t, "the broken file", func() bool { return len(errs) == 1 })
	testza.AssertEqual(t, m.Kubeconfig, errs[0].Path)
	testza.AssertNoError(t, os.WriteFile(m.Kubeconfig, good, 0o600))
	c.Until(t, "the repaired one", func() bool { return len(errs) == 0 })
}

func TestSettings_OfAContextComeBeforeTheOthers(t *testing.T) {
	m := uitest.New(t, two())
	c := start(t, m)
	on := true
	testza.AssertNoError(t, c.settings.Update(func(cfg *config.Config) {
		cfg.Theme = "light"
		cfg.ColumnPrefs = map[string]*config.GVRColumnPrefs{synthetic.GVRPods: {Order: []string{"Name"}}}
		cfg.Clusters = map[string]*config.ClusterPrefs{string(c.id("b")): {CompactRows: &on}}
	}))
	testza.AssertEqual(t, "light", c.Settings("").Theme)
	testza.AssertFalse(t, c.Settings(c.id("a")).CompactRows)
	testza.AssertTrue(t, c.Settings(c.id("b")).CompactRows)
	testza.AssertEqual(t, []string{"Name"}, c.Settings(c.id("b")).ColumnPrefs[synthetic.GVRPods].Order)
}

// Closing the app while everything is under way, on a live cluster, on one
// that is silent and on one that is being connected.
func TestClose_WhileEverythingIsUnderWay(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"a": uitest.Pods(30), "silent": uitest.Pods(3), "new": uitest.Pods(3)})
	c := start(t, m)
	c.connected("a", "silent")
	m.Clusters["silent"].Net.Silence()
	held, release := m.Clusters["a"].Hold(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/pod-0000001") })
	defer release()

	calls := 0
	bg := context.Background()
	for _, name := range []string{"a", "silent", "new"} {
		id := c.id(name)
		c.Connect(id)
		c.Activate(id)
		c.WatchKinds(bg, id, func([]backend.Kind) { calls++ })
		c.WatchNamespaces(bg, id, func(backend.Namespaces) { calls++ })
		l := c.OpenList(bg, id, synthetic.GVRPods, backend.Query{}, func() { calls++ })
		l.SetQuery(backend.Query{Namespaces: []string{"ns-000"}})
		l.Facets([]realtime.FacetRequest{{Kind: realtime.FacetNamespace, Limit: 5}}, func([]realtime.FacetResult) { calls++ })
		c.WatchObject(bg, pod(c, name, 1), func(backend.Object) { calls++ })
		c.ReadYAML(bg, pod(c, name, 1), false, func(backend.YAML, error) { calls++ })
		c.SaveNamespaces(id, []string{"ns-001"})
	}
	c.Disconnect(c.id("new"))
	<-held
	testza.AssertEqual(t, 0, calls, "nothing runs inside the call")
	c.stop()
	c.Drain()
	testza.AssertEqual(t, 0, calls)

	// Too late, and harmless.
	c.Connect(c.id("a"))
	c.ReadYAML(bg, pod(c, "a", 1), false, func(backend.YAML, error) { calls++ })
	late := c.open(bg, "a", synthetic.GVRPods, backend.Query{})
	c.Drain()
	testza.AssertEqual(t, 0, late.Window(realtime.WindowRequest{Limit: 1}).Total)
	testza.AssertEqual(t, 0, calls)
	saved, err := session.LoadNative()
	testza.AssertNoError(t, err)
	testza.AssertLen(t, saved.NamespaceSelections(), 3)
}

// The way for reads takes no write, on a cluster that anything may write to:
// one that is not named, as cluster.Request asks for, never works.
func TestRead_CannotWrite(t *testing.T) {
	m := uitest.New(t, two())
	c := start(t, m)
	// The services of a client that may write.
	c.Backend.Close()
	c.svc.Close()
	hub := server.NewHub(context.Background())
	deps, err := server.Bootstrap(context.Background(), hub, c.svc.Settings, c.svc.Session, server.Capabilities{Mode: "desktop", NoPlugins: true})
	testza.AssertNoError(t, err)
	defer deps.Shutdown()
	b := New(&boot.Services{Deps: deps, Hub: hub, Settings: c.svc.Settings, Session: c.svc.Session}, c.Post)
	defer b.Close()
	c.svc = nil
	id := string(c.id("a"))
	testza.AssertNoError(t, deps.Cluster.Connect(id))

	remove := func(ctx context.Context, id string) (struct{}, error) {
		ref := pod(c, "a", 0)
		return struct{}{}, b.resource.For(ctx).DeleteResource(id, ref.GVR, ref.Namespace, ref.Name)
	}
	var got error
	read(context.Background(), b, id, remove, func(_ struct{}, err error) { got = err })
	c.Until(t, "the refusal", func() bool { return got != nil })
	_, refused := errors.AsType[*cluster.WriteRefusedError](got)
	testza.AssertTrue(t, refused, "%v", got)
	_, err = services.Ask(context.Background(), b.app, cluster.Request{Context: id, Write: "deleting a resource"}, remove)
	testza.AssertNoError(t, err)
}
