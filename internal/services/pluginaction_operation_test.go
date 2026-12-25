package services

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
)

// work is an action whose plugin deletes pods, one with each step.
func work(id string, mutates bool, pods string, more ...string) string {
	return fmt.Sprintf("- {id: %s, label: Tidy up, command: work, mutates: %t, args: {pods: \"[%s]\"}%s}\n", id, mutates, pods, strings.Join(more, ""))
}

// newOperator is a commander with pods to delete.
func newOperator(t *testing.T, actions string) *door {
	t.Helper()
	d := newCommander(t, "pods:"+allVerbs, tabWith(actions))
	d.api.put(podPath("web"), webPod)
	for _, name := range []string{"a", "b", "c"} {
		d.api.put(podPath(name), pod(name, "u-"+name, nil))
	}
	return d
}

func (d *door) begin(id string) string {
	d.t.Helper()
	res := d.command(id)
	testza.AssertEqual(d.t, ActionRunning, res.Status, res.Message)
	testza.AssertNotEqual(d.t, "", res.Operation)
	return res.Operation
}

func (d *door) operation(id string) Operation {
	d.t.Helper()
	for _, op := range d.svc.Operations() {
		if op.ID == id {
			return op
		}
	}
	d.t.Fatalf("no operation %s", id)
	return Operation{}
}

