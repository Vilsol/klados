package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin/schema"
	"github.com/Vilsol/klados/internal/resource"
)

// The model goldens (testdata/ui-conformance/models): for every conformance
// template and every valid YAML example of the spec, one directory per
// case holding inputs.yaml (what the template reads) and model.json (the
// model the host must produce). Both renderers and the conformance harness
// read them. Run with -update to rewrite the models.

// caseInputs is a case's inputs.yaml.
type caseInputs struct {
	// Object names a fixture under testdata/ui-conformance/fixtures; Patch
	// is a JSON merge patch over it (null deletes).
	Object string         `json:"object"`
	Patch  map[string]any `json:"patch"`
	// Objects are fixtures with the other objects of the cluster, a document each:
	// lookups, trees and graphs find them. Without any they are loading.
	Objects []string `json:"objects"`
	// Denied are the kinds that the user may not list.
	Denied []string `json:"denied"`
	// Output is the plugin output's state: fresh (default), stale, pending,
	// error, unavailable. Its value is the fixture's plugins.<key>; StaleFor
	// is how long a stale value has been outdated at host.now.
	Output   string `json:"output"`
	StaleFor string `json:"staleFor"`
	Host     struct {
		ClusterID   string         `json:"clusterId"`
		ClusterName string         `json:"clusterName"`
		ReadOnly    bool           `json:"readOnly"`
		Namespaces  []string       `json:"namespaces"`
		Now         string         `json:"now"`
		Locale      string         `json:"locale"`
		GVR         string         `json:"gvr"`
		Settings    map[string]any `json:"settings"`
		// Those of the settings' schema, and the secret ones that are saved.
		SettingDefaults map[string]any `json:"settingDefaults"`
		SecretsSaved    []string       `json:"secretsSaved"`
		Capabilities    []string       `json:"capabilities"`
		Version         string         `json:"version"`
		Health          map[string]any `json:"health"`
	} `json:"host"`
	Data map[string]struct {
		State    string `json:"state"`
		Value    any    `json:"value"`
		Error    string `json:"error"`
		StaleFor string `json:"staleFor"`
		// Incomplete is why the value may lack some.
		Incomplete string `json:"incomplete"`
	} `json:"data"`
	// Metrics are answers by their query, or by "usage cpu" and "usage cpu by container": the values of each
	// series are a minute apart, the last one from host.now.
	Metrics map[string]struct {
		Series []struct {
			Labels map[string]string `json:"labels"`
			Values []float64         `json:"values"`
		} `json:"series"`
		Error       string `json:"error"`
		Fault       bool   `json:"fault"`
		Unavailable string `json:"unavailable"`
		StaleFor    string `json:"staleFor"`
	} `json:"metrics"`
	Views map[string]struct {
		Count   int                       `json:"count"`
		Facets  map[string]map[string]int `json:"facets"`
		Sums    map[string]any            `json:"sums"`
		Missing map[string]int            `json:"missing"`
		State   string                    `json:"state"`
	} `json:"views"`
	Tables map[string]struct {
		Total    *int     `json:"total"`
		Offset   int      `json:"offset"`
		Count    int      `json:"count"`
		Sort     string   `json:"sort"`
		Search   string   `json:"search"`
		Expanded []string `json:"expanded"`
	} `json:"tables"`
	Kinds kinds             `json:"kinds"`
	Tabs  map[string]string `json:"tabs"`
	Input map[string]any    `json:"input"`
	Forms map[string]struct {
		Rev    uint32         `json:"rev"`
		Values map[string]any `json:"values"`
	} `json:"forms"`
	Overview []struct {
		Label  string `json:"label"`
		Plugin string `json:"plugin"`
		Expr   string `json:"expr"`
		As     string `json:"as"`
		Value  any    `json:"value"`
		State  string `json:"state"`
	} `json:"overview"`
	Params  map[string]any `json:"params"`
	Dialog  string         `json:"dialog"`
	Missing []string       `json:"missing"`
}

