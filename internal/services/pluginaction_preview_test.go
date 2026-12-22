package services

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
)

// asks clicks on the only action, which must ask, and gives the request that
// agrees.
func (d *door) asks(obj map[string]any) ActionRequest {
	d.t.Helper()
	req := d.open("detailTab", "tab", "0:a", obj)
	res := d.run(req)
	testza.AssertEqual(d.t, ActionConfirm, res.Status, res.Message)
	req.Confirms = res.Confirmation.ID
	return req
}

func (d *door) preview(req ActionRequest) *ActionPreview {
	d.t.Helper()
	res := d.svc.PreviewAction(context.Background(), req)
	testza.AssertEqual(d.t, ActionDone, res.Status, res.Message)
	return res.Preview
}

func lines(p *ActionPreview) (out []string) {
	for _, c := range p.Changes {
		s := fmt.Sprintf("%s %s: %s → %s", c.Op, c.Path, c.Before, c.After)
		if c.Hidden {
			s += " (hidden)"
		}
		out = append(out, s)
	}
	return out
}

const confirmed = "- {label: A, confirm: {title: Sure, preview: true}, "

func TestPreview_IsWhatTheClusterWouldDo(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'metadata': {'annotations': {'a.b/c': 'x'}}, 'spec': {'suspend': true, 'n': null, 'list': [1, 3]}}"}}`)
	obj := pod("web", "u1", map[string]any{"suspend": false, "n": int64(3), "list": []any{int64(1), int64(2)}})
	obj["status"] = map[string]any{"phase": "Running"}
	req := d.asks(obj)
	p := d.preview(req)
	testza.AssertEqual(t, &ActionPreview{Outcome: PreviewChecked, Changes: p.Changes}, p)
	testza.AssertEqual(t, []string{`add metadata.annotations:  → {"a.b/c":"x"}`, "change spec.list[1]: 2 → 3", "remove spec.n: 3 → ", "change spec.suspend: false → true"}, lines(p))

	sent := d.api.allSent()
	testza.AssertEqual(t, 1, len(sent))
	testza.AssertTrue(t, sent[0].dryRun)
	testza.AssertEqual(t, 0, len(d.api.changed), "a preview changes nothing")
	testza.AssertEqual(t, ActionDone, d.svc.RunAction(context.Background(), req).Status, "and the question still stands")
	testza.AssertEqual(t, 1, len(d.api.changed))
	assertRefused(t, RefusedNoAction, d.svc.PreviewAction(context.Background(), req), "it was answered")
}

func TestPreview_OfferedWhereThereIsOne(t *testing.T) {
	object := `{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}`
	for action, want := range map[string]string{
		confirmed + `patch: {body: "{}"}}`:                             "show",
		`- {label: A, confirm: Sure, patch: {body: "{}"}}`:             "offer",
		`- {label: A, apply: {object: "` + object + `"}}`:              "offer",
		`- {label: A, confirm: {title: S, preview: true}, delete: {}}`: "",
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, action)
		req := d.open("detailTab", "tab", "0:a", pod("web", "u1", nil))
		res := d.run(req)
		testza.AssertEqual(t, want, res.Confirmation.Preview, action)
		req.Confirms = res.Confirmation.ID
		if want == "" {
			assertRefused(t, RefusedUnsupported, d.svc.PreviewAction(context.Background(), req))
		}
	}
}

// Of a Secret the user sees which keys change, and no value: not of the diff,
// not of the YAML, and not of what kubectl keeps in an annotation.
func TestPreview_HidesSecretValues(t *testing.T) {
	obj := secret("s", "u-s")
	obj["metadata"].(map[string]any)["annotations"] = map[string]any{"kubectl.kubernetes.io/last-applied-configuration": secretValue, "a": "b"}
	d := newWriter(t, "secrets:"+allVerbs, confirmed+`patch: {body: "{'metadata': {'annotations': null}, 'data': {'password': 'bmV3', 'more': 'bW9yZQ=='}}"}}`)
	for _, answer := range []map[string]any{nil, apiStatus(500, "", "no")} {
		d.api.answer = func(sentWrite) map[string]any { return answer }
		p := d.preview(d.asks(maps.Clone(obj)))
		testza.AssertEqual(t, []string{"add data.more:  →  (hidden)", "change data.password:  →  (hidden)", "remove metadata.annotations: {\"a\":\"b\"} → "}, lines(p))
	}

	d = newWriter(t, "secrets:"+allVerbs, `- {label: A, apply: {object: "{'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 'n', 'namespace': 'default'}, 'stringData': {'password': 'hunter2'}}"}}`)
	for _, answer := range []map[string]any{nil, apiStatus(500, "", "no"), apiStatus(422, "Invalid", "stringData.password: Invalid value: hunter2")} {
		d.api.answer = func(sentWrite) map[string]any { return answer }
		p := d.preview(d.asks(obj))
		testza.AssertEqual(t, "apiVersion: v1\nkind: Secret\nmetadata:\n  name: \"n\"\n  namespace: default\nstringData:\n  password: (hidden)\n", p.Object)
		testza.AssertFalse(t, strings.Contains(jsonOf(p), "hunter2"))
	}
}

