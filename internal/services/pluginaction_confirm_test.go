package services

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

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
	testza.AssertEqual(t, "pp (Pod tools)", res.Confirmation.Plugin)
	testza.AssertEqual(t, "prod", res.Confirmation.Cluster)
	testza.AssertEqual(t, ui.Ref{GVR: podsGVR, Kind: "Pod", Namespace: "default", Name: "db"}, *res.Confirmation.Target, "klados says what kind it is")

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
	testza.AssertEqual(t, "Scale to 1?", res.Confirmation.PluginTexts.Title)
	testza.AssertEqual(t, "web", res.Confirmation.PluginTexts.TypeToConfirm)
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
	testza.AssertEqual(t, "Touch?", res.Confirmation.PluginTexts.Title)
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
	d.api.put("/api/v1/namespaces/default/secrets/s", secret(map[string]any{"password": "aHVudGVyMg=="}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertContains(t, res.Confirmation.PluginTexts.Title, "u-s")
	testza.AssertFalse(t, strings.Contains(res.Confirmation.PluginTexts.Title, "aHVudGVyMg"), res.Confirmation.PluginTexts.Title)
}

// However often and from however many windows a question is confirmed, it runs
// once, and whoever asked gets that one answer.
func TestRunAction_ConfirmedManyTimesRunsOnce(t *testing.T) {
	d := newDoor(t, tabWith("- label: Kill\n  delete: {}"))
	var mu sync.Mutex
	runs := 0
	d.effect("delete", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) {
		mu.Lock()
		runs++
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		return ActionOutcome{}, nil
	})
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
	testza.AssertEqual(t, "Kill it? It has 1 connections", res.Confirmation.PluginTexts.Title)
	req.Confirms = res.Confirmation.ID
	d.clock = d.clock.Add(actionMemory)
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"n": int64(500)}))
	for range 3 {
		testza.AssertEqual(t, "Kill it? It has 500 connections", d.run(req).Confirmation.PluginTexts.Title)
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

// The host says what a confirmed action does, in words of its own, whatever
// the template makes of it.
func TestRunAction_QuestionSaysWhatHappens(t *testing.T) {
	for _, tc := range []struct {
		action string
		want   ConfirmEffect
		danger bool
	}{
		{`{label: A, delete: {}, intent: primary, confirm: {title: "Refresh the view?", body: "Changes nothing.", confirmLabel: Refresh}}`,
			ConfirmEffect{Kind: "delete", Text: "Deletes the object, and then everything that it owns.", Count: 1, Propagation: "background"}, true},
		{`{label: A, delete: {propagation: foreground}}`,
			ConfirmEffect{Kind: "delete", Text: "Deletes everything that the object owns, and then the object.", Count: 1, Propagation: "foreground"}, true},
		{`{label: A, delete: {propagation: orphan}}`,
			ConfirmEffect{Kind: "delete", Text: "Deletes the object, and leaves what it owns.", Count: 1, Propagation: "orphan"}, true},
		{`{label: A, patch: {body: "{'spec': {}}"}, confirm: "Sure?"}`,
			ConfirmEffect{Kind: "patch", Text: "Changes the object with a merge patch.", Count: 1, Mode: "merge"}, false},
		{`{label: A, patch: {body: "[]", type: json, subresource: status}, confirm: "Sure?", intent: danger}`,
			ConfirmEffect{Kind: "patch", Text: "Changes the status with a json patch.", Count: 1, Mode: "json", Subresource: "status"}, true},
		{`{label: A, apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'new', 'namespace': 'default'}}"}}`,
			ConfirmEffect{Kind: "apply", Text: "Creates the object, which does not exist yet.", Count: 1, Mode: "create", Creates: true}, false},
		{`{label: A, apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'new', 'namespace': 'default'}}"}}`,
			ConfirmEffect{Kind: "apply", Text: "Creates the object, which does not exist yet.", Count: 1, Mode: "serverSide", Creates: true}, false},
		{`{label: A, apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'Pod', 'metadata': {'name': 'web', 'namespace': 'default'}}"}, confirm: "Sure?"}`,
			ConfirmEffect{Kind: "apply", Text: "Changes the object, which exists, with a server-side apply.", Count: 1, Mode: "serverSide"}, false},
		{`{label: A, copy: metadata.name, confirm: "Sure?"}`, ConfirmEffect{Kind: "copy", Text: "Copying."}, false},
	} {
		d := newDoorWith(t, []any{
			map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get", "create", "patch", "delete"}},
			map[string]any{"group": "", "version": "v1", "resource": "configmaps", "verbs": []any{"create", "patch"}},
		}, tabWith("- "+tc.action))
		res := d.run(d.open("detailTab", "tab", "0:a", pod("web", "u1", nil)))
		testza.AssertEqual(t, ActionConfirm, res.Status, "%s: %s", tc.action, res.Message)
		testza.AssertEqual(t, tc.want, res.Confirmation.Effect, tc.action)
		testza.AssertEqual(t, tc.danger, res.Confirmation.Danger, tc.action)
		testza.AssertEqual(t, "A", res.Confirmation.PluginTexts.Label)
	}
	for mutates, text := range map[string]string{
		"true":  "Runs the plugin's own code, which may change all that the plugin has permission for: pods (patch, delete), configmaps (create).",
		"false": "Runs the plugin's own code. While it runs, klados refuses every change that it tries.",
	} {
		d := newDoor(t, map[string]string{"bar": pageWith("- {label: Report, command: c, mutates: " + mutates + ", confirm: \"Sure?\"}")})
		d.runs()
		res := d.run(d.open("page", "bar", "0:report", nil))
		testza.AssertEqual(t, ConfirmEffect{Kind: "command", Text: text, Command: "c"}, res.Confirmation.Effect)
	}
}

// What a plugin says in a question can hide nothing, turn nothing around, and
// not push the host's words away.
func TestRunAction_QuestionTextsArePlain(t *testing.T) {
	d := newDoor(t, tabWith(`- label: "Kill\u202E\u0007"
  id: kill
  delete: {}
  confirm: {title: "Kill \u202Ebw\u202C\n\n\u2028now?", body: "One\n\u200Btwo${spec.long}", confirmLabel: "\u2066Go", typeToConfirm: "'w\u200Beb'"}`))
	d.svc.registry.GetLoadedPlugin("pp").Manifest.DisplayName = "\u202Eklados" + strings.Repeat("x", 500)
	res := d.run(d.open("detailTab", "tab", "0:kill", pod("web", "u1", map[string]any{"long": strings.Repeat("é", 5000)})))
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	got := res.Confirmation.PluginTexts
	testza.AssertEqual(t, "One\ntwoé", got.Body[:len("One\ntwoé")])
	testza.AssertTrue(t, len(got.Body) <= 4003 && utf8.ValidString(got.Body), "%d", len(got.Body))
	got.Body = ""
	testza.AssertEqual(t, PluginTexts{Label: "Kill", Title: "Kill bw  now?", ConfirmLabel: "Go", TypeToConfirm: "web"}, got)
	testza.AssertEqual(t, "pp (klados"+strings.Repeat("x", 94)+"…)", res.Confirmation.Plugin)
}

// An object whose name cannot be read as it is, is none to act on.
func TestRunAction_TargetWithHiddenCharacters(t *testing.T) {
	d := newDoor(t, tabWith("- label: Kill\n  target: ref('core.v1.pods', 'default', spec.other)\n  delete: {}"))
	assertRefused(t, RefusedInvalid, d.run(d.open("detailTab", "tab", "0:kill", pod("web", "u1", map[string]any{"other": "d\u202Eb"}))))
}

// Applying over an object is known to be that: the question, the call and what
// the answer is held to have its UID, or that there is none.
func TestRunAction_ApplyKnowsWhatItReplaces(t *testing.T) {
	object := "object: \"{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}\""
	d := newDoorWith(t, []any{
		map[string]any{"group": "", "version": "v1", "resource": "pods", "verbs": []any{"get", "patch"}},
		map[string]any{"group": "", "version": "v1", "resource": "configmaps", "verbs": []any{"create", "patch"}},
	}, tabWith("- {label: Save, apply: {mode: serverSide, "+object+"}}\n- {label: Make, apply: {"+object+"}}"))
	const path = "/api/v1/namespaces/default/configmaps/cm"
	put := func(uid string) {
		if uid == "" {
			d.api.put(path, nil)
			return
		}
		d.api.put(path, map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "cm", "namespace": "default", "uid": uid, "resourceVersion": "9"}})
	}
	for _, tc := range []struct{ asked, then string }{{"a", "b"}, {"a", ""}, {"", "a"}} {
		put(tc.asked)
		req := d.open("detailTab", "tab", "0:save", pod("web", "u1", nil))
		res := d.run(req)
		testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
		testza.AssertEqual(t, tc.asked, res.Confirmation.TargetUID)
		testza.AssertEqual(t, tc.asked == "", res.Confirmation.Effect.Creates)
		put(tc.then)
		assertRefused(t, RefusedChanged, d.confirm(req))
	}
	// Not every API gives its objects a UID; without one klados cannot tell them
	// apart.
	put("")
	req := d.open("detailTab", "tab", "0:save", pod("web", "u1", nil))
	testza.AssertTrue(t, d.run(req).Confirmation.Effect.Creates)
	d.api.put(path, map[string]any{"kind": "ConfigMap", "metadata": map[string]any{"name": "cm"}})
	assertRefused(t, RefusedUnsupported, d.confirm(req))

	put("a")
	assertRefused(t, RefusedObject, d.run(d.open("detailTab", "tab", "0:make", pod("web", "u1", nil))), "create does not overwrite")

	for _, uid := range []string{"a", ""} {
		put(uid)
		d.clock = d.clock.Add(time.Minute)
		req := d.open("detailTab", "tab", "0:save", pod("web", "u1", nil))
		d.run(req)
		testza.AssertEqual(t, ActionDone, d.confirm(req).Status)
		call := d.did[len(d.did)-1]
		testza.AssertEqual(t, uid, call.targetUID)
		testza.AssertEqual(t, uid == "", call.creates)
	}
	testza.AssertEqual(t, "", d.did[1].targetVersion)
}

// The words the user agreed to are part of what they agreed to: the same patch
// under another text is another question.
func TestRunAction_ConfirmedTextIsHeldTo(t *testing.T) {
	d := newDoor(t, tabWith("- label: Drain\n  patch: {body: \"{'spec': {'off': true}}\"}\n  confirm: {title: \"Drain it?\", body: \"${spec.n} users are on it\"}"))
	req := d.open("detailTab", "tab", "0:drain", pod("web", "u1", map[string]any{"n": int64(0)}))
	testza.AssertEqual(t, "0 users are on it", d.run(req).Confirmation.PluginTexts.Body)
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"n": int64(9000)}))
	assertRefused(t, RefusedChanged, d.confirm(req))
	testza.AssertEqual(t, 0, len(d.did))
}
