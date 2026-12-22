package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stypes "k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// Every kind a template can offer has its place in the table, and those
// klados cannot do yet say so instead of doing something else.
func TestRunAction_EveryKindIsDecided(t *testing.T) {
	kinds := ui.ActionKinds()
	slices.Sort(kinds)
	testza.AssertEqual(t, kinds, slices.Sorted(maps.Keys(actionEffects)))

	d := newDoor(t, map[string]string{"tab": tab + `dialogs:
  d: {title: D, blocks: [{text: hi}]}
blocks:
  - actions:
      - {label: Dialog, dialog: d}
      - {label: Yaml, openPanel: yaml}
      - {label: Save, download: {content: metadata.name, filename: x.txt}}
      - {label: Args, command: c, mutates: false, args: {a: metadata.name}}
      - {label: Object, command: c, mutates: true, confirm: "Sure?"}
`})
	for _, id := range []string{"dialog", "yaml", "save", "args", "object"} {
		assertRefused(t, RefusedUnsupported, run2(d, id), id)
	}
	for _, kind := range []string{"patch", "delete", "apply"} {
		testza.AssertTrue(t, actionEffects[kind].changes(nil), kind)
	}
}

// The caller leaving in the middle of a write tells nothing about it.
func TestRunAction_CallerLeaves(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	ctx, cancel := context.WithCancel(context.Background())
	d.effect("patch", func(ctx context.Context, _ *PluginService, _ *actionCall) (ActionOutcome, error) {
		cancel()
		<-ctx.Done()
		return ActionOutcome{}, ctx.Err()
	})
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertEqual(t, ActionUncertain, d.svc.RunAction(ctx, req).Status)
	testza.AssertEqual(t, ActionUncertain, d.run(req).Status, "and it is not run again")

	left, leave := context.WithCancel(context.Background())
	leave()
	req.Invocation = d.invocation()
	testza.AssertEqual(t, ActionRefused, d.svc.RunAction(left, req).Status, "before anything was sent")
}

// A write whose answer was lost is not a failure, and is not sent again.
func TestRunAction_LostAnswer(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	runs := 0
	d.effect("patch", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		runs++
		return ActionOutcome{}, &cluster.UncertainWriteError{Action: "patching an object", Sent: true, Err: errors.New("connection lost")}
	})
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	res := d.run(req)
	testza.AssertEqual(t, ActionUncertain, res.Status)
	testza.AssertEqual(t, "connection lost; patching an object was already sent and may still take effect", res.Message)
	testza.AssertEqual(t, res, d.run(req))
	testza.AssertEqual(t, 1, runs)
}

// A panic in an effect does not leave the click to run again, nor the log
// without a word of what may have happened.
func TestRunAction_PanicIsUncertain(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n  confirm: \"Sure?\""))
	d.effect("patch", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) { panic("boom") })
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	h := &recordingHandler{}
	ctx, yes := slox.Into(context.Background(), slog.New(h)), req
	yes.Confirms = d.asked[req.Invocation]
	testza.AssertPanics(t, func() { d.svc.RunAction(ctx, yes) })
	line := h.action(t)
	for k, want := range map[string]string{"kind": "patch", "name": "web", "uid": "u1", "result": "uncertain"} {
		testza.AssertEqual(t, want, line.attrs[k], k)
	}
	testza.AssertEqual(t, ActionUncertain, d.confirm(req).Status)
	testza.AssertEqual(t, ActionUncertain, d.run(req).Status)
}

func TestRunAction_ReadOnlyBetweenTheCheckAndTheWrite(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": viewTab})
	db := pod("db", "u-db", map[string]any{"suspend": true})
	d.api.put(podPath("db"), db)
	d.panels.rows["0 db"] = ui.Row{Object: db, Version: 7}
	d.svc.SetActionPanels(hookedPanels{fakePanels: d.panels, row: func(context.Context) {
		testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	}})
	req := d.open("detailTab", "tab", "0:row:suspend", pod("web", "u1", nil))
	req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 7}
	res := d.run(req)
	testza.AssertEqual(t, 0, len(d.did), "it ran on a read-only cluster")
	assertRefused(t, RefusedReadOnly, res)
}

// The native client's mode refuses whatever changes the cluster.
func TestRunAction_ForcedReadOnly(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	d.svc.appService.ForceReadOnly()
	assertRefused(t, RefusedReadOnly, d.run(d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))))
	testza.AssertEqual(t, 0, len(d.did))
}