// until returns the operation once it is as asked.
func (d *door) until(id string, is func(Operation) bool) Operation {
	d.t.Helper()
	for range 3000 {
		if op := d.operation(id); is(op) {
			return op
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.t.Fatalf("it did not come to that: %+v", d.operation(id))
	return Operation{}
}

func ended(op Operation) bool { return op.Status != ActionRunning }

func steps(n int) func(Operation) bool { return func(op Operation) bool { return op.Steps >= n } }

func TestOperation_GoesOnToItsEnd(t *testing.T) {
	d := newOperator(t, work("tidy", true, "'a', 'b'", ", onSuccess: {toast: \"${string(result.pods)} pods\", refresh: []}"))
	h := &recordingHandler{}
	d.svc.ctx = logTo(h)
	id := d.begin("tidy")
	op := d.operation(id)
	testza.AssertEqual(t, Operation{
		ID: id, Plugin: "pp", Title: "pp (Pod tools)", Label: "Tidy up", Context: d.id, Cluster: d.svc.clusterName(d.id), Target: op.Target, Status: ActionRunning, Started: op.Started,
		Steps: 1, Fraction: new(0.5), Message: "after a", Did: "Deleted a (pods)",
	}, op)
	testza.AssertEqual(t, "web", op.Target.Name)

	op = d.until(id, ended)
	testza.AssertEqual(t, ActionDone, op.Status)
	testza.AssertEqual(t, "Deleted 2 pods: a, b. The plugin says: 2 pods", op.Result)
	testza.AssertFalse(t, op.Ended.IsZero())
	testza.AssertEqual(t, []string{"DELETE " + podPath("a"), "DELETE " + podPath("b")}, d.api.writes)
	testza.AssertNoError(t, d.svc.CancelOperation(id), "it ended just now")
	testza.AssertEqual(t, op, d.operation(id))
	testza.AssertNotNil(t, d.svc.CancelOperation("nothing"))

	line := h.line(t, "plugin operation")
	testza.AssertEqual(t, "ok [delete pods default/a delete pods default/b]", line.attrs["result"]+" "+line.attrs["changes"])
}

// One click starts one operation, and so does its repetition.
func TestOperation_StartsOnce(t *testing.T) {
	d := newOperator(t, work("tidy", true, "'a', '-', '-', '-'"))
	req := d.agreed("tidy")
	first := d.run(req)
	testza.AssertEqual(t, ActionRunning, first.Status, first.Message)
	testza.AssertEqual(t, first, d.run(req))
	d.clock = d.clock.Add(time.Minute)
	assertRefused(t, RefusedBusy, d.command("tidy"))
	testza.AssertEqual(t, 1, len(d.svc.Operations()))
	testza.AssertNoError(t, d.svc.CancelOperation(first.Operation))
	d.until(first.Operation, ended)
	d.clock = d.clock.Add(time.Minute)
	testza.AssertNotEqual(t, first.Operation, d.begin("tidy"), "it ended, so it may be begun again")
}

func TestOperation_Cancelled(t *testing.T) {
	undo := `, undo: "[{'method': 'k8s.patch', 'req': {'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'web', 'body': {'spec': {'x': 1}}}}]"`
	d := newOperator(t, strings.Replace(work("tidy", true, "'a', '-', '-', 'b'"), "}}", undo+"}}", 1)+work("quiet", false, "'-', '-'"))
	id := d.begin("tidy")
	for range 2 {
		go func() { _ = d.svc.CancelOperation(id) }()
	}
	op := d.until(id, ended)
	testza.AssertEqual(t, ActionCancelled, op.Status)
	testza.AssertEqual(t, "Changed web (pods); deleted a (pods). It ended early: it was cancelled. The plugin says: stopped with 3 left", strings.Replace(op.Result, "Deleted a (pods); changed web (pods)", "Changed web (pods); deleted a (pods)", 1))
	testza.AssertEqual(t, []string{"DELETE " + podPath("a"), "PATCH " + podPath("web")}, d.api.writes)

	id = d.begin("quiet")
	testza.AssertNoError(t, d.svc.CancelOperation(id))
	testza.AssertTrue(t, d.operation(id).Cancelling || ended(d.operation(id)))
	testza.AssertEqual(t, "It was cancelled; nothing was changed. The plugin says: stopped with 1 left", d.until(id, ended).Result)
}

// Nothing goes out once the cluster is read-only.
func TestOperation_ReadOnly(t *testing.T) {
	d := newOperator(t, work("late", true, "'-', '-', '-', 'b'")+work("tidy", true, "'a', 'b', 'c'")+work("reads", false, "'-', '-'"))
	set := func(on bool) { d.cfg.Read(func(c *config.Config) { c.ReadOnly = on }) }
	id := d.begin("late")
	set(true)
	op := d.until(id, ended)
	testza.AssertEqual(t, ActionRefused, op.Status)
	testza.AssertEqual(t, RefusedReadOnly, op.Refusal)
	testza.AssertEqual(t, 0, len(d.api.writes))
	id = d.begin("reads")
	testza.AssertEqual(t, "The plugin says: all is done", d.until(id, ended).Result)
	set(false)

	d.clock = d.clock.Add(time.Minute)
	d.api.onWrite = func() { set(true) }
	op = d.until(d.begin("tidy"), ended)
	testza.AssertEqual(t, ActionFailed, op.Status)
	testza.AssertContains(t, op.Result, "Deleted a (pods). ")
	testza.AssertContains(t, op.Result, "is read-only")
	testza.AssertEqual(t, []string{"DELETE " + podPath("a")}, d.api.writes)
}

// A refusal in any step ends it, and a plugin that says that it changes nothing
// can do so in no step.
func TestOperation_Refused(t *testing.T) {
	d := newOperator(t, work("lies", false, "'-', 'a', 'b'"))
	op := d.until(d.begin("lies"), ended)
	testza.AssertEqual(t, ActionRefused, op.Status)
	testza.AssertEqual(t, RefusedPermission, op.Refusal)
	testza.AssertContains(t, op.Result, "mutates: false")
	testza.AssertEqual(t, 2, op.Steps)
	testza.AssertEqual(t, 0, len(d.api.writes))
}

func TestOperation_EndsWithItsPlugin(t *testing.T) {
	for name, end := range map[string]func(d *door) error{
		"disabled":     func(d *door) error { return d.svc.DisablePlugin("pp") },
		"reloaded":     func(d *door) error { return d.svc.ReloadPlugin("pp") },
		"klados quits": func(d *door) error { return d.svc.Shutdown() },
	} {
		d := newOperator(t, work("tidy", true, "'a', '-', '-', '-', '-', 'b'"))
		id := d.begin("tidy")
		testza.AssertNoError(t, end(d), name)
		op := d.operation(id)
		testza.AssertEqual(t, ActionFailed, op.Status, name)
		testza.AssertContains(t, op.Result, "Deleted a (pods). It ended early: ", name)
		testza.AssertEqual(t, []string{"DELETE " + podPath("a")}, d.api.writes, name)
	}
}

func TestOperation_Disconnected(t *testing.T) {
	d := newOperator(t, work("tidy", true, "'a', '-', '-', '-', 'b'"))
	id := d.begin("tidy")
	testza.AssertNoError(t, d.mgr.Disconnect(d.id))
	op := d.until(id, ended)
	testza.AssertEqual(t, "Deleted a (pods). It ended early: the cluster was disconnected. The plugin says: stopped with 4 left", op.Result)
	testza.AssertEqual(t, ActionFailed, op.Status)
}

// While the cluster is down no step begins, and it goes on when that is back.
func TestOperation_Outage(t *testing.T) {
	d := newOperator(t, work("tidy", true, "'a', 'b', 'c'"))
	id := d.begin("tidy")
	d.outage.Refuse()
	op := d.until(id, func(op Operation) bool { return op.Waits != "" })
	testza.AssertEqual(t, ActionRunning, op.Status)
	d.outage.Restore()
	op = d.until(id, ended)
	testza.AssertEqual(t, ActionDone, op.Status, op.Result)
	testza.AssertEqual(t, "Deleted 3 pods: a, b, c. The plugin says: all is done", op.Result)
}

func TestOperation_OfAPluginThatBreaks(t *testing.T) {
	d := newOperator(t, work("trap", true, "'a', 'trap'"))
	op := d.until(d.begin("trap"), ended)
	testza.AssertEqual(t, ActionFailed, op.Status)
	testza.AssertContains(t, op.Result, "Deleted a (pods). It ended early: plugin is degraded: plugin_action")
}

// The guest is stopped in the middle of a write, whose answer nobody hears.
func TestOperation_LostWrite(t *testing.T) {
	d := newOperator(t, work("tidy", true, "'a', 'b', 'c'"))
	d.api.hook(func(r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == podPath("b") {
			panic(http.ErrAbortHandler)
		}
	})
	op := d.until(d.begin("tidy"), ended)
	testza.AssertEqual(t, ActionUncertain, op.Status)
	testza.AssertContains(t, op.Result, "No answer came to this, which may still take effect: deleting b (pods)")
}

// Whoever clicked was told that it ended early, so no operation begins
// of it, and what its plugin does to clean up is not sent.
func TestOperation_AfterTheAnswer(t *testing.T) {
	undo := `, undo: "[{'method': 'k8s.patch', 'req': {'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'web', 'body': {'spec': {'x': 1}}}}]"`
	d := newOperator(t, strings.Replace(work("tidy", true, "'a', 'b'"), "}}", undo+"}}", 1))
	req := d.agreed("tidy")
	arrived, release := make(chan struct{}, 10), make(chan struct{})
	d.api.hook(func(r *http.Request) {
		if r.URL.Path == podPath("a") {
			arrived <- struct{}{}
			<-release
		}
	})
	got := make(chan ActionResult, 1)
	go func() { got <- d.svc.RunAction(context.Background(), req) }()
	<-arrived
	d.outage.Silence() // the plugin still waits when the click is answered
	res := <-got
	testza.AssertEqual(t, ActionFailed, res.Status, res.Message)
	close(release)
	d.outage.Restore()
	rt, _ := d.svc.runtime("pp")
	for range 2 {
		_, err := rt.Action(t.Context(), plugin.ActionCall{ID: "act-echo", Context: d.id})
		testza.AssertNoError(t, err)
	}
	testza.AssertEqual(t, 0, len(d.svc.Operations()))
	testza.AssertEqual(t, 0, len(d.api.allSent()))
}

func TestOperation_SaysNoMoreThanItMay(t *testing.T) {
	d := newOperator(t, "- {id: loud, label: Loud, command: endless, mutates: false, args: {say: \"'<b>x</b> '\", times: \"5000\"}}\n- {id: huge, label: Huge, command: endless, mutates: false, args: {say: \"'0123456789'\", times: \"200000\"}}")
	id := d.begin("loud")
	op := d.until(id, steps(2))
	testza.AssertTrue(t, len(op.Message) < 310, len(op.Message))
	testza.AssertNil(t, op.Fraction)
	testza.AssertNoError(t, d.svc.CancelOperation(id))
	d.until(id, ended)

	res := d.command("huge")
	testza.AssertEqual(t, ActionFailed, res.Status)
	testza.AssertContains(t, res.Message, plugin.ErrTooLarge.Error())
}

func TestOperation_AreFew(t *testing.T) {
	actions := ""
	for i := range 5 {
		actions += work(fmt.Sprint("n", i), false, "'-', '-', '-', '-', '-', '-', '-', '-', '-', '-'")
	}
	d := newOperator(t, actions)
	for i := range 4 {
		d.begin(fmt.Sprint("n", i))
	}
	op := d.until(d.begin("n4"), ended)
	testza.AssertEqual(t, ActionFailed, op.Status)
	testza.AssertEqual(t, "The plugin already runs 4 operations; nothing was changed. The plugin says: stopped with 9 left", op.Result)
}

func TestOperation_Log(t *testing.T) {
	d := newOperator(t, work("tidy", true, "'a', 'b'"))
	h := &recordingHandler{}
	d.svc.ctx = logTo(h)
	id := d.begin("tidy")
	d.until(id, ended)
	_ = d.svc.Shutdown()
	line := h.line(t, "plugin operation")
	testza.AssertEqual(t, id, line.attrs["operation"])
	testza.AssertEqual(t, "ok", line.attrs["result"])
	testza.AssertEqual(t, "tidy", line.attrs["action"])
	testza.AssertEqual(t, "[delete pods default/a delete pods default/b]", line.attrs["changes"])
}

func TestLeftHalfDone(t *testing.T) {
	op := func(label string, whole bool, status ActionStatus) Operation {
		return Operation{Label: label, Whole: whole, Status: status}
	}
	drain, test, was := op("Drain node-1", false, ActionRunning), op("Test shop", false, ActionRunning), op("Uninstall old", true, ActionDone)
	testza.AssertEqual(t, "", LeftHalfDone(nil))
	testza.AssertEqual(t, "", LeftHalfDone([]Operation{drain, test, was}))
	back := op("Roll back shop\n to revision 1", true, ActionRunning)
	testza.AssertEqual(t, "Roll back shop  to revision 1 is not done. The window closes, and klados gives it 10 seconds to finish. Then it is stopped, which can leave it half done.", LeftHalfDone([]Operation{drain, back, was}))
	testza.AssertEqual(t, "Roll back shop  to revision 1; Uninstall web are not done. The window closes, and klados gives them 10 seconds to finish. Then they are stopped, which can leave them half done.", LeftHalfDone([]Operation{back, op("Uninstall web", true, ActionRunning)}))
}
