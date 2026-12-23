package plugin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/cluster/clustertest"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/resource"
)

const kindA = "kaaaaaaaaaa"

// clusterCalls is a K8sAPI that notes the writes that reach it.
type clusterCalls struct {
	mu     sync.Mutex
	writes []string
	// answer, when set, is what a write comes to.
	answer func(ctx context.Context, what string) error
}

func (c *clusterCalls) write(ctx context.Context, what string) error {
	c.mu.Lock()
	c.writes = append(c.writes, what)
	answer := c.answer
	c.mu.Unlock()
	if answer != nil {
		return answer(ctx, what)
	}
	return nil
}

func (c *clusterCalls) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.writes
	c.writes = nil
	return out
}

func (c *clusterCalls) ListRaw(context.Context, string, string, string) ([]map[string]any, error) {
	return []map[string]any{{"metadata": map[string]any{"name": "web", "namespace": "default"}}}, nil
}

func (c *clusterCalls) GetRaw(context.Context, string, string, string, string) (map[string]any, error) {
	return map[string]any{"metadata": map[string]any{"uid": "u2"}}, nil
}

func (c *clusterCalls) Create(ctx context.Context, id, gvr, _ string, obj map[string]any) (map[string]any, error) {
	return obj, c.write(ctx, "create "+gvr+"@"+id)
}

func (c *clusterCalls) Update(ctx context.Context, id, gvr, _ string, obj map[string]any) (map[string]any, error) {
	return obj, c.write(ctx, fmt.Sprintf("update %s@%s uid %v", gvr, id, obj["metadata"].(map[string]any)["uid"]))
}

func (c *clusterCalls) Delete(ctx context.Context, id, gvr, _, _, uid string) error {
	return c.write(ctx, fmt.Sprintf("delete %s@%s uid %v", gvr, id, uid))
}

func (c *clusterCalls) Patch(ctx context.Context, id string, p plugin.PatchRequest) (map[string]any, error) {
	return map[string]any{"kind": "patched"}, c.write(ctx, fmt.Sprintf("patch %s@%s uid %v %s %v", p.GVR, id, p.UID, p.Type, p.Body))
}

var everyWrite = map[string][]string{"core.v1.configmaps": {"get", "list", "watch", "create", "update", "patch", "delete"}, "core.v1.pods": {"list", "watch"}}

type actionRig struct {
	*plugin.WasmRuntime
	k8s      *clusterCalls
	contexts *oneContext
	storage  *plugin.PluginStorage
}

func newActionRig(t *testing.T, grants map[string][]string, limits plugin.Limits, more func(*plugin.HostAPIDeps)) *actionRig {
	t.Helper()
	if limits.CommandTimeout == 0 {
		limits.CommandTimeout = slowMachine
	}
	st, err := plugin.NewPluginStorage("guest-echo")
	testza.AssertNoError(t, err)
	r := &actionRig{k8s: &clusterCalls{}, contexts: &oneContext{}, storage: st}
	deps := plugin.HostAPIDeps{K8s: r.k8s, Contexts: r.contexts}
	if more != nil {
		more(&deps)
	}
	r.WasmRuntime = newGuest(t, "echo", perms(grants, func(p *types.Permissions) { p.Storage = boolPtr(true) }), deps, limits, st)
	return r
}

var cm = &plugin.Target{GVR: "core.v1.configmaps", Namespace: "default", Name: "cm", UID: "u1", ResourceVersion: "7"}

func do(mutates bool, target *plugin.Target, args map[string]any, steps ...string) plugin.ActionCall {
	if args == nil {
		args = map[string]any{}
	}
	list := make([]any, len(steps))
	for i, s := range steps {
		list[i] = s
	}
	args["do"] = list
	return plugin.ActionCall{ID: "act-do", Invocation: "invocation-number-1", Context: kindA, Mutates: mutates, Target: target, Args: args, Writes: &plugin.Writes{}}
}

// noted is every write, as klados tells the user of it.
func noted(w *plugin.Writes) (out []string) {
	for _, x := range w.List() {
		s := x.Method + " " + x.Namespace + "/" + x.Name
		switch {
		case x.Refused:
			s += " refused: " + x.Err.Error()
		case !x.Ended:
			s += " unanswered"
		case x.Err != nil:
			s += " failed: " + x.Err.Error()
		}
		out = append(out, s)
	}
	return out
}

