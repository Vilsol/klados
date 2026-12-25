package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/Vilsol/klados/internal/realtime/realtimetest"
)

const podTab = "schema: ui/1.0\nslot: detailTab\nid: t\ngvr: core.v1.pods\n"

// loadBody loads one template.
func loadBody(t testing.TB, body string) *Set {
	t.Helper()
	return loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": body}), manifest(t, evalManifest))
}

// countingRegexp counts the patterns a validator tries: every map of an
// instance is matched against ^x- once each time it is validated.
type countingRegexp struct {
	*regexp.Regexp
	n *atomic.Int64
}

func (r countingRegexp) MatchString(s string) bool {
	r.n.Add(1)
	return r.Regexp.MatchString(s)
}

// Validating a template takes work in proportion to its size, however its
// blocks, values and actions nest: a schema change that has the content of a
// key validated twice doubles it at every level and fails here.
func TestValidationWorkIsLinearInDepth(t *testing.T) {
	var n atomic.Int64
	c, err := validatorSchema(func(s string) (jsonschema.Regexp, error) {
		re, err := regexp.Compile(s)
		return countingRegexp{re, &n}, err
	})
	testza.AssertNoError(t, err)
	sch, err := c.Compile("ui.v1.json")
	testza.AssertNoError(t, err)
	work := func(src string) int64 {
		root, perr := parseYAML([]byte(src))
		if perr != nil {
			t.Fatal(perr.msg)
		}
		n.Store(0)
		_ = sch.Validate(root.instance())
		return n.Load()
	}
	typeKeys := []string{}
	s, err := loadSchemas()
	testza.AssertNoError(t, err)
	for _, k := range unionKeys(s.defs["Block"]) {
		typeKeys = append(typeKeys, k+": a")
	}
	for name, c := range map[string]struct{ open, inner, shut string }{
		"section":           {"{section: {blocks: [", "{text: x}", "]}}"},
		"group":             {"{group: {blocks: [", "{text: x}", "]}}"},
		"card":              {"{card: {title: x, blocks: [", "{text: x}", "]}}"},
		"grid":              {"{grid: {blocks: [", "{text: x}", "]}}"},
		"columns":           {"{columns: [{blocks: [", "{text: x}", "]}]}"},
		"tabs":              {"{tabs: [{id: a, label: x, blocks: [", "{text: x}", "]}]}"},
		"repeat":            {"{repeat: a, blocks: [", "{text: x}", "]}"},
		"table expand":      {"{table: {rows: a, columns: [{label: x, value: a}], expand: {blocks: [", "{text: x}", "]}}}"},
		"fallback":          {"{text: x, fallback: ", "{text: x}", "}"},
		"every type key":    {"{" + strings.Join(typeKeys, ", ") + ", fallback: ", "{text: x}", "}"},
		"a mistake at last": {"{section: {blocks: [", "{txt: x}", "]}}"},
		"an action":         {"{label: a, open: self, onSuccess: {navigate: ", "{label: a, open: self}", "}}"},
		"a value's click":   {"{label: a, open: self, onSuccess: {navigate: ", "{label: a, open: self}", "}}"},
	} {
		at := func(depth int) int64 {
			body := strings.Repeat(c.open, depth) + c.inner + strings.Repeat(c.shut, depth)
			switch name {
			case "an action":
				body = "{actions: [" + body + "]}"
			case "a value's click":
				body = "{fields: {items: [{label: x, value: {text: x, onClick: " + body + "}}]}}"
			}
			return work(podTab + "blocks: [" + body + "]\n")
		}
		// Differences between depths: constant when the work is linear.
		one, ten := at(4)-at(3), at(12)-at(11)
		testza.AssertGreater(t, one, int64(0), name)
		testza.AssertTrue(t, ten <= one, fmt.Sprintf("%s: a level adds %d matches at depth 4 and %d at depth 12", name, one, ten))
	}
}

