package ui

import (
	"context"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const bindings = "data:\n  mine:\n    lookupAll:\n      gvr: apps.v1.deployments\n      filter: \"item.spec.subjects.exists(s, s.name == args.name)\"\n    args: {name: metadata.name}\n    max: 10\n" +
	"blocks:\n  - text: \"${sources.mine.state} ${sources.mine.complete} ${sources.mine.problem}\"\n  - text: \"${size(data.mine)}\"\n"

func filterOf(t *testing.T, b *Bindings) SourceRequest {
	t.Helper()
	reqs := Sources(context.Background(), tmpl(t, "detailTab", "core.v1.pods", bindings), b)
	testza.AssertLen(t, reqs, 1)
	return reqs[0]
}

func subject(name any) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": "x"}, "spec": map[string]any{"subjects": []any{map[string]any{"name": name}}}}
}

func TestLookupAllFilter(t *testing.T) {
	b := baseBindings()
	req := filterOf(t, b)
	sift := req.List.Filter.Sift(context.Background())
	name := b.Object["metadata"].(map[string]any)["name"]
	testza.AssertTrue(t, sift.Wants(subject(name)))
	testza.AssertFalse(t, sift.Wants(subject("other")))
	// A missing field is null, as everywhere.
	testza.AssertFalse(t, sift.Wants(map[string]any{}))
	testza.AssertEqual(t, 0, sift.Failed)
	testza.AssertFalse(t, sift.Wants(map[string]any{"spec": map[string]any{"subjects": "none"}}))
	testza.AssertEqual(t, 1, sift.Failed)
	testza.AssertTrue(t, sift.Problem != "")

	// What the filter does not read makes no other source; what it reads does.
	b.Object["status"] = "changed"
	testza.AssertEqual(t, req.Key, filterOf(t, b).Key)
	b.Object["metadata"].(map[string]any)["name"] = "renamed"
	testza.AssertNotEqual(t, req.Key, filterOf(t, b).Key)
}

// A pass costs no more than a panel may.
func TestLookupAllFilterIsBounded(t *testing.T) {
	sift := filterOf(t, baseBindings()).List.Filter.Sift(context.Background())
	many := make([]any, 60)
	for i := range many {
		many[i] = map[string]any{"name": "other"}
	}
	obj, n := map[string]any{"spec": map[string]any{"subjects": many}}, 0
	for ; !sift.Over() && n < 1_000_000; n++ {
		sift.Wants(obj)
	}
	testza.AssertTrue(t, n > 1000 && n < 100_000, n)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	testza.AssertTrue(t, filterOf(t, baseBindings()).List.Filter.Sift(ctx).Over())
}

// A template can tell none from not known, whatever became of the source.
func TestSourcesTellWhatIsKnown(t *testing.T) {
	texts := func(r DataResult) []any {
		b := baseBindings()
		b.Data = map[string]DataResult{"mine": r}
		res := Evaluate(context.Background(), tmpl(t, "detailTab", "core.v1.pods", bindings), b)
		assertValidModel(t, res.JSON)
		return []any{res.Model.Blocks[0].Text, res.Model.Blocks[1].Text, res.Model.Blocks[1].State, len(res.Model.Notices)}
	}
	testza.AssertEqual(t, []any{"ready true ", "0", "", 0}, texts(DataResult{State: DataReady, Value: []any{}}))
	testza.AssertEqual(t, []any{"ready false Only some were read.", "0", "", 1}, texts(DataResult{State: DataReady, Value: []any{}, Incomplete: "Only some were read."}))
	testza.AssertEqual(t, []any{"pending false ", "", "pending", 0}, texts(DataResult{}))
	testza.AssertEqual(t, []any{"error false data source mine failed: Not permitted", "", "error", 0}, texts(DataResult{State: DataError, Error: "Not permitted"}))
}

func TestFilterScope(t *testing.T) {
	for filter, want := range map[string]string{
		"item.metadata.name == self.metadata.name": "self is not bound in a lookupAll's filter, which reads only the object, as item, and args",
		"metadata.name == args.name":               "metadata is not bound in a lookupAll's filter",
		"host.cluster.readOnly":                    "host is not bound in a lookupAll's filter",
	} {
		set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.0\nslot: detailTab\nid: t\ngvr: core.v1.pods\nlabel: T\ndata:\n  a:\n    lookupAll: {gvr: apps.v1.deployments, filter: \"" + filter + "\"}\nblocks:\n  - text: \"${size(data.a)}\"\n"}), manifest(t, evalManifest))
		testza.AssertContains(t, problemLines(set.Problems), want)
	}
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": "schema: ui/1.0\nslot: detailTab\nid: t\ngvr: core.v1.pods\nlabel: T\nblocks:\n  - text: \"${sources.a.complete}\"\n"}), manifest(t, evalManifest))
	testza.AssertContains(t, problemLines(set.Problems), "sources.a is not a data source of this template")
}
