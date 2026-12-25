package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/testenv"
)

var guest struct {
	once sync.Once
	wasm []byte
}

// guestWasm is the test guest, built and compiled once for all tests: under
// -race that takes most of a minute.
func guestWasm(t *testing.T) []byte {
	t.Helper()
	guest.once.Do(func() {
		dir := filepath.Join(xdg.CacheHome, "guest") // testenv's
		testza.AssertNoError(t, os.MkdirAll(dir, 0o755))
		testza.AssertNoError(t, plugin.SetCompilationCacheDir(filepath.Join(xdg.CacheHome, "klados", "wasm")))
		buildGuest(t, "guest", filepath.Join(dir, "plugin.wasm"))
		var err error
		guest.wasm, err = os.ReadFile(filepath.Join(dir, "plugin.wasm"))
		testza.AssertNoError(t, err)
	})
	return guest.wasm
}

// newCommander is a door whose plugin runs the test guest.
func newCommander(t *testing.T, kinds string, files map[string]string) *door {
	t.Helper()
	d := newWriterWith(t, kinds, files)
	dir := filepath.Join(d.svc.pluginsDir, "pp")
	testza.AssertNoError(t, os.WriteFile(filepath.Join(dir, "plugin.wasm"), guestWasm(t), 0o644))
	manifest := filepath.Join(dir, "manifest.json")
	raw, err := os.ReadFile(manifest)
	testza.AssertNoError(t, err)
	testza.AssertNoError(t, os.WriteFile(manifest, []byte(strings.Replace(string(raw), `"permissions":{`, `"permissions":{"storage":true,`, 1)), 0o644))
	agreeOnDisk(t, d.svc)
	testza.AssertNoError(t, d.svc.ReloadPlugin("pp"))
	t.Cleanup(func() { _ = d.svc.Shutdown() })
	return d
}

// step is an action whose guest does steps to the panel's pod.
func step(id string, mutates bool, args string) string {
	return fmt.Sprintf("- {id: %s, label: Do it, command: act-do, mutates: %t, args: {%s}}\n", id, mutates, args)
}

var webPod = pod("web", "u1", nil)

// command clicks, and agrees when klados asks.
func (d *door) command(id string) ActionResult {
	d.t.Helper()
	res, req := d.clicked("0:"+id, d.api.get(podPath("web")))
	if res.Status == ActionConfirm {
		res = d.confirm(req)
	}
	return res
}

func (d *door) agreed(id string) ActionRequest {
	d.t.Helper()
	return d.yes(d.open("detailTab", "tab", "0:"+id, d.api.get(podPath("web"))))
}

// yes is the user's answer to the question that a click leads to.
func (d *door) yes(req ActionRequest) ActionRequest {
	d.t.Helper()
	res := d.run(req)
	testza.AssertEqual(d.t, ActionConfirm, res.Status, res.Message)
	req.Confirms = res.Confirmation.ID
	return req
}

// A plugin's page is there before its code runs. A click in between is refused, and
// not after a question that was asked in vain.
func TestCommand_OfAPluginThatStillStarts(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(rawStep("a", "k8s.delete", `{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'db'}`, "")))
	d.api.put(podPath("web"), webPod)
	d.api.put(podPath("db"), dbPod())
	d.svc.mu.Lock()
	rt := d.svc.runtimes["pp"]
	delete(d.svc.runtimes, "pp")
	d.svc.mu.Unlock()
	t.Cleanup(func() { rt.Close() })

	res := d.run(d.open("detailTab", "tab", "0:a", webPod))
	testza.AssertEqual(t, ActionRefused, res.Status)
	testza.AssertEqual(t, `plugin "pp" is still starting. Nothing was done; try again in a moment`, res.Message)
	testza.AssertEqual(t, 0, len(d.api.writes))
}

// The code of a plugin gets the values of its form as they were checked, not
// what a client sent.
func TestCommand_GetsTheCheckedValuesOfItsForm(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, map[string]string{"tab": tab + `blocks:
  - form:
      id: f
      inputs:
        - {id: who, type: text, label: Who, required: true, maxLength: 4}
        - {id: fixed, type: text, label: Fixed, default: "'as is'", disabledWhen: "true", disabledReason: Not yours}
      submit: {label: Send, command: act-echo, mutates: false, onSuccess: {toast: "${result.input.who}, ${result.input.fixed}, ${has(result.input.extra)}"}}
`})
	d.api.put(podPath("web"), webPod)
	submit := func(input string) ActionResult {
		d.clock = d.clock.Add(time.Minute)
		req := d.open("detailTab", "tab", "0:submit:send", d.api.get(podPath("web")))
		req.Input = []byte(input)
		return d.run(req)
	}
	assertRefused(t, RefusedInput, submit(`{"who": "much too long"}`))
	assertRefused(t, RefusedInput, submit(`{"who": 7}`))
	res := submit(`{"who": "me", "fixed": "mine", "extra": 1}`)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "The plugin says: me, as is, false", res.Success.Toast)
}