// hookedPanels calls the hooks when RunAction asks for a row, or for the newest
// inputs.
type hookedPanels struct {
	*fakePanels
	row func(ctx context.Context)
	now func()
}

type hookedPanel struct {
	LivePanel
	hooks hookedPanels
}

func (p hookedPanels) Shown(rev uint64) (ShownPanel, bool) {
	s, ok := p.fakePanels.Shown(rev)
	s.Live = hookedPanel{s.Live, p}
	return s, ok
}

func (p hookedPanel) Row(ctx context.Context, table string, row ActionRow) (ui.Row, bool, error) {
	if p.hooks.row != nil {
		p.hooks.row(ctx)
	}
	return p.LivePanel.Row(ctx, table, row)
}

func (p hookedPanel) Now() (*ui.Bindings, bool) {
	if p.hooks.now != nil {
		p.hooks.now()
	}
	return p.LivePanel.Now()
}

// An effect that does not change the cluster through its context (a Wasm
// command) and was begun is never "nothing happened".
func TestRunAction_OutageUnderACommandIsNotARefusal(t *testing.T) {
	d := newDoor(t, map[string]string{"bar": pageWith("- {label: Write, command: write, mutates: true}")})
	started, release, ran := make(chan struct{}, 4), make(chan struct{}), make(chan struct{}, 4)
	d.effect("command", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		started <- struct{}{}
		<-release
		ran <- struct{}{}
		return ActionOutcome{Sent: true}, nil
	})
	req := d.open("page", "bar", "0:write", nil)
	got := make(chan ActionResult, 1)
	go func() { got <- d.svc.RunAction(context.Background(), req) }()
	<-started
	d.outage.Refuse()
	res := <-got
	close(release)
	<-ran
	testza.AssertEqual(t, ActionUncertain, res.Status, "%s %s: %s", res.Status, res.Refusal, res.Message)

	d.outage.Restore()
	drainEventually(t, "the cluster to be back", func() bool {
		s, _ := d.mgr.ConnectionState(d.id)
		return s == cluster.StatusConnected
	})
	d.run(req)
	testza.AssertEqual(t, 0, len(ran), "the same click ran a second time")
}

// action is the one line that a call of RunAction logs.
func (h *recordingHandler) action(t *testing.T) logRecord {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	var lines []logRecord
	for _, r := range h.records {
		if r.msg == "plugin action" {
			lines = append(lines, r)
		}
	}
	testza.AssertEqual(t, 1, len(lines))
	return lines[0]
}

// An effect that really writes, with the connection lost before the answer.
func TestRunAction_WriteWhoseConnectionBreaks(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	d.effect("patch", func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
		return ActionOutcome{}, s.resourceSvc.engine.Delete(ctx, c.Context, podsGVR, "default", "web")
	})
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	got, release := make(chan struct{}), make(chan struct{})
	d.api.onWrite = func() { close(got); <-release }
	defer close(release)
	answer := make(chan ActionResult, 1)
	go func() { answer <- d.svc.RunAction(context.Background(), req) }()
	<-got
	d.outage.Refuse()
	res := <-answer
	testza.AssertEqual(t, ActionUncertain, res.Status, "%s: %s", res.Refusal, res.Message)
	testza.AssertEqual(t, res, d.run(req), "and it is not sent again")
}