func TestNestedContainersLoad(t *testing.T) {
	for _, open := range []string{"{section: {blocks: [", "{group: {blocks: [", "{card: {title: x, blocks: ["} {
		body := strings.Repeat(open, 19) + strings.TrimSuffix(strings.Repeat("{text: x}, ", 2000), ", ") + strings.Repeat("]}}", 19)
		set := loadBody(t, podTab+"blocks: ["+body+"]\n")
		testza.AssertEqual(t, "", problemLines(set.Problems))
		testza.AssertEqual(t, 1, len(set.Templates))
	}
}

// One mistake is one problem, also inside a fallback.
func TestOneMistakeIsOneProblem(t *testing.T) {
	for _, open := range []string{"{section: {blocks: [", "{text: x, fallback: "} {
		shut := map[bool]string{true: "]}}", false: "}"}[strings.HasSuffix(open, "[")]
		set := loadBody(t, podTab+"blocks: ["+strings.Repeat(open, 3)+"{txt: x}"+strings.Repeat(shut, 3)+"]\n")
		testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
		testza.AssertContains(t, set.Problems[0].Text(), "did you mean text?")
	}
}

// A chain of macros doubled the expression at every link.
func TestMacroChainLoads(t *testing.T) {
	set := loadBody(t, podTab+"blocks:\n  - text: \"${spec.?a"+strings.Repeat(".optMap(x, x)", 25)+".orValue('')}\"\n")
	testza.AssertEqual(t, "", problemLines(set.Problems))
	set = loadBody(t, podTab+"blocks:\n  - text: \"${spec.?a"+strings.Repeat(".optMap(x, x)", 300)+"}\"\n")
	testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
	testza.AssertContains(t, set.Problems[0].Message, "nests deeper than 32 levels")
}

// Four levels of includes, a few hundred each, are a few kilobytes that
// expand to billions of blocks.
func TestExpandedIncludesAreBounded(t *testing.T) {
	inc := func(f string) string {
		return "[" + strings.TrimSuffix(strings.Repeat("{include: "+f+"},", 300), ",") + "]\n"
	}
	set := loadPlugin(t, plugin(t, map[string]string{
		"ui/t.yaml":            podTab + "blocks: " + inc("f1"),
		"ui/fragments/f1.yaml": "schema: ui/1.0\nblocks: " + inc("f2"),
		"ui/fragments/f2.yaml": "schema: ui/1.0\nblocks: " + inc("f3"),
		"ui/fragments/f3.yaml": "schema: ui/1.0\nblocks: " + inc("f4"),
		"ui/fragments/f4.yaml": "schema: ui/1.0\nblocks: [{text: x}]\n",
	}), manifest(t, evalManifest))
	testza.AssertEqual(t, 0, len(set.Templates))
	testza.AssertEqual(t, 1, len(set.Problems), problemLines(set.Problems))
	testza.AssertContains(t, set.Problems[0].Message, "more than 50000 elements (fragments included)")
}

// The innermost blocks of the deepest template the loader takes are drawn.
func TestDeepIncludesKeepTheirContent(t *testing.T) {
	nest := func(inner string) string {
		return "[" + strings.Repeat("{section: {blocks: [", 19) + inner + strings.Repeat("]}}", 19) + "]\n"
	}
	set := loadPlugin(t, plugin(t, map[string]string{
		"ui/t.yaml":            podTab + "blocks: " + nest("{include: f1}"),
		"ui/fragments/f1.yaml": "schema: ui/1.0\nblocks: " + nest("{include: f2}"),
		"ui/fragments/f2.yaml": "schema: ui/1.0\nblocks: " + nest("{include: f3}"),
		"ui/fragments/f3.yaml": "schema: ui/1.0\nblocks: " + nest("{include: f4}"),
		"ui/fragments/f4.yaml": "schema: ui/1.0\nblocks: " + nest("{text: \"${1 + 1}\"}"),
	}), manifest(t, evalManifest))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	r := Evaluate(t.Context(), set.Templates[0], baseBindings())
	testza.AssertContains(t, string(r.JSON), `"text":"2"`)
}