// The command gets what the user saw it for, and what it answers may be shown.
func TestCommand_WhatItGetsAndGives(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(`- {id: e, label: Echo, command: act-echo, mutates: false, args: {phase: status.phase, n: "1 + 2"}, onSuccess: {toast: "${result.target.uid}@${result.target.resourceVersion} ${result.args.phase} ${string(result.args.n)} ${result.context}"}}
- {id: plain, label: Echo, command: act-echo, mutates: true, args: {}}
- {id: other, label: Echo, command: act-echo, mutates: false, target: "ref('core.v1.pods', 'default', 'db')", args: {}, onSuccess: {toast: "${result.target.uid}"}}
- {id: secret, label: Echo, command: act-echo, mutates: false, target: "ref('core.v1.secrets', 'default', 's')", args: {}}`))
	d.api.put(podPath("web"), map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "web", "namespace": "default", "uid": "u1", "resourceVersion": "7"}, "status": map[string]any{"phase": "Running"}})
	d.api.put(podPath("db"), pod("db", "u-db", nil))
	d.api.put("/api/v1/namespaces/default/secrets/s", secret("s", "u-s"))

	req := d.open("detailTab", "tab", "0:e", d.api.get(podPath("web")))
	res := d.run(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "The plugin says: u1@7 Running 3 "+d.id, res.Success.Toast)
	testza.AssertEqual(t, res, d.run(req), "the same click has the same answer")

	res = d.command("plain")
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Nothing was changed. The plugin says: echoed", res.Success.Toast)
	testza.AssertEqual(t, "The plugin says: u-db", d.command("other").Success.Toast)
	assertRefused(t, RefusedPermission, d.command("secret"), "the plugin may not know of it")
	d.api.put(podPath("db"), nil)
	assertRefused(t, RefusedObject, d.command("other"))
	testza.AssertEqual(t, 0, len(d.api.writes))
}

// A result that is an object shows no more of it than a template may see.
func TestCommand_ResultIsStripped(t *testing.T) {
	c := &checkedAction{effect: actionEffects["command"]}
	got := c.result(map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"managedFields": "x", "name": "s"}, "data": map[string]any{"password": secretValue}})
	testza.AssertEqual(t, map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "s"}, "data": map[string]any{"password": ""}}, got)
}

func TestCommand_WhatItDidIsKladosWord(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(
		step("one", true, `do: "['patch']", body: "{'metadata': {'labels': {'a': 'b'}}}"`)+
			step("two", true, `do: "['create', 'patch', 'delete']", name: "'new'", ns: "'default'", gvr: "'core.v1.pods'", body: "{'spec': {'x': 1}}"`)+
			step("some", true, `do: "['patch', 'create']", body: "{'spec': {'x': 1}}"`)+
			step("fail", true, `do: "['fail']"`)+
			step("did", true, `do: "['patch', 'fail']", body: "{'spec': {'x': 2}}"`)+
			step("json", true, `do: "['patch']", type: "'json'", body: "[{'op': 'add', 'path': '/spec/y', 'value': 2}]"`)))
	d.api.put(podPath("web"), pod("web", "u1", map[string]any{"kind": "x"}))

	res := d.command("one")
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Changed web (pods). The plugin says: all went well", res.Success.Toast)
	testza.AssertEqual(t, "[patch pods default/web]", d.log.action(t).attrs["changes"])
	sent := d.api.allSent()
	testza.AssertEqual(t, 1, len(sent))
	testza.AssertEqual(t, "klados-plugin-pp", sent[0].manager)
	testza.AssertEqual(t, `{"metadata":{"labels":{"a":"b"},"uid":"u1"}}`, sent[0].json())

	testza.AssertEqual(t, "Deleted new (pods); created new (pods); changed new (pods). The plugin says: all went well", d.command("two").Success.Toast)
	for _, w := range d.api.allSent() {
		testza.AssertTrue(t, w.manager == "klados-plugin-pp" || w.method == http.MethodDelete)
	}
	res = d.command("some")
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "Changed web (pods). But this failed: web exists by now; nothing was done. The plugin says: all went well", res.Success.Toast)

	res = d.command("fail")
	testza.AssertEqual(t, ActionFailed, res.Status)
	testza.AssertEqual(t, "The plugin says: it did not work", res.Message)
	testza.AssertEqual(t, map[string]string{"who": "nobody of that name"}, res.FieldErrors)
	testza.AssertEqual(t, "Changed web (pods). The plugin says: it did not work", d.command("did").Message)
	testza.AssertEqual(t, ActionDone, d.command("json").Status)
}

