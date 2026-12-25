package services

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

const head11 = "schema: ui/1.1\nslot: detailTab\nid: tab\nlabel: Tab\ngvr: core.v1.pods\n"

// both suspends db, and then the object of the tab.
const both = head11 + `blocks:
  - actions:
      - id: both
        label: Both
        target: "ref('core.v1.pods', 'default', 'db')"
        patch: {body: "{'spec': {'a': 1}}", undo: {body: "{'spec': {'a': null}}"}}
        onSuccess:
          toast: One
          run:
            id: own
            label: Own
            patch: {body: "{'spec': {'b': 2}}", undo: {body: "{'spec': {'b': null}}"}}
            disabledWhen: spec.?off.orValue(false)
            disabledReason: It is off
            onSuccess: {toast: "Two of ${metadata.name}"}
      - label: Quiet
        patch: {body: "{'spec': {'a': 1}}"}
        onSuccess: {run: {label: Own, patch: {body: "{'spec': {'b': spec.?a.orValue(0)}}"}}}
      - label: Lost
        patch: {body: "{'spec': {'a': 1}}"}
        onSuccess: {run: {label: Gone, target: "ref('core.v1.pods', 'default', 'gone')", patch: {body: "{'spec': {'a': 1}}"}}}
      - label: Bad
        patch: {body: "{'spec': {'a': 1}}"}
        onSuccess: {run: {label: Harmless, delete: {}}}
`

func newChain(t *testing.T) *door {
	t.Helper()
	d := newWriterWith(t, "pods:"+allVerbs, map[string]string{"tab": both})
	d.api.put(podPath("db"), pod("db", "u-db", map[string]any{}))
	return d
}

// after is the request that the answer to req goes on with.
func (d *door) after(req ActionRequest, res ActionResult) ActionRequest {
	d.t.Helper()
	testza.AssertNotEqual(d.t, "", res.Success.Next, res.Message)
	req.After, req.Invocation, req.Action, req.Confirms = req.Invocation, d.invocation(), res.Success.Next, ""
	return req
}