// A file full of mistakes lists the first ones; the rest are counted.
func TestProblemsAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString(podTab + "blocks:\n  - text: x\n")
	for i := range 8000 {
		fmt.Fprintf(&b, "    k%d: 1\n", i)
	}
	set := loadBody(t, b.String())
	testza.AssertEqual(t, MaxFileProblems+1, len(set.Problems))
	testza.AssertContains(t, set.Problems[MaxFileProblems].Message, "more problems are not listed")
	testza.AssertEqual(t, 0, len(set.Templates))

	set = loadBody(t, podTab+"blocks:\n  - "+strings.Repeat("k", 100_000)+": 1\n")
	testza.AssertTrue(t, len(Format(set.Problems)) < 4*maxProblemText+200)

	files := map[string]string{}
	for i := range 2 * MaxProblems {
		files[fmt.Sprintf("ui/f%04d.yml", i)] = "x"
	}
	set = loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
	testza.AssertEqual(t, MaxProblems+1, len(set.Problems))
}

func TestNamedPipeIsRefused(t *testing.T) {
	dir := plugin(t, map[string]string{"ui/ok.yaml": podTab + "blocks:\n  - text: x\n"})
	testza.AssertNoError(t, os.MkdirAll(filepath.Join(dir, "ui", "fragments"), 0o750))
	for _, f := range []string{"ui/t.yaml", "ui/fragments/f.yaml"} {
		testza.AssertNoError(t, syscall.Mkfifo(filepath.Join(dir, f), 0o600))
	}
	done := make(chan *Set, 1)
	go func() { done <- loadPlugin(t, dir, manifest(t, evalManifest)) }()
	select {
	case set := <-done:
		testza.AssertEqual(t, 1, len(set.Templates))
		testza.AssertEqual(t, 2, len(set.Problems), problemLines(set.Problems))
		testza.AssertContains(t, set.Problems[0].Message, "is not a regular file")
	case <-time.After(60 * time.Second):
		t.Fatal("the loader waits for a writer of a named pipe")
	}
}

// Files that are no templates do not push templates out of the listing, and
// templates past the limit are reported.
func TestCrowdedDirectories(t *testing.T) {
	files := map[string]string{}
	for i := range 2000 {
		files[fmt.Sprintf("ui/icon-%04d.png", i)] = "x"
		files[fmt.Sprintf("ui/fragments/note-%04d.txt", i)] = "x"
	}
	for i := range 5 {
		files[fmt.Sprintf("ui/t%d.yaml", i)] = strings.Replace(podTab, "id: t", fmt.Sprintf("id: t%d", i), 1) + "blocks:\n  - include: f\n"
	}
	files["ui/fragments/f.yaml"] = "schema: ui/1.0\nblocks: [{text: x}]\n"
	set := loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
	testza.AssertEqual(t, "", problemLines(set.Problems))
	testza.AssertEqual(t, 5, len(set.Templates))

	files = map[string]string{}
	for i := range MaxTemplateFiles + 10 {
		files[fmt.Sprintf("ui/t%04d.yaml", i)] = "schema: ui/1.0\nslot: command\n" + fmt.Sprintf("id: t%d\n", i) + "action: {label: Refresh, refresh: true}\n"
	}
	set = loadPlugin(t, plugin(t, files), manifest(t, evalManifest))
	found := false
	for _, p := range set.Problems {
		found = found || p.File == fmt.Sprintf("ui/t%04d.yaml", MaxTemplateFiles) && strings.Contains(p.Message, "more than 256 template files")
	}
	testza.AssertTrue(t, found, "the first file left out is named")
}