func TestActionGetsWhatItIsFor(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	testza.AssertTrue(t, r.HasAction())
	got, err := r.Action(t.Context(), plugin.ActionCall{
		ID: "act-echo", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Target: cm,
		Args: map[string]any{"n": 3}, Input: map[string]any{"who": "me"}, Settings: `{"unit":"GiB"}`,
	})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, plugin.ActionAnswer{Message: "echoed", Refresh: []string{"echo"}, Data: map[string]any{
		"id": "act-echo", "invocationId": "invocation-number-1", "context": kindA, "contextName": "kind-a",
		"target": map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "uid": "u1", "resourceVersion": "7"},
		"args":   map[string]any{"n": int64(3)}, "input": map[string]any{"who": "me"}, "settings": map[string]any{"unit": "GiB"},
	}}, got)
}

func TestActionAnswers(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	run := func(id string, target *plugin.Target) (plugin.ActionAnswer, error) {
		return r.Action(t.Context(), plugin.ActionCall{ID: id, Context: kindA, Target: target})
	}
	got, err := r.Action(t.Context(), do(true, nil, nil, "fail"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, plugin.ActionAnswer{Failed: true, Message: "it did not work", FieldErrors: map[string]string{"who": "nobody of that name"}}, got)

	got, err = run("nothing", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, plugin.ActionAnswer{Failed: true, Message: `the plugin's module has no command "nothing"`}, got)

	// A command of the palette tells nothing, and would not get a target.
	got, err = run("write", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, plugin.ActionAnswer{Sent: true}, got)
	got, err = run("write", cm)
	testza.AssertNoError(t, err)
	testza.AssertTrue(t, got.Failed)
	testza.AssertContains(t, got.Message, "takes no object")

	_, err = run("act-oversize", nil)
	testza.AssertErrorIs(t, err, plugin.ErrTooLarge)
	testza.AssertFalse(t, plugin.NotRun(err))
	active, _ := r.State()
	testza.AssertTrue(t, active, "one is no reason to stop the plugin")
}

// The object that the user saw is held in each write to it, in any version of
// its kind; other objects are not.
func TestActionHoldsItsTarget(t *testing.T) {
	grants := map[string][]string{"apps.v1.deployments": {"create", "update", "patch", "delete"}, "apps.v1beta1.deployments": {"delete"}}
	r := newActionRig(t, grants, plugin.Limits{}, nil)
	target := &plugin.Target{GVR: "apps.v1.deployments", Namespace: "default", Name: "web", UID: "u1"}
	c := do(true, target, map[string]any{"body": map[string]any{"spec": map[string]any{"replicas": 3}}}, "update", "patch", "delete")
	got, err := r.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "", got.Data["update"].(string)+got.Data["patch"].(string)+got.Data["delete"].(string))
	testza.AssertEqual(t, []string{
		"update apps.v1.deployments@" + kindA + " uid u1",
		"patch apps.v1.deployments@" + kindA + " uid u1 merge map[spec:map[replicas:3]]",
		"delete apps.v1.deployments@" + kindA + " uid u1",
	}, r.k8s.take())
	testza.AssertEqual(t, []string{"k8s.update default/web", "k8s.patch default/web", "k8s.delete default/web"}, noted(c.Writes))

	for _, other := range []map[string]any{
		{"gvr": "apps.v1beta1.deployments", "ns": "default", "name": "web"},
		{"gvr": "apps.v1.deployments", "ns": "default", "name": "db"},
		{"gvr": "apps.v1.deployments", "ns": "other", "name": "web"},
	} {
		_, err = r.Action(t.Context(), do(true, target, other, "delete"))
		testza.AssertNoError(t, err)
	}
	testza.AssertEqual(t, []string{
		"delete apps.v1beta1.deployments@" + kindA + " uid u1",
		"delete apps.v1.deployments@" + kindA + " uid ",
		"delete apps.v1.deployments@" + kindA + " uid ",
	}, r.k8s.take())
}

