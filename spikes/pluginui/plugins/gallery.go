// Package plugins holds the ten ported UIs (templates in <plugin>/ui, each
// plugin's manifest) and the fixtures they are drawn against in the
// gallery: synthetic objects, plugin output and data function results.
package plugins

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

//go:embed */manifest.json */ui/*.yaml fixtures/*
var files embed.FS

// Now is the gallery's clock: fixtures are written relative to it, and the
// renderers format ages against it so screenshots are reproducible.
var Now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// Cluster is the cluster name the gallery's host reports.
const Cluster = "prod-eu-1"

// Manifest is the part of a plugin manifest the spike reads. Templates are
// listed under extensions.templates, which the real manifest.v1.json does
// not accept (see the README's product changes).
type Manifest struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Extensions struct {
		Templates []string `json:"templates"`
	} `json:"extensions"`
}

// Entry is one UI of the gallery: a compiled template and the inputs the
// host would give it.
type Entry struct {
	// Name is stable and file-name safe: <plugin>.<template id>[.<variant>].
	Name    string
	Title   string
	Variant string
	T       *tmpl.Compiled
	Env     *tmpl.Env
}

// Resolved is an Entry evaluated.
type Resolved struct {
	Name    string      `json:"name"`
	Title   string      `json:"title"`
	Variant string      `json:"variant,omitempty"`
	Now     string      `json:"now"`
	View    tmpl.View   `json:"view"`
	Diags   []tmpl.Diag `json:"diags,omitempty"`
}

// manifestV1 is the repository's schemas/manifest.v1.json, read from the
// source tree so the spike never validates against a stale copy.
func manifestV1() ([]byte, error) {
	return os.ReadFile(filepath.Join(Spike(), "..", "..", "schemas", "manifest.v1.json"))
}

// Spike is the folder spikes/pluginui, in or below which everything of it runs.
func Spike() string {
	dir, _ := os.Getwd()
	for {
		if _, err := os.Stat(filepath.Join(dir, "plugins", "gallery.go")); err == nil || dir == filepath.Dir(dir) {
			return dir
		}
		dir = filepath.Dir(dir)
	}
}

var manifestSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	raw, err := manifestV1()
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	// The real schema plus one key: extensions.templates.
	ext := doc["properties"].(map[string]any)["extensions"].(map[string]any)
	if ref, ok := ext["$ref"].(string); ok {
		name := path.Base(ref)
		ext = doc["$defs"].(map[string]any)[name].(map[string]any)
	}
	ext["properties"].(map[string]any)["templates"] = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("manifest.v1.json", doc); err != nil {
		return nil, err
	}
	return c.Compile("manifest.v1.json")
})

