package services

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// An action on another object than the panel's always asks, with the
// host's words for the object, and the object asked about is the one changed.
func TestRunAction_AnotherObjectIsConfirmed(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Refresh
  target: "{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': spec.other, 'text': 'web'}"
  patch: {body: "{'spec': {}}"}`))
	d.api.put(podPath("db"), pod("db", "u-db", nil))
	req := d.open("detailTab", "tab", "0:refresh", pod("web", "u1", map[string]any{"other": "db"}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, "Pod tools", res.Confirmation.Plugin)
	testza.AssertEqual(t, "prod", res.Confirmation.Cluster)
	testza.AssertEqual(t, ui.Ref{GVR: podsGVR, Namespace: "default", Name: "db"}, *res.Confirmation.Target)

	d.api.put(podPath("db"), pod("db", "u-db2", nil))
	assertRefused(t, RefusedChanged, d.confirm(req), "another db by then")
	testza.AssertEqual(t, 0, len(d.did))

	req.Invocation = d.invocation()
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
	testza.AssertEqual(t, "u-db2", d.did[0].targetUID)
}

func TestRunAction_Confirmation(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Scale
  patch: {body: "{'spec': {'at': string(host.now), 'n': spec.n}}"}
  confirm: {title: "Scale to ${spec.n}?", typeToConfirm: metadata.name}
- label: Kill
  delete: {}`))
	req := d.open("detailTab", "tab", "0:scale", pod("web", "u1", map[string]any{"n": int64(1)}))

	early := req
	early.Confirms, early.Typed = "a-question-of-old", "web"
	res := d.run(early)
	testza.AssertEqual(t, ActionConfirm, res.Status, "a confirmation nobody asked for only asks")
	testza.AssertEqual(t, "Scale to 1?", res.Confirmation.Title)
	testza.AssertEqual(t, "web", res.Confirmation.TypeToConfirm)
	testza.AssertEqual(t, res, d.run(req), "asking twice gives the same question")

	wrong := req
	wrong.Confirms, wrong.Typed = res.Confirmation.ID, "wbe"
	res = d.run(wrong)
	assertRefused(t, RefusedTyped, res)
	testza.AssertNotNil(t, res.Confirmation, "the question stands")
	testza.AssertEqual(t, 0, len(d.did))

	// The user took a while, and the panel has forgotten what it showed. What
	// happens is what the question was about, at
	// the time it was asked.
	d.clock = d.clock.Add(5 * time.Minute)
	right := req
	right.Confirms, right.Typed = res.Confirmation.ID, "web"
	f := d.panels.shown[req.Revision]
	delete(d.panels.shown, req.Revision)
	testza.AssertEqual(t, ActionDone, d.run(right).Status)
	d.panels.shown[req.Revision] = f
	testza.AssertEqual(t, map[string]any{"spec": map[string]any{"at": "2026-12-22T10:00:00Z", "n": int64(1)}}, d.did[0].act.Effect.Patch.Body)

	// Too long: the question is asked again.
	req.Invocation = d.invocation()
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	d.clock = d.clock.Add(time.Hour)
	right.Invocation, right.Confirms = req.Invocation, d.asked[req.Invocation]
	testza.AssertEqual(t, ActionConfirm, d.run(right).Status)
	right.Confirms = d.asked[req.Invocation]

	// The object changed while the question stood.
	d.panels.shown[req.Revision].now = &ui.Bindings{Object: pod("web", "u1", map[string]any{"n": int64(5)}), Host: ui.Host{ClusterID: d.id}}
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"n": int64(5)}))
	assertRefused(t, RefusedChanged, d.run(right))

	// delete asks without being told to.
	req = d.open("detailTab", "tab", "0:kill", pod("web", "u1", nil))
	res = d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status)
	testza.AssertTrue(t, res.Confirmation.Danger)
	testza.AssertEqual(t, 1, len(d.did))
}

// What the model said asks first does so, also when the text is gone by now.
func TestRunAction_AsksWhatItSaid(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Touch
  patch: {body: "{'spec': {}}"}
  confirm: "${spec.critical ? 'This is critical' : ''}"`))
	req := d.open("detailTab", "tab", "0:touch", pod("web", "u1", map[string]any{"critical": true}))
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"critical": false}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, "Touch?", res.Confirmation.Title)
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
}

// An object named after the time is the one the question names.
func TestRunAction_ApplyNamedAfterTheTime(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Snapshot
  apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'snap-' + string(int(host.now)), 'namespace': 'default'}}"}`))
	req := d.open("detailTab", "tab", "0:snapshot", pod("web", "u1", nil))
	d.clock = d.clock.Add(time.Minute)
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	name := res.Confirmation.Target.Name
	d.clock = d.clock.Add(time.Minute)
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
	testza.AssertEqual(t, name, d.did[0].act.Target.Name)
	testza.AssertEqual(t, fmt.Sprintf("snap-%d", d.clock.Add(-time.Minute).Unix()), name)
}