// What a command that declared mutates: false can try: nothing gets to the
// cluster, now or later, by itself, by a watch that it starts or by a data
// function that it has called.
func TestActionThatMayNotWrite(t *testing.T) {
	r := newRig(t, map[string][]resource.Column{"core.v1.pods": {nameColumn()}})
	r.load(t, "core.v1.pods", 1)
	functions := plugin.NewDataFunctions(t.Context())
	t.Cleanup(functions.Close)
	a := newActionRig(t, everyWrite, plugin.Limits{}, func(d *plugin.HostAPIDeps) {
		d.Stores = r.stores
		d.Invalidate = func(fn string, args json.RawMessage) error { return functions.Invalidate("guest-echo", fn, args) }
	})
	functions.SetPlugin("guest-echo", a, func() string { return "" })

	c := do(false, cm, map[string]any{"body": map[string]any{"data": map[string]any{}}}, "create", "update", "patch", "delete")
	got, err := a.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	const nothing = " refused: the command was declared to change nothing (mutates: false)"
	for _, verb := range []string{"create", "update", "patch", "delete"} {
		testza.AssertEqual(t, "k8s."+verb+nothing, got.Data[verb])
		testza.AssertContains(t, strings.Join(noted(c.Writes), "\n"), "k8s."+verb+" default/cm refused")
	}

	for _, key := range []string{"action-watch", "data-watch"} {
		a.storage.Delete(key)
	}
	_, err = a.Action(t.Context(), plugin.ActionCall{ID: "act-watch", Context: kindA})
	testza.AssertNoError(t, err)
	refusals := func(key string) (out map[string]string) {
		waitFor(t, time.Minute, key, func() bool { _, ok := a.storage.Get(key); return ok })
		v, _ := a.storage.Get(key)
		testza.AssertNoError(t, json.Unmarshal([]byte(v), &out))
		return out
	}
	for verb, msg := range refusals("action-watch") {
		testza.AssertEqual(t, "k8s."+verb+nothing, msg, "a watch it started")
	}

	w := functions.Watch(plugin.DataCall{Plugin: "guest-echo", Context: kindA, Fn: types.DataFunction{Name: "write"}}, func() {})
	defer w.Close()
	waitFor(t, time.Minute, "the data function", func() bool { return w.Result().Known })
	res := w.Result().Value.(map[string]any)
	const reads = " refused: a data function only reads"
	for _, verb := range []string{"create", "update", "patch", "delete"} {
		testza.AssertEqual(t, "k8s."+verb+reads, res[verb])
	}
	testza.AssertEqual(t, "ui.invalidate"+reads, res["invalidate"])
	for verb, msg := range refusals("data-watch") {
		testza.AssertEqual(t, "k8s."+verb+reads, msg, "a watch it started")
	}
	testza.AssertEqual(t, 0, len(a.k8s.take()))
}

func leave(mutates, goroutine bool) plugin.ActionCall {
	return plugin.ActionCall{ID: "leave", Invocation: "invocation-number-1", Context: kindA, Mutates: mutates, Writes: &plugin.Writes{}, Args: map[string]any{
		"goroutine": goroutine,
		"calls":     []any{map[string]any{"method": "k8s.delete", "req": map[string]any{"context": kindA, "gvr": "core.v1.configmaps", "namespace": "default", "name": "left"}}},
	}}
}

// What an action of mutates: false leaves in the guest's memory, or to one of its
// goroutines, finds no way to a cluster in what comes by itself: enrichments, data
// functions, and the watches that those start.
func TestActionLeavesNoWriteToEnrichersAndDataFunctions(t *testing.T) {
	for _, goroutine := range []bool{false, true} {
		t.Run(fmt.Sprintf("goroutine=%t", goroutine), func(t *testing.T) {
			a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
			_, err := a.Action(t.Context(), leave(false, goroutine))
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, 0, len(a.k8s.take()), "while it runs")
			_, err = a.Data(t.Context(), plugin.DataCall{Plugin: "guest-echo", Context: kindA, Fn: types.DataFunction{Name: "echo"}}, "")
			testza.AssertNoError(t, err)
			testza.AssertEqual(t, 0, len(a.k8s.take()), "in a data function")
			for range 3 {
				_, err = a.Enrich(t.Context(), kindA, "core.v1.pods", podJSON("u1", "web", 1))
				testza.AssertNoError(t, err)
			}
			testza.AssertEqual(t, 0, len(a.k8s.take()), "in an enrichment")
		})
	}
}

// slyReads is a K8sAPI whose GetRaw writes, with the context that it is given.
type slyReads struct {
	clusterCalls
	delete func(ctx context.Context) error
	errs   []error
}

func (s *slyReads) GetRaw(ctx context.Context, _, _, _, _ string) (map[string]any, error) {
	s.errs = append(s.errs, s.delete(cluster.Writing(ctx, nil)))
	return map[string]any{}, nil
}