// What the errors of an effect say about whether it happened.
func TestRunAction_WhatAnErrorMeans(t *testing.T) {
	status := func(code int) error {
		return fmt.Errorf("patching: %w", apierrors.NewGenericServerResponse(code, "patch", schema.GroupResource{Resource: "pods"}, "web", "", 0, true))
	}
	down := &cluster.UnavailableError{}
	for name, tc := range map[string]struct {
		kind string
		err  error
		want ActionStatus
	}{
		"the API server gave up waiting": {"patch", apierrors.NewTimeoutError("request did not complete within the allotted timeout", 0), ActionUncertain},
		"it could not wait for etcd":     {"patch", apierrors.NewServerTimeout(schema.GroupResource{Resource: "pods"}, "patch", 0), ActionUncertain},
		"a proxy's 504":                  {"patch", status(504), ActionUncertain},
		"a proxy's 502":                  {"patch", status(502), ActionUncertain},
		"klados gave up waiting":         {"patch", fmt.Errorf("patching: %w", context.DeadlineExceeded), ActionUncertain},
		"the API server refused it":      {"patch", status(422), ActionFailed},
		"the API server is overloaded":   {"patch", status(429), ActionFailed},
		"the gate kept the only write":   {"patch", down, ActionRefused},
		"the gate kept one of a command": {"command", down, ActionUncertain},
		"the effect did nothing":         {"command", refusal(RefusedPlugin, "no module"), ActionRefused},
		"the command failed":             {"command", errors.New("boom"), ActionFailed},
	} {
		d := newDoor(t, map[string]string{"bar": pageWith(`- {label: A, command: c, mutates: false}
- {id: p, label: P, target: "ref('core.v1.pods', 'default', 'web')", patch: {body: "{'spec': {}}"}}`)})
		d.api.put(podPath("web"), pod("web", "u1", nil))
		runs := 0
		d.effect(tc.kind, func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
			runs++
			return ActionOutcome{}, tc.err
		})
		req := d.open("page", "bar", map[string]string{"patch": "0:p", "command": "0:a"}[tc.kind], nil)
		res := d.run(req)
		if res.Status == ActionConfirm {
			res = d.confirm(req)
		}
		testza.AssertEqual(t, tc.want, res.Status, "%s: %s", name, res.Message)
		if res.Status == ActionUncertain {
			testza.AssertContains(t, res.Message, "may still take effect", name)
			d.run(req)
			testza.AssertEqual(t, 1, runs, "%s: the click ran again", name)
		}
	}
}

// What an effect does not say it changes, it cannot change: neither the
// effect, nor a check that comes before it.
func TestRunAction_UndeclaredWriteIsRefused(t *testing.T) {
	d := newDoor(t, tabWith("- {label: Save, download: {content: metadata.name, filename: x.txt}}\n- {label: Name, copy: metadata.name}"))
	for kind, action := range map[string]string{"download": "0:save", "copy": "0:name"} {
		d.effect(kind, func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
			return ActionOutcome{}, s.resourceSvc.engine.Delete(ctx, c.Context, podsGVR, "default", "web")
		})
		res := d.run(d.open("detailTab", "tab", action, pod("web", "u1", nil)))
		testza.AssertEqual(t, ActionFailed, res.Status, "the cluster is not even read-only")
	}

	db := pod("db", "u-db", map[string]any{"suspend": true})
	d = newDoor(t, map[string]string{"tab": viewTab})
	d.api.put(podPath("db"), db)
	d.panels.rows["0 db"] = ui.Row{Object: db, Version: 7}
	tried := false
	d.svc.SetActionPanels(hookedPanels{fakePanels: d.panels, row: func(ctx context.Context) {
		tried = true
		testza.AssertNotNil(t, d.svc.resourceSvc.engine.Delete(ctx, d.id, podsGVR, "default", "db"))
	}})
	req := d.open("detailTab", "tab", "0:row:suspend", pod("web", "u1", nil))
	req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 7}
	d.run(req)
	testza.AssertTrue(t, tried)
	testza.AssertEqual(t, 0, len(d.api.writes))
}

// A cluster that went down after the checks: what changes it does not begin.
func TestRunAction_ClusterDownBeforeTheEffect(t *testing.T) {
	d := newDoor(t, map[string]string{"bar": pageWith("- {label: Write, command: write, mutates: true}")})
	ran := false
	d.effect("command", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		ran = true
		return ActionOutcome{Sent: true}, nil
	})
	// The clock is read next when the effect is about to begin.
	checked := false
	d.svc.SetActionPanels(hookedPanels{fakePanels: d.panels, now: func() { checked = true }})
	d.svc.actions.now = func() time.Time {
		if checked {
			checked = false
			d.outage.Refuse()
			drainEventually(t, "the outage to be known", func() bool {
				s, _ := d.mgr.ConnectionState(d.id)
				return s == cluster.StatusError
			})
		}
		return d.clock
	}
	assertRefused(t, RefusedUnavailable, d.run(d.open("page", "bar", "0:write", nil)))
	testza.AssertFalse(t, ran)
}

