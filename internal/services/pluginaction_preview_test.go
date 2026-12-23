package services

import (
	"context"
	"fmt"
	"maps"
	"net/http"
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

// The API server has previewTime to answer. Then the user is told what klados
// knows by itself, however long the server goes on.
func TestPreview_DoesNotWaitForever(t *testing.T) {
	was := previewTime
	t.Cleanup(func() { previewTime = was })
	previewTime = time.Millisecond
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': {'a': 1}}"}}`)
	req := d.asks(pod("web", "u1", map[string]any{}))
	release := make(chan struct{})
	d.api.hook(func(r *http.Request) {
		if r.Method == http.MethodPatch {
			<-release
		}
	})
	p := d.preview(req)
	close(release)
	testza.AssertEqual(t, PreviewUnchecked, p.Outcome)
	testza.AssertEqual(t, []string{"add spec.a:  → 1"}, lines(p))
}

// Read-only mode that is turned on between the check and the dry run stops it.
func TestPreview_ReadOnlyInTheMiddle(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs+" x.io|widgets:"+allVerbs, `- {label: A, target: "ref('x.io.v1.widgets', 'default', 'w')", patch: {body: "{'spec': {'a': 1}}"}}`)
	d.api.put("/apis/x.io/v1/namespaces/default/widgets/w", map[string]any{"apiVersion": "x.io/v1", "kind": "Widget", "metadata": map[string]any{"name": "w", "uid": "u-w"}})
	d.api.put("/apis/apiregistration.k8s.io/v1/apiservices/v1.x.io", map[string]any{"apiVersion": "apiregistration.k8s.io/v1", "kind": "APIService"})
	req := d.asks(pod("web", "u1", nil))
	d.api.hook(func(r *http.Request) {
		if strings.Contains(r.URL.Path, "apiservices") {
			_ = d.cfg.Update(func(c *config.Config) { c.ReadOnly = true })
		}
	})
	assertRefused(t, RefusedReadOnly, d.svc.PreviewAction(context.Background(), req))
	testza.AssertEqual(t, 0, len(d.api.allSent()))
}

// A preview is of the question that was asked. When its answer would be refused,
// because the action does another thing by now, there is none.
func TestPreview_IsOfWhatWasAsked(t *testing.T) {
	const cm = "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}}"
	for action, was := range map[string]map[string]any{
		`apply: {mode: serverSide, object: "` + cm + `"}`:                                             nil,
		`target: "ref('core.v1.configmaps', 'default', 'cm')", patch: {body: "{'data': {'k': 'v'}}"}`: configMap("cm", "u-cm", nil),
		`target: "ref('core.v1.configmaps', 'default', 'cm')", patch: {ifUnchanged: true, body: "{'data': {'k': 'v'}}"}`: func() map[string]any {
			o := configMap("cm", "u-new", nil)
			o["metadata"].(map[string]any)["resourceVersion"] = "4"
			return o
		}(),
	} {
		d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, "+action+"}")
		d.api.put(configMapPath("cm"), was)
		req := d.asks(pod("web", "u1", nil))
		d.api.put(configMapPath("cm"), configMap("cm", "u-new", nil))
		assertRefused(t, RefusedChanged, d.svc.PreviewAction(context.Background(), req), action)
		testza.AssertEqual(t, 0, len(d.api.allSent()), action)
	}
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
		testza.AssertEqual(t, []string{"add data.more:  →  (hidden)", "change data.password:  →  (hidden)", "remove metadata.annotations: {\"a\":\"b\",\"" + lastApplied + "\":\"(hidden)\"} → "}, lines(p))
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