// Read-only mode turned on between the question and the answer.
func TestRunAction_ReadOnlyWhileAsking(t *testing.T) {
	d := newDoor(t, tabWith(suspend+"\n  confirm: Sure?"))
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	res := d.confirm(req)
	assertRefused(t, RefusedReadOnly, res)
	testza.AssertEqual(t, `patching an object refused: cluster "prod" is read-only`, res.Message)
	testza.AssertEqual(t, 0, len(d.did))
}

// What a question says of a Secret is computed from what a template may see,
// also after the Secret was read from the cluster.
func TestRunAction_QuestionHasNoSecretValue(t *testing.T) {
	d := newDoorWith(t, []any{map[string]any{"group": "", "version": "v1", "resource": "secrets", "verbs": []any{"get", "patch"}}}, map[string]string{"tab": strings.Replace(tabWith(`- label: Rotate
  patch: {body: "{'metadata': {'labels': {'a': 'b'}}}"}
  confirm: "Replace ${self.metadata.uid} ${self.data.password}?"`)["tab"], podsGVR, "core.v1.secrets", 1)})
	secret := func(data map[string]any) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "s", "namespace": "default", "uid": "u-s"}, "data": data}
	}
	req := d.open("detailTab", "tab", "0:rotate", ui.StripObject("core.v1.secrets", secret(map[string]any{"password": "aHVudGVyMg=="})))
	d.panels.shown[req.Revision].req.Target.GVR = "core.v1.secrets"
	d.api.put("/api/v1/namespaces/default/secrets/s", secret(map[string]any{"password": "aHVudGVyMg=="}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertContains(t, res.Confirmation.Title, "u-s")
	testza.AssertFalse(t, strings.Contains(res.Confirmation.Title, "aHVudGVyMg"), res.Confirmation.Title)
}

// However often and from however many windows a question is confirmed, it runs
// once, and whoever asked gets that one answer.
func TestRunAction_ConfirmedManyTimesRunsOnce(t *testing.T) {
	d := newDoor(t, tabWith("- label: Kill\n  delete: {}"))
	var mu sync.Mutex
	runs := 0
	e := actionEffects["delete"]
	e.run = func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		mu.Lock()
		runs++
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		return ActionOutcome{}, nil
	}
	actionEffects["delete"] = e
	req := d.open("detailTab", "tab", "0:kill", pod("web", "u1", nil))
	req.Confirms = d.run(req).Confirmation.ID
	results := make(chan ActionResult, 50)
	for range cap(results) {
		go func() { results <- d.svc.RunAction(context.Background(), req) }()
	}
	for range cap(results) {
		testza.AssertEqual(t, ActionDone, (<-results).Status)
	}
	testza.AssertEqual(t, 1, runs)
}

// The RPC says that a request whose answer was lost may be sent again. With
// a confirmation in it, that must never answer a question nobody has seen: here one
// about another object, after the refusal and the second question got lost.
func TestRunAction_RetriedConfirmationAnswersNoNewQuestion(t *testing.T) {
	d := newDoor(t, tabWith(`- label: Kill peer
  target: ref('core.v1.pods', 'default', spec.peer)
  delete: {}`))
	d.api.put(podPath("db"), pod("db", "u-db", nil))
	req := d.open("detailTab", "tab", "0:kill-peer", pod("web", "u1", map[string]any{"peer": "db"}))
	req.Confirms = d.run(req).Confirmation.ID
	d.api.put(podPath("db"), pod("db", "u-db2", nil))
	assertRefused(t, RefusedChanged, d.run(req), "another db by then")
	for range 3 {
		res := d.run(req)
		testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
		testza.AssertNotEqual(t, req.Confirms, res.Confirmation.ID)
	}
	testza.AssertEqual(t, 0, len(d.did), "the user agreed to delete u-db")
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status, "now they saw the second question")
	testza.AssertEqual(t, "u-db2", d.did[0].targetUID)
}

// The same when klados forgot the question, and asks it with other words.
func TestRunAction_ForgottenQuestionIsNotAnsweredByARetry(t *testing.T) {
	d := newDoor(t, tabWith("- label: Kill\n  delete: {}\n  confirm: \"Kill it? It has ${spec.n} connections\""))
	req := d.open("detailTab", "tab", "0:kill", pod("web", "u1", map[string]any{"n": int64(1)}))
	res := d.run(req)
	testza.AssertEqual(t, "Kill it? It has 1 connections", res.Confirmation.Title)
	req.Confirms = res.Confirmation.ID
	d.clock = d.clock.Add(actionMemory)
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"n": int64(500)}))
	for range 3 {
		testza.AssertEqual(t, "Kill it? It has 500 connections", d.run(req).Confirmation.Title)
	}
	testza.AssertEqual(t, 0, len(d.did), "nobody answered the second question")
}

// An action that asks for nothing any more still does not run for somebody who
// confirms a question of before.
func TestRunAction_ConfirmingWhatNeedsNoConfirmationAsks(t *testing.T) {
	d := newDoor(t, tabWith(suspend))
	req := d.open("detailTab", "tab", "0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	req.Confirms = "a-question-of-old"
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	testza.AssertEqual(t, 0, len(d.did))
	testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
}
