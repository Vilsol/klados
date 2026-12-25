package author

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// Inputs is the inputs.yaml of a case: what a template reads. All of it is
// optional. The conformance suite (docs/PLUGIN_UI.md, 14.5) has the same.
type Inputs struct {
	// Object is the file of the panel's object, from the case's folder; the case's
	// object.yaml when there is one. Its plugins.<key> is the output of the
	// plugin's enricher. Patch is a JSON merge patch over it.
	Object string         `json:"object"`
	Patch  map[string]any `json:"patch"`
	// Objects are files with the other objects of the cluster: lookups and views
	// find them. Without any, not even an empty list, they are loading.
	Objects []string `json:"objects"`
	// Output is the state of the enricher's output: fresh, stale (for StaleFor),
	// pending, error or unavailable.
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
		// SettingDefaults are given over those of the manifest, SecretsSaved are the
		// secret settings that have a value.
		SettingDefaults map[string]any `json:"settingDefaults"`
		SecretsSaved    []string       `json:"secretsSaved"`
		Capabilities    []string       `json:"capabilities"`
		Version         string         `json:"version"`
	} `json:"host"`
	// Data are the results of data sources, by name.
	Data map[string]Datum `json:"data"`
	// Metrics are the answers of Prometheus by query, or by "usage cpu" and "usage
	// cpu by container". Without any they are loading.
	Metrics map[string]Metric `json:"metrics"`
	Views   map[string]struct {
		Count   int                       `json:"count"`
		Facets  map[string]map[string]int `json:"facets"`
		Sums    map[string]any            `json:"sums"`
		Missing map[string]int            `json:"missing"`
		State   string                    `json:"state"`
	} `json:"views"`
	Tables map[string]Table `json:"tables"`
	// Tabs are the chosen tabs, by the key of their block.
	Tabs map[string]string `json:"tabs"`
	// Tab is a tab to open by its id alone, in the first tabs block that has it.
	Tab string `json:"tab"`
	// Forms are what the user has put into the forms, by id; "" is a dialog's.
	Forms map[string]struct {
		Rev    uint32         `json:"rev"`
		Values map[string]any `json:"values"`
	} `json:"forms"`
	Input  map[string]any `json:"input"`
	Params map[string]any `json:"params"`
	// Dialog evaluates that dialog of the template instead.
	Dialog  string   `json:"dialog"`
	Missing []string `json:"missing"`
	// Kinds are what the cluster serves besides what klados knows, by GVR.
	Kinds map[string]kindOf `json:"kinds"`
	// Wasm has the plugin's module compute what is not given: its data functions'
	// results and its enricher's output.
	Wasm bool `json:"wasm"`

	// state is one of States.
	state string
}

// Table is what the user did in a table: the window of a paged one, open rows.
type Table struct {
	Total    *int     `json:"total"`
	Offset   int      `json:"offset"`
	Count    int      `json:"count"`
	Sort     string   `json:"sort"`
	Search   string   `json:"search"`
	Expanded []string `json:"expanded"`
}

// Metric is an answer. The values of a series are a minute apart, the last one
// is of host.now.
type Metric struct {
	Series []struct {
		Labels map[string]string `json:"labels"`
		Values []float64         `json:"values"`
	} `json:"series"`
	Error       string `json:"error"`
	Fault       bool   `json:"fault"` // the query is wrong
	Unavailable string `json:"unavailable"`
	StaleFor    string `json:"staleFor"`
}

// Datum is the result of a data source: ready when it has no state.
type Datum struct {
	State      string `json:"state"`
	Value      any    `json:"value"`
	Error      string `json:"error"`
	StaleFor   string `json:"staleFor"`
	Incomplete string `json:"incomplete"`
}

// now is the host's clock where nothing sets one, so that a case gives the same
// on every day.
var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

const (
	inputsFile = "inputs.yaml"
	objectFile = "object.yaml"
)

// Case is one test case of a template: a folder testdata/ui/<slot>/<id>/<name>.
type Case struct {
	Dir      string
	Template *ui.Template
	Name     string
}

// Cases finds the cases of the plugin's templates. A folder that belongs to no
// template is an error, for a renamed template must not lose its tests.
func (p *Plugin) Cases() (out []Case, err error) {
	dirs, err := fs.Glob(p.files, "testdata/ui/*/*/*")
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		if fi, err := fs.Stat(p.files, dir); err != nil || !fi.IsDir() {
			continue
		}
		slot, id := path.Base(path.Dir(path.Dir(dir))), path.Base(path.Dir(dir))
		t := p.UI.Template(slot, id)
		if t == nil {
			return nil, fmt.Errorf("%s: no template %s/%s loaded; klados plugin check says why", dir, slot, id)
		}
		out = append(out, Case{dir, t, path.Base(dir)})
	}
	return out, nil
}

