package schema

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/editor/text"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

var update = flag.Bool("update", false, "rewrite golden files")

var schemas = map[string]*Schema{}

func load(t testing.TB, kind string) *Schema {
	if s, ok := schemas[kind]; ok {
		return s
	}
	b, err := os.ReadFile(filepath.Join("testdata", kind+".schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	schemas[kind] = New(m)
	return schemas[kind]
}

func pick(t testing.TB) func(api, kind string) *Schema {
	return func(_, kind string) *Schema {
		if _, err := os.Stat(filepath.Join("testdata", kind+".schema.json")); err != nil {
			return nil
		}
		return load(t, kind)
	}
}

// fixtures maps the shared YAML test files to the kind whose schema the
// editor would use (multi.yaml picks per document).
var fixtures = map[string]string{
	"deployment.yaml":  "Deployment",
	"pod.yaml":         "Pod",
	"configmap.yaml":   "ConfigMap",
	"secret.yaml":      "Secret",
	"certificate.yaml": "Certificate",
	"multi.yaml":       "",
	"malformed.yaml":   "Pod",
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs (run with -update and review the diff)", path)
	}
}

func completer(t testing.TB, kind string) *Completer {
	if kind == "" {
		return &Completer{For: pick(t)}
	}
	return &Completer{Default: load(t, kind)}
}

func labels(l editor.CompletionList) string {
	var parts []string
	for _, it := range l.Items {
		s := it.Label
		if it.Required {
			s += "*"
		}
		if it.Detail != "" && it.Detail != "enum" && it.Detail != "boolean" {
			s += ":" + it.Detail
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// For every line that opens a mapping ("key:"), the keys offered on a new
// line below it; for every "key: value", the values offered for it.
func TestCompletionGolden(t *testing.T) {
	for file, kind := range fixtures {
		src, err := os.ReadFile(filepath.Join("..", "testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		c := completer(t, kind)
		var b strings.Builder
		lines := strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")
		for i, ln := range lines {
			trim := strings.TrimRight(ln, " ")
			ind := text.Indent(ln)
			switch {
			case strings.HasSuffix(trim, ":") && !strings.HasPrefix(strings.TrimSpace(trim), "#"):
				child := strings.Repeat(" ", ind+2)
				if strings.HasPrefix(trim[ind:], "- ") {
					child += "  "
				}
				s := editor.NewSession(strings.Join(lines[:i+1], "\n") + "\n" + child + "\n" + strings.Join(lines[i+1:], "\n"))
				off := len(strings.Join(lines[:i+1], "\n")) + 1 + len(child)
				fmt.Fprintf(&b, "%d %s\n  keys: %s\n", i+1, trim, labels(c.Complete(s, off)))
			case strings.Contains(trim, ": ") && !strings.HasPrefix(strings.TrimSpace(trim), "#"):
				s := editor.NewSession(string(src))
				off := len(strings.Join(lines[:i], "\n")) + len(trim)
				if i > 0 {
					off++
				}
				if l := c.Complete(s, off); len(l.Items) > 0 {
					fmt.Fprintf(&b, "%d %s\n  values: %s\n", i+1, trim, labels(l))
				}
			}
		}
		golden(t, strings.TrimSuffix(file, ".yaml")+".completion", b.String())
	}
}

func TestDiagnosticsGolden(t *testing.T) {
	for file, kind := range fixtures {
		src, err := os.ReadFile(filepath.Join("..", "testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		p := pick(t)
		if kind != "" {
			k := kind
			p = func(string, string) *Schema { return load(t, k) }
		}
		r, ds := check(string(src), p)
		var b strings.Builder
		for _, d := range ds {
			l, c := r.Pos(d.From)
			fmt.Fprintf(&b, "%d:%d-%d %s %s\n", l+1, c+1, c+1+d.To-d.From, d.Severity, d.Message)
		}
		golden(t, strings.TrimSuffix(file, ".yaml")+".diagnostics", b.String())
	}
}

func check(src string, pick func(string, string) *Schema) (text.Rope, []editor.Diagnostic) {
	r := text.New(src)
	docs, wrong := yamledit.Check(src)
	return r, Validate(r, docs, wrong, pick)
}

func diags(t *testing.T, kind, src string) []string {
	t.Helper()
	r, ds := check(src, func(string, string) *Schema { return load(t, kind) })
	var out []string
	for _, d := range ds {
		out = append(out, fmt.Sprintf("%s %q: %s", d.Severity, r.Slice(d.From, d.To), d.Message))
	}
	return out
}

func TestValidateCases(t *testing.T) {
	cases := []struct {
		kind, src string
		want      []string
	}{
		{"Deployment", "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: x}\nspec:\n  replicas: three\n  selector: {}\n  template: {}\n",
			[]string{`error "three": spec.replicas: expected integer, got string`}},
		{"Pod", "apiVersion: v1\nkind: Pod\nspec:\n  containers:\n    - image: x\n      ports: [{containerPort: 80, protocol: TCP}]\n",
			[]string{`error "image": spec.containers[0]: missing required field "name"`}},
		{"Pod", "kind: Pod\nspec:\n  containers: []\n  hostNetwork: maybe\n  nodeSelector: {disk: 1}\n",
			[]string{`error "maybe": spec.hostNetwork: expected boolean, got string`, `error "1": spec.nodeSelector.disk: expected string, got integer`}},
		{"Pod", "kind: Pod\nspec:\n  containers: []\n  restartPolicyy: Always\n",
			[]string{`warning "restartPolicyy": unknown field "restartPolicyy" in spec`}},
		{"Pod", "kind: Pod\nkind: Pod\n", []string{`error "kind: Pod": mapping key "kind" already defined at line 1`}},
		{"Pod", "kind: Pod\nspec:\n  containers:\n  - name: a\n    resources: {limits: {cpu: 1, memory: 1Gi}}\n    ports: [{containerPort: 80, name: http}]\n", nil},
		{"Certificate", "kind: Certificate\nspec:\n  secretName: s\n  issuerRef: {name: x}\n  privateKey: {algorithm: DSA}\n",
			[]string{`error "DSA": spec.privateKey.algorithm: "DSA" is not one of ECDSA, Ed25519, RSA`}},
		{"Certificate", "kind: Certificate\nspec:\n  secretName: s\n", []string{`error "spec": spec: missing required field "issuerRef"`}},
		// With an error of the syntax the rest is checked all the same, but nothing is
		// missing that may only be left out.
		{"Pod", "kind: Pod\nspec:\n  containers:\n  - name: x: y\n    imagee: z\n  hostNetwork: 1\n",
			[]string{`error "- name: x: y": mapping values are not allowed in this context`, `warning "imagee": unknown field "imagee" in spec.containers[0]`, `error "1": spec.hostNetwork: expected boolean, got integer`}},
		{"Pod", "kind: Pod\nmetadata:\n  name: x\n   labels: oops\n", []string{`error "labels: oops": mapping values are not allowed in this context`}},
	}
	for _, c := range cases {
		got := diags(t, c.kind, c.src)
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%q:\n got  %q\n want %q", c.src, got, c.want)
		}
	}
	if ds := diags(t, "Pod", "kind: 1\nb: |\n"+strings.Repeat("  b\n", MaxValidateBytes/4)); ds != nil {
		t.Fatal("large documents are not validated")
	}
	if ds := diags(t, "Pod", "kind: Pod\nspec:\n  containers: []\n"+manyFields(2*mostProblems)); len(ds) != mostProblems {
		t.Fatal(len(ds))
	}
}

func manyFields(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "a%d: 1\n", i)
	}
	return b.String()
}

func TestCompleteAndHover(t *testing.T) {
	c := completer(t, "Pod")
	s := editor.NewSession("apiVersion: v1\nkind: Pod\nspec:\n  containers:\n    - name: app\n      imagePull\n")
	off := strings.Index(s.Doc.Text().String(), "imagePull") + len("imagePull")
	l := c.Complete(s, off)
	if len(l.Items) == 0 || l.From != off-len("imagePull") {
		t.Fatalf("keys: %+v", l)
	}
	s.Doc.SetCursor(off, false)
	p := editor.NewPopup(s, l)
	if p == nil || p.Filtered[0].Label != "imagePullPolicy" || p.Filtered[0].Insert != "imagePullPolicy: " {
		t.Fatalf("filtered: %+v", p)
	}
	p.Accept(s)
	if !strings.Contains(s.Doc.Text().String(), "      imagePullPolicy: \n") {
		t.Fatalf("accept: %q", s.Doc.Text().String())
	}
	if h := c.Hover(s, strings.Index(s.Doc.Text().String(), "containers")+2); !strings.HasPrefix(h, "spec.containers ([]Container)\nList of containers") {
		t.Fatalf("hover: %q", h)
	}
	cc := completer(t, "Certificate")
	s = editor.NewSession("kind: Certificate\nspec:\n  privateKey:\n    algorithm: E\n")
	l = cc.Complete(s, strings.Index(s.Doc.Text().String(), ": E")+3)
	if labels(l) != "ECDSA Ed25519 RSA" {
		t.Fatalf("enum values: %s", labels(l))
	}
	s = editor.NewSession("kind: Pod\nspec:\n  hostNetwork: \n")
	if l := c.Complete(s, strings.Index(s.Doc.Text().String(), ": \n")+2); labels(l) != "true false" {
		t.Fatalf("booleans: %s", labels(l))
	}
}

func BenchmarkValidatePod(b *testing.B) {
	src, _ := os.ReadFile(filepath.Join("..", "testdata", "pod.yaml"))
	p := func(string, string) *Schema { return load(b, "Pod") }
	for b.Loop() {
		check(string(src), p)
	}
}

func BenchmarkValidate1MB(b *testing.B) {
	src := strings.Repeat("---\n"+mustRead(b, "deployment.yaml"), (1<<20)/1500)
	p := func(string, string) *Schema { return load(b, "Deployment") }
	b.SetBytes(int64(len(src)))
	for b.Loop() {
		check(src, p)
	}
}

func BenchmarkCompleteDeployment(b *testing.B) {
	c := completer(b, "Deployment")
	src := mustRead(b, "deployment.yaml")
	s := editor.NewSession(src)
	off := strings.Index(src, "imagePullPolicy")
	for b.Loop() {
		c.Complete(s, off)
	}
}

func mustRead(t testing.TB, f string) string {
	b, err := os.ReadFile(filepath.Join("..", "testdata", f))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A cluster can serve such a schema. Following it without an end would take the
// window down, and what was typed with it.
func TestSchemaWithItselfInIt(t *testing.T) {
	self := func(def map[string]any) *Schema {
		return New(map[string]any{"$ref": "#/definitions/a", "definitions": map[string]any{"a": def}})
	}
	ref := map[string]any{"$ref": "#/definitions/a"}
	for _, s := range []*Schema{
		self(map[string]any{"type": "array", "items": ref}),
		self(map[string]any{"type": "object", "anyOf": []any{ref, ref, ref}}),
		self(map[string]any{"anyOf": []any{ref, ref, ref}}),
	} {
		if name, types := s.TypeName(s.Root()), s.Types(s.Root()); len(name) > 100 || len(types) > 1 {
			t.Errorf("%q, %q", name, types)
		}
	}
}