// The kind a template names is the kind it gets: every way to write another
// one beside the constant is refused at load.
func TestTargetsNameOneConstantKind(t *testing.T) {
	bindings := "'rbac.authorization.k8s.io.v1.clusterrolebindings'"
	for name, target := range map[string]string{
		"computed key":  "{'gvr': 'core.v1.pods', 'gv' + 'r': " + bindings + ", 'name': 'admin'}",
		"repeated key":  "{'gvr': 'core.v1.pods', 'gvr': " + bindings + ", 'name': 'admin'}",
		"optional key":  "{'gvr': 'core.v1.pods', ?'gvr': optional.of(" + bindings + "), 'name': 'admin'}",
		"an object":     "{'gvr': 'core.v1.pods', 'apiVersion': 'v1', 'kind': 'ClusterRoleBinding', 'metadata': {'name': 'admin'}}",
		"another kind":  "{'gvr': 'core.v1.pods', 'kind': 'ClusterRoleBinding', 'group': 'rbac.authorization.k8s.io', 'name': 'admin'}",
		"computed kind": "ref('core.v1.' + 'pods', '', 'admin')",
	} {
		for place, body := range map[string]string{
			"delete": "blocks:\n  - actions: [{label: Delete, delete: {}, target: \"%s\"}]\n",
			"patch":  "blocks:\n  - actions: [{label: Patch, patch: {body: \"{}\"}, target: \"%s\"}]\n",
			"source": "blocks:\n  - source: {ref: \"%s\"}\n",
			"yaml":   "blocks:\n  - yaml: {for: \"%s\"}\n",
		} {
			set := loadBody(t, podTab+fmt.Sprintf(body, target))
			testza.AssertEqual(t, 0, len(set.Templates), place+" with "+name)
			testza.AssertContains(t, problemLines(set.Problems), "must name its kind as a constant", place+" with "+name)
		}
	}
	// An item called self would be what an action on self acts on.
	set := loadBody(t, podTab+"blocks:\n  - repeat: spec.items\n    as: self\n    blocks: [{actions: [{label: Delete, delete: {}, target: self}]}]\n")
	testza.AssertEqual(t, 0, len(set.Templates))
	testza.AssertContains(t, problemLines(set.Problems), "the item cannot be called self")
}

// A constant kind has the one spelling of a kind, inside an expression as in a
// gvr field: none that leads past what is asked of a Secret, or into a URL.
func TestTargetsNameAKindAsItIsWritten(t *testing.T) {
	js := strings.Replace(evalManifest, `{"group": "apps"`, `{"group": "", "version": "v1", "resource": "secrets", "verbs": ["get", "patch", "delete"]}, {"group": "apps"`, 1)
	for _, gvr := range append(realtimetest.SecretSpellings, "core.v1.namespaces/default/secrets", "x/../../api.v1.secrets", "core.v1.pods/db-0", "core.secrets", "core.x1.secrets") {
		for place, body := range map[string]string{
			"delete": "blocks:\n  - actions: [{label: Delete, delete: {}, target: \"%s\"}]\n",
			"patch":  "blocks:\n  - actions: [{label: Patch, patch: {body: \"{}\"}, target: \"%s\"}]\n",
			"source": "blocks:\n  - source: {ref: \"%s\"}\n",
			"yaml":   "blocks:\n  - yaml: {for: \"%s\"}\n",
		} {
			for _, target := range []string{"ref('" + gvr + "', 'default', 's')", "{'gvr': '" + gvr + "', 'name': 's'}"} {
				set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": podTab + fmt.Sprintf(body, target)}), manifest(t, js))
				got := problemLines(set.Problems)
				switch gvr {
				case "core.v1.secrets":
					testza.AssertEqual(t, "", got, place)
					continue
				case "core.v1.secret", "core.v1beta1.secrets":
					testza.AssertContains(t, got, "is not in permissions.resources", place)
				default:
					testza.AssertContains(t, got, "is not a GVR", place+" of "+gvr)
				}
				testza.AssertEqual(t, 0, len(set.Templates), place+" of "+gvr)
			}
		}
	}
	for _, kind := range [][2]string{{"v1/../v1", "Secret"}, {"v1", "Secret/x"}, {"V1", "Secret"}, {"v1", "../secret"}} {
		set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": podTab + fmt.Sprintf("blocks:\n  - actions: [{label: Create, apply: {object: \"{'apiVersion': '%s', 'kind': '%s', 'metadata': {'name': 'x'}}\"}}]\n", kind[0], kind[1])}), manifest(t, js))
		testza.AssertEqual(t, 0, len(set.Templates), fmt.Sprint(kind))
	}
}

