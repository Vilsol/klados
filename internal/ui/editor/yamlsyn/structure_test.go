package yamlsyn

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Vilsol/klados/internal/ui/editor/text"
)

// at builds a highlighter over src with § marking the offset.
func at(t *testing.T, src string) (*Highlighter, int) {
	t.Helper()
	off := strings.Index(src, "§")
	if off < 0 {
		t.Fatal("no § in source")
	}
	r := text.New(strings.Replace(src, "§", "", 1))
	h := NewHighlighter(r)
	h.Ensure(r.Lines()-1, 0)
	return h, off
}

func TestPositionKeys(t *testing.T) {
	cases := []struct {
		src, path, prefix string
		value             bool
		siblings          []string
	}{
		{"apiVersion: v1\nkind: Pod\n§", "", "", false, []string{"apiVersion", "kind"}},
		{"spec:\n  replicas: 3\n  sel§\n  template: {}", "spec", "sel", false, []string{"replicas", "template"}},
		{"spec:\n  template:\n    spec:\n      containers:\n        - name: app\n          im§", "spec.template.spec.containers[0]", "im", false, []string{"name"}},
		{"spec:\n  containers:\n  - name: a\n  - name: b\n    §", "spec.containers[1]", "", false, []string{"name"}},
		{"spec:\n  containers:\n  - name: a\n  - name: b\n  volumes:\n  - na§", "spec.volumes[0]", "na", false, nil},
		{"spec:\n  containers:\n    - §", "spec.containers[0]", "", false, nil},
		{"spec:\n  containers:\n    - name: a\n    - ima§", "spec.containers[1]", "ima", false, nil},
		{"spec:\n  restartPolicy: Ne§", "spec.restartPolicy", "Ne", true, nil},
		{"spec:\n  containers:\n    - imagePullPolicy: §", "spec.containers[0].imagePullPolicy", "", true, nil},
		{"metadata:\n  labels:\n    app: web\n    §\nspec: {}", "metadata.labels", "", false, []string{"app"}},
		{"a: 1\n---\nkind: Pod\nme§", "", "me", false, []string{"kind"}},
		{"data:\n  x: |\n    some text§\n", "", "", false, nil},
		{"a: b # comm§ent", "", "", false, nil},
		{"data:\n  x: |\n    text\n  ver§", "data", "ver", false, []string{"x"}},
	}
	for _, c := range cases {
		h, off := at(t, c.src)
		p := h.At(off)
		inScalar := c.path == "" && c.prefix == "" && c.siblings == nil && !c.value
		if inScalar && p.InScalar {
			continue
		}
		if p.Path.String() != c.path || p.Prefix != c.prefix || p.Value != c.value || !slices.Equal(p.Siblings, c.siblings) {
			t.Errorf("%q:\n got  path=%q prefix=%q value=%v siblings=%v inScalar=%v\n want path=%q prefix=%q value=%v siblings=%v",
				c.src, p.Path, p.Prefix, p.Value, p.Siblings, p.InScalar, c.path, c.prefix, c.value, c.siblings)
		}
		if p.PrefixStart != off-len(c.prefix) && !p.InScalar {
			t.Errorf("%q: PrefixStart %d, want %d", c.src, p.PrefixStart, off-len(c.prefix))
		}
	}
}

// A ":" in braces may come after nothing, or after a key that is no word on its line.
func TestPositionInOddBraces(t *testing.T) {
	for _, src := range []string{"{: §", "a: {*b : §}", "a: {b: 1, : §", "{\"a\n  b\": §", "{: {§"} {
		h, off := at(t, src)
		if p := h.At(off); p.Path.String() == "a.b" || slices.ContainsFunc(p.Siblings, func(s string) bool { return s != "" && s != "b" }) {
			t.Errorf("%q: %+v", src, p)
		}
	}
}

func TestKeyPathAndDocuments(t *testing.T) {
	src, err := os.ReadFile("../testdata/deployment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r := text.New(string(src))
	h := NewHighlighter(r)
	h.Ensure(r.Lines()-1, 0)
	find := func(s string) int { return strings.Index(string(src), s) }
	cases := map[string]string{
		"replicas: 3":         "spec.replicas",
		"maxSurge":            "spec.strategy.rollingUpdate.maxSurge",
		"image: registry":     "spec.template.spec.containers[0].image",
		"containerPort":       "spec.template.spec.containers[0].ports[0].containerPort",
		"value: debug":        "spec.template.spec.containers[0].env[0].value",
		"terminationGrace":    "spec.template.spec.terminationGracePeriodSeconds",
		"deployment.kubernet": "metadata.annotations.deployment.kubernetes.io/revision",
	}
	for needle, want := range cases {
		if got := h.KeyPath(find(needle)).String(); got != want {
			t.Errorf("%s: %q, want %q", needle, got, want)
		}
	}

	multi, _ := os.ReadFile("../testdata/multi.yaml")
	r = text.New(string(multi))
	h = NewHighlighter(r)
	h.Ensure(r.Lines()-1, 0)
	line := r.LineOf(strings.Index(string(multi), "kind: Service"))
	a, b := h.Document(line)
	if r.Line(a) != "apiVersion: v1" || r.Line(b) != "---" {
		t.Fatalf("document of the Service: lines %d..%d (%q..%q)", a, b, r.Line(a), r.Line(b))
	}
	if p := h.KeyPath(strings.Index(string(multi), "targetPort")).String(); p != "spec.ports[0].targetPort" {
		t.Fatalf("path in the second document: %q", p)
	}
}
