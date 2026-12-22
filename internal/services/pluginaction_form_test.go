package services

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/plugin/ui"
)

const scaleForm = tab + `blocks:
  - form:
      id: f
      inputs:
        - {id: replicas, type: number, label: Replicas, min: 0, max: 10, required: true}
        - {id: pool, type: select, label: Pool, options: "spec.pools"}
        - {id: zone, type: text, label: Zone, when: "input.pool == 'big'", required: true}
        - {id: fixed, type: text, label: Fixed, default: "'as is'", disabledWhen: "true", disabledReason: Not yours}
      validate: [{rule: "input.replicas < 5 || input.pool == 'big'", message: "${input.replicas} replicas need the big pool."}]
      submit:
        label: Scale
        patch: {body: "{'spec': {'n': input.replicas, 'pool': input.pool, 'zone': input.zone, 'fixed': input.fixed}}"}
`

func scaled(pools ...any) map[string]any {
	return pod("web", "u1", map[string]any{"pools": pools})
}

// Nothing of a form runs unless all of it is in order, whatever a client sends.
func TestRunAction_ChecksTheForm(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": scaleForm})
	submit := func(input string) ActionResult {
		d.clock = d.clock.Add(1 << 30)
		req := d.open("detailTab", "tab", "0:submit:scale", scaled("small", "big"))
		req.Input = []byte(input)
		return d.run(req)
	}
	for name, c := range map[string]struct {
		input   string
		fields  []string
		message string
	}{
		"nothing sent":             {`{}`, []string{"pool", "replicas"}, ""},
		"required is missing":      {`{"replicas": null, "pool": "small"}`, []string{"replicas"}, ""},
		"past its bounds":          {`{"replicas": 11, "pool": "small"}`, []string{"replicas"}, ""},
		"another type":             {`{"replicas": "3", "pool": ["small"]}`, []string{"pool", "replicas"}, ""},
		"no option":                {`{"replicas": 3, "pool": "huge"}`, []string{"pool"}, ""},
		"a rule of the whole form": {`{"replicas": 7, "pool": "small"}`, nil, "7 replicas need the big pool."},
		"a field that came later":  {`{"replicas": 7, "pool": "big"}`, []string{"zone"}, ""},
	} {
		res := submit(c.input)
		assertRefused(t, RefusedInput, res, name)
		var got []string
		for _, id := range []string{"fixed", "pool", "replicas", "zone"} {
			if res.FieldErrors[id] != "" {
				got = append(got, id)
			}
		}
		testza.AssertEqual(t, c.fields, got, name)
		testza.AssertEqual(t, len(c.fields), len(res.FieldErrors), name)
		if c.message != "" {
			testza.AssertEqual(t, c.message, res.Message, name)
		}
	}
	testza.AssertLen(t, d.did, 0)

	// What is hidden, disabled or of no field counts for nothing.
	res := submit(`{"replicas": 3, "pool": "small", "zone": "z1", "fixed": "mine", "extra": {"a": 1}}`)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, map[string]any{"n": int64(3), "pool": "small", "zone": nil, "fixed": "as is"}, d.did[0].act.Effect.Patch.Body.(map[string]any)["spec"])
}