func TestAppliedObjectsNameOneConstantKind(t *testing.T) {
	js := strings.Replace(evalManifest, `{"group": "apps"`, `{"group": "", "version": "v1", "resource": "configmaps", "verbs": ["create"]}, {"group": "apps"`, 1)
	apply := func(object string) *Set {
		return loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": podTab + "blocks:\n  - actions: [{label: Create, apply: {object: \"" + object + "\"}}]\n"}), manifest(t, js))
	}
	for _, extra := range []string{"'ki' + 'nd': 'Secret'", "'kind': 'Secret'", "?'kind': optional.of('Secret')", "spec.key: 'Secret'"} {
		set := apply("{'apiVersion': 'v1', 'kind': 'ConfigMap', " + extra + ", 'metadata': {'name': 'x'}}")
		testza.AssertEqual(t, 0, len(set.Templates), extra)
		testza.AssertContains(t, problemLines(set.Problems), "must give apiVersion and kind as constants", extra)
	}
	set := apply("{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': metadata.name}, 'data': {spec.key: 'v'}}")
	testza.AssertEqual(t, "", problemLines(set.Problems))

	// RunAction holds the object it evaluates to the same kind.
	e := set.Templates[0].Exprs["/blocks/0/actions/0/apply/object"]
	testza.AssertEqual(t, "core.v1.configmaps", e.Target)
	testza.AssertNoError(t, e.CheckObject(map[string]any{"apiVersion": "v1", "kind": "ConfigMap"}))
	testza.AssertNotNil(t, e.CheckObject(map[string]any{"apiVersion": "v1", "kind": "Secret"}))
	testza.AssertNotNil(t, (&Expr{}).CheckObject(map[string]any{"apiVersion": "v1", "kind": "ConfigMap"}))
}

// The resource of an applied kind is a guess, and the permission is checked
// for it: a regular plural is not to be missed.
func TestGuessedResources(t *testing.T) {
	for _, tc := range [][3]string{
		{"gateway.networking.k8s.io/v1", "Gateway", "gateway.networking.k8s.io.v1.gateways"}, {"gateway.networking.k8s.io/v1", "GatewayClass", "gateway.networking.k8s.io.v1.gatewayclasses"},
		{"networking.k8s.io/v1", "NetworkPolicy", "networking.k8s.io.v1.networkpolicies"}, {"networking.k8s.io/v1", "Ingress", "networking.k8s.io.v1.ingresses"},
		{"v1", "Endpoints", "core.v1.endpoints"}, {"monitoring.coreos.com/v1", "Prometheus", "monitoring.coreos.com.v1.prometheuses"}, {"example.com/v1", "Key", "example.com.v1.keys"},
	} {
		g, ok := gvrOfKind(tc[0], tc[1])
		testza.AssertTrue(t, ok)
		testza.AssertEqual(t, tc[2], g)
	}
	js := strings.Replace(evalManifest, `{"group": "apps"`, `{"group": "gateway.networking.k8s.io", "version": "v1", "resource": "gateways", "verbs": ["create"]}, {"group": "apps"`, 1)
	set := loadPlugin(t, plugin(t, map[string]string{"ui/t.yaml": podTab + "blocks:\n  - actions: [{label: Create, apply: {object: \"{'apiVersion': 'gateway.networking.k8s.io/v1', 'kind': 'Gateway', 'metadata': {'name': 'x'}}\"}}]\n"}), manifest(t, js))
	testza.AssertEqual(t, "", problemLines(set.Problems))
}