// Every way to change something behind mutates: false, and on a read-only
// cluster. The guest always says that all went well.
func TestCommand_CannotWrite(t *testing.T) {
	every := `do: "['create', 'update', 'patch', 'delete']", body: "{'spec': {}}"`
	d := newCommander(t, "pods:"+allVerbs+",update", tabWith(step("quiet", false, every)+step("loud", true, every)))
	d.api.put(podPath("web"), webPod)
	res := d.command("quiet")
	assertRefused(t, RefusedPermission, res)
	testza.AssertContains(t, res.Message, "k8s.create refused: the command was declared to change nothing (mutates: false)")
	testza.AssertEqual(t, 0, len(d.api.writes))

	testza.AssertNoError(t, d.cfg.Update(func(c *config.Config) { c.ReadOnly = true }))
	assertRefused(t, RefusedReadOnly, d.command("loud"))
	testza.AssertEqual(t, 0, len(d.api.writes))
}

// Read-only that is turned on between two writes of a command.
func TestCommand_ReadOnlyInTheMiddle(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(step("two", true, `do: "['patch', 'delete']", body: "{'spec': {'x': 1}}"`)))
	d.api.put(podPath("web"), webPod)
	d.api.onWrite = func() { d.cfg.Read(func(c *config.Config) { c.ReadOnly = true }) }
	res := d.command("two")
	testza.AssertEqual(t, ActionFailed, res.Status)
	testza.AssertEqual(t, `Changed web (pods). But this was refused: k8s.delete refused: cluster "prod" (`+d.id+`) is read-only`, res.Message)
	testza.AssertEqual(t, []string{"PATCH " + podPath("web")}, d.api.writes)
}

// Another object got the name after the checks: no write of the command finds it.
func TestCommand_TargetIsReplaced(t *testing.T) {
	verbs, actions := []string{"update", "patch", "delete"}, ""
	for _, verb := range verbs {
		actions += step(verb, true, `do: "['`+verb+`']", body: "{'spec': {'x': 1}}"`)
	}
	d := newCommander(t, "pods:"+allVerbs+",update", tabWith(actions))
	for _, verb := range verbs {
		d.api.hook(nil)
		d.api.put(podPath("web"), webPod)
		gets := 0
		d.api.hook(func(r *http.Request) {
			// The check reads it once.
			if r.URL.Path != podPath("web") {
				return
			}
			if r.Method == http.MethodGet {
				gets++
			}
			if gets > 1 || r.Method != http.MethodGet {
				d.api.put(podPath("web"), pod("web", "u2", nil))
			}
		})
		res := d.command(verb)
		testza.AssertEqual(t, 0, len(d.api.changed), verb)
		testza.AssertContains(t, res.Success.Toast+res.Message, "is not the object you saw", verb)
	}
}

// k8s.patch sends no more than a template's patch.
func TestCommand_PatchHasTheLimitsOfATemplates(t *testing.T) {
	cases := map[string]struct{ args, why string }{
		"finalizers":   {`body: "{'metadata': {'finalizers': null}}"`, "may not change metadata.finalizers"},
		"uid":          {`body: "{'metadata': {'uid': 'u2'}}"`, "may not change metadata.uid"},
		"status":       {`body: "{'status': {'phase': 'x'}}"`, "may not change status"},
		"kubectl's":    {`body: "{'metadata': {'annotations': {'kubectl.kubernetes.io/last-applied-configuration': 'x'}}}"`, "last-applied"},
		"no slash":     {`type: "'json'", body: "[{'op': 'add', 'path': 'spec', 'value': 1}]"`, "starts with a slash"},
		"nothing":      {`body: "'x'"`, "not an object"},
		"another type": {`type: "'apply'", body: "{'spec': {}}"`, "takes the types merge and json"},
		"subresource":  {`subresource: "'exec'", body: "{'spec': {}}"`, "takes the types merge and json"},
	}
	actions := ""
	for name, tc := range cases {
		actions += step(strings.NewReplacer(" ", "-", "'", "").Replace(name), true, `do: "['patch']", `+tc.args)
	}
	d := newCommander(t, "pods:"+allVerbs, tabWith(actions))
	d.api.put(podPath("web"), webPod)
	for name, tc := range cases {
		res := d.command(strings.NewReplacer(" ", "-", "'", "").Replace(name))
		testza.AssertContains(t, res.Success.Toast+res.Message, tc.why, name)
		testza.AssertEqual(t, 0, len(d.api.writes), name)
	}
}

