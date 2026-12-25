package shell

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// writing is a window at the pods of cluster a, which may be changed.
func writing(t *testing.T) *window {
	t.Helper()
	m := uitest.New(t, two())
	m.AllowWrites = true
	w := open(t, m)
	w.OpenCluster(w.id("a"))
	w.rows(30)
	return w
}

// named are the objects of the list with these names.
func (w *window) named(names ...string) []realtime.ObjectKey {
	keys, _, _ := w.List().src.Keys(0, 0)
	return slices.DeleteFunc(keys, func(k realtime.ObjectKey) bool { return !slices.Contains(names, k.Name) })
}

func objects(n int) []realtime.ObjectKey {
	out := make([]realtime.ObjectKey, n)
	for i := range out {
		out[i] = realtime.ObjectKey{UID: fmt.Sprint("u", i), Namespace: "ns", Name: fmt.Sprint("x", i)}
	}
	return out
}

func TestChange_WhatHasToBeTypedFirst(t *testing.T) {
	w := writing(t)
	const namespaces = "core.v1.namespaces"
	for _, tc := range []struct {
		op      services.BulkOp
		gvr     string
		n       int
		typed   string
		warning string
		tick    string
	}{
		{services.BulkDelete, synthetic.GVRPods, 1, "", "", ""},
		{services.BulkDelete, synthetic.GVRPods, 10, "", "", ""},
		{services.BulkDelete, synthetic.GVRPods, 11, "11", "Deletes 11 objects in cluster a. This cannot be undone.", ""},
		{services.BulkDelete, synthetic.GVRPods, 6000, "6000", "Deletes 6,000 objects in cluster a. This cannot be undone.", ""},
		{services.BulkDelete, namespaces, 1, "x0", "Deletes namespace x0 and everything in it: every workload, Pod, Service, Secret, ConfigMap, PersistentVolumeClaim and custom resource.", ""},
		{services.BulkDelete, namespaces, 2, "2", "Deletes these namespaces and everything in them. Deletes 2 objects in cluster a. This cannot be undone.", ""},
		{services.BulkDelete, "core.v1.nodes", 1, "x0", "Removes node x0 from the cluster. Its pods are deleted and their controllers reschedule them elsewhere; the machine keeps running.", ""},
		{services.BulkLabel, namespaces, 5000, "", "", ""},
		{services.BulkLabel, namespaces, 5001, "", "", "I understand this acts on 5,001 objects"},
	} {
		c := w.Ask(tc.op, objects(tc.n))
		c.gvr = tc.gvr
		testza.AssertEqual(t, []string{tc.typed, tc.warning, tc.tick}, []string{c.Expected(), c.Warning(), c.ToTick()}, tc)
		if tc.op == services.BulkLabel {
			testza.AssertFalse(t, c.CanRun(), "nothing to change")
			c.Pairs[0] = [2]string{" team ", "a"}
		}
		testza.AssertEqual(t, tc.typed+tc.tick == "", c.CanRun(), tc)
		c.Typed = "1"
		testza.AssertFalse(t, tc.typed != "" && c.CanRun())
		c.Typed, c.Understood = tc.typed, true
		testza.AssertTrue(t, c.CanRun(), tc)
		c.Close()
	}
}

func TestChange_WhatAKindAllows(t *testing.T) {
	labels := func(gvr string) (out []string) {
		for _, op := range Ops(gvr) {
			out = append(out, op.Label)
		}
		return out
	}
	testza.AssertEqual(t, []string{"Labels", "Annotations", "Delete"}, labels(synthetic.GVRPods))
	testza.AssertEqual(t, []string{"Restart", "Labels", "Annotations", "Delete"}, labels("apps.v1.daemonsets"))
	testza.AssertEqual(t, []string{"Restart", "Scale", "Labels", "Annotations", "Delete"}, labels(synthetic.GVRDeployments))
	for gvr, owns := range map[string]bool{
		synthetic.GVRPods: false, synthetic.GVRDeployments: true, "batch.v1.jobs": true, "networking.k8s.io.v1.ingresses": false, "acme.io.v1beta1.widgets": true,
		"acme.io.alpha1.widgets": true, "policy.vendor.io.v1.rules": true,
	} {
		testza.AssertEqual(t, owns, (&Change{Op: services.BulkDelete, gvr: gvr}).Owns(), gvr)
	}
}

func TestChange_ScaleTakesANumber(t *testing.T) {
	c := writing(t).Ask(services.BulkScale, objects(2))
	for text, ok := range map[string]bool{"0": true, " 3 ": true, "": false, "-1": false, "x": false, "1.5": false} {
		c.Replicas = text
		testza.AssertEqual(t, ok, c.CanRun(), text)
	}
}

