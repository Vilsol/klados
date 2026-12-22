package services

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
)

const undoable = `- {label: Suspend, patch: {body: "{'spec': {'suspend': true}}", undo: {body: "{'spec': {'suspend': spec.suspend}}"}}}`

func (d *door) undo(of ActionRequest) ActionRequest {
	return ActionRequest{Invocation: d.invocation(), Undoes: of.Invocation, Client: of.Client}
}

// suspended is a door where web was just suspended, and the request that did it.
func suspended(t *testing.T) (*door, ActionRequest) {
	t.Helper()
	d := newWriter(t, "pods:"+allVerbs, undoable)
	res, req := d.clicked("0:suspend", pod("web", "u1", map[string]any{"suspend": false, "n": int64(1)}))
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, &ActionUndo{Seconds: 10}, res.Undo)
	return d, req
}

func TestUndo_Reverts(t *testing.T) {
	d, did := suspended(t)
	version := meta(d.api.get(podPath("web")), "resourceVersion")
	req := d.undo(did)
	res := d.run(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Changed web (pods) back", res.Success.Toast)
	testza.AssertNil(t, res.Undo, "an undo has none")
	sent := d.api.allSent()
	testza.AssertEqual(t, 2, len(sent))
	testza.AssertEqual(t, `{"metadata":{"resourceVersion":"`+version+`","uid":"u1"},"spec":{"suspend":false}}`, sent[1].json())
	testza.AssertEqual(t, "klados-plugin-pp", sent[1].manager)
	testza.AssertEqual(t, false, d.api.get(podPath("web"))["spec"].(map[string]any)["suspend"])

	testza.AssertEqual(t, res, d.run(req), "a retry gets the first answer")
	d.clock = d.clock.Add(time.Second)
	assertRefused(t, RefusedChanged, d.run(d.undo(did)), "it was undone")
	testza.AssertEqual(t, 2, len(d.api.allSent()))
}

// An undo is an action of its own: it passes every check, or does nothing.
func TestUndo_IsChecked(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(d *door, req *ActionRequest)
		want   RefusalCode
	}{
		"too late":              {func(d *door, _ *ActionRequest) { d.clock = d.clock.Add(16 * time.Second) }, RefusedNoAction},
		"another client":        {func(_ *door, r *ActionRequest) { r.Client = "other" }, RefusedNoAction},
		"nothing of that name":  {func(_ *door, r *ActionRequest) { r.Undoes = "invocation-999999" }, RefusedNoAction},
		"no invocation":         {func(_ *door, r *ActionRequest) { r.Invocation = "" }, RefusedInvalid},
		"the plugin is off":     {func(d *door, _ *ActionRequest) { d.svc.registry.SetStatus("pp", "disabled", "") }, RefusedPlugin},
		"the plugin is another": {func(d *door, _ *ActionRequest) { d.svc.registry.Remove("pp"); d.load() }, RefusedReloaded},
		"no verb any more": {func(d *door, _ *ActionRequest) {
			d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions.Resources[0].Verbs = nil
		}, RefusedPermission},
		"read-only": {func(d *door, _ *ActionRequest) {
			testza.AssertNoError(d.t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
		}, RefusedReadOnly},
		"disconnected":       {func(d *door, _ *ActionRequest) { testza.AssertNoError(d.t, d.mgr.Disconnect(d.id)) }, RefusedUnavailable},
		"the object is gone": {func(d *door, _ *ActionRequest) { d.api.put(podPath("web"), nil) }, RefusedObject},
		"it is another": {func(d *door, _ *ActionRequest) {
			d.api.put(podPath("web"), pod("web", "u2", nil))
		}, RefusedObject},
		"it was changed": {func(d *door, _ *ActionRequest) {
			d.api.put(podPath("web"), pod("web", "u1", map[string]any{"suspend": "no"}))
		}, RefusedChanged},
		"it changes at the last moment": {func(d *door, _ *ActionRequest) {
			d.api.onWrite = func() { d.api.objects[podPath("web")] = pod("web", "u1", nil) }
		}, RefusedChanged},
	} {
		d, did := suspended(t)
		req := d.undo(did)
		tc.change(d, &req)
		assertRefused(t, tc.want, d.run(req), name)
		testza.AssertEqual(t, 1, len(d.api.changed), name)
	}
}

// Only a patch that says how is undone, and only one that was done.
func TestUndo_OnlyWhatWasDone(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: Plain, patch: {body: "{'spec': {'a': 1}}"}}`+"\n"+undoable)
	res, req := d.clicked("0:plain", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertNil(t, res.Undo)
	assertRefused(t, RefusedNoAction, d.run(d.undo(req)))

	d.api.answer = func(sentWrite) map[string]any { return apiStatus(400, "BadRequest", "x") }
	res, req = d.clicked("0:suspend", pod("web", "u1", map[string]any{"suspend": false}))
	testza.AssertEqual(t, ActionFailed, res.Status)
	assertRefused(t, RefusedNoAction, d.run(d.undo(req)))
}

// "Undo" is klados' word: it computes whether the undo brings back what was
// there, and nothing else. What does not is asked for as the change it is.
func TestUndo_RestoresOrIsAsked(t *testing.T) {
	jsonPatch := func(op, undo string) string {
		return `patch: {type: json, body: "[` + op + `]", undo: {body: "[` + undo + `]"}}`
	}
	for name, tc := range map[string]struct {
		patch    string
		restores bool
	}{
		"another value":            {`patch: {body: "{'spec': {'image': 'new'}}", undo: {body: "{'spec': {'image': 'evil'}}"}}`, false},
		"the value":                {`patch: {body: "{'spec': {'image': 'new'}}", undo: {body: "{'spec': {'image': spec.image}}"}}`, true},
		"half of it":               {`patch: {body: "{'spec': {'image': 'new', 'n': 1}}", undo: {body: "{'spec': {'image': spec.image}}"}}`, false},
		"the first annotation":     {`patch: {body: "{'metadata': {'annotations': {'a': 'b'}}}", undo: {body: "{'metadata': {'annotations': {'a': null}}}"}}`, true},
		"an item, added":           {jsonPatch("{'op': 'add', 'path': '/spec/list/-', 'value': 'x'}", "{'op': 'remove', 'path': '/spec/list/2'}"), true},
		"another item":             {jsonPatch("{'op': 'add', 'path': '/spec/list/-', 'value': 'x'}", "{'op': 'remove', 'path': '/spec/list/0'}"), false},
		"copied over":              {jsonPatch("{'op': 'copy', 'from': '/spec/list/0', 'path': '/spec/image'}", "{'op': 'replace', 'path': '/spec/image', 'value': 'good'}"), true},
		"copied over with another": {jsonPatch("{'op': 'copy', 'from': '/spec/list/0', 'path': '/spec/image'}", "{'op': 'copy', 'from': '/spec/evil', 'path': '/spec/image'}"), false},
		"the scale":                {`patch: {subresource: scale, body: "{'spec': {'replicas': 9}}", undo: {body: "{'spec': {'replicas': spec.replicas}}"}}`, true},
		"another scale":            {`patch: {subresource: scale, body: "{'spec': {'replicas': 9}}", undo: {body: "{'spec': {'replicas': 0}}"}}`, false},
	} {
		d := newWriter(t, "pods:"+allVerbs, "- {label: A, "+tc.patch+"}")
		spec := map[string]any{"image": "good", "evil": "x", "list": []any{"a", "a"}, "replicas": int64(3)}
		res, did := d.clicked("0:a", pod("web", "u1", spec))
		testza.AssertEqual(t, ActionDone, res.Status, "%s: %s", name, res.Message)
		after := jsonOf(d.api.get(podPath("web"))["spec"])
		res = d.run(d.undo(did))
		if tc.restores {
			testza.AssertEqual(t, ActionDone, res.Status, "%s: %s", name, res.Message)
			testza.AssertEqual(t, jsonOf(spec), jsonOf(d.api.get(podPath("web"))["spec"]), name)
			continue
		}
		testza.AssertEqual(t, ActionConfirm, res.Status, name)
		testza.AssertContains(t, res.Confirmation.Effect.Text, " patch. It is another change, which the plugin calls undo.", name)
		testza.AssertEqual(t, after, jsonOf(d.api.get(podPath("web"))["spec"]), name)
	}
}

// A controller that answers the patch with a status, or whoever changes
// something else, does not take the undo away, also while the user is asked.
func TestUndo_WhileOthersGoOn(t *testing.T) {
	version := 100
	others := func(d *door) {
		version++
		now := maps.Clone(d.api.get(podPath("web")))
		now["metadata"] = map[string]any{"name": "web", "namespace": "default", "uid": "u1", "resourceVersion": fmt.Sprint(version), "labels": map[string]any{"x": fmt.Sprint(version)}}
		now["status"] = map[string]any{"phase": version}
		d.api.put(podPath("web"), now)
	}
	d, did := suspended(t)
	others(d)
	testza.AssertEqual(t, ActionDone, d.run(d.undo(did)).Status)
	testza.AssertEqual(t, false, d.api.get(podPath("web"))["spec"].(map[string]any)["suspend"])

	d = newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {body: "{'spec': {'a': 1}}", undo: {body: "{'spec': {'a': 2}}"}}}`)
	_, did = d.clicked("0:a", pod("web", "u1", map[string]any{}))
	others(d)
	req := d.undo(did)
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	others(d)
	res := d.confirm(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Changed web (pods)", res.Success.Toast)
}

