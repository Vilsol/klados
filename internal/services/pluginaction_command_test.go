package services

import (
	"context"
	"encoding/json"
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
		testza.AssertNoError(t, plugin.SetCompilationCacheDir(filepath.Join(dir, "compiled")))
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
	testza.AssertNoError(t, d.svc.ReloadPlugin("pp"))
	t.Cleanup(func() { _ = d.svc.Shutdown() })
	return d
}

// step is an action whose guest does steps to the panel's pod.
func step(id string, mutates bool, args string) string {
	return fmt.Sprintf("- {id: %s, label: Do it, command: act-do, mutates: %t, args: {%s}}\n", id, mutates, args)
}

var webPod = pod("web", "u1", nil)

func (d *door) command(id string) ActionResult {
	d.t.Helper()
	return d.click("0:"+id, d.api.get(podPath("web")))
}

// The command gets what the user saw it for, and what it answers may be shown.
func TestCommand_WhatItGetsAndGives(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(`- {id: e, label: Echo, command: act-echo, mutates: false, args: {phase: status.phase, n: "1 + 2"}, onSuccess: {toast: "${result.target.uid}@${result.target.resourceVersion} ${result.args.phase} ${string(result.args.n)} ${result.input.who} ${result.context}"}}
- {id: plain, label: Echo, command: act-echo, mutates: true, args: {}}
- {id: other, label: Echo, command: act-echo, mutates: false, target: "ref('core.v1.pods', 'default', 'db')", args: {}, onSuccess: {toast: "${result.target.uid}"}}
- {id: secret, label: Echo, command: act-echo, mutates: false, target: "ref('core.v1.secrets', 'default', 's')", args: {}}`))
	d.api.put(podPath("web"), map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "web", "namespace": "default", "uid": "u1", "resourceVersion": "7"}, "status": map[string]any{"phase": "Running"}})
	d.api.put(podPath("db"), pod("db", "u-db", nil))
	d.api.put("/api/v1/namespaces/default/secrets/s", secret("s", "u-s"))

	req := d.open("detailTab", "tab", "0:e", d.api.get(podPath("web")))
	req.Input = []byte(`{"who": "me"}`)
	res := d.run(req)
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "u1@7 Running 3 me "+d.id, res.Success.Toast)
	testza.AssertEqual(t, res, d.run(req), "the same click has the same answer")

	res = d.command("plain")
	testza.AssertEqual(t, ActionDone, res.Status, res.Message)
	testza.AssertEqual(t, "echoed", res.Success.Toast, "the plugin's message")
	testza.AssertEqual(t, "u-db", d.command("other").Success.Toast)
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
	sent := d.api.allSent()
	testza.AssertEqual(t, 1, len(sent))
	testza.AssertEqual(t, "klados-plugin-pp", sent[0].manager)
	testza.AssertEqual(t, `{"metadata":{"labels":{"a":"b"},"uid":"u1"}}`, sent[0].json())

	testza.AssertEqual(t, "Made 3 changes. The plugin says: all went well", d.command("two").Success.Toast)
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

	recent := d.svc.RecentActions("pp")
	testza.AssertEqual(t, []string{"patch pods default/web"}, recent[len(recent)-1].Changes)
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
		d.api.before = nil
		d.api.put(podPath("web"), webPod)
		gets := 0
		d.api.before = func(r *http.Request) {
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
		}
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
		arrived, release := make(chan struct{}, 10), make(chan struct{})
		var reads atomic.Int32
		var over atomic.Bool
		d.api.before = func(r *http.Request) {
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
		}
		req := d.open("detailTab", "tab", "0:a", webPod)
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
	req := d.open("detailTab", "tab", "0:a", webPod)
	res := d.run(req)
	testza.AssertEqual(t, ActionUncertain, res.Status, res.Message)
	testza.AssertEqual(t, res, d.run(req))
	testza.AssertEqual(t, 1, len(d.api.writes))
	testza.AssertNoError(t, d.svc.ReloadPlugin("pp"))
	res = d.command("b")
	testza.AssertEqual(t, ActionFailed, res.Status, res.Message)
	testza.AssertContains(t, res.Message, "nothing was changed")
}

// What klados logs of a command names what it changed, and no value.
func TestCommand_Log(t *testing.T) {
	d := newCommander(t, "pods:"+allVerbs, tabWith(step("a", true, `do: "['patch', 'delete']", body: "{'metadata': {'labels': {'a': 'hunter2'}}}"`)))
	d.api.put(podPath("web"), webPod)
	h := &recordingHandler{}
	d.svc.RunAction(logTo(h), d.open("detailTab", "tab", "0:a", webPod))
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
