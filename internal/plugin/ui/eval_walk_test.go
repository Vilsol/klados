package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/Vilsol/klados/internal/celenv"
)

// objects is a cluster with these objects, by GVR: a Resolver, too. Kinds of
// denied are forbidden, those of syncing not read yet.
type objects struct {
	t       testing.TB
	kinds   kinds
	byGVR   map[string][]map[string]any
	denied  []string
	syncing []string
	reads   int
	// beside are the objects whose health was asked for, and beside how many.
	beside []string
}

func (o *objects) state(gvr string) error {
	o.reads++
	switch {
	case slices.Contains(o.denied, gvr):
		return ErrForbidden
	case slices.Contains(o.syncing, gvr):
		return ErrPending
	case !o.kinds.Served(gvr):
		return ErrUnserved
	}
	return nil
}

func metaOf(obj map[string]any) map[string]any { return obj["metadata"].(map[string]any) }

func (o *objects) Get(_ context.Context, ref ObjectRef) (map[string]any, error) {
	if err := o.state(ref.GVR); err != nil {
		return nil, err
	}
	for _, obj := range o.byGVR[ref.GVR] {
		if m := metaOf(obj); m["name"] == ref.Name && orText(fmt.Sprint(m["namespace"]), "") == orText(ref.Namespace, "<nil>") {
			return obj, nil
		}
	}
	return nil, nil
}

func (o *objects) Health(ctx context.Context, ref ObjectRef, beside int) (*Health, error) {
	o.beside = append(o.beside, fmt.Sprintf("%s/%s %d", ref.Namespace, ref.Name, beside))
	obj, err := o.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		return &Health{Level: Missing, Reason: "Does not exist"}, nil
	}
	level, reason := celenv.Health(obj["status"])
	if level == "" {
		return nil, nil
	}
	return &Health{Level: level, Reason: reason}, nil
}

func (o *objects) List(ctx context.Context, q ListQuery) (out []map[string]any, _ string, _ error) {
	if err := o.state(q.GVR); err != nil {
		return nil, "", err
	}
	var sift *Sift
	if q.Filter != nil {
		sift = q.Filter.Sift(ctx)
	} else if q.OwnerUID == "" && q.Namespace == "" {
		o.t.Errorf("a list of all %s", q.GVR)
	}
	selector, err := labels.Parse(q.LabelSelector)
	testza.AssertNoError(o.t, err)
	for _, obj := range o.byGVR[q.GVR] {
		if of, _, _ := unstructured.NestedStringMap(obj, "metadata", "labels"); !selector.Matches(labels.Set(of)) {
			continue
		}
		owners, _ := metaOf(obj)["ownerReferences"].([]any)
		if (q.Namespace == "" || metaOf(obj)["namespace"] == q.Namespace) && (q.Filter == nil && q.OwnerUID == "" || sift != nil && sift.Wants(obj) || slices.ContainsFunc(owners, func(x any) bool { return x.(map[string]any)["uid"] == q.OwnerUID })) {
			out = append(out, obj)
		}
	}
	return out, "", nil
}

func object(apiVersion, kind, name, uid string, owners ...string) map[string]any {
	refs := make([]any, len(owners))
	for i, o := range owners {
		refs[i] = map[string]any{"uid": o}
	}
	return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": "shop", "uid": uid, "ownerReferences": refs}}
}

func shop(t testing.TB) *objects {
	return &objects{t: t, kinds: kinds{"apps.v1.deployments": {"Deployment", true}, "core.v1.pods": {"Pod", true}, "core.v1.secrets": {"Secret", true}},
		byGVR: map[string][]map[string]any{
			"core.v1.secrets": {object("v1", "Secret", "tls", "s1", "u1"), object("v1", "Secret", "other", "s2", "u9")},
			"core.v1.pods":    {object("v1", "Pod", "a", "p1", "s1"), object("v1", "Pod", "b", "p2", "s1", "u1"), object("v1", "Pod", "c", "p3", "p1")},
		}}
}