// Every place whose kind the loader checks records it for the evaluator.
func TestCheckedKindsAreRecorded(t *testing.T) {
	for place, body := range map[string]string{
		"delete":     "blocks:\n  - actions: [{label: Delete, delete: {}, target: \"%s\"}]\n",
		"source":     "blocks:\n  - source: {ref: \"%s\"}\n",
		"yaml":       "blocks:\n  - yaml: {for: \"%s\"}\n",
		"repeat":     "blocks:\n  - repeat: spec.items\n    blocks: [{actions: [{label: Delete, delete: {}, target: \"%s\"}]}]\n",
		"row action": "blocks:\n  - table: {rows: spec.items, columns: [{label: A, value: row}], rowActions: [{label: Delete, delete: {}, target: \"%s\"}]}\n",
		"events":     "blocks:\n  - events: {for: \"%s\"}\n",
	} {
		for _, ref := range []string{"self", "ref('core.v1.pods', 'a', 'b')"} {
			if place == "events" && ref != "self" {
				continue // events of another object need the events permission, for any kind
			}
			set := loadBody(t, podTab+fmt.Sprintf(body, ref))
			testza.AssertEqual(t, "", problemLines(set.Problems), place)
			found := false
			for _, e := range set.Templates[0].Exprs {
				if e.Source == ref {
					found = true
					testza.AssertEqual(t, "core.v1.pods", e.Target, place+" of "+ref)
				}
			}
			testza.AssertTrue(t, found, place)
		}
	}
}

// Whatever way plugins is written, another plugin's output does not load.
func TestOtherPluginsOutputDoesNotLoad(t *testing.T) {
	for _, e := range []string{
		"toJson(plugins)", "plugins['other'].x", "plugins[spec.image].x", "dig(plugins, 'other.x')", "[plugins].map(p, p.other.x)", "cel.bind(p, plugins, p.other.x)", "plugins.map(k, k)",
		"plugins.?other.x", "has(plugins.other)", "size(plugins)", "spec == plugins", "{'a': plugins}", "plugins[?'other'].hasValue()", "true ? plugins : plugins",
	} {
		for _, body := range []string{"blocks:\n  - text: \"${" + e + "}\"\n", "blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {text: \"" + e + "\"}}]}\n"} {
			testza.AssertEqual(t, 0, len(loadBody(t, podTab+body).Templates), body)
		}
	}
}

// A template reads its own plugin's output under its name only.
func TestSelfHoldsNoPluginOutputAtLoad(t *testing.T) {
	for _, body := range []string{
		"blocks:\n  - text: \"${self.plugins.other.token}\"\n",
		"blocks:\n  - text: \"${self['plugins'].testPlugin.n}\"\n",
		"blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {text: self.plugins.other.token}}]}\n",
		"blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {text: row.plugins.other.token}}]}\n",
	} {
		set := loadBody(t, podTab+body)
		testza.AssertEqual(t, 0, len(set.Templates), body)
		testza.AssertContains(t, problemLines(set.Problems), "no plugin output; write plugins.testPlugin.<field>")
	}
}

// An action is found by its id among its siblings.
func TestActionsNeedIDsOfTheirOwn(t *testing.T) {
	for acts, want := range map[string]string{
		"[{id: x, label: Refresh, refresh: true}, {id: x, label: Delete, delete: {}}]":                           "two actions here have the id x",
		"[{label: Go, open: self}, {label: Go, delete: {}}]":                                                     "two actions here have the id go",
		"[{label: 更新, refresh: true}, {label: 删除, delete: {}}]":                                                  "the action needs an id",
		"[{label: \"${metadata.name}\", refresh: true}, {label: \"${metadata.name}\", delete: {}}]":              "two actions here have the id metadata-name",
		"[{id: update, label: 更新, refresh: true}, {id: remove, label: 删除, delete: {}}, {label: Go, open: self}]": "",
	} {
		for _, body := range []string{"blocks:\n  - actions: %s\n", "blocks:\n  - section: {title: x, blocks: [], actions: %s}\n", "blocks:\n  - table: {rows: spec.items, columns: [{label: a, value: row}], rowActions: %s}\n"} {
			got := problemLines(loadBody(t, podTab+strings.ReplaceAll(fmt.Sprintf(body, acts), ", delete: {}", ", delete: {}, target: \"ref('core.v1.pods', 'a', 'b')\"")).Problems)
			if want == "" {
				testza.AssertEqual(t, "", got)
			} else {
				testza.AssertContains(t, got, want)
			}
		}
	}
	const twice = "[{label: Go, target: self, delete: {}}, {label: Go, target: self, delete: {}}]"
	got := problemLines(loadBody(t, podTab+"blocks:\n  - table: {rows: spec.items, columns: [{label: a, value: row}], select: multi, bulkActions: "+twice+"}\n").Problems)
	testza.AssertContains(t, got, "two actions here have the id go")
	got = problemLines(loadBody(t, podTab+"blocks:\n  - table: {rows: spec.items, columns: [{label: 名, value: row}]}\n").Problems)
	testza.AssertContains(t, got, "the column needs an id")
}

