package reference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/plugin/author"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// widget is the object that the examples are about: it has every field that one of
// them reads.
const widget = `apiVersion: example.com/v1
kind: Widget
metadata:
  name: web
  namespace: shop
  uid: 0c5b7c1e-6b5f-4b0e-9f57-2f1f3c8a1d11
  labels: {app: web, tier: frontend}
  annotations:
    description: "The **web** site"
    kubectl.kubernetes.io/last-applied-configuration: '{"spec": {"replicas": 2}}'
  ownerReferences: [{apiVersion: example.com/v1, kind: Shop, name: shop, uid: 7d1a, controller: true}]
spec:
  interval: 10m
  replicas: 3
  minReplicas: 1
  maxReplicas: 5
  prune: true
  secretName: web-tls
  strategy: {canary: {steps: [{setWeight: 20}, {pause: {}}, {setWeight: 100}]}}
  selector: {matchLabels: {app: web}}
  sourceRef: {kind: GitRepository, name: flux-system}
  issuerRef: {group: cert-manager.io, kind: Issuer, name: letsencrypt}
  rules: [{host: web.example.com}]
  taints: [{key: dedicated, effect: NoExecute}, {key: spot, effect: NoSchedule}]
  containers: [{name: web, image: "registry.example.com/web:1.2"}]
  resourceRefs: [{kind: ConfigMap, name: web}, {kind: Service, name: web}]
  template: {spec: {containers: [{name: web, image: "registry.example.com/web:1.2"}]}}
  values: {replicas: 3}
status:
  phase: Running
  notBefore: "2026-12-01T00:00:00Z"
  notAfter: "2027-03-01T00:00:00Z"
  renewalTime: "2027-02-01T00:00:00Z"
  currentReplicas: 2
  desiredReplicas: 3
  currentStepIndex: 1
  allocatable: {memory: 16Gi}
  used: {cpu: 250m}
  hard: {cpu: "1"}
  inventory: {entries: []}
  history: [{version: 2, lastDeployed: "2026-12-19T10:00:00Z"}, {version: 1, lastDeployed: "2026-12-01T00:00:00Z"}]
  conditions:
    - {type: Ready, status: "False", reason: Issuing, message: The certificate is not there yet, lastTransitionTime: "2026-12-20T11:00:00Z"}
    - {type: Issuing, status: "True", reason: Requested, message: The issuer was asked, lastTransitionTime: "2026-12-20T11:00:00Z"}
`

const manifest = `{"schemaVersion": 1, "name": "example", "version": "0.1.0", "displayName": "Example", "minHostVersion": "2.0.0",
"permissions": {"logs": true, "exec": true, "metrics": true, "storage": true, "resources": [
  {"group": "example.com", "version": "v1", "resource": "widgets", "verbs": ["get", "list", "watch", "patch", "update", "delete"]},
  {"group": "velero.io", "version": "v1", "resource": "backups", "verbs": ["create"]},
  {"group": "cert-manager.io", "version": "v1", "resource": "clusterissuers", "verbs": ["get", "list", "watch"]},
  {"group": "source.toolkit.fluxcd.io", "version": "v1", "resource": "gitrepositories", "verbs": ["get", "patch"]},
  {"group": "source.toolkit.fluxcd.io", "version": "v1", "resource": "ocirepositories", "verbs": ["get", "patch"]},
  {"group": "", "version": "v1", "resource": "events", "verbs": ["list", "watch"]},
  {"group": "", "version": "v1", "resource": "pods", "verbs": ["list", "watch"]},
  {"group": "apps", "version": "v1", "resource": "replicasets", "verbs": ["list", "watch"]},
  {"group": "", "version": "v1", "resource": "secrets", "verbs": ["get"]}]},
"extensions": {"ui": ["ui/"], "enrichers": {"gvrs": [], "wasm": "plugin.wasm"}, "data": [{"name": "health"}], "commands": [{"id": "renew", "label": "Renew"}]}}`