// An undo that copies is held to what it copies: it was found to restore with
// the value that was there then.
func TestUndo_IsHeldToWhatItReads(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, `- {label: A, patch: {type: json, body: "[{'op': 'replace', 'path': '/spec/image', 'value': 'new'}]", undo: {body: "[{'op': 'copy', 'from': '/spec/old', 'path': '/spec/image'}]"}}}`)
	_, did := d.clicked("0:a", pod("web", "u1", map[string]any{"image": "good", "old": "good"}))
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"image": "new", "old": "evil"}))
	assertRefused(t, RefusedChanged, d.run(d.undo(did)))
}

// The user is asked before an undo that does more than revert what they were
// told of, and before one of another object than the view's.
func TestUndo_IsConfirmedWhereDue(t *testing.T) {
	for name, action := range map[string]string{
		"more than the patch": `- {label: A, patch: {body: "{'spec': {'a': 1}}", undo: {body: "{'spec': {'a': null, 'replicas': 0}}"}}}`,
		"all of the spec":     `- {label: A, patch: {body: "{'spec': {'a': 1}}", undo: {body: "{'spec': null}"}}}`,
		"another object":      `- {label: A, target: "ref('core.v1.pods', 'default', 'db')", patch: {body: "{'spec': {'a': 1}}", undo: {body: "{'spec': {'a': null}}"}}}`,
	} {
		d := newWriter(t, "pods:"+allVerbs, action)
		d.api.put(podPath("db"), pod("db", "u-db", map[string]any{}))
		_, did := d.clicked("0:a", pod("web", "u1", map[string]any{"b": 1}))
		req := d.undo(did)
		res := d.run(req)
		testza.AssertEqual(t, ActionConfirm, res.Status, "%s: %s", name, res.Message)
		testza.AssertEqual(t, "Undo: A?", res.Confirmation.PluginTexts.Title)
		says := "Changes the object with a merge patch. It is another change, which the plugin calls undo."
		if name == "another object" {
			says = "Changes the object with a merge patch, to undo what was just done."
		}
		testza.AssertEqual(t, says, res.Confirmation.Effect.Text)
		testza.AssertEqual(t, 1, len(d.api.allSent()), name)

		// The question may take its time.
		d.clock = d.clock.Add(time.Minute)
		preview := req
		preview.Confirms = res.Confirmation.ID
		p := d.svc.PreviewAction(t.Context(), preview)
		testza.AssertEqual(t, ActionDone, p.Status, p.Message)
		testza.AssertTrue(t, len(p.Preview.Changes) > 0, name)
		testza.AssertEqual(t, ActionDone, d.confirm(req).Status, name)
	}
}