// kinds is what a cluster serves: the kind and scope of each GVR.
type kinds map[string]struct {
	Kind       string `json:"kind"`
	Namespaced bool   `json:"namespaced"`
}

// knownKinds is a cluster with the kinds that klados knows, and the routes of the Gateway API.
func knownKinds() kinds {
	out := kinds{"gateway.networking.k8s.io.v1.httproutes": {"HTTPRoute", true}}
	for _, d := range resource.BuiltinDescriptors() {
		out[d.GVR()] = struct {
			Kind       string `json:"kind"`
			Namespaced bool   `json:"namespaced"`
		}{d.Kind, !d.ClusterScoped}
	}
	return out
}

func (k kinds) Resolve(group, kind string) (string, bool) {
	for gvr, r := range k {
		if r.Kind == kind && strings.HasPrefix(gvr, orText(group, "core")+".v") {
			return gvr, true
		}
	}
	return "", false
}

func (k kinds) Served(gvr string) bool { return k[gvr].Kind != "" }

func (k kinds) Kind(gvr string) string { return k[gvr].Kind }

func (k kinds) ClusterScoped(gvr string) bool { return k.Served(gvr) && !k[gvr].Namespaced }

// fixedNow is the host's clock in every case that does not set one.
var fixedNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func conformanceDir(t testing.TB, parts ...string) string {
	return filepath.Join(append([]string{repoRoot(t), "testdata", "ui-conformance"}, parts...)...)
}