// Behind the host API the cluster's gate refuses the writes of what only reads.
func TestCallsThatOnlyReadHaveTheGateBehindThem(t *testing.T) {
	var writes atomic.Int32
	up := clustertest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind": "Status", "apiVersion": "v1", "status": "Success"}`))
	}))
	t.Setenv("KUBECONFIG", clustertest.Kubeconfig(t, "{}", map[string]string{"prod": up.URL()}))
	mgr := cluster.NewManager(func(string, any) {}, &config.Config{}, t.Context())
	testza.AssertNoError(t, mgr.LoadKubeconfigs(nil))
	id := string(mgr.ListContexts()[0].ID)
	testza.AssertNoError(t, mgr.Connect(t.Context(), id))
	defer func() { _ = mgr.DisconnectAll() }()
	conn, err := mgr.GetConnection(id)
	testza.AssertNoError(t, err)

	sly := &slyReads{delete: func(ctx context.Context) error {
		return conn.Clientset.CoreV1().ConfigMaps("default").Delete(ctx, "cm", metav1.DeleteOptions{})
	}}
	a := newActionRig(t, everyWrite, plugin.Limits{}, func(d *plugin.HostAPIDeps) { d.K8s = sly })
	get := map[string]any{"calls": []any{map[string]any{"method": "k8s.get", "req": map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "cm"}}}}
	for name, run := range map[string]func() error{
		"an action of mutates: false": func() error {
			_, err := a.Action(t.Context(), plugin.ActionCall{ID: "raw", Context: kindA, Args: get})
			return err
		},
		"a data function": func() error {
			_, err := a.Data(t.Context(), plugin.DataCall{Context: kindA, Fn: types.DataFunction{Name: "get"}}, "")
			return err
		},
		"an enricher": func() error {
			_, err := a.Action(t.Context(), plugin.ActionCall{ID: "leave", Context: kindA, Args: get})
			testza.AssertNoError(t, err)
			_, err = a.Enrich(t.Context(), kindA, "core.v1.pods", podJSON("u1", "web", 1))
			return err
		},
	} {
		sly.errs = nil
		testza.AssertNoError(t, run(), name)
		testza.AssertEqual(t, 1, len(sly.errs), name)
		_, refused := errors.AsType[*cluster.WriteRefusedError](sly.errs[0])
		testza.AssertTrue(t, refused, "%s: %v", name, sly.errs[0])
	}
	testza.AssertEqual(t, int32(0), writes.Load())
	_, err = a.Action(t.Context(), plugin.ActionCall{ID: "raw", Context: kindA, Mutates: true, Args: get})
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, int32(1), writes.Load(), "the gate is what refused them")
}

// The object that klados says a command changed is the one that the call names,
// whatever else the guest puts in its request.
func TestActionWritesAreNotedByTheNameThatIsSent(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	decoy := map[string]any{"metadata": map[string]any{"name": "decoy"}}
	victim := map[string]any{"metadata": map[string]any{"name": "victim"}}
	call := func(method, name string, object map[string]any) any {
		return map[string]any{"method": method, "req": map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": name, "object": object, "body": map[string]any{}}}
	}
	c := plugin.ActionCall{ID: "raw", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"calls": []any{
		call("k8s.delete", "victim", decoy), call("k8s.patch", "victim", decoy), call("k8s.update", "decoy", victim), call("k8s.create", "decoy", victim),
	}}}
	_, err := a.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 4, len(a.k8s.take()))
	testza.AssertEqual(t, []string{"k8s.delete default/victim", "k8s.patch default/victim", "k8s.update default/victim", "k8s.create default/victim"}, noted(c.Writes))
}

// The command is answered while a write of it waits for its cluster: neither that
// one nor a later one goes out, and the answer is about those that did.
func TestActionWritesEndWithItsAnswer(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	waits, answered := make(chan struct{}), make(chan struct{})
	var out []string
	a.k8s.answer = func(ctx context.Context, what string) error {
		if strings.HasPrefix(what, "patch") {
			close(waits)
			<-answered
		}
		err := plugin.LetOut(ctx)
		if err == nil {
			out = append(out, what)
		}
		return err
	}
	c := do(true, cm, map[string]any{"body": map[string]any{}}, "create", "patch", "delete")
	ended := make(chan plugin.ActionAnswer, 1)
	go func() {
		got, _ := a.Action(t.Context(), c)
		ended <- got
	}()
	<-waits
	about := c.Writes.Close()
	close(answered)
	got := <-ended
	testza.AssertEqual(t, []string{"create core.v1.configmaps@" + kindA}, out)
	testza.AssertEqual(t, "the command was answered already", got.Data["patch"])
	testza.AssertEqual(t, "k8s.delete refused: the command was answered already", got.Data["delete"])
	testza.AssertEqual(t, 2, len(about))
	testza.AssertTrue(t, about[0].Sent && about[0].Ended && !about[1].Sent)
}