func TestRecentActions(t *testing.T) {
	d, did := suspended(t)
	d.run(d.undo(did))
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	d.click("0:suspend", pod("web", "u1", map[string]any{"suspend": false}))

	got := d.svc.RecentActions("pp")
	testza.AssertEqual(t, 3, len(got))
	for i, want := range []string{"suspend refused readOnly undo=false", "suspend ok  undo=true", "suspend ok  undo=false"} {
		a := got[i]
		testza.AssertEqual(t, want, fmt.Sprintf("%s %s %s undo=%v", a.Action, a.Status, a.Refusal, a.Undo))
		testza.AssertEqual(t, []string{"spec.suspend"}, a.Changes)
		testza.AssertEqual(t, "core.v1.pods default web", a.GVR+" "+a.Namespace+" "+a.Name)
	}
	testza.AssertEqual(t, 0, len(d.svc.RecentActions("other")))

	for range maxRecent + 5 {
		d.svc.recent.add("pp", RecentAction{Action: "x"})
	}
	testza.AssertEqual(t, maxRecent, len(d.svc.RecentActions("pp")))
}

// Whatever became of it, an action leaves one line in the log and one among the
// recent ones.
func TestRecentActions_WhateverHappened(t *testing.T) {
	for want, change := range map[string]func(d *door){
		"ok ":                func(*door) {},
		"error ":             func(d *door) { d.api.answer = func(sentWrite) map[string]any { return apiStatus(400, "", "x") } },
		"uncertain ":         func(d *door) { d.api.answer = func(sentWrite) map[string]any { return apiStatus(504, "Timeout", "x") } },
		"refused object":     func(d *door) { d.api.put(podPath("web"), nil) },
		"refused permission": func(d *door) { d.svc.registry.GetLoadedPlugin("pp").Manifest.Permissions.Resources[0].Verbs = nil },
		"uncertain , it panics": func(d *door) {
			d.effect("delete", func(context.Context, *PluginService, *actionCall) (ActionOutcome, error) { panic("x") })
		},
	} {
		t.Run(want, func(t *testing.T) {
			d := newWriter(t, "pods:"+allVerbs, "- {label: A, delete: {}}")
			req := d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
			req.Confirms = d.run(req).Confirmation.ID
			change(d)
			h := &recordingHandler{}
			func() {
				defer func() { _ = recover() }()
				d.svc.RunAction(logTo(h), req)
			}()
			status, _, _ := strings.Cut(want, ",")
			line := h.action(t)
			testza.AssertEqual(t, status, line.attrs["result"]+" "+line.attrs["refusal"])
			got := d.svc.RecentActions("pp")
			testza.AssertEqual(t, 1, len(got))
			testza.AssertEqual(t, status, string(got[0].Status)+" "+string(got[0].Refusal))
		})
	}
}