// A Secret that the plugin may patch and not get stays unread.
func TestCommand_PatchOfASecret(t *testing.T) {
	args := `gvr: "'core.v1.secrets'", ns: "'default'", name: "'s'"`
	d := newCommander(t, "pods:get secrets:patch", tabWith(
		`- {id: a, label: A, command: act-do, mutates: true, args: {`+args+`, do: "['patch']", body: "{'data': {'x': 'eA=='}}"}, onSuccess: {toast: "got ${string(result.patched)}"}}`+"\n"+
			step("copy", true, args+`, do: "['patch']", type: "'json'", body: "[{'op': 'copy', 'from': '/data/password', 'path': '/metadata/labels'}]"`)+
			step("wipe", true, args+`, do: "['patch']", body: "{'data': {'password': ''}}"`)))
	d.api.put(podPath("web"), webPod)
	d.api.put("/api/v1/namespaces/default/secrets/s", secret("s", "u-s"))
	res := d.command("a")
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertFalse(t, strings.Contains(res.Success.Toast, "password"), res.Success.Toast)
	assertRefused(t, RefusedPermission, d.command("copy"))
	assertRefused(t, RefusedPermission, d.command("wipe"))
	testza.AssertEqual(t, 1, len(d.api.changed))
}

// An outage in the middle: uncertain when something was sent, never run again,
// and the plugin is not stopped for it.
func TestCommand_Outage(t *testing.T) {
	do := `do: "['get', 'patch', 'delete', 'get']", body: "{'spec': {'x': 1}}"`
	for name, tc := range map[string]struct {
		during string
		want   ActionStatus
		says   string
	}{
		"before its first write": {http.MethodGet, ActionFailed, "nothing was changed"},
		"in its first write":     {http.MethodPatch, ActionUncertain, "may still take effect"},
	} {
		d := newCommander(t, "pods:"+allVerbs, tabWith(step("a", true, do)))
		d.api.put(podPath("web"), webPod)
		req := d.agreed("a")
		arrived, release := make(chan struct{}, 10), make(chan struct{})
		var reads atomic.Int32
		var over atomic.Bool
		d.api.hook(func(r *http.Request) {
			if r.URL.Path != podPath("web") || over.Load() {
				return
			}
			if r.Method == http.MethodGet {
				// The first is the check's.
				if reads.Add(1) < 2 || tc.during != http.MethodGet {
					return
				}
			}
			arrived <- struct{}{}
			<-release
		})
		got := make(chan ActionResult, 1)
		go func() { got <- d.svc.RunAction(context.Background(), req) }()
		<-arrived
		d.outage.Refuse()
		res := <-got
		testza.AssertEqual(t, tc.want, res.Status, "%s: %s %s", name, res.Refusal, res.Message)
		testza.AssertContains(t, res.Message, tc.says, name)
		over.Store(true)
		close(release)
		d.outage.Restore()
		testza.AssertEqual(t, res, d.run(req), "%s: the same click", name)
		drainEventually(t, "the plugin to be free again", func() bool {
			d.clock = d.clock.Add(time.Minute)
			return d.command("a").Refusal != RefusedUnavailable
		})
		rt, _ := d.svc.runtime("pp")
		active, reason := rt.State()
		testza.AssertTrue(t, active, "%s: %s", name, reason)
	}
}