// Inputs reads what the case's folder has of them.
func (p *Plugin) inputs(dir string) (in Inputs, err error) {
	src, err := p.readFile(dir, inputsFile)
	if errors.Is(err, fs.ErrNotExist) {
		src = nil
	} else if err != nil {
		return in, err
	}
	if err := strictly(path.Join(dir, inputsFile), src, &in); err != nil {
		return in, err
	}
	if in.Object == "" {
		if _, err := fs.Stat(p.files, path.Join(dir, objectFile)); err == nil {
			in.Object = objectFile
		}
	}
	return in, nil
}

// strictly reads the YAML of a file of a case into v, a pointer to a struct, and says
// of a field that is not there where it stands, and which there are.
func strictly(file string, src []byte, v any) error {
	err := k8syaml.UnmarshalStrict(src, v)
	if err == nil {
		return nil
	}
	var doc yaml.Node
	if yaml.Unmarshal(src, &doc) == nil && len(doc.Content) == 1 {
		if key, takes := unknownKey(doc.Content[0], reflect.TypeOf(v)); key != nil {
			hint := ui.DidYouMean(key.Value, takes)
			if hint != "" {
				hint += " "
			}
			return fmt.Errorf("%s:%d:%d: unknown field %q; %sthe fields are %s, and docs/plugin-ui/test-cases.md has what is in them", file, key.Line, key.Column, key.Value, hint, strings.Join(takes, ", "))
		}
	}
	return fmt.Errorf("%s: %w", file, err)
}

// unknownKey is the first key in n that a value of the type of has no field for, and
// the fields that it has.
func unknownKey(n *yaml.Node, of reflect.Type) (key *yaml.Node, takes []string) {
	for of.Kind() == reflect.Pointer {
		of = of.Elem()
	}
	switch {
	case n.Kind == yaml.SequenceNode && of.Kind() == reflect.Slice:
		for _, i := range n.Content {
			if key, takes = unknownKey(i, of.Elem()); key != nil {
				return key, takes
			}
		}
	case n.Kind == yaml.MappingNode && of.Kind() == reflect.Map:
		for i := 1; i < len(n.Content); i += 2 {
			if key, takes = unknownKey(n.Content[i], of.Elem()); key != nil {
				return key, takes
			}
		}
	case n.Kind == yaml.MappingNode && of.Kind() == reflect.Struct:
		fields := map[string]reflect.Type{}
		for f := range of.Fields() {
			if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" {
				fields[name], takes = f.Type, append(takes, name)
			}
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			field, ok := fields[n.Content[i].Value]
			if !ok {
				return n.Content[i], takes
			}
			if in, has := unknownKey(n.Content[i+1], field); in != nil {
				return in, has
			}
		}
	}
	return nil, nil
}

// Panel is a template evaluated for the inputs of a case, or for an object.
type Panel struct {
	*ui.Result
	Template *ui.Template
	Dialog   string
	bindings *ui.Bindings
	world    *world
}

func (p *Panel) Close() { p.world.close() }

// Evaluate gives the panel of template t for in, whose files are named from the
// folder dir of the plugin.
func (p *Plugin) Evaluate(ctx context.Context, t *ui.Template, dir string, in Inputs) (*Panel, error) {
	var objects []map[string]any
	for _, file := range in.Objects {
		more, err := p.objects(dir, file)
		if err != nil {
			return nil, err
		}
		objects = append(objects, more...)
	}
	var about map[string]any
	if in.Object != "" {
		one, err := p.objects(dir, in.Object)
		if err != nil {
			return nil, err
		}
		if len(one) != 1 {
			return nil, fmt.Errorf("%s has %d objects; a panel is about one", in.Object, len(one))
		}
		patch, _ := whole(in.Patch).(map[string]any)
		about = mergePatch(one[0], patch)
	} else if aboutObject(t) && in.Dialog == "" {
		return nil, fmt.Errorf("a template of the slot %s is about an object: add %s", t.Slot, objectFile)
	}
	if gvr := in.Host.GVR; about != nil {
		t = p.of(t, gvrOf(about))
	} else if gvr != "" {
		t = p.of(t, gvr)
	}
	b, err := p.bindings(t, in, about)
	if err != nil {
		return nil, err
	}
	if about != nil {
		objects = append(objects, about)
	}
	return p.panel(ctx, t, objects, in, b)
}