const logo = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>`

// examples loads and evaluates the examples, each as a template of a plugin.
type examples struct {
	ctx context.Context
	dir string
}

func newExamples(ctx context.Context, _ string) (*examples, error) {
	dir, err := os.MkdirTemp("", "klados-reference-")
	if err != nil {
		return nil, err
	}
	e := &examples{ctx, dir}
	for name, src := range map[string]string{"manifest.json": manifest, "assets/logo.svg": logo, "strings/en.json": `{"pods.ready": "{n} pods are ready"}`, "testdata/ui/detailTab/example/a/object.yaml": widget} {
		if err := e.write(name, src); err != nil {
			e.close()
			return nil, err
		}
	}
	return e, nil
}

func (e *examples) close() { _ = os.RemoveAll(e.dir) }

func (e *examples) write(name, src string) error {
	file := filepath.Join(e.dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(src), 0o600)
}

func indent(src, by string) string {
	return by + strings.ReplaceAll(strings.TrimRight(src, "\n"), "\n", "\n"+by) + "\n"
}

func item(src, by string) string {
	return by + "- " + strings.TrimPrefix(indent(src, by+"  "), by+"  ")
}

// head has what the examples refer to.
const head = `schema: ui/1.1
slot: detailTab
id: example
gvr: example.com.v1.widgets
label: Example
tick: 30s
views: {all: {gvr: example.com.v1.widgets}}
data: {health: {fn: health}}
dialogs: {scale: {title: "To ${params.replicas}", blocks: [{text: Scale}]}}
`

// show gives what an example tells the user, and what it does if it is an action.
func (e *examples) show(prefix, word, src string) (shown, does string, err error) {
	var body string
	slot := "detailTab"
	switch {
	case prefix == "Value":
		body = "blocks:\n  - fields:\n      items:\n        - label: Value\n          value:\n" + indent(src, "            ")
	case prefix == "Input":
		body = "blocks:\n  - form:\n      id: example\n      live: true\n      inputs:\n"
		if strings.Contains(src, "input.scope") {
			body += "        - {id: scope, label: Scope, type: text, default: \"'ns'\"}\n"
		}
		body += item(src, "        ")
	case word == "saveSettings":
		slot, body = "settings", "blocks:\n  - form:\n      id: example\n      inputs: [{id: a, label: A, type: text}]\n      submit:\n"+indent(src, "        ")
	case word == "apply":
		body = "blocks:\n  - form:\n      id: example\n      inputs: [{id: name, label: Name, type: text, default: \"'nightly'\"}]\n      submit:\n" + indent(src, "        ")
	case prefix == "Action":
		body = "blocks:\n  - actions:\n" + item(src, "      ")
	case word == "card":
		body = "blocks:\n  - repeat: spec.rules\n    as: rule\n    blocks:\n" + item(src, "      ")
	default:
		body = "blocks:\n" + item(src, "  ")
	}
	panel, err := e.panel(slot, body)
	if err != nil {
		return "", "", err
	}
	defer panel.Close()
	if shown, err = panel.Outline(e.ctx); err != nil {
		return "", "", err
	}
	// The wrapping is not of the example.
	_, shown, _ = strings.Cut(shown, "\n")
	shown = dedent(shown)
	if prefix == "Input" {
		lines := strings.SplitAfter(strings.TrimSuffix(shown, "\n"), "\n")
		shown = strings.TrimSpace(lines[len(lines)-1]) + "\n"
	}
	if prefix != "Action" {
		return shown, "", nil
	}
	for _, a := range panel.Actions(e.ctx) {
		if a.Error != "" {
			return "", "", errors.New(a.Error)
		}
		out, err := k8syaml.Marshal(a.Effect)
		if err != nil {
			return "", "", err
		}
		does = string(out)
	}
	return shown, does, nil
}

func dedent(s string) string {
	by := len(s) - len(strings.TrimLeft(s, " "))
	return strings.TrimPrefix(strings.ReplaceAll("\n"+s, "\n"+strings.Repeat(" ", by), "\n"), "\n")
}

// panel evaluates a template for the widget. A template that does not load, and an
// expression that fails, is an error.
func (e *examples) panel(slot, body string) (*author.Panel, error) {
	src := head
	if slot != "detailTab" {
		src = fmt.Sprintf("schema: ui/1.1\nslot: %s\nid: example\n", slot)
	}
	if err := e.write("ui/example.yaml", src+body); err != nil {
		return nil, err
	}
	p, err := author.Open(e.dir)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	if p.UI.Errors() > 0 {
		return nil, errors.New(ui.Format(p.UI.Problems))
	}
	in := author.Inputs{Objects: []string{}, Data: map[string]author.Datum{"health": {Value: "ok"}}}
	dir := "testdata/ui/detailTab/example/a"
	if slot == "detailTab" {
		in.Object = "object.yaml"
	}
	panel, err := p.Evaluate(e.ctx, p.UI.Templates[0], dir, in)
	if err != nil {
		return nil, err
	}
	if len(panel.Diagnostics) > 0 {
		defer panel.Close()
		return nil, errors.New(panel.Diagnostics[0].Message)
	}
	return panel, nil
}

// stands are what the names in the examples of functions stand for.
var stands = []struct{ name, is string }{
	{"row", "{'type': 'Ready', 'status': 'False', 'metadata': {'labels': {'app': 'web'}}}"},
	{"c", "spec.containers[0]"},
	{"msg", "'a message'"},
	{"results", "[{'result': 'pass'}, {'result': 'pass'}, {'result': 'fail'}]"},
	{"taints", "spec.taints"},
	{"items", "[{'cpu': '250m'}, {'cpu': '1'}]"},
}

// evaluate gives the value of an expression for the widget, as JSON.
func (e *examples) evaluate(expr string) (string, error) {
	if strings.HasPrefix(expr, `"`) && strings.Contains(expr, "${") {
		// It is prose with an expression in it.
		return e.first("  - text: " + expr + "\n")
	}
	expr = strings.ReplaceAll(expr, "data['status']", "'{a: 1}'")
	for _, s := range stands {
		if regexp.MustCompile(`(^|[^\w.'])` + s.name + `[.,)]`).MatchString(expr) {
			expr = "cel.bind(" + s.name + ", " + s.is + ", " + expr + ")"
		}
	}
	q, err := json.Marshal("toJson(" + expr + ")")
	if err != nil {
		return "", err
	}
	return e.first("  - fields:\n      items:\n        - {label: Value, value: {text: " + string(q) + ", maxLines: 0}}\n")
}

// first is the text of the first block, or of its first value.
func (e *examples) first(block string) (string, error) {
	panel, err := e.panel("detailTab", "blocks:\n"+block)
	if err != nil {
		return "", err
	}
	defer panel.Close()
	var m struct {
		Blocks []struct {
			Text  string
			Items []struct{ Value struct{ Text string } }
		}
	}
	if err := json.Unmarshal(panel.JSON, &m); err != nil {
		return "", err
	}
	text := m.Blocks[0].Text
	if len(m.Blocks[0].Items) > 0 {
		text = m.Blocks[0].Items[0].Value.Text
	}
	return "`" + strings.ReplaceAll(text, "|", "\\|") + "`", nil
}