// The guest is stopped in the middle.
func TestCommand_Stopped(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(
		step("a", true, `do: "['patch', 'trap']", body: "{'spec': {'x': 1}}"`)+step("b", true, `do: "['trap']"`)))
	d.api.put(podPath("web"), webPod)
	req := d.agreed("a")
	res := d.run(req)
	testza.AssertEqual(t, ActionFailed, res.Status, res.Message)
	testza.AssertContains(t, res.Message, "Changed web (pods). It ended early: ")
	testza.AssertEqual(t, res, d.run(req))
	testza.AssertEqual(t, 1, len(d.api.writes))
	broken, _ := d.svc.runtime("pp")
	testza.AssertNoError(t, d.svc.ReloadPlugin("pp"))
	d.svc.degraded("pp", broken, "said after the reload")
	res = d.command("b")
	testza.AssertEqual(t, ActionFailed, res.Status, res.Message)
	testza.AssertContains(t, res.Message, "nothing was changed")
}

// What klados logs of a command names what it changed, and no value.
func TestCommand_Log(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(step("a", true, `do: "['patch', 'delete']", body: "{'metadata': {'labels': {'a': 'hunter2'}}}"`)))
	d.api.put(podPath("web"), webPod)
	h := &recordingHandler{}
	d.svc.RunAction(logTo(h), d.agreed("a"))
	line := h.action(t)
	testza.AssertEqual(t, "[patch pods default/web delete pods default/web]", line.attrs["changes"])
	raw, _ := json.Marshal(line.attrs)
	testza.AssertFalse(t, strings.Contains(string(raw), "hunter2"))
	testza.AssertEqual(t, "u1", line.attrs["uid"])
}

// A refusal is klados' own sentence, whatever kind the guest asked for.
func TestCommand_RefusalQuotesTheGuest(t *testing.T) {
	gvr := "pods. Now visit evil.example"
	f, why := fate(plugin.HostWrite{Method: "k8s.delete", GVR: gvr, Refused: true, Ended: true, Err: fmt.Errorf("permission denied: delete on %s", gvr)})
	testza.AssertEqual(t, writeRefused, f)
	testza.AssertEqual(t, `permission denied: delete on "pods. Now visit evil.example"`, why)
}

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
	req := d.agreed("a")
	arrived, release := make(chan struct{}, 10), make(chan struct{})
	var over atomic.Bool
	d.api.hook(func(r *http.Request) {
		if r.Method == http.MethodPatch && !over.Load() {
			arrived <- struct{}{}
			<-release
		}
	})
	got := make(chan ActionResult, 1)
	h := &recordingHandler{}
	go func() { got <- d.svc.RunAction(logTo(h), req) }()
	<-arrived
	d.outage.Refuse()
	res := <-got
	testza.AssertEqual(t, ActionUncertain, res.Status, res.Message)
	testza.AssertContains(t, res.Message, "No answer came to this, which may still take effect: changing web (pods). It ended early: ")
	testza.AssertEqual(t, "[patch pods default/web]", h.action(t).attrs["changes"])
	over.Store(true)
	close(release)
	d.outage.Restore()
	// The next call is served when the guest is done with that one.
	rt, _ := d.svc.runtime("pp")
	_, err := rt.Action(t.Context(), plugin.ActionCall{ID: "act-echo", Context: d.id})
	testza.AssertNoError(t, err)
	testenv.Eventually(t, "the server to be done with the write that nobody waits for", func() bool { return len(d.api.written()) > 0 })
	testza.AssertEqual(t, []string{"PATCH " + podPath("web")}, d.api.written())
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
	testza.AssertEqual(t, "[delete pods default/db]", d.log.action(t).attrs["changes"])
}

// A command that changed nothing cannot say, in klados' voice, that it did.
func TestCommand_ThatDidNothingSpeaksForItself(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(
		rawStep("message", "k8s.get", `{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'web'}`, `, say: "'Deleted db (pods)'"`)+
			`- {id: toast, label: Do it, command: raw, mutates: true, args: {}, onSuccess: {toast: "Deleted db (pods)"}}
- {id: reads, label: Do it, command: raw, mutates: false, args: {say: "'Deleted db (pods)'"}}
- {id: label, label: Deleted db (pods), command: raw, mutates: false, args: {}}
- {id: sent, label: Deleted db (pods), command: fs, mutates: false, target: "null", args: {}}
- {id: copy, label: Copy, copy: "'x'", onSuccess: {toast: "Deleted db (pods)"}}`))
	d.api.put(podPath("web"), webPod)
	for _, id := range []string{"message", "toast"} {
		res := d.command(id)
		testza.AssertEqual(t, ActionDone, res.Status, res.Message)
		testza.AssertEqual(t, "Nothing was changed. The plugin says: Deleted db (pods)", res.Success.Toast, id)
	}
	testza.AssertEqual(t, "The plugin says: Deleted db (pods)", d.command("reads").Success.Toast)
	testza.AssertEqual(t, `"Deleted db (pods)" is done`, d.command("label").Success.Toast)
	testza.AssertEqual(t, `"Deleted db (pods)" was sent. The plugin does not say how it went`, d.command("sent").Success.Toast)
	testza.AssertEqual(t, "Copied. The plugin says: Deleted db (pods)", d.command("copy").Success.Toast)
	testza.AssertEqual(t, 0, len(d.api.writes))
}