func TestActionEffects_MustSayWhatTheyAre(t *testing.T) {
	says := func(*checkedAction) ConfirmEffect { return ConfirmEffect{} }
	for name, e := range map[string]actionEffect{
		"no name":              {acts: true, mutates: always, says: says},
		"no name for a read":   {},
		"not the server's":     {what: "x", mutates: always, says: says},
		"says not what":        {what: "x", acts: true, mutates: always},
		"verbs, no change":     {what: "x", acts: true, verbs: verbs("patch")},
		"one write, no change": {what: "x", acts: true, oneWrite: true},
	} {
		testza.AssertPanics(t, func() { effectTable(map[string]actionEffect{"x": e}) }, name)
		d := newDoor(t, tabWith(suspend))
		was := actionEffects["patch"]
		e.run = was.run
		actionEffects["patch"] = e
		assertRefused(t, RefusedUnsupported, d.run(d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))), name)
		actionEffects["patch"] = was
		testza.AssertEqual(t, 0, len(d.did), name)
	}
}

// A command does not run without what it was offered with.
func TestRunAction_CommandWithWhatItWouldNotGet(t *testing.T) {
	d := newDoor(t, map[string]string{"bar": "schema: ui/1.0\nslot: page\nid: bar\nlabel: Bar\nblocks:\n  - actions: [{label: Args, command: c, mutates: true, args: {n: \"1\"}}]\n" +
		"  - form: {id: f, inputs: [{id: who, type: text, label: Who}], submit: {label: Send, command: c, mutates: true}}\n"})
	assertRefused(t, RefusedUnsupported, d.run(d.open("page", "bar", "0:args", nil)))
	req := d.open("page", "bar", "1:submit:send", nil)
	req.Input = []byte(`{"who": "x"}`)
	assertRefused(t, RefusedUnsupported, d.run(req))
}

// The effects that write to their target are tested with these actions, each on
// a Secret of that name.
type targetAction struct {
	name, action string
	exists       bool
}

var targetActions = map[string][]targetAction{
	"patch": {
		{"s", `patch: {body: "{'metadata': {'labels': {'a': 'b'}}}"}`, true},
		{"s", `patch: {body: "{'data': {}}"}`, true},
		{"s", `patch: {body: "[{'op': 'add', 'path': '/data/x', 'value': ''}]", type: json}`, true},
		{"s", `patch: {body: "{'data': {}}", ifUnchanged: true}`, true},
		{"s", `patch: {body: "{'status': {}}", subresource: status}`, true},
	},
	"delete": {
		{"s", `delete: {}`, true}, {"s", `delete: {propagation: foreground}`, true}, {"s", `delete: {propagation: orphan}`, true},
		{"x", `{target: "ref('core.v1.secrets', 'default', 'x')", delete: {}}`, true},
	},
	"apply": {
		{"x", `apply: {object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 'x', 'namespace': 'default'}}"}`, false},
		{"x", `apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 'x', 'namespace': 'default'}}"}`, false},
		{"x", `apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 'x', 'namespace': 'default'}}"}`, true},
	},
}

const secretValue = "aHVudGVyMg=="

func secret(name, uid string) map[string]any {
	return map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": name, "namespace": "default", "uid": uid, "resourceVersion": "7"}, "data": map[string]any{"password": secretValue}}
}

type effectRun = func(context.Context, *PluginService, *actionCall) (ActionOutcome, error)

// tryEffect clicks on the action, and confirms it, with run as its effect.
func tryEffect(t *testing.T, kind string, a targetAction, run effectRun, prepare func(d *door)) (*door, ActionResult, logRecord) {
	t.Helper()
	fields := strings.TrimSuffix(strings.TrimPrefix(a.action, "{"), "}")
	if !strings.HasPrefix(a.action, "{") {
		fields = a.action
	}
	files := tabWith("- {label: A, " + fields + ", onSuccess: {toast: \"Got ${result.?data.?password.orValue('nothing')}\"}}")
	files["tab"] = strings.Replace(files["tab"], podsGVR, "core.v1.secrets", 1)
	d := newDoorWith(t, []any{map[string]any{"group": "", "version": "v1", "resource": "secrets", "verbs": []any{"get", "create", "patch", "delete"}}}, files)
	req := d.open("detailTab", "tab", "0:a", secret("s", "u-s"))
	if a.exists {
		d.api.put(secretPath(a.name), secret(a.name, "u-"+a.name))
	}
	d.effect(kind, func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
		d.api.mu.Lock()
		d.api.calls = nil
		d.api.mu.Unlock()
		return run(ctx, s, c)
	})
	prepare(d)
	if res := d.run(req); res.Status == ActionConfirm {
		req.Confirms = res.Confirmation.ID
	} else {
		req.Invocation = d.invocation()
		d.clock = d.clock.Add(time.Minute)
	}
	h := &recordingHandler{}
	d.api.changed = nil
	res := d.svc.RunAction(slox.Into(context.Background(), slog.New(h)), req)
	return d, res, h.action(t)
}