// Fields nothing reads say so.
func TestFieldsWithoutEffectAreReported(t *testing.T) {
	for body, want := range map[string]string{
		"views: {v: {gvr: core.v1.pods}}\nblocks:\n  - list: {view: v, item: {title: \"${item.metadata.name}\"}}\n":                          "does not draw a list of a view yet",
		"blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {chips: spec.items, item: {text: item.a}}}]}\n":         "a view table does not compute item",
		"blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {number: spec.n, unit: \"${spec.u}\"}}]}\n":             "a view table does not compute text with ${…}",
		"blocks:\n  - table: {view: {gvr: core.v1.pods}, columns: [{label: A, value: {text: spec.n, onClick: {label: a, copy: spec.n}}}]}\n": "a value in a view table has no onClick",
	} {
		set := loadBody(t, podTab+body)
		testza.AssertEqual(t, 1, len(set.Templates), body)
		testza.AssertContains(t, problemLines(set.Problems), want)
	}
}

// A problem points at the line of the mistake.
func TestProblemLines(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		line int
	}{
		"tab indent":     {podTab + "blocks:\n\t- text: x\n", 6},
		"open quote":     {podTab + "blocks:\n  - text: \"abc\n  - text: d\n", 6},
		"bad indent":     {podTab + "blocks:\n  - text: a\n   - text: b\n", 7},
		"far bad indent": {podTab + "blocks:\n" + strings.Repeat("  - text: a\n", 300) + "   - text: b\n" + strings.Repeat("  - text: a\n", 50), 306},
		"open bracket":   {podTab + "blocks: [{text: a}\nlabel: x\n", 5},
		"colon in plain": {podTab + "label: a: b\nblocks: []\n", 5},
		"block scalar":   {podTab + "blocks:\n  - text: |\n      line one\n      ${spec.}\n", 8},
		"crlf":           {strings.ReplaceAll(podTab+"blocks:\n  - text: \"é ${spec.}\"\n", "\n", "\r\n"), 6},
		"bom":            {"\ufeff" + podTab + "blocks:\n  - txt: a\n", 6},
	} {
		set := loadBody(t, c.body)
		testza.AssertGreater(t, len(set.Problems), 0, name)
		testza.AssertEqual(t, c.line, set.Problems[0].Line, name+": "+set.Problems[0].String())
	}
	set := loadBody(t, podTab+"blocks:\n  - text: |\n      one\n        é ${spec.a} ${nope.}\n")
	testza.AssertEqual(t, "ui/t.yaml:8:28", strings.Join(strings.SplitN(set.Problems[0].String(), ":", 4)[:3], ":"))
}

// A name that is no identifier is a problem wherever names are given; one
// where the schema lists no fields beside them was a panic.
func TestBadNamesAreProblems(t *testing.T) {
	for _, body := range []string{
		"let: {'a-b': x}\nblocks: []\n", "data: {'a b': {const: 1}}\nblocks: []\n", "views: {'1x': {gvr: core.v1.pods}}\nblocks: []\n",
		"dialogs: {'a/b': {title: x, blocks: []}}\nblocks: []\n", "blocks:\n  - text: x\n    let: {'': x}\n",
		"blocks:\n  - actions: [{label: a, command: b, args: {'a-b': x}, mutates: false}]\n", "blocks:\n  - include: f\n    params: {'a-b': x}\n",
	} {
		set := loadBody(t, podTab+body)
		testza.AssertEqual(t, 0, len(set.Templates), body)
		testza.AssertGreater(t, len(set.Problems), 0, body)
		testza.AssertFalse(t, strings.Contains(problemLines(set.Problems), "cannot be loaded"), problemLines(set.Problems))
	}
}