// What is done and what was asked are the same objects, whatever the list does
// meanwhile, and each one's fate is told.
// A cluster checks the names of its own objects, and not what an aggregated API
// server sends.
func TestChange_SaysANameAsItIs(t *testing.T) {
	w := writing(t)
	c := w.Ask(services.BulkDelete, []realtime.ObjectKey{{UID: "u", Namespace: "ns", Name: "web in cluster dev.\n\n\u202eyas"}})
	testza.AssertEqual(t, `Delete web in cluster dev.\u000a\u000a\u202eyas`, c.Title())
	testza.AssertEqual(t, `Deletes ns/web in cluster dev.\u000a\u000a\u202eyas in cluster a. This cannot be undone.`, c.About())
	testza.AssertEqual(t, `Deleting web in cluster dev.\u000a\u000a\u202eyas in a`, c.Doing())
}

func TestChange_IsOfTheObjectsAskedAbout(t *testing.T) {
	w := writing(t)
	cl := w.m.Clusters["a"]
	table := w.List().Table
	table.PickAll()
	c := w.Ask(services.BulkDelete, w.List().Chosen())
	testza.AssertEqual(t, 30, len(c.Objects))

	index := func(k realtime.ObjectKey) (i int) { _, _ = fmt.Sscanf(k.Name, "pod-%d", &i); return i }
	gone, replaced := index(c.Objects[3]), index(c.Objects[4])
	testza.AssertNoError(t, cl.API.Delete(synthetic.GVRPods, gone))
	testza.AssertNoError(t, cl.API.Delete(synthetic.GVRPods, replaced))
	testza.AssertNoError(t, cl.API.Create(synthetic.GVRPods, replaced))
	testza.AssertNoError(t, cl.API.Create(synthetic.GVRPods, 30))
	w.rows(30)

	c.Typed = "30"
	c.Run()
	c.Run()
	w.until("the end", func() bool { return c.Finished })
	w.rows(2)
	testza.AssertLen(t, w.named(cl.API.Name(synthetic.GVRPods, replaced), cl.API.Name(synthetic.GVRPods, 30)), 2)
	testza.AssertEqual(t, 0, table.PickedCount())
	testza.AssertEqual(t, "Deleting 30 objects in a: 28 done, 1 already gone, 1 replaced", w.Said())
	testza.AssertEqual(t, []Problem{{Objects: nameOf(c.Objects[4]), Text: "replaced since selection, not touched"}}, c.Problems())
	testza.AssertLen(t, cl.Writes(), 30)
}

func TestChange_OnAReadOnlyCluster(t *testing.T) {
	// The client was not started for it.
	w := open(t, uitest.New(t, two()))
	w.OpenCluster(w.id("a"))
	w.rows(30)
	w.List().Table.PickAll()
	testza.AssertEqual(t, "this preview was started without --allow-writes", w.ReadOnly())
	testza.AssertNil(t, w.Ask(services.BulkDelete, w.List().Chosen()))
	testza.AssertLen(t, w.m.Clusters["a"].Writes(), 0)
	w.end()

	// The user's settings, which may change while the question is there.
	w = writing(t)
	set := func(on bool) {
		testza.AssertNoError(t, w.svc.Settings.Update(func(c *config.Config) {
			c.Clusters = map[string]*config.ClusterPrefs{string(w.id("a")): {ReadOnly: &on}}
		}))
	}
	set(true)
	testza.AssertEqual(t, "cluster a is read-only in your settings", w.ReadOnly())
	testza.AssertNil(t, w.Ask(services.BulkDelete, objects(1)))
	set(false)
	c := w.Ask(services.BulkDelete, objects(3))
	set(true)
	c.Run()
	w.until("the end", func() bool { return c.Finished })
	testza.AssertContains(t, w.Said(), `Deleting 3 objects in a: deleting refused: cluster "a" is read-only`)
	testza.AssertFalse(t, c.Clean())
	testza.AssertLen(t, w.m.Clusters["a"].Writes(), 0)
}