// The preview tells of all that changes, also of what klados shows to no
// template: what kubectl applied last, which decides what the next kubectl apply
// deletes, and a field of the name that klados gives to plugins' output.
func TestPreview_TellsOfWhatTemplatesDoNotSee(t *testing.T) {
	obj := pod("web", "u1", nil)
	obj["metadata"].(map[string]any)["annotations"] = map[string]any{lastApplied: "{}", "a": "b"}
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {type: json, body: "[{'op': 'add', 'path': '/metadata/annotations', 'value': {'a': 'b'}}, {'op': 'add', 'path': '/plugins', 'value': 1}]"}}`)
	testza.AssertEqual(t, []string{`remove metadata.annotations["` + lastApplied + `"]: "{}" → `, "add plugins:  → 1"}, lines(d.preview(d.asks(obj))))
}

// What a preview did not list as a change does not change either: also what was
// as the patch wants it when the user looked.
func TestPreview_HoldsWhatItSaidStays(t *testing.T) {
	for name, was := range map[string]map[string]any{
		"nothing changes":      {"suspend": true, "n": int64(1)},
		"one of the two stays": {"suspend": true, "n": int64(5)},
	} {
		d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': {'suspend': true, 'n': 1}}"}}`)
		req := d.asks(pod("web", "u1", was))
		p := d.preview(req)
		testza.AssertFalse(t, strings.Contains(strings.Join(lines(p), "\n"), "suspend"), name)
		d.api.put(podPath("web"), pod("web", "u1", map[string]any{"suspend": false, "n": was["n"]}))
		assertRefused(t, RefusedChanged, d.run(req), name)
		testza.AssertEqual(t, 0, len(d.api.changed), name)
	}
}

// A value that is only copied is held too, and an apply holds all it names.
func TestPreview_HoldsWhatItReads(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {type: json, body: "[{'op': 'copy', 'from': '/spec/a', 'path': '/spec/b'}]"}}`)
	req := d.asks(pod("web", "u1", map[string]any{"a": "x", "b": "x"}))
	testza.AssertNil(t, lines(d.preview(req)))
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"a": "y", "b": "x"}))
	assertRefused(t, RefusedChanged, d.run(req))

	for _, status := range []map[string]any{nil, apiStatus(500, "", "no")} {
		d = newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, `- {label: A, apply: {mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}, 'data': {'k': 'v', 'n': '1'}}"}}`)
		d.api.answer = func(sentWrite) map[string]any { return status }
		d.api.put(configMapPath("cm"), configMap("cm", "u-cm", map[string]any{"k": "v"}))
		req = d.asks(pod("web", "u1", nil))
		d.preview(req)
		d.api.put(configMapPath("cm"), configMap("cm", "u-cm", map[string]any{"k": "other"}))
		assertRefused(t, RefusedChanged, d.run(req))
	}
	testza.AssertEqual(t, 0, len(d.api.changed))
}

// Between klados' last look and its write the API server holds the object to
// what the preview showed: by its version.
func TestPreview_IsHeldToAtTheLastMoment(t *testing.T) {
	const cm = `{mode: serverSide, object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'cm', 'namespace': 'default'}, 'data': {'k': 'v'}}"}`
	for _, action := range []string{`patch: {body: "{'spec': {'a': 1}}"}`, `patch: {type: json, body: "[{'op': 'add', 'path': '/spec', 'value': {}}]"}`, `apply: ` + cm} {
		for _, previewed := range []bool{true, false} {
			d := newWriter(t, "pods:"+allVerbs+" configmaps:"+allVerbs, "- {label: A, confirm: Sure, "+action+"}")
			d.api.put(configMapPath("cm"), configMap("cm", "u-cm", map[string]any{"k": "old"}))
			req := d.asks(pod("web", "u1", nil))
			if previewed {
				d.preview(req)
			}
			d.api.onWrite = func() {
				for _, obj := range d.api.objects {
					obj["metadata"].(map[string]any)["resourceVersion"] = "9"
				}
			}
			res := d.run(req)
			testza.AssertEqual(t, previewed, res.Refusal == RefusedChanged, "%s: %s", action, res.Message)
			testza.AssertEqual(t, !previewed, res.Status == ActionDone, "%s: %s", action, res.Message)
		}
	}
}

