package services

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

// rawStep is an action whose guest makes a host call as it is written.
func rawStep(id, method, req, more string) string {
	return fmt.Sprintf(`- {id: %s, label: Do it, command: raw, mutates: true, args: {calls: "[{'method': '%s', 'req': %s}]"%s}}`+"\n", id, method, req, more)
}

func dbPod() map[string]any { return pod("db", "u-db", nil) }

// An outage in the middle of a write answers "uncertain" for what was sent.
// Nothing more may be sent after that answer, also when the cluster is back
// before the guest is done.
func TestCommand_SendsNothingAfterItsAnswer(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(step("a", true, `do: "['patch', 'delete']", body: "{'spec': {'x': 1}}"`)))
	d.api.put(podPath("web"), webPod)
	arrived, release := make(chan struct{}, 10), make(chan struct{})
	var over atomic.Bool
	d.api.before = func(r *http.Request) {
		if r.Method == http.MethodPatch && !over.Load() {
			arrived <- struct{}{}
			<-release
		}
	}
	req := d.open("detailTab", "tab", "0:a", webPod)
	got := make(chan ActionResult, 1)
	go func() { got <- d.svc.RunAction(context.Background(), req) }()
	<-arrived
	d.outage.Refuse()
	res := <-got
	testza.AssertEqual(t, ActionUncertain, res.Status, res.Message)
	over.Store(true)
	close(release)
	d.outage.Restore()
	time.Sleep(2 * time.Second)
	d.api.mu.Lock()
	defer d.api.mu.Unlock()
	testza.AssertFalse(t, slices.Contains(d.api.writes, "DELETE "+podPath("web")), "LOG %v after %q", d.api.writes, res.Message)
}

// What klados says of a change is what it sent.
func TestCommand_NamesTheObjectItChanged(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(rawStep("a", "k8s.delete",
		`{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'db', 'object': {'metadata': {'name': 'old-cache'}}}`, "")))
	d.api.put(podPath("web"), webPod)
	d.api.put(podPath("db"), dbPod())
	res := d.command("a")
	testza.AssertEqual(t, []string{"DELETE " + podPath("db")}, d.api.writes)
	testza.AssertEqual(t, "Deleted db (pods)", res.Success.Toast)
	testza.AssertEqual(t, []string{"delete pods default/db"}, d.svc.RecentActions("pp")[0].Changes)
}

// A command that changed nothing cannot say, in klados' voice, that it did.
func TestCommand_ThatDidNothingSpeaksForItself(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(
		rawStep("message", "k8s.get", `{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'web'}`, `, say: "'Deleted db (pods)'"`)+
			`- {id: toast, label: Do it, command: raw, mutates: true, args: {}, onSuccess: {toast: "Deleted db (pods)"}}`))
	d.api.put(podPath("web"), webPod)
	for _, id := range []string{"message", "toast"} {
		res := d.command(id)
		testza.AssertEqual(t, ActionDone, res.Status, res.Message)
		testza.AssertNotEqual(t, "Deleted db (pods)", res.Success.Toast, id)
	}
	testza.AssertEqual(t, 0, len(d.api.writes))
}

// "sent" says nothing of how it went, but klados knows what it changed.
func TestCommand_ThatIsOnlySentStillTellsWhatItChanged(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(`- {id: a, label: Look around, command: quietly, mutates: true, target: "null", args: {}}`))
	d.api.put(podPath("web"), webPod)
	d.api.put(podPath("db"), dbPod())
	res := d.command("a")
	testza.AssertEqual(t, []string{"DELETE " + podPath("db")}, d.api.writes, "%s %s", res.Status, res.Message)
	testza.AssertContains(t, res.Success.Toast, "Deleted db (pods)")
}

// What a plugin may not write, it may not write another way either.
func TestCommand_CreateAndUpdateHaveTheLimitsOfAPatch(t *testing.T) {
	obj := func(name, more string) string {
		return `{'gvr': 'core.v1.pods', 'namespace': 'default', 'object': {'apiVersion': 'v1', 'kind': 'Pod', 'metadata': {'name': '` + name + `'` + more + `}}`
	}
	cases := map[string]string{
		"finalizers":  `, 'finalizers': []}`,
		"owners":      `, 'ownerReferences': [{'apiVersion': 'v1', 'kind': 'Node', 'name': 'n', 'uid': 'n1'}]}`,
		"lastapplied": `, 'annotations': {'kubectl.kubernetes.io/last-applied-configuration': 'x'}}`,
		"status":      `}, 'status': {'phase': 'x'}`,
	}
	actions := ""
	for id, more := range cases {
		actions += rawStep("update-"+id, "k8s.update", obj("web", more), "") + rawStep("create-"+id, "k8s.create", obj("new-"+id, more), "")
	}
	d := newCommander(t, "pods:"+allVerbs+",update", tabWith(actions))
	for id := range cases {
		for _, how := range []string{"update-", "create-"} {
			d.api.put(podPath("web"), webPod)
			d.api.mu.Lock()
			d.api.changed = nil
			d.api.mu.Unlock()
			res := d.command(how + id)
			testza.AssertEqual(t, 0, len(d.api.changed), "LOG %s%s: %s %s", how, id, res.Success.Toast, res.Message)
		}
	}
}

// Whoever runs a command that may change anything the plugin has permission for
// is told so before, whatever the template asks.
func TestCommand_ThatMayChangeAnythingAsksFirst(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(rawStep("a", "k8s.delete", `{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'db'}`, "")))
	d.api.put(podPath("web"), webPod)
	d.api.put(podPath("db"), dbPod())
	res := d.run(d.open("detailTab", "tab", "0:a", webPod))
	testza.AssertEqual(t, ActionConfirm, res.Status, "LOG %v %s", d.api.writes, res.Success.Toast)
}

// A plugin that may patch a Secret and not get it is not told what is in it.
func TestCommand_PatchDoesNotShowWhatThePluginMayNotGet(t *testing.T) {
	d := newCommander(t, "pods:get secrets:patch", tabWith(`- {id: a, label: A, command: raw, mutates: true, args: {calls: "[{'method': 'k8s.patch', 'req': {'gvr': 'core.v1.secrets', 'namespace': 'default', 'name': 's', 'body': {'data': {'x': 'eA=='}}}}]"}, onSuccess: {toast: "${result.answers[0]}"}}`))
	d.api.put(podPath("web"), webPod)
	d.api.put("/api/v1/namespaces/default/secrets/s", secret("s", "u-s"))
	testza.AssertEqual(t, `Changed s (secrets). The plugin says: {"ok":true}`, d.command("a").Success.Toast)
}

// The cluster gave up on a write, which may have been done: uncertain, however
// well the guest says that it went.
func TestCommand_ALostAnswerIsUncertain(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(step("a", true, `do: "['delete']"`)))
	d.api.put(podPath("web"), webPod)
	for _, code := range []int{http.StatusGatewayTimeout, http.StatusInternalServerError} {
		d.api.answer = func(sentWrite) map[string]any { return apiStatus(code, "", "it took too long") }
		res := d.command("a")
		testza.AssertEqual(t, ActionUncertain, res.Status, "%d: %s %s", code, res.Message, res.Success.Toast)
	}
}