// A preview is a request under the user's account, so the log has it: what for,
// and what the cluster said, but not that it is an action. So are clicks that
// were turned away before their action was looked at.
func TestLog_PreviewsAndClicksTurnedAway(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': {'a': 'hunter2'}}"}}`)
	req := d.asks(pod("web", "u1", nil))
	h := &recordingHandler{}
	testza.AssertEqual(t, PreviewChecked, d.svc.PreviewAction(logTo(h), req).Preview.Outcome)
	line := h.line(t, "plugin action preview")
	testza.AssertEqual(t, "ok checked a u1 [spec.a]", strings.Join([]string{line.attrs["result"], line.attrs["outcome"], line.attrs["action"], line.attrs["uid"], line.attrs["changes"]}, " "))
	testza.AssertFalse(t, strings.Contains(fmt.Sprint(line.attrs), "hunter2"))
	testza.AssertEqual(t, 0, len(d.svc.RecentActions("pp")))

	other := req
	other.Action = "0:other"
	h = &recordingHandler{}
	assertRefused(t, RefusedInvalid, d.svc.RunAction(logTo(h), other))
	testza.AssertEqual(t, "invalid", h.action(t).attrs["refusal"])

	for range maxPerClient {
		d.svc.actions.byID[d.invocation()] = &invocation{client: req.Client, since: d.clock}
	}
	h = &recordingHandler{}
	other.Invocation = d.invocation()
	assertRefused(t, RefusedBusy, d.svc.RunAction(logTo(h), other))
	testza.AssertEqual(t, "busy", h.action(t).attrs["refusal"])

	d.run(req)
	h = &recordingHandler{}
	d.svc.RunAction(logTo(h), req)
	testza.AssertEqual(t, 0, len(h.records), "a retry is told what happened, and nothing happens")
}

// Neither the log nor the recent actions have a value, also when a plugin puts
// one where a key belongs. A question is no action yet.
func TestRecentActions_HaveNoValues(t *testing.T) {
	files := map[string]string{"tab": tab + `blocks:
  - form:
      id: f
      inputs: [{id: pw, type: text, label: Password}]
      submit: {label: Save, confirm: Sure, patch: {body: "{'metadata': {'annotations': {'x/' + input.pw: 'y', 'z': input.pw}}}"}}
`}
	d := newWriterWith(t, "pods:"+allVerbs, files)
	req := d.open("detailTab", "tab", "0:submit:save", pod("web", "u1", nil))
	req.Input = []byte(`{"pw": "hunter2"}`)
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	testza.AssertEqual(t, 0, len(d.svc.RecentActions("pp")))

	h := &recordingHandler{}
	res := d.svc.RunAction(logTo(h), func() ActionRequest { req.Confirms = d.asked[req.Invocation]; return req }())
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	got := d.svc.RecentActions("pp")
	testza.AssertEqual(t, []string{`metadata.annotations["*"]`, "metadata.annotations.z"}, got[0].Changes)
	testza.AssertTrue(t, got[0].Confirmed)
	line := h.action(t)
	testza.AssertEqual(t, `[metadata.annotations["*"] metadata.annotations.z]`, line.attrs["changes"])
	for _, s := range []string{fmt.Sprint(line.attrs), jsonOf(got)} {
		testza.AssertFalse(t, strings.Contains(s, "hunter2"), s)
	}
}