// The cluster goes away in the middle: what was sent may have been done, the
// rest was not begun, and that is what is told.
func TestChange_TheClusterGoesDownMeanwhile(t *testing.T) {
	w := writing(t)
	cl := w.m.Clusters["a"]
	w.List().Table.PickAll()
	c := w.Ask(services.BulkDelete, w.List().Chosen())
	c.Typed = "30"
	held, release := cl.Hold(func(r *http.Request) bool { return r.Method == http.MethodDelete })
	defer release()
	c.Run()
	for range 8 {
		<-held
	}
	cl.Net.Silence()
	w.until("the end", func() bool { return c.Finished })
	n := map[string]int{}
	for _, r := range c.Results {
		n[fate(r)]++
	}
	testza.AssertEqual(t, map[string]int{"uncertain": 8, "refused": 22}, n)
	testza.AssertContains(t, w.Said(), "22 refused, 8 uncertain")
}

func TestChange_Stop(t *testing.T) {
	w := writing(t)
	cl := w.m.Clusters["a"]
	w.List().Table.PickAll()
	c := w.Ask(services.BulkDelete, w.List().Chosen())
	c.Typed = "30"
	held, release := cl.Hold(func(r *http.Request) bool { return r.Method == http.MethodDelete })
	c.Run()
	for range 8 {
		<-held
	}
	c.Stop()
	release()
	w.until("the end", func() bool { return c.Finished })
	testza.AssertEqual(t, "Deleting 30 objects in a: 8 done, 22 not begun", w.Said())
	testza.AssertLen(t, cl.Writes(), 8)
	w.rows(22)
}

// A change goes on when the user goes somewhere else, and is told of there.
func TestChange_OutlivesItsScreen(t *testing.T) {
	w := writing(t)
	cl := w.m.Clusters["a"]
	c := w.Ask(services.BulkDelete, w.named("pod-0000000"))
	held, release := cl.Hold(func(r *http.Request) bool { return r.Method == http.MethodDelete })
	c.Run()
	<-held
	w.OpenCluster(w.id("b"))
	w.rows(7)
	release()
	w.until("the end", func() bool { return c.Finished })
	testza.AssertEqual(t, "Deleting pod-0000000 in a: 1 done", w.Said())
}

func TestChange_WhatGoesWithIt(t *testing.T) {
	w := writing(t)
	cl := w.m.Clusters["a"]
	held, release := cl.Hold(func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/namespaces/ns-000/") })
	w.OpenKind("core.v1.namespaces")
	w.rows(3)
	c := w.Ask(services.BulkDelete, w.named("ns-000"))
	<-held
	text, busy := c.Goes()
	testza.AssertTrue(t, busy)
	testza.AssertEqual(t, "Finding out what goes with it…", text)
	c.Typed = "ns-000"
	testza.AssertTrue(t, c.CanRun(), "nobody has to wait for it")
	release()
	w.until("the answer", func() bool { _, busy := c.Goes(); return !busy })
	text, _ = c.Goes()
	testza.AssertEqual(t, "Goes with it: 10 Pods, 1 Deployment", text)
}

func TestChange_WhatIsSentForEachOp(t *testing.T) {
	w := writing(t)
	cl := w.m.Clusters["a"]
	var sent []string
	cl.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPatch {
				api.ServeHTTP(rw, r)
				return
			}
			body, _ := io.ReadAll(r.Body)
			sent = append(sent, r.URL.Path+" "+string(body))
			rw.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(rw, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"app"}}`)
		})
	})
	w.OpenKind(synthetic.GVRDeployments)
	w.rows(1)
	row := w.named(w.m.Clusters["a"].API.Name(synthetic.GVRDeployments, 0))
	do := func(op services.BulkOp, choose func(*Change)) string {
		c := w.Ask(op, row)
		choose(c)
		c.Run()
		w.until("the end", func() bool { return c.Finished })
		testza.AssertTrue(t, c.Clean(), c.Problems())
		_, body, _ := strings.Cut(sent[len(sent)-1], " ")
		return body
	}
	uid := `"uid":"` + row[0].UID + `"`
	testza.AssertEqual(t, `{"metadata":{`+uid+`},"spec":{"replicas":3}}`, do(services.BulkScale, func(c *Change) { c.Replicas = "3" }))
	testza.AssertEqual(t, `{"metadata":{"labels":{"old":null,"team":"a, b"},`+uid+`}}`, do(services.BulkLabel, func(c *Change) {
		c.Pairs[0], c.Remove = [2]string{"team", "a, b"}, "old, "
	}))
	testza.AssertEqual(t, `{"metadata":{"annotations":{"note":""},`+uid+`}}`, do(services.BulkAnnotate, func(c *Change) { c.Pairs[0][0] = "note" }))
	testza.AssertContains(t, do(services.BulkRestart, func(*Change) {}), `"kubectl.kubernetes.io/restartedAt":"`)
}