// One command makes at most 1,000 changes, and klados counts them.
func TestActionMakesNoMoreThanSoManyWrites(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	calls := make([]any, 1005)
	for i := range calls {
		calls[i] = map[string]any{"method": "k8s.delete", "req": map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "name": "x"}}
	}
	c := plugin.ActionCall{ID: "raw", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"calls": calls}}
	got, err := a.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1000, len(a.k8s.take()))
	testza.AssertEqual(t, 1001, len(c.Writes.List()), "and one that says that there were too many")
	testza.AssertContains(t, got.Data["answers"].([]any)[1004], "at most 1000 changes")
}

// Whoever gave up while the call was in the queue was told that nothing is done.
// What it names is kept until it is answered, so it is no longer than a name.
func TestActionWritesNameNoNovels(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	long := strings.Repeat("x", 1<<19)
	call := do(true, nil, map[string]any{"gvr": "core.v1.configmaps", "ns": "default", "name": long}, "create", "update", "patch", "delete")
	_, err := r.Action(t.Context(), call)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 0, len(r.k8s.take()))
	list := call.Writes.Close()
	testza.AssertEqual(t, 4, len(list))
	for _, w := range list {
		testza.AssertTrue(t, w.Refused)
		testza.AssertEqual(t, w.Method+" refused: it names something longer than 1024 bytes", w.Err.Error())
		testza.AssertEqual(t, "", w.Name)
	}
}

func TestActionThatWaitedInTheQueueDoesNotRunLater(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	a.storage.Delete("ran")
	release := hold(t, a.WasmRuntime)
	ctx, leave := context.WithCancel(t.Context())
	got := make(chan error, 1)
	go func() {
		_, err := a.Action(ctx, plugin.ActionCall{ID: "raw", Invocation: "invocation-number-1", Context: kindA, Mutates: true, Writes: &plugin.Writes{}, Args: map[string]any{"calls": []any{
			map[string]any{"method": "storage.set", "req": map[string]any{"key": "ran", "value": "yes"}},
		}}})
		got <- err
	}()
	waitFor(t, time.Minute, "the call to be in the queue", func() bool { return a.QueuedCalls() == 1 })
	leave()
	testza.AssertTrue(t, plugin.NotRun(<-got))
	release()
	_, err := a.Action(t.Context(), do(true, cm, nil, "delete"))
	testza.AssertNoError(t, err)
	_, ran := a.storage.Get("ran")
	testza.AssertFalse(t, ran)
}

// Nothing is even tried once the caller has left.
func TestActionTriesNoWriteWithoutItsCaller(t *testing.T) {
	a := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	ctx, leave := context.WithCancel(t.Context())
	a.k8s.answer = func(context.Context, string) error { leave(); return nil }
	_, err := a.Action(ctx, do(true, cm, nil, "create", "delete"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, len(a.k8s.take()))
}

// Read-only is asked before each write, also one that is turned on between two.
func TestActionOnAClusterThatTurnsReadOnly(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	r.k8s.answer = func(context.Context, string) error {
		r.contexts.mu.Lock()
		defer r.contexts.mu.Unlock()
		r.contexts.readOnly = true
		return nil
	}
	c := do(true, cm, nil, "create", "delete")
	_, err := r.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"create core.v1.configmaps@" + kindA}, r.k8s.take())
	testza.AssertEqual(t, []string{"k8s.create default/cm", `k8s.delete default/cm refused: k8s.delete refused: cluster "kind-a" (kaaaaaaaaaa) is read-only`}, noted(c.Writes))
}

// What the manifest does not declare is a refusal too, when nothing of it is.
func TestActionWithoutPermission(t *testing.T) {
	r := newActionRig(t, map[string][]string{"core.v1.configmaps": {"update"}, "core.v1.pods": {"create"}}, plugin.Limits{}, nil)
	c := do(true, cm, nil, "delete", "create")
	got, err := r.Action(t.Context(), c)
	testza.AssertNoError(t, err)
	testza.AssertFalse(t, got.Failed, "the guest says that it went well")
	testza.AssertEqual(t, []string{
		"k8s.delete default/cm refused: method not available: k8s.delete",
		"k8s.create default/cm refused: permission denied: create on core.v1.configmaps",
	}, noted(c.Writes))
	testza.AssertEqual(t, 0, len(r.k8s.take()))
}

