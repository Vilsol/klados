package ui

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/resource"
)

func eventsTab(t *testing.T, spec string) *Set {
	t.Helper()
	return loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.1\nslot: detailTab\nid: t\nlabel: T\ngvr: apps.v1.deployments\nblocks:\n  - events: {" + spec + "}\n"}), manifest(t, evalManifest))
}

var eventKinds = kinds{"core.v1.pods": {Kind: "Pod", Namespaced: true}, "apps.v1.deployments": {Kind: "Deployment", Namespaced: true}}

func TestEventsOfMany(t *testing.T) {
	web := map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "web", "namespace": "shop", "uid": "u-web"}}
	block := func(spec string, change func(*Bindings)) *Result {
		set := eventsTab(t, spec)
		testza.AssertEqual(t, "", problemLines(set.Problems), spec)
		b := &Bindings{Object: web, Host: Host{ClusterID: "k1", Namespaces: []string{"shop"}}, Kinds: eventKinds}
		if change != nil {
			change(b)
		}
		return Evaluate(t.Context(), set.Templates[0], b)
	}
	of := `{"field":"FIELD_CELL","key":"cel:` + eventOf + `","values":`
	sorted := `"sort":{"columnId":"Last seen","descending":true}`
	eq := func(want string, r *Result) {
		t.Helper()
		testza.AssertEqual(t, want, jsonOf(t, r.Model.Blocks[0]))
	}

	eq(`{"t":"events","k":"0","query":{"context":"k1","filter":{"terms":[`+of+`["Pod.","Deployment.apps"]}]},"gvr":"core.v1.events","namespaces":["shop"],`+sorted+`},"about":"Pod, Deployment","limit":200}`,
		block(`kinds: [core.v1.pods, apps.v1.deployments]`, nil))
	eq(`{"t":"events","k":"0","query":{"context":"k1","filter":{"terms":[`+of+`["Pod."]},{"field":"FIELD_CELL","key":"cel:`+eventType+`","values":["Warning"]}]},"gvr":"core.v1.events",`+sorted+`},"about":"Pod","types":["Warning"],"limit":500}`,
		block(`kinds: [core.v1.pods], namespaces: "[]", types: [Warning], limit: 9000`, nil))

	// What the cluster does not say yet is waited for, what it lacks is said.
	testza.AssertContains(t, jsonOf(t, block(`kinds: [core.v1.pods]`, func(b *Bindings) { b.Kinds = nil }).Model.Blocks[0]), `"state":"pending"`)
	testza.AssertContains(t, jsonOf(t, block(`kinds: [core.v1.pods]`, func(b *Bindings) { b.Kinds = kinds{} }).Model.Blocks[0]), "does not serve core.v1.pods")

	// Of what an object owns, as far as that is read.
	owned := `ownedBy: self, kinds: [core.v1.pods]`
	first := block(owned, nil)
	testza.AssertEqual(t, 1, len(first.Reads))
	eq(`{"t":"events","k":"0","query":{"context":"k1","filter":{"terms":[`+of+`["Deployment.apps","Pod."]},{"field":"FIELD_CELL","key":"cel:`+eventUID+`","values":["u-web","u-1"]}]},"gvr":"core.v1.events","namespaces":["shop"],`+sorted+`},"about":"web and what it owns","limit":200}`,
		block(owned, func(b *Bindings) {
			b.Reads = map[string]DataResult{}
			for key := range first.Reads {
				b.Reads[key] = DataResult{State: DataReady, Value: []any{map[string]any{"metadata": map[string]any{"name": "web-1", "namespace": "shop", "uid": "u-1"}}}}
			}
		}))
}