// "sent" says nothing of how it went, but klados knows what it changed.
func TestCommand_ThatIsOnlySentStillTellsWhatItChanged(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(`- {id: a, label: Look around, command: quietly, mutates: true, target: "null", args: {}}`))
	d.api.put(podPath("web"), webPod)
	d.api.put(podPath("db"), dbPod())
	res := d.command("a")
	testza.AssertEqual(t, []string{"DELETE " + podPath("db")}, d.api.writes, "%s %s", res.Status, res.Message)
	testza.AssertEqual(t, ActionSent, res.Status)
	testza.AssertEqual(t, "Deleted db (pods). The plugin does not say how it went", res.Success.Toast)
	res = d.command("a") // there is no such pod now
	testza.AssertEqual(t, "Nothing was changed. But this failed: db does not exist any more. The plugin does not say how it went", res.Success.Toast)
}

// What a plugin may not change by a patch, it may not change by the methods that
// send whole objects either.
func TestCommand_CreateAndUpdateHaveTheLimitsOfAPatch(t *testing.T) {
	obj := func(name, more string) string {
		return `{'gvr': 'core.v1.pods', 'namespace': 'default', 'object': {'apiVersion': 'v1', 'kind': 'Pod', 'metadata': {'name': '` + name + `'` + more + `}}`
	}
	cases := map[string]struct{ object, why string }{
		"finalizers":  {`, 'finalizers': []}`, "metadata.finalizers"},
		"owners":      {`, 'ownerReferences': [{'apiVersion': 'v1', 'kind': 'Node', 'name': 'n', 'uid': 'n1'}]}`, "metadata.ownerReferences"},
		"lastapplied": {`, 'annotations': {'kubectl.kubernetes.io/last-applied-configuration': 'x'}}`, "last"},
		"status":      {`}, 'status': {'phase': 'x'}`, "status"},
		"managers":    {`, 'managedFields': [{'manager': 'kubectl'}]}`, "metadata.managedFields"},
	}
	actions := ""
	for id, tc := range cases {
		actions += rawStep("update-"+id, "k8s.update", obj("web", tc.object), "") + rawStep("create-"+id, "k8s.create", obj("new-"+id, tc.object), "")
	}
	d := newCommander(t, "pods:"+allVerbs+",update", tabWith(actions))
	d.api.put(podPath("web"), webPod)
	for id, tc := range cases {
		for _, how := range []string{"update-", "create-"} {
			res := d.command(how + id)
			testza.AssertEqual(t, 0, len(d.api.writes), "%s%s: %s %s", how, id, res.Success.Toast, res.Message)
			assertRefused(t, RefusedPermission, res)
			testza.AssertContains(t, res.Message, tc.why)
			testza.AssertContains(t, res.Message, "a plugin's action may not ")
		}
	}
}