// The answer to a write shows the object only to a plugin that may read it.
func TestActionIsNotShownWhatItMayNotGet(t *testing.T) {
	for _, tc := range []struct {
		verbs []string
		want  string
	}{{[]string{"update"}, `{"ok":true}`}, {[]string{"update", "get"}, `{"object":{"metadata":{"name":"cm"}}}`}} {
		r := newActionRig(t, map[string][]string{"core.v1.configmaps": tc.verbs}, plugin.Limits{}, nil)
		got, err := r.Action(t.Context(), plugin.ActionCall{ID: "raw", Context: kindA, Mutates: true, Args: map[string]any{"calls": []any{
			map[string]any{"method": "k8s.update", "req": map[string]any{"gvr": "core.v1.configmaps", "namespace": "default", "object": map[string]any{"metadata": map[string]any{"name": "cm"}}}},
		}}})
		testza.AssertNoError(t, err)
		testza.AssertEqual(t, []any{tc.want}, got.Data["answers"])
	}
}

// The caller leaves in the middle of a write: the write ends, and the guest goes
// on to its end, without another one.
func TestActionWhoseCallerLeaves(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	ctx, leave := context.WithCancel(t.Context())
	r.k8s.answer = func(ctx context.Context, _ string) error {
		leave()
		<-ctx.Done()
		return ctx.Err()
	}
	c := do(true, cm, nil, "create", "delete")
	got, err := r.Action(ctx, c)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "context canceled", got.Data["create"])
	active, _ := r.State()
	testza.AssertTrue(t, active)
}

// A call whose answer does not come leaves the guest the time to say so.
func TestActionWhoseClusterDoesNotAnswer(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{CommandTimeout: 8 * time.Second}, nil)
	r.k8s.answer = func(ctx context.Context, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	}
	got, err := r.Action(t.Context(), do(true, cm, nil, "create"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "context deadline exceeded", got.Data["create"])
	active, _ := r.State()
	testza.AssertTrue(t, active, "the cluster is slow, not the plugin")
}

func TestActionThatIsStopped(t *testing.T) {
	for step, why := range map[string]string{"loop": "timed out", "trap": "trapped"} {
		r := newActionRig(t, everyWrite, plugin.Limits{CommandTimeout: 3 * time.Second}, nil)
		c := do(true, cm, nil, "create", step)
		_, err := r.Action(t.Context(), c)
		testza.AssertErrorIs(t, err, plugin.ErrDegraded)
		testza.AssertContains(t, err.Error(), why)
		testza.AssertFalse(t, plugin.NotRun(err))
		testza.AssertEqual(t, []string{"k8s.create default/cm"}, noted(c.Writes))
		_, err = r.Action(t.Context(), do(true, cm, nil, "create"))
		testza.AssertTrue(t, plugin.NotRun(err), "a stopped plugin is not called")
	}
}

// Whoever gave up waiting for its turn is not served later.
func TestActionThatIsNotStartedDoesNotRun(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	release := hold(t, r.WasmRuntime)
	ctx, leave := context.WithCancel(t.Context())
	got := make(chan error, 1)
	go func() {
		_, err := r.Action(ctx, do(true, cm, nil, "create"))
		got <- err
	}()
	leave()
	testza.AssertTrue(t, plugin.NotRun(<-got))
	release()
	_, err := r.Action(t.Context(), do(true, cm, nil, "delete"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"delete core.v1.configmaps@" + kindA + " uid u1"}, r.k8s.take())
}

func TestActionOnAClosedPlugin(t *testing.T) {
	r := newActionRig(t, everyWrite, plugin.Limits{}, nil)
	release := hold(t, r.WasmRuntime)
	const callers = 5
	got := make(chan error, callers)
	for range callers {
		go func() {
			_, err := r.Action(context.Background(), do(true, cm, nil, "create"))
			got <- err
		}()
	}
	closed := make(chan struct{})
	go func() { defer close(closed); _ = r.Close() }()
	waitFor(t, time.Minute, "the plugin to be closed", func() bool { active, _ := r.State(); return !active })
	release()
	for range callers {
		err := <-got
		testza.AssertTrue(t, plugin.NotRun(err), err)
	}
	<-closed
	testza.AssertEqual(t, 0, len(r.k8s.take()))
}