// A plugin sees the events of kinds that it may list, and has to name them.
func TestEventsOfManyNeedPermissions(t *testing.T) {
	for spec, want := range map[string]string{
		`kinds: [core.v1.nodes]`:                     "core.v1.nodes is not in permissions.resources (the events of a kind needs list and watch)",
		`kinds: ["*"]`:                               "",
		`kinds: [spec.kind]`:                         "",
		`kinds: [core.v1.pods], for: self`:           "for is one object",
		`namespaces: "[]"`:                           "kinds",
		`ownedBy: self`:                              "kinds",
		`ownedBy: spec.owner, kinds: [core.v1.pods]`: "must name its kind as a constant",
		// An object that a template makes up would have any uid.
		`ownedBy: "{'gvr': 'apps.v1.deployments', 'namespace': 'shop', 'name': 'x', 'metadata': {'uid': 'u'}}", kinds: [core.v1.pods]`: "must name its kind as a constant",
		`ownedBy: self, kinds: [core.v1.pods], namespaces: "[]"`:                                                                       "take namespaces out",
	} {
		problems := problemLines(eventsTab(t, spec).Problems)
		testza.AssertNotEqual(t, "", problems, spec)
		testza.AssertContains(t, problems, want, spec)
	}
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.1\nslot: detailTab\nid: t\nlabel: T\ngvr: apps.v1.deployments\nblocks:\n  - events: {kinds: [apps.v1.deployments]}\n"}), manifest(t, hostileManifest))
	testza.AssertContains(t, problemLines(set.Problems), "core.v1.events is not in permissions.resources")
}

// The cells by which the engine selects events are what the API server's events
// give, whatever they lack.
func TestTheCellsOfEvents(t *testing.T) {
	p := projection.New(t.Context(), projection.Options{Descriptor: func(string) *resource.Descriptor { return &resource.Descriptor{} }})
	ids := []string{realtime.CELCellID(eventType), realtime.CELCellID(eventUID), realtime.CELCellID(eventOf)}
	release, err := p.Require(eventsGVR, ids)
	testza.AssertNoError(t, err)
	defer release()
	for _, c := range []struct {
		event map[string]any
		want  []string
	}{
		{map[string]any{"type": "Warning", "involvedObject": map[string]any{"kind": "Pod", "apiVersion": "v1", "uid": "u1"}}, []string{"Warning", "u1", "Pod."}},
		{map[string]any{"type": "Normal", "involvedObject": map[string]any{"kind": "ReplicaSet", "apiVersion": "apps/v1"}}, []string{"Normal", "", "ReplicaSet.apps"}},
		{map[string]any{"metadata": map[string]any{"name": "e"}}, []string{"", "", "."}},
	} {
		cols := p.Columns(eventsGVR)
		cells := p.Project("k1", eventsGVR, cols, &unstructured.Unstructured{Object: c.event}, nil)
		for i, id := range ids {
			at, ok := cols.Index(id)
			testza.AssertTrue(t, ok, id)
			testza.AssertEqual(t, realtime.StringCell(c.want[i]), cells[at], id)
		}
	}
}

// time() in a text is about now, and has the panel evaluated again as time passes.
func TestTimeInAText(t *testing.T) {
	tab := func(body string) *Set {
		return loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.1\nslot: detailTab\nid: t\nlabel: T\ngvr: apps.v1.deployments\n" + body}), manifest(t, evalManifest))
	}
	set := tab("blocks:\n  - text: \"Expires ${time(status.?until.orValue(null))}, was seen ${time(status.seen)}\"\n")
	testza.AssertEqual(t, "", problemLines(set.Problems))
	testza.AssertEqual(t, time.Minute, set.Templates[0].Deps().Tick)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	b := &Bindings{Object: map[string]any{"status": map[string]any{"until": "2026-12-20T12:05:00Z", "seen": "2026-12-20T09:00:00Z"}}, Host: Host{Now: now}}
	testza.AssertContains(t, jsonOf(t, Evaluate(t.Context(), set.Templates[0], b).Model.Blocks[0]), `"Expires in 5 minutes, was seen 3 hours ago"`)
	b.Host.Now = now.Add(time.Hour)
	testza.AssertContains(t, jsonOf(t, Evaluate(t.Context(), set.Templates[0], b).Model.Blocks[0]), `"Expires 55 minutes ago, was seen 4 hours ago"`)

	testza.AssertEqual(t, 10*time.Second, tab("tick: 10s\nblocks:\n  - text: \"${time(status.seen)}\"\n").Templates[0].Deps().Tick)
	cell := tab("blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: \"time(status.startTime)\"}]}\n")
	testza.AssertContains(t, problemLines(cell.Problems), "has no time(): it is computed when an object changes")
}