// readValue reads YAML or JSON into JSON-shaped Go values with int64 and
// float64 numbers, as the realtime cache decodes objects.
func readValue(t testing.TB, src []byte) any {
	t.Helper()
	js, err := k8syaml.YAMLToJSON(src)
	if err != nil {
		t.Fatalf("not YAML: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(js))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return normalise(v)
}

func mergePatch(dst map[string]any, patch map[string]any) map[string]any {
	out := make(map[string]any, len(dst))
	for k, v := range dst {
		out[k] = v
	}
	for k, v := range patch {
		if v == nil {
			delete(out, k)
			continue
		}
		pm, ok := v.(map[string]any)
		dm, ok2 := out[k].(map[string]any)
		if ok && ok2 {
			out[k] = mergePatch(dm, pm)
			continue
		}
		out[k] = v
	}
	return out
}

// caseBindings turns a case's inputs into bindings for template t.
func caseBindings(t testing.TB, tmpl *Template, plugin, version string, in caseInputs) (*Bindings, string) {
	t.Helper()
	b := &Bindings{Params: in.Params, Input: in.Input, Tabs: in.Tabs, Missing: in.Missing}
	for _, f := range in.Overview {
		b.Overview = append(b.Overview, OverviewField{Label: f.Label, Plugin: f.Plugin, Expr: f.Expr, As: f.As, Value: normalise(f.Value), State: f.State})
	}
	if in.Kinds != nil {
		b.Kinds = in.Kinds
	}
	for id, f := range in.Forms {
		if b.Forms == nil {
			b.Forms = map[string]FormValues{}
		}
		values, ok := tmpl.UpdateForm(in.Dialog, id, FormValues{}, f.Rev, normalise(f.Values).(map[string]any))
		testza.AssertTrue(t, ok, id)
		b.Forms[id] = values
	}
	h := in.Host
	b.Host = Host{ClusterID: orText(h.ClusterID, "k0a1b2c3d4e"), ClusterName: orText(h.ClusterName, "test"), ReadOnly: h.ReadOnly,
		Namespaces: h.Namespaces, Now: fixedNow, Plugin: plugin, PluginVersion: version, Settings: h.Settings, SettingDefaults: h.SettingDefaults, SecretsSaved: h.SecretsSaved, Locale: h.Locale,
		GVR: h.GVR, Capabilities: h.Capabilities, Version: orText(h.Version, "v1.31.2"), Health: h.Health}
	if h.Now != "" {
		now, err := time.Parse(time.RFC3339, h.Now)
		testza.AssertNoError(t, err)
		b.Host.Now = now
	}
	if in.Object != "" {
		src, err := os.ReadFile(conformanceDir(t, "fixtures", in.Object))
		testza.AssertNoError(t, err)
		obj := readValue(t, src).(map[string]any)
		if in.Patch != nil {
			// Back through JSON, for whole numbers to be int64 as in the cache.
			js, err := json.Marshal(in.Patch)
			testza.AssertNoError(t, err)
			obj = mergePatch(obj, readValue(t, js).(map[string]any))
		}
		var out any
		if p, ok := obj["plugins"].(map[string]any); ok {
			out = p[tmpl.OwnKey]
			delete(obj, "plugins")
		}
		b.Object = obj
		b.Output = Output{State: OutputFresh, Value: out}
		switch in.Output {
		case "stale":
			d, err := time.ParseDuration(orText(in.StaleFor, "5s"))
			testza.AssertNoError(t, err)
			b.Output.State, b.Output.StaleSince = OutputStale, b.Host.Now.Add(-d)
		case "pending":
			b.Output = Output{State: OutputPending}
		case "error":
			b.Output = Output{State: OutputError, Reason: "the enricher timed out"}
		case "unavailable":
			b.Output = Output{State: OutputUnavailable}
		}
	}
	if len(in.Data) > 0 {
		b.Data = map[string]DataResult{}
		for name, d := range in.Data {
			// Through JSON, for whole numbers to be int64 as in what a data function answers.
			js, err := json.Marshal(d.Value)
			testza.AssertNoError(t, err)
			r := DataResult{Value: readValue(t, js), Error: d.Error, Incomplete: d.Incomplete}
			switch d.State {
			case "", "ready":
				r.State = DataReady
			case "error":
				r.State = DataError
			case "unavailable":
				r.State = DataUnavailable
			default:
				r.State = DataPending
			}
			if d.StaleFor != "" {
				dur, err := time.ParseDuration(d.StaleFor)
				testza.AssertNoError(t, err)
				r.Since = b.Host.Now.Add(-dur)
			}
			b.Data[name] = r
		}
	}
	if len(in.Metrics) > 0 {
		answers := map[string]*MetricAnswer{}
		for query, m := range in.Metrics {
			a := &MetricAnswer{Known: m.Series != nil, Error: m.Error, Fault: m.Fault, Unavailable: m.Unavailable}
			for _, s := range m.Series {
				one := metrics.TimeSeries{Labels: s.Labels}
				for i, v := range s.Values {
					one.Points = append(one.Points, metrics.TimeSeriesPoint{Timestamp: b.Host.Now.Unix() - int64(len(s.Values)-1-i)*60, Value: v})
				}
				a.Series = append(a.Series, one)
			}
			if m.StaleFor != "" {
				d, err := time.ParseDuration(m.StaleFor)
				testza.AssertNoError(t, err)
				a.Since = b.Host.Now.Add(-d)
			}
			answers[query] = a
		}
		of := func(q MetricQuery) *MetricAnswer {
			if q.By != "" {
				return answers["usage "+q.Usage+" by "+q.By]
			}
			return answers[orText(q.Query, "usage "+q.Usage)]
		}
		for _, r := range Sources(t.Context(), tmpl, b) { // no fixture has queries of what others gave
			if r.Kind == "metric" && r.Failed == nil {
				if b.Data == nil {
					b.Data = map[string]DataResult{}
				}
				b.Data[r.Name] = of(r.Metric).Result(r.Metric)
			}
		}
		b.Metrics = map[string]*MetricAnswer{}
		for key, q := range Evaluate(t.Context(), tmpl, b).Metrics {
			b.Metrics[key] = of(q)
		}
		b.Spent = 0
	}
	if len(in.Views) > 0 {
		b.Views = map[string]ViewSummary{}
		for name, v := range in.Views {
			b.Views[name] = ViewSummary{Count: v.Count, Facets: v.Facets, Missing: v.Missing, State: v.State}
			if v.Sums != nil {
				s := b.Views[name]
				js, err := json.Marshal(v.Sums)
				testza.AssertNoError(t, err)
				s.Sums, _ = readValue(t, js).(map[string]any)
				b.Views[name] = s
			}
		}
	}
	if len(in.Tables) > 0 {
		b.Tables = map[string]TableState{}
		for k, v := range in.Tables {
			b.Tables[k] = TableState{Total: v.Total, Offset: v.Offset, Count: v.Count, Sort: v.Sort, Search: v.Search, Expanded: v.Expanded}
		}
	}
	return b, in.Dialog
}

var (
	modelSchemaOnce sync.Once
	modelSchemaVal  *jsonschema.Schema
	modelSchemaErr  error
)

func modelSchema(t testing.TB) *jsonschema.Schema {
	t.Helper()
	modelSchemaOnce.Do(func() {
		c, err := schema.NewCompiler()
		if err != nil {
			modelSchemaErr = err
			return
		}
		c.AssertFormat()
		modelSchemaVal, modelSchemaErr = c.Compile(schema.UIModelName)
	})
	testza.AssertNoError(t, modelSchemaErr)
	return modelSchemaVal
}

// assertValidModel checks a model against schemas/ui-model.v1.json.
func assertValidModel(t testing.TB, js []byte) {
	t.Helper()
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	testza.AssertNoError(t, err)
	if err := modelSchema(t).Validate(v); err != nil {
		t.Errorf("the model does not validate against ui-model.v1.json: %v\n%s", err, js)
	}
}

// clusterOf is the cluster with the objects of a case.
func clusterOf(t testing.TB, in caseInputs) *objects {
	t.Helper()
	o := &objects{t: t, kinds: in.Kinds, denied: in.Denied, byGVR: map[string][]map[string]any{}}
	for _, file := range in.Objects {
		src, err := os.ReadFile(conformanceDir(t, "fixtures", file))
		testza.AssertNoError(t, err)
		for _, doc := range strings.Split(string(src), "\n---\n") {
			obj := readValue(t, []byte(doc)).(map[string]any)
			group, _, grouped := strings.Cut(obj["apiVersion"].(string), "/")
			if !grouped {
				group = ""
			}
			gvr, ok := in.Kinds.Resolve(group, obj["kind"].(string))
			testza.AssertTrue(t, ok, obj["kind"])
			o.byGVR[gvr] = append(o.byGVR[gvr], obj)
		}
	}
	return o
}

func marshalModel(t testing.TB, m *Model) []byte {
	t.Helper()
	js, err := json.MarshalIndent(m, "", "  ")
	testza.AssertNoError(t, err)
	return append(js, '\n')
}

// runCases evaluates every case under dir against tmpl and compares its
// model with the golden.
func runModelCases(t *testing.T, dir string, tmpl *Template, plugin, version string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Errorf("%s has no cases: %v", dir, err)
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		caseDir := filepath.Join(dir, e.Name())
		src, err := os.ReadFile(filepath.Join(caseDir, "inputs.yaml"))
		if err != nil {
			t.Errorf("%s: %v", caseDir, err)
			continue
		}
		n++
		t.Run(e.Name(), func(t *testing.T) {
			var in caseInputs
			testza.AssertNoError(t, k8syaml.UnmarshalStrict(src, &in))
			if in.Kinds == nil && in.Objects != nil && plugin == App {
				in.Kinds = knownKinds()
			}
			b, dialog := caseBindings(t, tmpl, plugin, version, in)
			evaluate := func() *Result {
				if dialog != "" {
					return EvaluateDialog(context.Background(), tmpl, dialog, b)
				}
				return Evaluate(context.Background(), tmpl, b)
			}
			var r *Result
			if in.Objects == nil {
				r = evaluate()
			} else {
				perms := ManifestPermissions(manifest(t, orText(conformanceManifests[plugin], specSnippetManifest)))
				if plugin == App {
					perms = func(string, string) bool { return true }
				}
				cluster := clusterOf(t, in)
				given := b.Data
				for range tmpl.SourceLevels() {
					b.Data = ResolveSources(context.Background(), Sources(context.Background(), tmpl, b), cluster, perms)
					maps.Copy(b.Data, given)
				}
				r = WithReads(context.Background(), b, cluster, perms, evaluate)
			}
			if r.Model == nil {
				t.Fatalf("no model: status %d %s", r.Status, r.Message)
			}
			got := marshalModel(t, r.Model)
			assertValidModel(t, got)
			golden := filepath.Join(caseDir, "model.json")
			if *update {
				testza.AssertNoError(t, os.WriteFile(golden, got, 0o640))
				return
			}
			want, err := os.ReadFile(golden)
			testza.AssertNoError(t, err, "run with -update to write it")
			testza.AssertEqual(t, string(want), string(got))
		})
	}
	return n
}

func conformanceSet(t testing.TB, name string) *Set {
	t.Helper()
	files := map[string]string{}
	for pattern, dir := range map[string]string{"*.yaml": "ui/", "fragments/*.yaml": "ui/fragments/", "strings/*.json": "strings/"} {
		found, _ := filepath.Glob(conformanceDir(t, "templates", name, pattern))
		for _, f := range found {
			b, err := os.ReadFile(f)
			testza.AssertNoError(t, err)
			files[dir+filepath.Base(f)] = string(b)
		}
	}
	set := loadPlugin(t, plugin(t, files), manifest(t, conformanceManifests[name]))
	testza.AssertEqual(t, "", problemLines(slices.DeleteFunc(slices.Clone(set.Problems), func(p Problem) bool {
		// Of a list with more than about 50 items, more than a pod has containers or
		// a report results, such a cell may fail, and is then counted as left out.
		return strings.HasPrefix(p.Path, "/views/") && strings.Contains(p.Message, "its worst case may cost")
	})))
	return set
}

// Every conformance template has model cases, and each gives its golden.
func TestConformanceModels(t *testing.T) {
	names := sortedKeys(conformanceManifests)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			set := conformanceSet(t, name)
			m := manifest(t, conformanceManifests[name])
			for _, tmpl := range set.Templates {
				t.Run(tmpl.ID, func(t *testing.T) {
					n := runModelCases(t, conformanceDir(t, "models", name, tmpl.ID), tmpl, m.Name, m.Version)
					testza.AssertTrue(t, n > 0, "no cases for "+tmpl.ID)
				})
			}
		})
	}
}

// Every valid YAML example of the spec has model cases.
func TestSpecExampleModels(t *testing.T) {
	var names []string
	for n := range specSnippets {
		names = append(names, n)
	}
	sort.Strings(names)
	fences := map[string]fence{}
	for _, f := range specFences(t) {
		fences[f.Name] = f
	}
	for _, name := range names {
		sn := specSnippets[name]
		f, ok := fences[name]
		testza.AssertTrue(t, ok, name)
		dirName := strings.ReplaceAll(name, "#", "-")
		t.Run(dirName, func(t *testing.T) {
			src := snippetTemplate(sn.kind, sn.slot, sn.gvr, sn.extra, string(f.Body))
			m := manifest(t, specSnippetManifest)
			if sn.name != "" {
				m.Name = sn.name
			}
			set := loadPlugin(t, plugin(t, map[string]string{"ui/example.yaml": src}), m)
			testza.AssertEqual(t, 1, len(set.Templates), problemLines(set.Problems))
			n := runModelCases(t, conformanceDir(t, "models", "spec", dirName), set.Templates[0], m.Name, m.Version)
			testza.AssertTrue(t, n > 0, "no cases for "+name)
		})
	}
}