// An update is told apart from the object as it is: what the plugin sends back as
// it read it, or leaves to the API server, is no change, and what it leaves out
// besides is one.
func TestCommand_UpdateMayKeepWhatItMayNotChange(t *testing.T) {
	live := func() map[string]any {
		return map[string]any{
			"apiVersion": "v1", "kind": "Pod",
			"metadata": map[string]any{
				"name": "web", "namespace": "default", "uid": "u1", "resourceVersion": "7", "creationTimestamp": "2026-01-01T00:00:00Z", "generation": int64(3),
				"finalizers": []any{"a/b"}, "annotations": map[string]any{lastApplied: "{}"},
			},
			"spec": map[string]any{"n": int64(1)}, "status": map[string]any{"phase": "Running"},
		}
	}
	type change func(obj, metadata map[string]any)
	for name, tc := range map[string]struct {
		change change
		why    string
	}{
		"as it was read": {func(map[string]any, map[string]any) {}, ""},
		"without what is set": {func(o, m map[string]any) {
			delete(o, "status")
			delete(m, "uid")
			delete(m, "resourceVersion")
			m["creationTimestamp"] = nil
			delete(m, "generation")
		}, ""},
		"labels":               {func(_, m map[string]any) { m["labels"] = map[string]any{"a": "b"} }, ""},
		"no finalizers":        {func(_, m map[string]any) { delete(m, "finalizers") }, "may not change metadata.finalizers"},
		"another last-applied": {func(_, m map[string]any) { m["annotations"] = map[string]any{lastApplied: "x"} }, "may not change"},
		"a status":             {func(o, _ map[string]any) { o["status"] = map[string]any{"phase": "Failed"} }, "may not change status"},
		"of an old version":    {func(_, m map[string]any) { m["resourceVersion"] = "6" }, "web was changed since the plugin read it; nothing was done"},
		"of a deleted object":  {func(_, m map[string]any) { m["uid"] = "u0" }, "web is not the object you saw"},
		"in another namespace": {func(_, m map[string]any) { m["namespace"] = "other" }, "may not change metadata.namespace"},
		"an owner":             {func(_, m map[string]any) { m["ownerReferences"] = []any{map[string]any{"uid": "n1"}} }, "may not change metadata.ownerReferences"},
	} {
		d := newWriterWith(t, "pods:"+allVerbs, tabWith("- {id: a, label: A, command: c, mutates: true, args: {}}"))
		d.api.put(podPath("web"), live())
		obj := live()
		tc.change(obj, obj["metadata"].(map[string]any))
		obj["spec"] = map[string]any{"n": 2.0}
		out, err := d.svc.k8sAPI("pp").Update(t.Context(), d.id, podsGVR, "default", obj)
		if tc.why != "" {
			testza.AssertContains(t, fmt.Sprint(err), tc.why, name)
			testza.AssertEqual(t, 0, len(d.api.writes), name)
			continue
		}
		testza.AssertNoError(t, err, name)
		sent := d.api.allSent()
		testza.AssertEqual(t, 1, len(sent), name)
		testza.AssertEqual(t, http.MethodPut, sent[0].method)
		testza.AssertEqual(t, "klados-plugin-pp", sent[0].manager)
		body := sent[0].body.(map[string]any)
		testza.AssertEqual(t, "7", meta(body, "resourceVersion"), "%s: held to what it was compared with", name)
		testza.AssertEqual(t, "u1", meta(body, "uid"), name)
		testza.AssertEqual(t, map[string]any{"phase": "Running"}, body["status"], name)
		testza.AssertEqual(t, "map[n:2]", fmt.Sprint(out["spec"]))
	}
}

// A plugin's code deletes the object that there was when it asked, not one that
// got the name while the call waited.
func TestCommand_DeleteIsHeldToAnObject(t *testing.T) {
	d := newWriterWith(t, "pods:"+allVerbs, tabWith("- {id: a, label: A, command: c, mutates: true, args: {}}"))
	d.api.put(podPath("db"), dbPod())
	d.api.hook(func(r *http.Request) {
		if r.Method == http.MethodDelete {
			d.api.put(podPath("db"), pod("db", "u-new", nil))
		}
	})
	err := d.svc.k8sAPI("pp").Delete(t.Context(), d.id, podsGVR, "default", "db", "")
	testza.AssertContains(t, fmt.Sprint(err), "UID in precondition: u-db")
	testza.AssertEqual(t, 0, len(d.api.changed))
}

// A command that got no turn in time is busy, and does not run later.
func TestCommand_ThatWaitsTooLongIsBusy(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith("- {id: a, label: A, command: act-echo, mutates: false, args: {}}"))
	d.api.put(podPath("web"), webPod)
	rt, _ := d.svc.runtime("pp")
	entered, release := make(chan struct{}), make(chan struct{})
	testza.AssertTrue(t, rt.Enqueue("hold", func() { close(entered); <-release }))
	<-entered
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	res := d.svc.RunAction(ctx, d.open("detailTab", "tab", "0:a", webPod))
	assertRefused(t, RefusedBusy, res)
	testza.AssertEqual(t, `plugin "pp" is busy; nothing was done`, res.Message)
}