func walkOver(t testing.TB, body string, o *objects) *Result {
	t.Helper()
	tm, b := tmpl(t, "detailTab", "core.v1.pods", body), baseBindings()
	b.Kinds = o.kinds
	r := WithReads(t.Context(), b, o, ManifestPermissions(manifest(t, evalManifest)), func() *Result { return Evaluate(t.Context(), tm, b) })
	if r.Model != nil {
		assertValidModel(t, r.JSON)
	}
	return r
}

func outline(nodes []*TreeNode, by string) string {
	var b strings.Builder
	for _, n := range nodes {
		b.WriteString(by + n.Label)
		if n.Detail != "" {
			b.WriteString(" (" + n.Detail + ")")
		}
		b.WriteString("\n" + outline(n.Children, by+"  "))
	}
	return b.String()
}

const ownershipTree = `blocks:
  - tree: {source: {ownership: {root: self, kinds: [core.v1.secrets, core.v1.pods]}}}
`

func TestOwnershipTree(t *testing.T) {
	r := walkOver(t, ownershipTree, shop(t))
	// b belongs to both, and stands below the first; c is a level too deep.
	eq(t, "Pod web-1\n  Secret tls\n    Pod a\n  Pod b\n", outline(r.Model.Blocks[0].Nodes, ""))
	testza.AssertLen(t, r.Model.Notices, 0)
	testza.AssertEqual(t, "core.v1.secrets", r.Model.Blocks[0].Nodes[0].Children[0].Ref.GVR)

	r = walkOver(t, strings.Replace(ownershipTree, "}}}", ", depth: 4}}, node: {label: \"${item.metadata.name}\", value: {badge: item.kind}}}", 1), shop(t))
	eq(t, "web-1\n  tls\n    a\n      c\n  b\n", outline(r.Model.Blocks[0].Nodes, ""))
	testza.AssertEqual(t, "tls", r.Model.Blocks[0].Nodes[0].Children[0].Ref.Name)
}

// What may not be read, is not read yet, or does not fit is said.
func TestOwnership_SaysWhatIsMissing(t *testing.T) {
	o := shop(t)
	o.denied = []string{"core.v1.secrets"}
	r := walkOver(t, ownershipTree, o)
	eq(t, "Pod web-1\n  Pod b\n", outline(r.Model.Blocks[0].Nodes, ""))
	testza.AssertEqual(t, []string{"Not permitted: list on core.v1.secrets"}, r.Model.Notices)

	o = shop(t)
	o.syncing = []string{"core.v1.pods"}
	r = walkOver(t, ownershipTree, o)
	eq(t, "Pod web-1\n  Secret tls\n", outline(r.Model.Blocks[0].Nodes, ""))
	testza.AssertEqual(t, []string{NotReadYet}, r.Model.Notices)

	r = walkOver(t, strings.Replace(ownershipTree, "}}}", "}}, maxNodes: 2}", 1), shop(t))
	eq(t, "Pod web-1\n  Secret tls\n", outline(r.Model.Blocks[0].Nodes, ""))
	testza.AssertTrue(t, r.Model.Blocks[0].Truncated)
	testza.AssertEqual(t, []string{"Only 2 of at least 4 objects are here."}, r.Model.Notices)
}

// However many objects own something, few lists are followed.
func TestOwnership_FewLists(t *testing.T) {
	o := shop(t)
	o.byGVR["core.v1.secrets"] = nil
	for i := range 400 {
		o.byGVR["core.v1.secrets"] = append(o.byGVR["core.v1.secrets"], object("v1", "Secret", fmt.Sprint("s", i), fmt.Sprint("s", i), "u1"))
	}
	r := walkOver(t, ownershipTree, o)
	testza.AssertLen(t, r.Reads, MaxOwnerLists)
	testza.AssertEqual(t, MaxOwnerLists, o.reads)
	testza.AssertLen(t, r.Model.Notices, 1)
	testza.AssertContains(t, r.Model.Notices[0], "at most 128 lists")
}

const referencesTree = `blocks:
  - tree:
      source: {references: {root: self, follow: "item.?spec.refs.orValue([])", owned: [core.v1.pods]}}
      empty: None
`

func follows(obj map[string]any, refs ...any) map[string]any {
	obj["spec"] = map[string]any{"refs": refs}
	return obj
}