// Another API server than the cluster's own may write for a dry run, so it is
// sent none, and the change is shown as klados computes it. Who serves a kind is
// asked once; who may not know gets a dry run for what is a custom resource.
func TestPreview_NoDryRunForAnotherAPIServer(t *testing.T) {
	const api, crd = "/apis/apiregistration.k8s.io/v1/apiservices/v1.x.io", "/apis/apiextensions.k8s.io/v1/customresourcedefinitions/widgets.x.io"
	const widget = "/apis/x.io/v1/namespaces/default/widgets/w"
	for name, tc := range map[string]struct {
		objects map[string]map[string]any
		want    PreviewOutcome
		reads   int
	}{
		"the cluster's own": {map[string]map[string]any{api: {"spec": map[string]any{"group": "x.io"}}}, PreviewChecked, 1},
		"another":           {map[string]map[string]any{api: {"spec": map[string]any{"service": map[string]any{"name": "s"}}}, crd: servedCRD("v1")}, PreviewUnchecked, 1},
		"a custom resource": {map[string]map[string]any{crd: servedCRD("v1")}, PreviewChecked, 4},
		"not known":         {nil, PreviewUnchecked, 4},
	} {
		d := newWriter(t, "pods:"+allVerbs+" x.io|widgets:"+allVerbs, `- {label: A, target: "ref('x.io.v1.widgets', 'default', 'w')", patch: {body: "{'spec': {'a': 1}}"}}`)
		d.api.put(widget, map[string]any{"apiVersion": "x.io/v1", "kind": "Widget", "metadata": map[string]any{"name": "w", "namespace": "default", "uid": "u-w", "resourceVersion": "1"}})
		for path, obj := range tc.objects {
			obj["apiVersion"], obj["kind"] = "x", "X"
			d.api.put(path, obj)
		}
		req := d.asks(pod("web", "u1", nil))
		for range 2 {
			p := d.preview(req)
			testza.AssertEqual(t, tc.want, p.Outcome, name)
			testza.AssertEqual(t, []string{`add spec:  → {"a":1}`}, lines(p), name)
		}
		reads := 0
		for _, c := range d.api.calls {
			if strings.HasSuffix(c, api) || strings.HasSuffix(c, crd) {
				reads++
			}
		}
		testza.AssertEqual(t, tc.reads, reads, name)
		sent := 0
		if tc.want == PreviewChecked {
			sent = 2
		}
		testza.AssertEqual(t, sent, len(d.api.allSent()), name)
		testza.AssertEqual(t, ActionDone, d.run(req).Status, name)
	}
}

// Without a dry run the preview says what the action does: all of it.
func TestPreview_WithoutADryRunListsEveryOperation(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {type: json, body: "[{'op': 'add', 'path': '/spec/a', 'value': 1}, {'op': 'copy', 'from': '/spec/evil', 'path': '/spec/image'}, {'op': 'move', 'from': '/spec/keep', 'path': '/spec/gone'}]"}}`)
	d.api.answer = func(w sentWrite) map[string]any {
		return apiStatus(400, "BadRequest", `admission webhook "x" does not support dry run`)
	}
	p := d.preview(d.asks(pod("web", "u1", map[string]any{"evil": "x", "keep": "y", "image": "good"})))
	testza.AssertEqual(t, PreviewUnchecked, p.Outcome)
	testza.AssertEqual(t, []string{"add spec.a:  → 1", `add spec.gone:  → "y"`, `change spec.image: "good" → "x"`, `remove spec.keep: "y" → `}, lines(p))
}

// What a client asks for at a time is bounded.
func TestPreview_FewAtATime(t *testing.T) {
	d := newWriter(t, "pods:"+allVerbs, confirmed+`patch: {body: "{'spec': {'a': 1}}"}}`)
	req := d.asks(pod("web", "u1", nil))
	got, release := make(chan struct{}, maxPreviews+1), make(chan struct{})
	d.api.hook(func(r *http.Request) {
		if r.Method == http.MethodPatch {
			got <- struct{}{}
			<-release
		}
	})
	answers := make(chan ActionResult, maxPreviews)
	for range maxPreviews {
		go func() { answers <- d.svc.PreviewAction(context.Background(), req) }()
	}
	for range maxPreviews {
		<-got
	}
	assertRefused(t, RefusedBusy, d.svc.PreviewAction(context.Background(), req))
	close(release)
	for range maxPreviews {
		testza.AssertEqual(t, PreviewChecked, (<-answers).Preview.Outcome)
	}
	testza.AssertEqual(t, PreviewChecked, d.preview(req).Outcome)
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