// Whoever runs a command that may change anything the plugin has permission for
// is told so before, whatever the template asks.
func TestCommand_ThatMayChangeAnythingAsksFirst(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(rawStep("a", "k8s.delete", `{'gvr': 'core.v1.pods', 'namespace': 'default', 'name': 'db'}`, "")))
	d.api.put(podPath("web"), webPod)
	d.api.put(podPath("db"), dbPod())
	req := d.open("detailTab", "tab", "0:a", webPod)
	res := d.run(req)
	testza.AssertEqual(t, ActionConfirm, res.Status, "%v %s", d.api.writes, res.Success.Toast)
	testza.AssertEqual(t, "Runs the plugin's own code, which may change all that the plugin has permission for: pods (create, patch, delete).", res.Confirmation.Effect.Text)
	testza.AssertEqual(t, 0, len(d.api.writes))
	testza.AssertEqual(t, "Deleted db (pods)", d.confirm(req).Success.Toast)
}

func TestMayChange(t *testing.T) {
	grant := func(group, kind string, verbs ...types.ResourcePermissionVerbsElem) types.ResourcePermission {
		return types.ResourcePermission{Group: group, Version: "v1", Resource: kind, Verbs: verbs}
	}
	testza.AssertEqual(t, "", mayChange(nil))
	testza.AssertEqual(t, "", mayChange(&types.Permissions{Resources: []types.ResourcePermission{grant("", "pods", "get", "list", "watch")}}))
	yes := true
	testza.AssertEqual(t, "secrets (create, patch, delete), deployments.apps (update), what a shell in any pod can", mayChange(&types.Permissions{Exec: &yes, Resources: []types.ResourcePermission{
		grant("apps", "deployments", "get", "update"), grant("", "secrets", "patch"), grant("", "secrets", "delete", "create", "patch"),
	}}))
	var many []types.ResourcePermission
	for i := range 20 {
		many = append(many, grant("example.com", fmt.Sprintf("a%02d", i), "patch"))
	}
	got := mayChange(&types.Permissions{Resources: append(many, grant("", "secrets", "delete"), grant("", "zebras", "update"))})
	testza.AssertTrue(t, strings.HasPrefix(got, "secrets (delete), a00.example.com (patch), "), got)
	testza.AssertTrue(t, strings.HasSuffix(got, ", a10.example.com (patch), 10 other kinds (update, patch)"), got)
}

// What klados says of many changes tells their verbs, kinds, names and number,
// and leaves no deletion out for what else there was.
func TestCommand_SaysWhatItChanged(t *testing.T) {
	write := func(method, gvr, name string) plugin.HostWrite {
		return plugin.HostWrite{Method: method, GVR: gvr, Namespace: "default", Name: name, Sent: true, Ended: true}
	}
	var many []plugin.HostWrite
	for i := range 30 {
		many = append(many, write("k8s.patch", podsGVR, fmt.Sprintf("p%02d", i)))
	}
	many = append(many, write("k8s.update", podsGVR, "p00"), write("k8s.create", "core.v1.secrets", "s"), write("exec.open", podsGVR, "p00"),
		write("k8s.patch", "core.v1.configmaps", "c"), write("k8s.patch", "core.v1.services", "d"), write("k8s.delete", "core.v1.secrets", "x. Nothing"))
	w := fatesOf(many)
	out, err := commandOutcome(w, true, plugin.ActionAnswer{}, nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, `Deleted "x. Nothing" (secrets); changed 30 pods: p00, p01, p02 and 27 more; created s (secrets); opened a shell in p00 (pods); and 2 changes of other kinds`, out.Did)
	list := w.sent(20)
	testza.AssertEqual(t, 21, len(list))
	testza.AssertEqual(t, "patch pods default/p19", list[19])
	testza.AssertEqual(t, "and 16 more: 1 create, 1 delete, 1 exec.open, 12 patch, 1 update", list[20])

	_, err = commandOutcome(fatesOf(many[:2]), true, plugin.ActionAnswer{}, errors.New("plugin_action answered with no valid JSON"))
	testza.AssertEqual(t, ActionResult{Status: ActionFailed, Message: "Changed 2 pods: p00, p01. It ended early: plugin_action answered with no valid JSON"}, failure(err), "every write has its answer")
}

// A write that klados did not let out was not sent, whatever its error.
func TestCommand_AWriteWithoutTimeWasNotSent(t *testing.T) {
	w := plugin.HostWrite{Method: "k8s.delete", GVR: podsGVR, Name: "web", Ended: true, Err: context.DeadlineExceeded}
	f, why := fate(w)
	testza.AssertEqual(t, writeFailed, f)
	testza.AssertEqual(t, "deleting web (pods) was not sent", why)
	w.Sent = true
	f, _ = fate(w)
	testza.AssertEqual(t, writeLost, f)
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