func to(apiVersion, kind, name string) any {
	return map[string]any{"apiVersion": apiVersion, "kind": kind, "namespace": "shop", "name": name}
}

func TestReferencesTree(t *testing.T) {
	o := shop(t)
	o.byGVR["apps.v1.deployments"] = []map[string]any{follows(object("apps/v1", "Deployment", "web", "d1"), to("v1", "Pod", "a"), to("apps/v1", "Deployment", "web"))}
	tm, b := tmpl(t, "detailTab", "core.v1.pods", referencesTree), baseBindings()
	b.Kinds = o.kinds
	follows(b.Object, to("apps/v1", "Deployment", "web"), to("v1", "Secret", "tls"), to("v1", "Secret", "gone"), to("example.com/v1", "Thing", "x"), to("v1", "Pod", "a"))
	o.denied = []string{"core.v1.secrets"}
	r := WithReads(t.Context(), b, o, ManifestPermissions(manifest(t, evalManifest)), func() *Result { return Evaluate(t.Context(), tm, b) })
	assertValidModel(t, r.JSON)
	eq(t, `Pod web-1
  Deployment web
  Secret tls (Not permitted: get on core.v1.secrets)
  Secret gone (Not permitted: get on core.v1.secrets)
  Thing x (The cluster does not serve this kind)
  Pod a
    Pod c
  Pod b
`, outline(r.Model.Blocks[0].Nodes, ""))
	testza.AssertEqual(t, "warn", r.Model.Blocks[0].Nodes[0].Children[1].Tone)

	o.denied = nil
	b.Reads = nil
	r = WithReads(t.Context(), b, o, ManifestPermissions(manifest(t, evalManifest)), func() *Result { return Evaluate(t.Context(), tm, b) })
	testza.AssertContains(t, outline(r.Model.Blocks[0].Nodes, ""), "Secret gone (Does not exist)")

	// The plugin has declared neither: the manifest counts, not the cluster.
	b.Reads = nil
	r = WithReads(t.Context(), b, o, func(string, string) bool { return false }, func() *Result { return Evaluate(t.Context(), tm, b) })
	testza.AssertContains(t, outline(r.Model.Blocks[0].Nodes, ""), "Deployment web (apps.v1.deployments is not declared by the plugin")
}

// A walk that names hundreds of objects reads few of them, and one whose
// objects name each other ends.
func TestReferences_Bounds(t *testing.T) {
	o, refs := shop(t), []any{}
	for i := range 200 {
		refs = append(refs, to("v1", "Secret", fmt.Sprint("s", i)))
	}
	tm, b := tmpl(t, "detailTab", "core.v1.pods", strings.Replace(referencesTree, ", owned: [core.v1.pods]", "", 1)), baseBindings()
	b.Kinds = o.kinds
	follows(b.Object, refs...)
	r := WithReads(t.Context(), b, o, ManifestPermissions(manifest(t, evalManifest)), func() *Result { return Evaluate(t.Context(), tm, b) })
	testza.AssertEqual(t, MaxFollowed, o.reads)
	testza.AssertLen(t, r.Model.Blocks[0].Nodes[0].Children, 200)
	testza.AssertContains(t, r.Model.Blocks[0].Nodes[0].Children[199].Detail, "at most 64 objects")
}

func TestWalk_RootThatIsNotThere(t *testing.T) {
	root := func(expr string) string { return strings.Replace(ownershipTree, "root: self", "root: \""+expr+"\"", 1) }
	r := walkOver(t, root("ref('core.v1.secrets', 'shop', 'tls')"), shop(t))
	eq(t, "Secret tls\n  Pod a\n    Pod c\n  Pod b\n", outline(r.Model.Blocks[0].Nodes, ""))
	r = walkOver(t, root("ref('core.v1.secrets', 'shop', 'none')"), shop(t))
	testza.AssertEqual(t, []string{"error", "Does not exist"}, []string{r.Model.Blocks[0].State, r.Model.Blocks[0].Error})
	o := shop(t)
	o.syncing = []string{"core.v1.secrets"}
	r = walkOver(t, root("ref('core.v1.secrets', 'shop', 'tls')"), o)
	testza.AssertEqual(t, "pending", r.Model.Blocks[0].State)
}