// What the cluster refuses, or cannot tell, is said, and the change is shown
// as the action has it.
func TestPreview_WithoutADryRun(t *testing.T) {
	const jsonPatch = `patch: {type: json, body: "[{'op': 'add', 'path': '/spec/a', 'value': 1}, {'op': 'remove', 'path': '/spec/b'}, {'op': 'replace', 'path': '/spec/c', 'value': 'x'}]"}}`
	const merge = `patch: {body: "{'spec': {'a': 1, 'b': null, 'c': 'x'}}"}}`
	want := []string{"add spec.a:  → 1", "remove spec.b: 2 → ", `change spec.c: "y" → "x"`}
	for name, tc := range map[string]struct {
		status  map[string]any
		outcome PreviewOutcome
		why     string
	}{
		"a webhook that cannot": {apiStatus(400, "BadRequest", `admission webhook "w" does not support dry run`), PreviewUnchecked, "the cluster could not tell beforehand what this changes"},
		"an error":              {apiStatus(500, "InternalError", "x"), PreviewUnchecked, "the cluster could not tell beforehand what this changes"},
		"too slow":              {apiStatus(504, "Timeout", "x"), PreviewUnchecked, "the cluster could not tell beforehand what this changes"},
		"a policy":              {apiStatus(403, "Forbidden", `admission webhook "w" denied the request: no`), PreviewRefused, "a policy of the cluster (w) does not allow it: no"},
		"no right": {apiStatus(403, "Forbidden", `pods "web" is forbidden: User "u" cannot patch resource "pods"`), PreviewRefused,
			"the cluster does not let you do this to pods in the namespace default"},
	} {
		for _, patch := range []string{merge, jsonPatch} {
			d := newWriter(t, "pods:"+allVerbs, confirmed+patch)
			d.api.answer = func(w sentWrite) map[string]any {
				if w.dryRun {
					return tc.status
				}
				return nil
			}
			req := d.asks(pod("web", "u1", map[string]any{"b": int64(2), "c": "y"}))
			p := d.preview(req)
			testza.AssertEqual(t, tc.outcome, p.Outcome, name)
			testza.AssertEqual(t, tc.why, p.Why, name)
			testza.AssertEqual(t, want, lines(p), name)
			testza.AssertEqual(t, ActionDone, d.svc.RunAction(context.Background(), req).Status, "%s: a preview does not decide", name)
		}
	}
}

// The question is there before, and without, its preview; one that the cluster
// does not answer ends, and the cluster going down ends it too.
func TestPreview_DoesNotHoldUp(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': {'a': 1}}"}}`)
	req := d.asks(pod("web", "u1", nil))
	testza.AssertEqual(t, 0, len(d.api.allSent()), "asking makes no dry run")
	got, release := make(chan struct{}), make(chan struct{})
	d.api.onWrite = func() { close(got); <-release }
	answer := make(chan ActionResult, 1)
	go func() { answer <- d.svc.PreviewAction(context.Background(), req) }()
	<-got
	d.outage.Refuse()
	res := <-answer
	close(release)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, PreviewUnchecked, res.Preview.Outcome)

	assertRefused(t, RefusedUnavailable, d.svc.PreviewAction(context.Background(), req), "and while it is down")
	d.outage.Restore()
	drainEventually(t, "the cluster to be back", func() bool {
		s, _ := d.mgr.ConnectionState(d.id)
		return s == cluster.StatusConnected
	})
	d.api.onWrite = nil
	testza.AssertEqual(t, PreviewChecked, d.preview(req).Outcome)

	// The caller leaves.
	ctx, leave := context.WithCancel(context.Background())
	d.api.onWrite = leave
	testza.AssertEqual(t, PreviewUnchecked, d.svc.PreviewAction(ctx, req).Preview.Outcome)
}