// A form is checked against what is, not against what its window shows.
func TestRunAction_ChecksTheFormAsItIsNow(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": scaleForm})
	req := d.open("detailTab", "tab", "0:submit:scale", scaled("small", "big"))
	req.Input = []byte(`{"replicas": 3, "pool": "small"}`)
	now := scaled("big")
	d.api.put(podPath("web"), now)
	d.update(func(b *ui.Bindings) { b.Object = now })
	res := d.run(req)
	assertRefused(t, RefusedInput, res)
	testza.AssertNotEqual(t, "", res.FieldErrors["pool"])

	// What was wrong when it was drawn, and is not any more, may go.
	req = d.open("detailTab", "tab", "0:submit:scale", scaled("big"))
	req.Input = []byte(`{"replicas": 3, "pool": "small"}`)
	now = scaled("small", "big")
	d.api.put(podPath("web"), now)
	d.update(func(b *ui.Bindings) { b.Object = now })
	res = d.run(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
}

// What is confirmed is what was typed, and is checked again.
func TestRunAction_ConfirmsWhatWasTyped(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": strings.Replace(scaleForm, "label: Scale\n", "label: Scale\n        confirm: Sure?\n", 1)})
	ask := func() ActionRequest {
		req := d.open("detailTab", "tab", "0:submit:scale", scaled("small", "big"))
		req.Input = []byte(`{"replicas": 3, "pool": "small"}`)
		res := d.run(req)
		testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
		req.Confirms = res.Confirmation.ID
		return req
	}
	req := ask()
	other := req
	other.Input = []byte(`{"replicas": 4, "pool": "small"}`)
	assertRefused(t, RefusedInvalid, d.run(other), "the same click with other values")
	other.Invocation = d.invocation()
	testza.AssertEqual(t, ActionConfirm, d.run(other).Status, "another click gets a question of its own")
	testza.AssertLen(t, d.did, 0)

	now := scaled("big")
	d.api.put(podPath("web"), now)
	d.update(func(b *ui.Bindings) { b.Object = now })
	res := d.run(req)
	assertRefused(t, RefusedInput, res)
	testza.AssertNotEqual(t, "", res.FieldErrors["pool"])
	testza.AssertLen(t, d.did, 0)
}

const keyForm = tab + `blocks:
  - form:
      id: f
      inputs:
        - {id: key, type: text, label: Key, sensitive: true, validate: [{rule: "input.key != 'bad key'", message: "Not ${input.key}."}]}
        - {id: note, type: text, label: Note}
      submit:
        label: "Save ${input.key}"
        id: a
        confirm: {title: "Save ${input.key}?", body: "${input.key} ${input.note}", preview: true}
        onSuccess: {toast: "Saved ${result.?data.?key.orValue(result.?spec.?key.orValue('-'))}"}
        `

// What is typed into a sensitive field reaches the cluster and nothing else.
func TestRunAction_SensitiveValuesShowNowhere(t *testing.T) {
	const key = "hunter2"
	for name, c := range map[string]struct {
		action  string
		status  ActionStatus
		preview string // something that the preview does say
	}{
		"a merge patch":       {`patch: {body: "{'metadata': {'labels': {'k': input.key}}, 'spec': {'key': input.key, 'code': input.key.upperAscii(), 'note': input.note}}", undo: {body: "{'metadata': {'labels': null}, 'spec': {'key': 'old', 'note': null, 'code': input.key}}"}}`, ActionDone, "spec.note"},
		"a key of a map":      {`patch: {body: "{'spec': {'keys': {input.key: 'v'}, 'note': input.note}}"}`, ActionDone, "spec.note"},
		"a json patch":        {`patch: {type: json, body: "[{'op': 'add', 'path': '/spec/key', 'value': input.key}, {'op': 'add', 'path': '/spec/note', 'value': input.note}]"}`, ActionDone, "spec.note"},
		"a json patch's path": {`patch: {type: json, body: "[{'op': 'add', 'path': '/spec/' + input.key, 'value': 1}]"}`, ActionDone, ""},
		"an object":           {`apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'made', 'namespace': 'default'}, 'data': {'key': input.key, 'note': input.note, 'len': string(size(input.key))}}"}`, ActionDone, "plain note"},
		"an object's name":    {`apply: {object: "{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': input.key, 'namespace': 'default'}}"}`, ActionRefused, ""},
		"a refusal":           {`patch: {body: "{'spec': {'key': input.key}}"}`, ActionFailed, "spec.key"},
	} {
		d := newWriterWith(t, "pods:"+allVerbs+" configmaps:"+allVerbs, map[string]string{"tab": keyForm + c.action + "\n"})
		h := &recordingHandler{}
		ctx := slox.Into(context.Background(), slog.New(h))
		if c.status == ActionFailed {
			d.api.answer = func(w sentWrite) map[string]any {
				if w.dryRun {
					return nil
				}
				return map[string]any{"kind": "Status", "status": "Failure", "code": http.StatusForbidden, "reason": "Forbidden", "message": `admission webhook "p" denied the request: ` + key + " is no key"}
			}
		}
		req := d.open("detailTab", "tab", "0:submit:a", pod("web", "u1", map[string]any{"key": "old"}))
		req.Input = []byte(`{"key": "` + key + `", "note": "plain note"}`)
		var said []any
		say := func(res ActionResult) ActionResult {
			said = append(said, res.Message, res.FieldErrors, res.Success)
			if res.Confirmation != nil {
				said = append(said, fmt.Sprintf("%+v %+v", *res.Confirmation, res.Confirmation.Target))
			}
			if res.Preview != nil {
				said = append(said, fmt.Sprintf("%+v", *res.Preview))
			}
			return res
		}
		res := say(d.svc.RunAction(ctx, req))
		if res.Status == ActionConfirm {
			req.Confirms = res.Confirmation.ID
			p := say(d.svc.PreviewAction(ctx, req))
			testza.AssertEqual(t, ActionDone, p.Status, name, p.Message)
			testza.AssertContains(t, fmt.Sprintf("%+v", *p.Preview), c.preview, name)
			res = say(d.svc.RunAction(ctx, req))
			sent := false
			for _, w := range d.api.allSent() {
				sent = sent || strings.Contains(fmt.Sprint(w.body), key)
			}
			testza.AssertTrue(t, sent, name)
		}
		testza.AssertEqual(t, c.status, res.Status, name, res.Message)
		if res.Undo != nil {
			d.clock = d.clock.Add(1 << 30)
			undo := ActionRequest{Invocation: d.invocation(), Undoes: req.Invocation, Client: req.Client}
			if res = say(d.svc.RunAction(ctx, undo)); res.Status == ActionConfirm {
				undo.Confirms = res.Confirmation.ID
				say(d.svc.PreviewAction(ctx, undo))
				res = say(d.svc.RunAction(ctx, undo))
			}
			testza.AssertEqual(t, ActionDone, res.Status, name, res.Message)
		}
		wrong := req
		wrong.Invocation, wrong.Confirms, wrong.Input = d.invocation(), "", []byte(`{"key": "bad key", "note": ""}`)
		say(d.svc.RunAction(ctx, wrong))

		recent := d.svc.RecentActions("pp")
		h.mu.Lock()
		text := fmt.Sprintf("%v\n%+v\n%v", said, recent, h.records)
		h.mu.Unlock()
		for _, no := range []string{key, strings.ToUpper(key), "bad key"} {
			testza.AssertFalse(t, strings.Contains(text, no), "%s: %s", name, text)
		}
	}
}

// A dialog opens with the params that the row on the cluster gives, after the
// question that its template wants, and its submit is of the object it opened
// for: another one of the name is not touched.
func TestRunAction_Dialogs(t *testing.T) {
	d := newDoor(t, map[string]string{"tab": tab + `views:
  all: {gvr: core.v1.pods}
dialogs:
  scale:
    title: Scale ${params.of}
    form: {inputs: [{id: count, type: number, label: Count, max: 5}]}
    submit: {label: Scale, patch: {body: "{'spec': {'n': input.count}}"}}
blocks:
  - table:
      view: all
      columns: [{label: Name, value: metadata.name}]
      rowActions: [{label: Scale, dialog: scale, params: {of: row.metadata.name}}]
  - actions: [{label: Ask, dialog: scale, params: {of: metadata.name}, confirm: "Sure?"}]
`})
	req := d.open("detailTab", "tab", "1:ask", pod("web", "u1", nil))
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	res := d.confirm(req)
	testza.AssertEqual(t, &ui.Perform{Kind: "dialog", Dialog: "scale", Params: map[string]any{"of": "web"}}, res.Perform, res.Message)
	testza.AssertEqual(t, "", res.Success.Toast)

	db := pod("db", "u-db", nil)
	d.panels.rows["0 db"] = ui.Row{Object: db, Version: 7}
	req = d.open("detailTab", "tab", "0:row:scale", pod("web", "u1", nil))
	req.Row = &ActionRow{Namespace: "default", Name: "db", UID: "u-db", Version: 7}
	res = d.run(req)
	testza.AssertEqual(t, &ui.Perform{Kind: "dialog", Dialog: "scale", Params: map[string]any{"of": "db"}}, res.Perform, res.Message)

	submit := func(uid string) ActionResult {
		req := d.open("detailTab", "tab#scale", "dialog:scale:submit:scale", pod("web", "u2", nil))
		d.panels.shown[d.revs].then.Params = map[string]any{"of": "web"}
		req.Input, req.TargetUID = []byte(`{"count": 3}`), uid
		return d.run(req)
	}
	assertRefused(t, RefusedObject, submit("u1"), "it was opened for the pod before")
	testza.AssertLen(t, d.did, 0)
	res = submit("u2")
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
}