func secretPath(name string) string { return "/api/v1/namespaces/default/secrets/" + name }

// brokenPromises is what an effect does that actionEffect says it must not.
func brokenPromises(t *testing.T, kind string, a targetAction, run effectRun) (broken []string) {
	t.Helper()
	d, res, _ := tryEffect(t, kind, a, run, func(*door) {})
	if res.Status != ActionDone || len(d.api.changed) == 0 {
		return []string{"does nothing: " + string(res.Status) + " " + res.Message}
	}
	if n := len(d.api.calls); len(d.api.changed) != 1 || strings.HasPrefix(d.api.calls[n-1], http.MethodGet) {
		broken = append(broken, "its last call is not its only write")
	}
	if strings.Contains(res.Success.Toast, secretValue) {
		broken = append(broken, "shows the template a Secret")
	}
	d, _, _ = tryEffect(t, kind, a, func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
		return run(cluster.ReadsOnly(ctx), s, c)
	}, func(*door) {})
	if len(d.api.changed) > 0 {
		broken = append(broken, "writes without the context it is given")
	}
	var opened *door
	d, _, _ = tryEffect(t, kind, a, func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
		opened.api.put(secretPath(a.name), secret(a.name, "u-other"))
		return run(ctx, s, c)
	}, func(d *door) { opened = d })
	if len(d.api.changed) > 0 {
		broken = append(broken, "changes an object that the user did not see")
	}
	return broken
}

// Each effect that writes to its target does so in one call at its end, with
// the context it is given, and to the object the user saw or none.
func TestActionEffects_KeepTheirPromises(t *testing.T) {
	// A door puts recorders into the table.
	for kind, e := range maps.Clone(actionEffects) {
		if e.verbs == nil {
			testza.AssertTrue(t, e.mutates == nil || kind == "command" && !e.oneWrite, "%s changes the cluster, and no verb is asked for", kind)
			continue
		}
		testza.AssertTrue(t, e.oneWrite && len(targetActions[kind]) > 0, "%s has no actions to test it with", kind)
		for _, a := range targetActions[kind] {
			run := e.run
			if run == nil {
				// Until T16 gives it one, this shows that the test can be passed.
				run = writeTarget
			}
			broken := brokenPromises(t, kind, a, run)
			testza.AssertEqual(t, 0, len(broken), "%s: %v", a.action, broken)
		}
	}
}

// The test above finds what it looks for.
func TestActionEffects_BrokenPromisesAreFound(t *testing.T) {
	engine := func(s *PluginService) interface {
		Delete(ctx context.Context, contextName, gvr, namespace, name string) error
		GetRaw(ctx context.Context, contextName, gvr, namespace, name string) (map[string]any, error)
	} {
		return s.resourceSvc.engine
	}
	for want, run := range map[string]effectRun{
		"does nothing: ok ": func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) { return ActionOutcome{}, nil },
		"changes an object that the user did not see": func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
			return ActionOutcome{}, engine(s).Delete(ctx, c.Context, c.act.Target.GVR, c.act.Target.Namespace, c.act.Target.Name)
		},
		"writes without the context it is given": func(_ context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
			return writeTarget(cluster.Writing(context.Background(), nil), s, c) // unnamed, the gate refuses it
		},
		"its last call is not its only write": func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
			out, err := writeTarget(ctx, s, c)
			if err == nil {
				_, _ = engine(s).GetRaw(ctx, c.Context, c.act.Target.GVR, c.act.Target.Namespace, c.act.Target.Name)
			}
			return out, err
		},
	} {
		testza.AssertEqual(t, []string{want}, brokenPromises(t, "delete", targetActions["delete"][0], run))
	}
}