func (p *Plugin) panel(ctx context.Context, t *ui.Template, objects []map[string]any, in Inputs, b *ui.Bindings) (*Panel, error) {
	if in.state == "empty" {
		objects, b.Object, in.Objects = nil, bare(b.Object), []string{}
		b.Output, b.Data, b.Views, b.Tables = ui.Output{State: ui.OutputFresh}, nil, nil, nil
		if b.Object != nil {
			objects = []map[string]any{b.Object}
		}
	}
	w, err := newWorld(ctx, objects, in.Kinds)
	if err != nil {
		return nil, err
	}
	w.absent = in.Objects == nil
	for range t.SourceLevels() {
		if in.Wasm {
			if err := p.compute(ctx, t, w, b, in); err != nil {
				w.close()
				return nil, err
			}
		}
		w.bind(ctx, t, b, ui.ManifestPermissions(p.Manifest))
		if len(in.Metrics) > 0 {
			if err := in.answers(ctx, t, b); err != nil {
				w.close()
				return nil, err
			}
		}
	}
	panel := &Panel{Template: t, Dialog: in.Dialog, bindings: b, world: w}
	if in.state != "" {
		panel.force(ctx, in.state)
	}
	evaluate := func() {
		panel.Result = w.evaluate(ctx, t, in.Dialog, b, ui.ManifestPermissions(p.Manifest), in.state == "loading")
	}
	evaluate()
	if in.Tab != "" {
		block, ids := tabsWith(panel.JSON, in.Tab)
		if block == "" {
			panel.Close()
			return nil, &LacksError{Template: templateName(t), What: "tab", ID: in.Tab, Has: ids}
		}
		b.Tabs = maps.Clone(b.Tabs)
		if b.Tabs == nil {
			b.Tabs = map[string]string{}
		}
		b.Tabs[block] = in.Tab
		evaluate()
	}
	return panel, nil
}

// LacksError: a template has no tab or dialog of that id where it was looked for.
type LacksError struct {
	Template, What, ID string
	Has                []string
}

func (e *LacksError) Error() string {
	return fmt.Sprintf("%s has no %s %s; it has %s", e.Template, e.What, e.ID, orElse(strings.Join(e.Has, ", "), "none"))
}

// tabsWith is the key of the first tabs block of a model with the tab id, or "" and
// the ids of all tabs that it shows.
func tabsWith(model []byte, id string) (block string, ids []string) {
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case node:
			if str(v, "t") == "tabs" {
				for _, tab := range nodes(v, "tabs") {
					if ids = append(ids, str(tab, "id")); str(tab, "id") == id && block == "" {
						block = str(v, "k")
					}
				}
			}
			for _, key := range slices.Sorted(maps.Keys(v)) {
				walk(v[key])
			}
		case []any:
			for _, i := range v {
				walk(i)
			}
		}
	}
	var m node
	if json.Unmarshal(model, &m) == nil {
		walk(m)
	}
	return block, ids
}