// A preview passes the checks of the confirmation, and belongs to one question.
func TestPreview_IsChecked(t *testing.T) {
	const action = confirmed + `patch: {body: "{'spec': {'a': spec.n}}"}}`
	for name, tc := range map[string]struct {
		change func(d *door, req *ActionRequest)
		want   RefusalCode
	}{
		"no question":         {func(_ *door, r *ActionRequest) { r.Confirms = "" }, RefusedNoAction},
		"another question":    {func(_ *door, r *ActionRequest) { r.Confirms = "x" }, RefusedNoAction},
		"another request":     {func(_ *door, r *ActionRequest) { r.Input = []byte("{}") }, RefusedNoAction},
		"forgotten":           {func(d *door, _ *ActionRequest) { d.clock = d.clock.Add(time.Hour) }, RefusedNoAction},
		"malformed":           {func(_ *door, r *ActionRequest) { r.Slot = "" }, RefusedInvalid},
		"read-only":           {func(d *door, _ *ActionRequest) { _ = d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }) }, RefusedReadOnly},
		"the plugin is off":   {func(d *door, _ *ActionRequest) { d.svc.registry.SetStatus("pp", "disabled", "") }, RefusedPlugin},
		"the object is other": {func(d *door, _ *ActionRequest) { d.api.put(podPath("web"), pod("web", "u2", nil)) }, RefusedObject},
		"it would do another thing": {func(d *door, _ *ActionRequest) {
			d.api.put(podPath("web"), pod("web", "u1", map[string]any{"n": int64(2)}))
		}, RefusedChanged},
	} {
		d := newWriter(t, "pods:"+allVerbs, action)
		req := d.asks(pod("web", "u1", map[string]any{"n": int64(1)}))
		tc.change(d, &req)
		assertRefused(t, tc.want, d.svc.PreviewAction(context.Background(), req), name)
		testza.AssertEqual(t, 0, len(d.api.allSent()), name)
	}
}

// Who agrees to a preview agrees to what it showed: when a value it told of is
// another by then, nothing is done. What it did not tell of may change.
func TestPreview_IsHeldTo(t *testing.T) {
	for value, want := range map[string]ActionStatus{"3": ActionDone, "4": ActionRefused} {
		d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': {'replicas': '9'}}"}}`)
		req := d.asks(pod("web", "u1", map[string]any{"replicas": "3"}))
		testza.AssertEqual(t, []string{`change spec.replicas: "3" → "9"`}, lines(d.preview(req)))
		now := pod("web", "u1", map[string]any{"replicas": value, "other": "x"})
		now["metadata"].(map[string]any)["resourceVersion"] = "8"
		d.api.put(podPath("web"), now)
		res := d.svc.RunAction(context.Background(), req)
		testza.AssertEqual(t, want, res.Status, res.Message)
		if want == ActionRefused {
			testza.AssertEqual(t, "web is not as the preview showed it any more; nothing was done", res.Message)
			testza.AssertEqual(t, 0, len(d.api.changed))
		}
	}
}

func TestPreview_IsBounded(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': self.spec.want}"}}`)
	want := map[string]any{}
	for i := range 150 {
		want[fmt.Sprintf("k%03d", i)] = strings.Repeat("x", 1000) + "\u202e"
	}
	want["k000"] = "\u202eevil"
	p := d.preview(d.asks(pod("web", "u1", map[string]any{"want": want})))
	testza.AssertEqual(t, 100, len(p.Changes))
	testza.AssertEqual(t, 50, p.More)
	testza.AssertEqual(t, `"\u202eevil"`, p.Changes[0].After, "what turns the text around is spelled out")
	testza.AssertTrue(t, len(jsonOf(p)) < 64<<10)

	d = newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, `- {label: A, apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}, 'data': self.spec.want}"}}`)
	p = d.preview(d.asks(pod("web", "u1", map[string]any{"want": want})))
	testza.AssertTrue(t, p.Cut && len(p.Object) < 17<<10)
}

// The status and the scale are compared by themselves; what an apply changes of
// an object that exists is a list, and what it would make is the object.
func TestPreview_OfEachKind(t *testing.T) {
	object := `"{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}, 'data': {'k': 'v'}}"`
	for _, tc := range []struct {
		action string
		exists bool
		want   []string
	}{
		{`patch: {subresource: status, body: "{'status': {'abort': true}}"}`, false, []string{"add status.abort:  → true"}},
		{`patch: {subresource: scale, body: "{'spec': {'replicas': 3}}"}`, false, []string{"change spec.replicas: 1 → 3"}},
		{`apply: {mode: serverSide, object: ` + object + `}`, true, []string{"change data.k: \"old\" → \"v\""}},
		{`apply: {mode: serverSide, object: ` + object + `}`, false, nil},
		{`apply: {object: ` + object + `}`, false, nil},
		{`patch: {body: "{'spec': {'replicas': 1}}"}`, false, nil},
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, confirm: Sure, "+tc.action+"}")
		if tc.exists {
			d.api.put(configMapPath("cm"), configMap("cm", "u-cm", map[string]any{"k": "old", "other": "x"}))
		}
		obj := pod("web", "u1", map[string]any{"replicas": int64(1)})
		obj["status"] = map[string]any{"phase": "x"}
		p := d.preview(d.asks(obj))
		testza.AssertEqual(t, tc.want, lines(p), tc.action)
		object := ""
		if strings.HasPrefix(tc.action, "apply") && !tc.exists {
			object = "apiVersion: v1\ndata:\n  k: v\nkind: ConfigMap\nmetadata:\n  name: cm\n  namespace: default\n"
		}
		testza.AssertEqual(t, object, p.Object, tc.action)
		testza.AssertEqual(t, PreviewChecked, p.Outcome)
	}
}