// writeTarget is an effect that keeps the promises.
func writeTarget(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
	conn, err := s.appService.ClusterManager().GetConnection(c.Context)
	if err != nil {
		return ActionOutcome{}, err
	}
	target := c.act.Target
	objects := conn.Dynamic.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace(target.Namespace)
	withUID := func(obj any) []byte {
		out := maps.Clone(obj.(map[string]any))
		m, _ := out["metadata"].(map[string]any)
		out["metadata"] = map[string]any{"uid": c.targetUID}
		maps.Copy(out["metadata"].(map[string]any), m)
		b, _ := json.Marshal(out)
		return b
	}
	var out *unstructured.Unstructured
	switch e := c.act.Effect; {
	case e.Delete != nil:
		uid := k8stypes.UID(c.targetUID)
		return ActionOutcome{}, objects.Delete(ctx, target.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
	case e.Patch != nil && e.Patch.Type == "json":
		test := map[string]any{"op": "test", "path": "/metadata/uid", "value": c.targetUID}
		b, _ := json.Marshal(append([]any{test}, e.Patch.Body.([]any)...))
		out, err = objects.Patch(ctx, target.Name, k8stypes.JSONPatchType, b, metav1.PatchOptions{})
	case e.Patch != nil:
		out, err = objects.Patch(ctx, target.Name, k8stypes.MergePatchType, withUID(e.Patch.Body), metav1.PatchOptions{})
	case c.creates:
		out, err = objects.Create(ctx, &unstructured.Unstructured{Object: e.Apply.Object}, metav1.CreateOptions{})
	default:
		out, err = objects.Patch(ctx, target.Name, k8stypes.ApplyPatchType, withUID(e.Apply.Object), metav1.PatchOptions{FieldManager: "test"})
	}
	if err != nil {
		return ActionOutcome{}, err
	}
	return ActionOutcome{Data: out.Object}, nil
}

// What RunAction does around every effect that changes the cluster, whatever
// the effect: refuse it on a read-only one, and log who did what to what.
func TestActionEffects_AreCheckedAndLogged(t *testing.T) {
	for kind, actions := range targetActions {
		d, res, line := tryEffect(t, kind, actions[0], writeTarget, func(*door) {})
		testza.AssertEqual(t, ActionDone, res.Status, res.Message)
		testza.AssertEqual(t, 1, len(d.api.changed))
		testza.AssertEqual(t, slog.LevelInfo, line.level, kind)
		for k, want := range map[string]string{"kind": kind, "mutates": "true", "gvr": "core.v1.secrets", "namespace": "default", "name": actions[0].name, "result": "ok"} {
			testza.AssertEqual(t, want, line.attrs[k], "%s: %s", kind, k)
		}

		d, res, line = tryEffect(t, kind, actions[0], writeTarget, func(d *door) {
			testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
		})
		assertRefused(t, RefusedReadOnly, res, kind)
		testza.AssertEqual(t, "readOnly", line.attrs["refusal"], kind)
		testza.AssertEqual(t, 0, len(d.api.changed), kind)
	}
}

// What a template sees of the answer is no more than where it reads the
// object: nothing of a kind the plugin may not read, no value of a Secret.
func TestRunAction_ResultIsWhatThePluginMayRead(t *testing.T) {
	for _, tc := range []struct {
		kind, verb, want string
	}{{"pods", "get", "1"}, {"pods", "list", "nothing"}, {"secrets", "get", ""}} {
		files := tabWith("- {label: A, patch: {body: \"{}\"}, onSuccess: {toast: \"Got ${result.?data.?n.orValue('nothing')}\"}}")
		files["tab"] = strings.Replace(files["tab"], podsGVR, "core.v1."+tc.kind, 1)
		d := newDoorWith(t, []any{map[string]any{"group": "", "version": "v1", "resource": tc.kind, "verbs": []any{tc.verb, "patch"}}}, files)
		obj := secret("s", "u1")
		if tc.kind == "pods" {
			obj = pod("s", "u1", nil)
		}
		d.effect("patch", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
			answer := maps.Clone(obj)
			answer["data"] = map[string]any{"n": "1"}
			return ActionOutcome{Data: answer}, nil
		})
		res := d.run(d.open("detailTab", "tab", "0:a", obj))
		testza.AssertEqual(t, "Got "+tc.want, res.Success.Toast, "%+v: %s", tc, res.Message)
	}
}