func (p *Plugin) objects(dir, file string) ([]map[string]any, error) {
	src, err := p.readFile(dir, file)
	if err != nil {
		return nil, err
	}
	out, err := Objects(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return out, nil
}

// bindings are what in says, without what the world has to answer.
func (p *Plugin) bindings(t *ui.Template, in Inputs, about map[string]any) (*ui.Bindings, error) {
	if in.Dialog != "" && obj(t.Raw, "dialogs")[in.Dialog] == nil {
		return nil, &LacksError{Template: templateName(t), What: "dialog", ID: in.Dialog, Has: slices.Sorted(maps.Keys(obj(t.Raw, "dialogs")))}
	}
	b := &ui.Bindings{Tabs: in.Tabs, Missing: in.Missing}
	b.Params, _ = whole(in.Params).(map[string]any)
	b.Input, _ = whole(in.Input).(map[string]any)
	for id, f := range in.Forms {
		values, _ := whole(f.Values).(map[string]any)
		held, ok := t.UpdateForm(in.Dialog, id, ui.FormValues{}, f.Rev, values)
		if !ok {
			return nil, fmt.Errorf("forms: %s has no form %q", templateName(t), id)
		}
		if b.Forms == nil {
			b.Forms = map[string]ui.FormValues{}
		}
		b.Forms[id] = held
	}
	h := in.Host
	settings, _ := whole(h.Settings).(map[string]any)
	b.Host = ui.Host{
		ClusterID: orElse(h.ClusterID, contextID), ClusterName: orElse(h.ClusterName, contextName), ReadOnly: h.ReadOnly,
		Namespaces: h.Namespaces, Now: now, Plugin: p.Manifest.Name, PluginVersion: p.Manifest.Version,
		Settings: p.settings(settings), Locale: h.Locale, GVR: orElse(h.GVR, t.GVR), Capabilities: h.Capabilities, Version: orElse(h.Version, "v1.31.2"),
		SettingDefaults: p.settings(nil), SecretsSaved: h.SecretsSaved,
	}
	defaults, _ := whole(h.SettingDefaults).(map[string]any)
	maps.Copy(b.Host.SettingDefaults, defaults)
	if h.Now != "" {
		at, err := time.Parse(time.RFC3339, h.Now)
		if err != nil {
			return nil, fmt.Errorf("host.now: %w", err)
		}
		b.Host.Now = at
	}
	if about != nil {
		if err := p.about(t, b, about, in.Output, in.StaleFor); err != nil {
			return nil, err
		}
	}
	for name, d := range in.Data {
		r := ui.DataResult{Value: whole(d.Value), Error: d.Error, Incomplete: d.Incomplete}
		switch d.State {
		case "", "ready":
			r.State = ui.DataReady
		case "error":
			r.State = ui.DataError
		case "unavailable":
			r.State = ui.DataUnavailable
		case "pending":
			r.State = ui.DataPending
		default:
			return nil, fmt.Errorf("data.%s.state: %s is not ready, pending, error or unavailable", name, d.State)
		}
		if d.StaleFor != "" {
			since, err := time.ParseDuration(d.StaleFor)
			if err != nil {
				return nil, fmt.Errorf("data.%s.staleFor: %w", name, err)
			}
			r.Since = b.Host.Now.Add(-since)
		}
		if b.Data == nil {
			b.Data = map[string]ui.DataResult{}
		}
		b.Data[name] = r
	}
	for name, v := range in.Views {
		if b.Views == nil {
			b.Views = map[string]ui.ViewSummary{}
		}
		sums, _ := whole(v.Sums).(map[string]any)
		b.Views[name] = ui.ViewSummary{Count: v.Count, Facets: v.Facets, Sums: sums, Missing: v.Missing, State: orElse(v.State, "live")}
	}
	for k, v := range in.Tables {
		if b.Tables == nil {
			b.Tables = map[string]ui.TableState{}
		}
		b.Tables[k] = ui.TableState{Total: v.Total, Offset: v.Offset, Count: v.Count, Sort: v.Sort, Search: v.Search, Expanded: v.Expanded}
	}
	return b, nil
}

// answers gives b what in says that Prometheus answers.
func (in Inputs) answers(ctx context.Context, t *ui.Template, b *ui.Bindings) error {
	all := map[string]*ui.MetricAnswer{}
	for query, m := range in.Metrics {
		a := &ui.MetricAnswer{Known: m.Series != nil, Error: m.Error, Fault: m.Fault, Unavailable: m.Unavailable}
		for _, s := range m.Series {
			one := metrics.TimeSeries{Labels: s.Labels}
			for i, v := range s.Values {
				one.Points = append(one.Points, metrics.TimeSeriesPoint{Timestamp: b.Host.Now.Unix() - int64(len(s.Values)-1-i)*60, Value: v})
			}
			a.Series = append(a.Series, one)
		}
		if m.StaleFor != "" {
			since, err := time.ParseDuration(m.StaleFor)
			if err != nil {
				return fmt.Errorf("metrics.%s.staleFor: %w", query, err)
			}
			a.Since = b.Host.Now.Add(-since)
		}
		all[query] = a
	}
	of := func(q ui.MetricQuery) *ui.MetricAnswer {
		if q.By != "" {
			return all["usage "+q.Usage+" by "+q.By]
		}
		return all[orElse(q.Query, "usage "+q.Usage)]
	}
	for _, r := range ui.Sources(ctx, t, b) {
		if _, given := b.Data[r.Name]; r.Kind == "metric" && r.Failed == nil && !given && of(r.Metric) != nil {
			if b.Data == nil {
				b.Data = map[string]ui.DataResult{}
			}
			b.Data[r.Name] = of(r.Metric).Result(r.Metric)
		}
	}
	b.Metrics = map[string]*ui.MetricAnswer{}
	for key, q := range evaluate(ctx, t, in.Dialog, b).Metrics {
		b.Metrics[key] = of(q)
	}
	b.Spent = 0
	return nil
}

// globalSlots have a kind and no object.
var globalSlots = []string{"listBanner", "createForm"}

// about makes b that of obj, whose plugins.<key> is the output of the plugin's
// enricher.
func (p *Plugin) about(t *ui.Template, b *ui.Bindings, obj map[string]any, state, staleFor string) error {
	outputs, _ := obj["plugins"].(map[string]any)
	value, given := outputs[t.OwnKey]
	b.Object, b.Output = raw(obj), ui.Output{State: ui.OutputFresh, Value: value}
	if state == "" && !given && p.enriches(t.GVR) {
		state = "pending"
	}
	switch state {
	case "", "fresh":
	case "stale":
		since, err := time.ParseDuration(orElse(staleFor, "5s"))
		if err != nil {
			return fmt.Errorf("staleFor: %w", err)
		}
		b.Output.State, b.Output.StaleSince = ui.OutputStale, b.Host.Now.Add(-since)
	case "pending":
		b.Output = ui.Output{State: ui.OutputPending}
	case "error":
		b.Output = ui.Output{State: ui.OutputError, Reason: "the enricher timed out"}
	case "unavailable":
		b.Output = ui.Output{State: ui.OutputUnavailable}
	default:
		return fmt.Errorf("output: %s is not fresh, stale, pending, error or unavailable", state)
	}
	return nil
}

func (p *Plugin) enriches(gvr string) bool {
	e := p.Manifest.Extensions
	return e != nil && e.Enrichers != nil && slices.Contains(e.Enrichers.Gvrs, gvr)
}

// settings are given over the defaults of the plugin's settings.
func (p *Plugin) settings(given map[string]any) map[string]any {
	out := map[string]any{}
	if e := p.Manifest.Extensions; e != nil && e.Settings != nil {
		schema, _ := whole(e.Settings.Schema).(map[string]any)
		for name, prop := range obj(schema, "properties") {
			if m, ok := prop.(map[string]any); ok && m["default"] != nil {
				out[name] = m["default"]
			}
		}
	}
	for name, v := range given {
		out[name] = v
	}
	return out
}

// Action is an action of a panel and what it would do. Nothing here does it.
type Action struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// Row is the object of the view table's row that it was resolved for, or for a
	// bulk action the key of the row.
	Row      string  `json:"row,omitempty"`
	Mutates  bool    `json:"mutates,omitempty"`
	Disabled string  `json:"disabled,omitempty"`
	Target   *ui.Ref `json:"target,omitempty"`
	// Effect is what klados does for it, without what is sensitive.
	Effect map[string]any `json:"effect,omitempty"`
	// Success is what happens when it was done.
	Success *ui.Success `json:"onSuccess,omitempty"`
	// Then is what follows it, with the same click.
	Then  *Action `json:"then,omitempty"`
	Error string  `json:"error,omitempty"`
}