func TestChain_OneQuestionForBoth(t *testing.T) {
	d := newChain(t)
	req := d.open("detailTab", "tab", "0:both", pod("web", "u1", map[string]any{}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	q := res.Confirmation
	testza.AssertEqual(t, "db", q.Target.Name)
	testza.AssertLen(t, q.Then, 1)
	testza.AssertEqual(t, []string{"web", "u1", "patch"}, []string{q.Then[0].Target.Name, q.Then[0].TargetUID, q.Then[0].Effect.Kind})
	testza.AssertFalse(t, q.Danger)

	asked := req
	asked.Confirms = q.ID
	p := d.preview(asked)
	testza.AssertEqual(t, []string{"add spec.a:  → 1"}, lines(p))
	testza.AssertEqual(t, "Pod default/db", p.Of)
	testza.AssertLen(t, p.Then, 1)
	testza.AssertEqual(t, []string{"add spec.b:  → 2"}, lines(p.Then[0]))
	testza.AssertEqual(t, "Pod default/web", p.Then[0].Of)

	res = d.confirm(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Changed db (pods). The plugin says: One", res.Success.Toast)
	testza.AssertEqual(t, []string{"u-db"}, d.api.changed, "each is a request of its own")
	next := d.after(req, res)
	res = d.run(next)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Changed web (pods). The plugin says: Two of web", res.Success.Toast)
	testza.AssertEqual(t, "", res.Success.Next)
	testza.AssertEqual(t, []string{"u-db", "u1"}, d.api.changed)
	testza.AssertEqual(t, res, d.run(next), "a retry gets the first answer")

	again := next
	again.Invocation = d.invocation()
	assertRefused(t, RefusedRevision, d.run(again), "it goes on once")
	for _, done := range []ActionRequest{next, req} {
		undo := d.undo(done)
		undone := d.run(undo)
		if undone.Status == ActionConfirm { // of another object than that of the tab
			undone = d.confirm(undo)
		}
		testza.AssertEqual(t, ActionDone, undone.Status, undone.Message)
	}
	testza.AssertEqual(t, []string{"u-db", "u1", "u1", "u-db"}, d.api.changed, "each has its undo")
}

// Nothing begins unless all of it could be done.
func TestChain_AllOrNothing(t *testing.T) {
	d := newChain(t)
	assertRefused(t, RefusedDisabled, d.run(d.open("detailTab", "tab", "0:both", pod("web", "u1", map[string]any{"off": true}))))

	req := d.open("detailTab", "tab", "0:both", pod("web", "u1", map[string]any{}))
	d.api.put(podPath("web"), pod("web", "u2", map[string]any{}))
	assertRefused(t, RefusedObject, d.run(req))
	res := d.run(d.open("detailTab", "tab", "0:lost", pod("web", "u1", map[string]any{})))
	assertRefused(t, RefusedObject, res)
	testza.AssertContains(t, res.Message, "what follows it cannot be done, so nothing was: ")

	d = newChain(t)
	req = d.open("detailTab", "tab", "0:both", pod("web", "u1", map[string]any{}))
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	d.api.put(podPath("web"), pod("web", "u2", map[string]any{}))
	assertRefused(t, RefusedObject, d.confirm(req), "what follows is held to the question, too")
	testza.AssertLen(t, d.api.changed, 0)

	step := d.open("detailTab", "tab", "0:both:then:own", pod("web", "u1", map[string]any{}))
	assertRefused(t, RefusedInvalid, d.run(step), "a step does not run by itself")
}

// Without a question the second is held to what it was at the click. When it is not
// done the user reads that the first was.
func TestChain_TheSecondFails(t *testing.T) {
	d := newChain(t)
	req := d.open("detailTab", "tab", "0:quiet", pod("web", "u1", map[string]any{}))
	res := d.run(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	res = d.run(d.after(req, res))
	assertRefused(t, RefusedChanged, res, "it would write another value now that the first was done")
	testza.AssertContains(t, res.Message, "Changed web (pods). What was to follow was not done: ")
	testza.AssertEqual(t, []string{"u1"}, d.api.changed)

	d = newChain(t)
	req = d.open("detailTab", "tab", "0:both", pod("web", "u1", map[string]any{}))
	d.run(req)
	res = d.confirm(req)
	next := d.after(req, res)
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	res = d.run(next)
	assertRefused(t, RefusedReadOnly, res)
	testza.AssertContains(t, res.Message, "Changed db (pods). What was to follow was not done: ")

	for name, change := range map[string]func(*ActionRequest){
		"another client": func(r *ActionRequest) { r.Client = "other" },
		"another action": func(r *ActionRequest) { r.Action = "0:bad:then:harmless" },
		"after nothing":  func(r *ActionRequest) { r.After = "invocation-999999" },
	} {
		other := next
		other.Invocation = d.invocation()
		change(&other)
		assertRefused(t, RefusedRevision, d.run(other), name)
	}
}

// What comes second is asked for as if it had been clicked: a delete is never behind
// a harmless label.
func TestChain_ADeleteIsSaid(t *testing.T) {
	d := newChain(t)
	req := d.open("detailTab", "tab", "0:bad", pod("web", "u1", map[string]any{}))
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertTrue(t, res.Confirmation.Danger)
	testza.AssertEqual(t, "Deletes the object, and then everything that it owns.", res.Confirmation.Then[0].Effect.Text)
	testza.AssertLen(t, d.api.changed, 0)
}

const many = `schema: ui/1.1
slot: page
id: bar
label: Bar
data: {pods: {lookupAll: {gvr: core.v1.pods}}}
blocks:
  - table:
      rows: data.pods
      rowKey: row.metadata.name
      select: multi
      columns: [{label: Name, value: row.metadata.name}]
      bulkActions:
        - label: Suspend
          target: row
          kinds: [core.v1.pods]
          patch: {body: "{'spec': {'suspend': true, 'was': row.spec.?suspend.orValue(false)}}"}
          when: "!row.spec.?hidden.orValue(false)"
          disabledWhen: row.spec.?suspend.orValue(false)
          disabledReason: "${row.metadata.name} is suspended"
          confirm: "Suspend ${total}?"
          onSuccess: {toast: "Suspended ${total}", refresh: [pods]}
        - {label: Delete, target: row, kinds: [core.v1.pods], delete: {}, confirm: "Delete ${row.metadata.name}?"}
`

func newMany(t *testing.T, objs ...map[string]any) (*door, ActionRequest) {
	t.Helper()
	d := newWriterWith(t, "pods:"+allVerbs, map[string]string{"bar": many})
	var list []any
	for _, o := range objs {
		d.api.put(podPath(meta(o, "name")), o)
		list = append(list, o)
	}
	req := d.open("page", "bar", "0:bulk:suspend", nil)
	d.update(func(b *ui.Bindings) { b.Data = map[string]ui.DataResult{"pods": {State: ui.DataReady, Value: list}} })
	d.panels.shown[d.revs].then = d.panels.shown[d.revs].now
	return d, req
}

func keys(names ...string) (out []ActionRow) {
	for _, name := range names {
		out = append(out, ActionRow{Key: name})
	}
	return out
}

// One question names every object, and what is left out with the reason; then it goes
// on as an operation, past what fails.
func TestBulk_ManyRows(t *testing.T) {
	d, req := newMany(t, pod("a", "ua", map[string]any{}), pod("b", "ub", map[string]any{"suspend": true}), pod("c", "uc", map[string]any{}), pod("d", "ud", map[string]any{}), pod("e", "ue", map[string]any{"hidden": true}))
	d.api.put(podPath("d"), pod("d", "other", map[string]any{}))
	assertRefused(t, RefusedInvalid, d.run(req), "for which rows?")
	req.Invocation, req.Rows = d.invocation(), keys("a", "b", "c", "d", "e", "gone")
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	q := res.Confirmation
	testza.AssertEqual(t, 3, q.Effect.Count, "d has the uid of another object, which the question names")
	testza.AssertEqual(t, []string{"Pod default/a", "Pod default/c", "Pod default/d"}, q.Objects)
	testza.AssertEqual(t, "Suspend 3?", q.PluginTexts.Title)
	left := map[string]string{}
	for _, l := range q.LeftOut {
		left[l.Row] = l.Why
	}
	testza.AssertEqual(t, map[string]string{"pods default/b": `it is off: "b is suspended"`, "e": "the action is not offered any more", "gone": "the row is not in the table any more"}, left)
	testza.AssertLen(t, d.api.allSent(), 0)

	d.api.put(podPath("c"), nil)
	res = d.confirm(req)
	testza.AssertEqual(t, ActionRunning, res.Status, res.Message)
	op := d.until(res.Operation, ended)
	testza.AssertEqual(t, []string{"ua", "other"}, d.api.changed)
	testza.AssertEqual(t, []any{"pp (Pod tools)", "Suspend", 2, 1.0}, []any{op.Title, op.Label, op.Steps, *op.Fraction})
	testza.AssertEqual(t, "Changed 2 pods. Not done: pods default/c: c does not exist any more", op.Result, "the user agreed to three")
	testza.AssertEqual(t, ActionFailed, op.Status)
	testza.AssertEqual(t, [][]string{{"pods"}}, d.panels.refreshed)
}

func TestBulk_GoesOnPastFailures(t *testing.T) {
	d, req := newMany(t, pod("a", "ua", map[string]any{}), pod("b", "ub", map[string]any{}), pod("c", "uc", map[string]any{}))
	req.Action, req.Rows = "0:bulk:delete", keys("a", "b", "c")
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertTrue(t, res.Confirmation.Danger)
	testza.AssertEqual(t, "Delete?", res.Confirmation.PluginTexts.Title, "a question about one row is not put for three")
	d.api.answer = func(w sentWrite) map[string]any {
		if w.path == podPath("b") {
			return apiStatus(403, "Forbidden", "no")
		}
		return nil
	}
	res = d.confirm(req)
	op := d.until(res.Operation, ended)
	testza.AssertEqual(t, ActionFailed, op.Status)
	testza.AssertContains(t, op.Result, "Deleted 2 pods. Not done: Pod default/b: ")
	testza.AssertEqual(t, []string{"ua", "uc"}, d.api.changed)
}

func TestBulk_IsChecked(t *testing.T) {
	d, req := newMany(t, pod("a", "ua", map[string]any{}), pod("b", "ub", map[string]any{"suspend": true}))
	again := func(rows []ActionRow) ActionResult {
		r := req
		r.Invocation, r.Rows = d.invocation(), rows
		return d.run(r)
	}
	tooMany := make([]ActionRow, maxBulkRows+1)
	for i := range tooMany {
		tooMany[i].Key = d.invocation()
	}
	assertRefused(t, RefusedInvalid, again(tooMany))
	assertRefused(t, RefusedInvalid, again(keys("a", "a")))
	assertRefused(t, RefusedInvalid, again([]ActionRow{{}}))
	assertRefused(t, RefusedDisabled, again(keys("b")))
	res := again(keys("b", "gone"))
	assertRefused(t, RefusedDisabled, res)
	testza.AssertContains(t, res.Message, `none of the 2 rows can be changed: it is off: "b is suspended"`, "the plugin's words are quoted")
	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	assertRefused(t, RefusedReadOnly, again(keys("a")))
	testza.AssertLen(t, d.api.allSent(), 0)
}

// Turning read-only on, or a cancel, stops what is left.
func TestBulk_Stops(t *testing.T) {
	for name, tc := range map[string]struct {
		stop func(d *door, op string)
		want ActionStatus
		says string
	}{
		"cancelled":         {func(d *door, op string) { testza.AssertNoError(d.t, d.svc.CancelOperation(op)) }, ActionCancelled, "Deleted 1 pods. Not done: the last 2 (cancelled)"},
		"the plugin is off": {func(d *door, _ string) { d.svc.registry.SetStatus("pp", "disabled", "") }, ActionFailed, "Deleted 1 pods. Not done: the last 2: plugin \"pp\" is disabled"},
		"read-only":         {func(d *door, _ string) { _ = d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }) }, ActionFailed, "; the last 1 (not tried)"},
	} {
		t.Run(name, func(t *testing.T) {
			d, req := newMany(t, pod("a", "ua", map[string]any{}), pod("b", "ub", map[string]any{}), pod("c", "uc", map[string]any{}))
			req.Action, req.Rows = "0:bulk:delete", keys("a", "b", "c")
			testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
			wrote, on := make(chan struct{}), make(chan struct{})
			d.effect("delete", func(ctx context.Context, s *PluginService, c *actionCall) (ActionOutcome, error) {
				out, err := writeTarget(ctx, s, c)
				if c.targetUID == "ua" {
					close(wrote)
					<-on
				}
				return out, err
			})
			res := d.confirm(req)
			testza.AssertEqual(t, ActionRunning, res.Status, res.Message)
			<-wrote
			tc.stop(d, res.Operation)
			close(on)
			op := d.until(res.Operation, ended)
			testza.AssertEqual(t, tc.want, op.Status, op.Result)
			testza.AssertContains(t, op.Result, tc.says)
			testza.AssertEqual(t, []string{"ua"}, d.api.changed)
		})
	}
}

// The rows of a view table are its objects, read from the cluster.
func TestBulk_ViewRows(t *testing.T) {
	d := newWriterWith(t, "pods:"+allVerbs, map[string]string{"tab": viewTab})
	for _, name := range []string{"a", "b"} {
		o := pod(name, "u"+name, map[string]any{})
		d.api.put(podPath(name), o)
		d.panels.rows["0 "+name] = ui.Row{Object: o, Version: 7}
	}
	req := d.open("detailTab", "tab", "0:bulk:kill", pod("web", "u1", nil))
	row := func(name string) ActionRow { return ActionRow{Namespace: "default", Name: name, UID: "u" + name} }
	req.Rows = []ActionRow{row("a"), row("b"), row("gone")}
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
	testza.AssertEqual(t, []string{"Pod default/a", "Pod default/b"}, res.Confirmation.Objects)
	testza.AssertEqual(t, "default/gone", res.Confirmation.LeftOut[0].Row)
	res = d.confirm(req)
	op := d.until(res.Operation, ended)
	testza.AssertEqual(t, "Deleted 2 pods", op.Result)
	testza.AssertEqual(t, []string{"ua", "ub"}, d.api.changed)
}

// What was not done is not said of ten objects alone when there are more.
func TestBulk_SaysHowManyMoreFailed(t *testing.T) {
	var objs []map[string]any
	var names []string
	for i := range 13 {
		names = append(names, fmt.Sprintf("p%02d", i))
		objs = append(objs, pod(names[i], "u"+names[i], map[string]any{}))
	}
	d, req := newMany(t, objs...)
	d.api.answer = func(w sentWrite) map[string]any {
		if w.path == podPath("p00") {
			return nil
		}
		return apiStatus(403, "Forbidden", "no")
	}
	req.Action, req.Rows = "0:bulk:delete", keys(names...)
	testza.AssertEqual(t, ActionConfirm, d.run(req).Status)
	op := d.until(d.confirm(req).Operation, ended)
	testza.AssertContains(t, op.Result, "Deleted 1 pods. Not done: Pod default/p01: ")
	testza.AssertContains(t, op.Result, "Pod default/p10: ")
	testza.AssertTrue(t, strings.HasSuffix(op.Result, "; and 2 more"), op.Result)
}

const parts = `schema: ui/1.1
slot: detailTab
id: tab
label: Tab
gvr: core.v1.pods
blocks:
  - table:
      rows: "spec.parts.map(p, {'name': p})"
      rowKey: row.name
      select: multi
      columns: [{label: Name, value: row.name}]
      bulkActions:
        - {label: Remove, target: "ref('core.v1.pods', metadata.namespace, metadata.name)", patch: {body: "{'spec': {'parts': spec.parts.filter(p, p != row.name)}}"}}
        - {label: Forget, target: "ref('core.v1.pods', metadata.namespace, metadata.name)", patch: {body: "{'spec': {row.name: null}}"}}
        - {label: Take, target: "ref('core.v1.pods', metadata.namespace, metadata.name)", patch: {type: json, body: "[{'op': 'remove', 'path': '/spec/parts/0'}]"}}
`

// Rows may be parts of one object. What is done to it for one was made from what it was
// before the others, so nothing is written over that another row wrote.
func TestBulk_RowsOfOneObject(t *testing.T) {
	d := newWriterWith(t, "pods:"+allVerbs, map[string]string{"tab": parts})
	ask := func(action string) (ActionRequest, *ActionConfirmation) {
		t.Helper()
		req := d.open("detailTab", "tab", action, pod("web", "u1", map[string]any{"parts": []any{"a", "b", "c"}, "a": "1", "b": "2"}))
		req.Rows = keys("a", "b")
		res := d.run(req)
		testza.AssertEqual(t, ActionConfirm, res.Status, res.Message)
		return req, res.Confirmation
	}
	for _, action := range []string{"0:bulk:remove", "0:bulk:take"} {
		_, q := ask(action)
		testza.AssertEqual(t, 1, q.Effect.Count, action)
		testza.AssertEqual(t, "web", q.Target.Name)
		testza.AssertEqual(t, []ConfirmLeave{{Row: "b", Why: "another selected row changes the same of Pod default/web"}}, q.LeftOut)
	}

	req, q := ask("0:bulk:forget")
	testza.AssertLen(t, q.LeftOut, 0)
	testza.AssertEqual(t, 1, q.Effect.Count, "it is one object")
	testza.AssertEqual(t, "web", q.Target.Name)
	op := d.until(d.confirm(req).Operation, ended)
	testza.AssertEqual(t, "Changed 1 pods", op.Result)
	testza.AssertEqual(t, []string{"u1", "u1"}, d.api.changed)
}