// LoadPlugin validates dir's manifest and compiles its templates.
func LoadPlugin(dir string) (Manifest, []*tmpl.Compiled, error) {
	var m Manifest
	raw, err := files.ReadFile(dir + "/manifest.json")
	if err != nil {
		return m, nil, err
	}
	sch, err := manifestSchema()
	if err != nil {
		return m, nil, err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return m, nil, err
	}
	if err := sch.Validate(inst); err != nil {
		return m, nil, fmt.Errorf("%s/manifest.json: %w", dir, err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, nil, err
	}
	var out []*tmpl.Compiled
	for _, f := range m.Extensions.Templates {
		data, err := files.ReadFile(dir + "/" + f)
		if err != nil {
			return m, nil, err
		}
		c, err := tmpl.Load(m.Name, f, data)
		if err != nil {
			return m, nil, err
		}
		out = append(out, c)
	}
	return m, out, nil
}

func fixture(name string) (map[string]any, error) {
	data, err := files.ReadFile("fixtures/" + name)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := yaml.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func items(name string) ([]map[string]any, error) {
	obj, err := fixture(name)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, it := range obj["items"].([]any) {
		out = append(out, it.(map[string]any))
	}
	return out, nil
}

// Gallery loads the four plugins and pairs each UI with fixtures: the ten
// UIs, plus three variants of the two synthetic ones (read-only, renewal in
// progress, suspended).
func Gallery() ([]Entry, error) {
	deployments, err := items("deployments.json")
	if err != nil {
		return nil, err
	}
	nodes, err := items("nodes.json")
	if err != nil {
		return nil, err
	}
	cert, err := fixture("certificate.yaml")
	if err != nil {
		return nil, err
	}
	kust, err := fixture("kustomization.yaml")
	if err != nil {
		return nil, err
	}
	addInventory(kust, 260)
	views := tmpl.FixtureViews{"apps.v1.deployments": deployments, "core.v1.nodes": nodes}
	host := func(m Manifest) tmpl.Host {
		return tmpl.Host{Cluster: Cluster, Now: Now, Plugin: m.Name, Version: m.Version}
	}

	var out []Entry
	for _, dir := range []string{"hello-plugin", "node-annotator", "cert-manager-ui", "flux-ui"} {
		m, ts, err := LoadPlugin(dir)
		if err != nil {
			return nil, err
		}
		for _, c := range ts {
			env := &tmpl.Env{Host: host(m), Views: views}
			switch c.T.GVR {
			case "apps.v1.deployments":
				env.Object = deployments[1] // shop/cart, 1 of 2 ready
			case "core.v1.nodes":
				env.Object = nodes[1] // worker-b, two taints
			case "cert-manager.io.v1.certificates":
				env.Object = cert
			case "kustomize.toolkit.fluxcd.io.v1.kustomizations":
				env.Object = kust
			}
			if c.T.Data != nil && c.T.Data.Fn == "clusterHealth" {
				env.Result = ClusterHealth(nodes)
			}
			e := Entry{Name: m.Name + "." + c.T.ID, Title: title(m, c), T: c, Env: env}
			out = append(out, e)
			switch c.T.ID {
			case "certificate-status":
				ro := *env
				ro.Host.ReadOnly = true
				out = append(out, Entry{Name: e.Name + ".read-only", Title: e.Title, Variant: "read-only mode on", T: c, Env: &ro})
				issuing := *env
				issuing.Object = withIssuing(cert)
				out = append(out, Entry{Name: e.Name + ".issuing", Title: e.Title, Variant: "renewal in progress", T: c, Env: &issuing})
			case "kustomization-status":
				sus := *env
				sus.Object = suspended(kust)
				out = append(out, Entry{Name: e.Name + ".suspended", Title: e.Title, Variant: "suspended, not ready", T: c, Env: &sus})
			}
		}
	}
	return out, nil
}

func title(m Manifest, c *tmpl.Compiled) string {
	return fmt.Sprintf("%s · %s · %s", m.Name, c.T.Slot, c.T.Label)
}

// ResolveAll evaluates every entry.
func ResolveAll() ([]Resolved, error) {
	es, err := Gallery()
	if err != nil {
		return nil, err
	}
	out := make([]Resolved, len(es))
	for i, e := range es {
		v, d := e.T.Evaluate(e.Env)
		out[i] = Resolved{Name: e.Name, Title: e.Title, Variant: e.Variant, Now: Now.Format(time.RFC3339), View: v, Diags: d}
	}
	return out, nil
}

// ClusterHealth is what the node-annotator's Wasm data function
// clusterHealth returns (written here in Go; the gallery runs no guest):
// ready and total nodes, and taint keys with their effects and node count.
func ClusterHealth(nodes []map[string]any) map[string]any {
	ready := 0
	type agg struct {
		count   int
		effects []string
	}
	keys := map[string]*agg{}
	for _, n := range nodes {
		p := n["plugins"].(map[string]any)["nodeAnnotator"].(map[string]any)
		if p["readinessSummary"] == "Ready" {
			ready++
		}
		spec, _ := n["spec"].(map[string]any)
		taints, _ := spec["taints"].([]any)
		for _, t := range taints {
			tm := t.(map[string]any)
			k, _ := tm["key"].(string)
			a := keys[k]
			if a == nil {
				a = &agg{}
				keys[k] = a
			}
			a.count++
			if e, _ := tm["effect"].(string); e != "" && !slices.Contains(a.effects, e) {
				a.effects = append(a.effects, e)
			}
		}
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	list := make([]any, 0, len(names))
	for _, k := range names {
		effects := make([]any, len(keys[k].effects))
		for i, e := range keys[k].effects {
			effects[i] = e
		}
		list = append(list, map[string]any{"key": k, "count": int64(keys[k].count), "effects": effects})
	}
	return map[string]any{"ready": int64(ready), "total": int64(len(nodes)), "taintKeys": list}
}

var inventoryKinds = []struct{ group, kind, version string }{
	{"apps", "Deployment", "v1"}, {"", "Service", "v1"}, {"", "ConfigMap", "v1"},
	{"networking.k8s.io", "Ingress", "v1"}, {"", "ServiceAccount", "v1"}, {"autoscaling", "HorizontalPodAutoscaler", "v2"},
	{"policy", "PodDisruptionBudget", "v1"}, {"monitoring.coreos.com", "ServiceMonitor", "v1"},
}

func addInventory(k map[string]any, n int) {
	entries := make([]any, n)
	for i := range n {
		ik := inventoryKinds[i%len(inventoryKinds)]
		entries[i] = map[string]any{"id": fmt.Sprintf("shop_svc-%03d_%s_%s", i/len(inventoryKinds), ik.group, ik.kind), "v": ik.version}
	}
	k["status"].(map[string]any)["inventory"] = map[string]any{"entries": entries}
}

func clone(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func withIssuing(cert map[string]any) map[string]any {
	c := clone(cert)
	st := c["status"].(map[string]any)
	st["conditions"] = append(st["conditions"].([]any), map[string]any{
		"type": "Issuing", "status": "True", "reason": "ManuallyTriggered",
		"message": "Certificate re-issuance manually triggered", "lastTransitionTime": "2026-12-15T11:59:30Z",
	})
	c["plugins"] = map[string]any{"certManagerUi": map[string]any{"state": "Issuing", "message": "Certificate re-issuance manually triggered"}}
	return c
}

func suspended(k map[string]any) map[string]any {
	c := clone(k)
	c["spec"].(map[string]any)["suspend"] = true
	conds := c["status"].(map[string]any)["conditions"].([]any)
	conds[0] = map[string]any{"type": "Ready", "status": "False", "reason": "BuildFailed",
		"message":            "kustomize build failed: accumulating resources: 'clusters/prod/apps/payments' does not exist",
		"lastTransitionTime": "2026-12-15T10:02:00Z"}
	return c
}