// Actions resolves every action that the panel shows, in the order of its model.
func (p *Panel) Actions(ctx context.Context) []Action {
	var out []Action
	if p.Model == nil {
		return out
	}
	var m node
	if err := json.Unmarshal(p.JSON, &m); err != nil {
		return out
	}
	var walk func(v any, table string)
	walk = func(v any, table string) {
		switch v := v.(type) {
		case node:
			if str(v, "t") == "action" {
				if a, ok := p.action(ctx, v, table); ok {
					out = append(out, a)
				}
				return
			}
			if str(v, "t") == "table" && str(v, "source") == "view" {
				table = str(v, "k")
			}
			keys := make([]string, 0, len(v))
			for key := range v {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			for _, key := range keys {
				walk(v[key], table)
			}
		case []any:
			for _, i := range v {
				walk(i, table)
			}
		}
	}
	walk(m, "")
	return out
}

// action resolves an action of the model; one of the rows of a view table for the
// first row of it. false: it is klados' own, as opening a row is.
func (p *Panel) action(ctx context.Context, n node, table string) (Action, bool) {
	var row *ui.Row
	a := Action{Key: str(n, "k"), Label: str(n, "label"), Kind: str(n, "kind")}
	if t, ok := p.Tables[table]; ok && !p.world.absent {
		if o := p.world.firstRow(ctx, t.Query); o != nil {
			row = p.row(o)
			a.Row = subject(o)
		}
	}
	a = p.resolve(ctx, a, row)
	return a, a.Error != ui.ErrNoAction.Error()
}

func (p *Panel) row(o map[string]any) *ui.Row {
	return &ui.Row{Object: raw(o), Output: ui.Output{State: ui.OutputFresh, Value: obj(o, "plugins")[p.Template.OwnKey]}}
}

func (p *Panel) resolve(ctx context.Context, a Action, row *ui.Row) Action {
	f, err := ui.FindAction(ctx, p.Template, p.Dialog, p.bindings, a.Key)
	var r *ui.ResolvedAction
	switch {
	case err != nil:
	case f.Bulk() && row == nil:
		// For the row that is meant, or the first that has it.
		rows := f.Rows
		if a.Row != "" {
			rows = []string{a.Row}
		}
		err = errors.New("the table has no row to do it to")
		for _, key := range rows {
			if r, err = f.Resolve(ctx, key, nil); err == nil {
				a.Row = key
				break
			}
		}
	default:
		r, err = f.Resolve(ctx, "", row)
	}
	if err != nil {
		a.Error = err.Error()
		return a
	}
	a.Label, a.Kind, a.Mutates, a.Target = r.Label, r.Kind, r.Mutates, r.Target
	if r.Disabled {
		a.Disabled = orElse(r.DisabledReason, "disabled")
	}
	if !r.Form.OK() {
		a.Error = "the form is not in order: " + strings.Join(append(fieldErrors(r.Form.Fields), r.Form.Errors...), "; ")
	}
	effect, _ := whole(r.Effect).(map[string]any)
	delete(effect, "kind")
	for id := range p.sensitive() {
		hide(effect, []string{"input", id})
	}
	for _, at := range r.Secret {
		hide(effect, append([]string{"patch", "body"}, at...))
		hide(effect, append([]string{"apply", "object"}, at...))
	}
	for _, at := range r.SecretUndo {
		hide(effect, append([]string{"patch", "undo"}, at...))
	}
	if len(effect) > 0 {
		a.Effect = effect
	}
	done := r
	if f.Bulk() {
		if q, err := f.Asked(ctx, 1); err == nil {
			done = q
		}
	}
	if s := done.Succeeded(ctx, nil); s.Toast != "" || s.Then != nil || len(s.Refresh) > 0 || s.Close || s.Stay {
		a.Success = &s
	}
	if r.Then != nil {
		a.Then = new(p.resolve(ctx, Action{Key: r.Then.K, Row: a.Row}, row))
	}
	return a
}

// sensitive are the ids of the inputs that the panel masks.
func (p *Panel) sensitive() map[string]bool {
	var m any
	_ = json.Unmarshal(p.JSON, &m)
	out := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case node:
			if v["sensitive"] == true {
				out[str(v, "id")] = true
			}
			for _, x := range v {
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(m)
	return out
}

func fieldErrors(fields map[string]string) []string {
	var out []string
	for id, says := range fields {
		out = append(out, id+": "+says)
	}
	slices.Sort(out)
	return out
}

// hide puts dots where something sensitive stands.
func hide(v any, at []string) {
	if l, ok := v.([]any); ok {
		if i, err := strconv.Atoi(at[0]); err == nil && i < len(l) {
			if len(at) == 1 {
				l[i] = "•••"
			} else {
				hide(l[i], at[1:])
			}
		}
		return
	}
	m, ok := v.(map[string]any)
	if !ok || m[at[0]] == nil {
		return
	}
	if len(at) == 1 {
		m[at[0]] = "•••"
		return
	}
	hide(m[at[0]], at[1:])
}

func metadata(o map[string]any, key string) string { return str(obj(o, "metadata"), key) }

// whole is v with whole numbers as int64, as the engine has them.
func whole(v any) any {
	js, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	_ = utiljson.Unmarshal(js, &out)
	return out
}

func mergePatch(dst, patch map[string]any) map[string]any {
	out := make(map[string]any, len(dst))
	for k, v := range dst {
		out[k] = v
	}
	for k, v := range patch {
		into, isMap := out[k].(map[string]any)
		with, isPatch := v.(map[string]any)
		switch {
		case v == nil:
			delete(out, k)
		case isMap && isPatch:
			out[k] = mergePatch(into, with)
		default:
			out[k] = v
		}
	}
	return out
}

func orElse(s, other string) string {
	if s == "" {
		return other
	}
	return s
}