// Without its root a tree begins with what is below it, and an empty one says so.
func TestTree_WithoutItsRoot(t *testing.T) {
	body := strings.Replace(ownershipTree, "tree: {", "tree: {showRoot: false, empty: Nothing below, ", 1)
	eq(t, "Secret tls\n  Pod a\nPod b\n", outline(walkOver(t, body, shop(t)).Model.Blocks[0].Nodes, ""))
	o := shop(t)
	o.byGVR = nil
	b := walkOver(t, body, o).Model.Blocks[0]
	testza.AssertLen(t, b.Nodes, 0)
	testza.AssertEqual(t, "Nothing below", b.Empty)
}

// The health of what references name is read for the user, with no permission of the
// plugin, and only where a dot can come of it.
func TestHealth_OfReferences(t *testing.T) {
	o := shop(t)
	o.kinds["example.com.v1.widgets"] = o.kinds["core.v1.pods"]
	o.byGVR["example.com.v1.widgets"] = []map[string]any{
		{"metadata": map[string]any{"name": "good", "namespace": "shop"}, "status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}},
		{"metadata": map[string]any{"name": "bad", "namespace": "shop"}, "status": map[string]any{"phase": "Failed"}},
		{"metadata": map[string]any{"name": "mute", "namespace": "shop"}},
	}
	tm := tmpl(t, "detailTab", "core.v1.pods", `label: T
blocks:
  - fields:
      items:
        - {label: Bad, value: {ref: "ref('example.com.v1.widgets', 'shop', 'bad')", health: true}}
        - {label: Unasked, value: {ref: "ref('example.com.v1.widgets', 'shop', 'unasked')"}}
        - {label: Secret, value: {ref: "ref('core.v1.secrets', 'shop', 'tls')", health: true}}
        - {label: Role, value: {ref: "ref('rbac.authorization.k8s.io.v1.roles', 'shop', 'r')", health: true}}
        - label: Chips
          value:
            chips: "['good', 'mute', 'gone', 'bad']"
            item: {text: item, ref: "ref('example.com.v1.widgets', 'shop', item)", health: true}
`)
	b := baseBindings()
	b.Kinds = o.kinds
	none := func(string, string) bool { return false }
	r := WithReads(t.Context(), b, o, none, func() *Result { return Evaluate(t.Context(), tm, b) })
	assertValidModel(t, r.JSON)
	slices.Sort(o.beside)
	testza.AssertEqual(t, []string{"shop/bad 4", "shop/gone 4", "shop/good 4", "shop/mute 4"}, o.beside, "each once, and how many there are")
	items := r.Model.Blocks[0].Items.([]FieldItem)
	testza.AssertEqual(t, &Health{Level: "unhealthy", Reason: "Failed"}, items[0].Value.Ref.Health)
	var dots []string
	for _, c := range items[4].Value.Items.([]Chip) {
		level := "-"
		if c.Ref.Health != nil {
			level = c.Ref.Health.Level
		}
		dots = append(dots, level)
	}
	testza.AssertEqual(t, []string{"healthy", "-", "missing", "unhealthy"}, dots)
	for _, i := range []int{1, 2, 3} {
		testza.AssertNil(t, items[i].Value.Ref.Health)
	}
}

func TestHealth_IsBounded(t *testing.T) {
	o := shop(t)
	tm, b := tmpl(t, "detailTab", "core.v1.pods", `label: T
blocks:
  - table:
      rows: spec.names
      columns: [{label: Name, value: {ref: "ref('core.v1.pods', 'shop', row)", health: true}}]
`), baseBindings()
	b.Kinds = o.kinds
	names := []any{}
	for i := range MaxHealth + 20 {
		names = append(names, fmt.Sprintf("p%d", i))
	}
	b.Object = map[string]any{"metadata": map[string]any{"name": "web"}, "spec": map[string]any{"names": names}}
	r := WithReads(t.Context(), b, o, nil, func() *Result { return Evaluate(t.Context(), tm, b) })
	testza.AssertLen(t, o.beside, MaxHealth)
	testza.AssertEqual(t, []string{"Only the first 100 objects here say how they are."}, r.Model.Notices)
}
