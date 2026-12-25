package author

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/session"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// States are what a panel can be made to show besides what it has: its sources
// loading, failed or out of date, an object with nothing in it, and a read-only
// cluster.
var States = []string{"loading", "error", "stale", "empty", "readOnly"}

// Preview shows the templates of a plugin over its cases, or over objects from
// elsewhere. It has one call at a time.
type Preview struct {
	mu     sync.Mutex
	plugin *Plugin
	opts   PreviewOptions
}

// PreviewOptions are what a preview shows besides the plugin's own cases.
type PreviewOptions struct {
	// Objects are those of the cluster: a template of their kind is shown for each.
	Objects []map[string]any
	// Data are results of data sources, by name; Settings those of the plugin.
	Data, Settings map[string]any
	ReadOnly       bool
	// Wasm has the plugin's module compute what is not given.
	Wasm bool
	Now  time.Time
}

func NewPreview(p *Plugin, opts PreviewOptions) *Preview {
	for i, o := range opts.Objects {
		opts.Objects[i] = identified(gvrOf(o), o)
	}
	return &Preview{plugin: p, opts: opts}
}

// Close waits for the call in progress.
func (v *Preview) Close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.plugin.Close()
}

// Shown is a template and what it can be shown for.
type Shown struct {
	Template string `json:"template"`
	Slot     string `json:"slot"`
	Label    string `json:"label,omitempty"`
	// GVRs are the kinds that it is for.
	GVRs []string `json:"gvrs,omitempty"`
	// Subjects are its cases, and objects of its kinds as "<Kind> <namespace>/<name>".
	// One that has neither is shown for the objects in the cases of the others.
	Subjects []string `json:"subjects"`
}

const (
	caseSubject = "case "
	// maxSubjects bounds the objects offered for one template.
	maxSubjects = 100
	// anySubject is the one of a template that is about no object.
	anySubject = "the cluster"
)

// Templates lists what there is to show.
func (v *Preview) Templates() ([]Shown, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	cases, err := v.plugin.Cases()
	if err != nil {
		return nil, err
	}
	out := []Shown{}
	if v.plugin.UI == nil {
		return out, nil
	}
	for i, t := range v.plugin.UI.Templates {
		if i > 0 && v.plugin.UI.Templates[i-1].File == t.File {
			continue // the same for another kind
		}
		s := Shown{Template: templateName(t), Slot: t.Slot, GVRs: v.plugin.kinds(t), Label: v.plugin.UI.Slots[i].Label, Subjects: []string{}}
		for _, c := range cases {
			if c.Template == t {
				s.Subjects = append(s.Subjects, caseSubject+c.Name)
			}
		}
		if aboutObject(t) {
			for _, o := range v.objectsOf(t) {
				s.Subjects = append(s.Subjects, subject(o))
			}
			if len(s.Subjects) == 0 {
				s.Subjects = append(s.Subjects, v.borrowed(t, cases)...)
			}
		} else if len(v.opts.Objects) > 0 || len(s.Subjects) == 0 {
			s.Subjects = append(s.Subjects, anySubject)
		}
		out = append(out, s)
	}
	return out, nil
}

// aboutObject tells whether a template cannot be shown without an object.
func aboutObject(t *ui.Template) bool {
	return t.GVR != "" && !slices.Contains(globalSlots, t.Slot)
}

// takes tells whether t is for objects like o.
func (v *Preview) takes(t *ui.Template, o map[string]any) bool {
	return t.GVR == "*" || slices.Contains(v.plugin.kinds(t), gvrOf(o))
}

// borrowed are the cases of other templates that are about an object of a kind of
// t, one for each object.
func (v *Preview) borrowed(t *ui.Template, cases []Case) (out []string) {
	seen := map[string]bool{}
	for _, c := range cases {
		in, err := v.plugin.inputs(c.Dir)
		if err != nil || in.Object == "" || in.Dialog != "" {
			continue
		}
		about, err := v.plugin.objects(c.Dir, in.Object)
		if err != nil || len(about) != 1 || !v.takes(t, about[0]) || seen[subject(about[0])] {
			continue
		}
		seen[subject(about[0])] = true
		out = append(out, caseSubject+templateName(c.Template)+"/"+c.Name)
	}
	return out
}

func (v *Preview) objectsOf(t *ui.Template) (out []map[string]any) {
	for _, o := range v.opts.Objects {
		if !v.takes(t, o) {
			continue
		}
		if out = append(out, o); len(out) == maxSubjects {
			break
		}
	}
	return out
}

func subject(o map[string]any) string {
	return ref(node{"kind": o["kind"], "namespace": metadata(o, "namespace"), "name": metadata(o, "name")})
}

// Look is one look at a template: for what, in which state, and what the user did
// in it.
type Look struct {
	Template string `json:"template"`
	Subject  string `json:"subject"`
	State    string `json:"state,omitempty"`
	// Dialog is one of the template's, opened with Params.
	Dialog string            `json:"dialog,omitempty"`
	Params map[string]any    `json:"params,omitempty"`
	Tabs   map[string]string `json:"tabs,omitempty"`
	// Tab is a tab to open by its id alone.
	Tab   string `json:"tab,omitempty"`
	Forms map[string]struct {
		Rev    uint32         `json:"rev"`
		Values map[string]any `json:"values"`
	} `json:"forms,omitempty"`
	// Expanded are the open rows of tables, by the key of the table.
	Expanded map[string][]string `json:"expanded,omitempty"`
	// Input is what an action submits.
	Input map[string]any `json:"input,omitempty"`
}

// With evaluates the template and hands the panel to fn, which must not keep it.
func (v *Preview) With(ctx context.Context, l Look, fn func(*Panel) error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	p, err := v.look(ctx, l)
	if err != nil {
		return err
	}
	defer p.Close()
	return fn(p)
}

func (v *Preview) look(ctx context.Context, l Look) (*Panel, error) {
	t, err := v.plugin.Template(l.Template)
	if err != nil {
		return nil, err
	}
	if l.State != "" && !slices.Contains(States, l.State) {
		return nil, fmt.Errorf("the state is one of %s, not %s", strings.Join(States, ", "), l.State)
	}
	dir, name, isCase := ".", "", false
	in := Inputs{Objects: []string{}, Wasm: v.opts.Wasm}
	objects := v.opts.Objects
	if name, isCase = strings.CutPrefix(l.Subject, caseSubject); isCase {
		if in, dir, err = v.caseInputs(t, name); err != nil {
			return nil, err
		}
		objects = nil
	}
	if l.Dialog != "" {
		in.Dialog = l.Dialog
	}
	if l.Params != nil {
		in.Params = l.Params
	}
	if l.Tabs != nil {
		in.Tabs, in.Tab = l.Tabs, "" // a case only says which are open at first
	}
	if l.Tab != "" {
		in.Tab = l.Tab
	}
	if l.Forms != nil {
		in.Forms = l.Forms
	}
	if l.Input != nil {
		in.Input = l.Input
	}
	for k, rows := range l.Expanded {
		if in.Tables == nil {
			in.Tables = map[string]Table{}
		}
		t := in.Tables[k]
		t.Expanded = rows
		in.Tables[k] = t
	}
	in.state = l.State
	if isCase {
		return v.plugin.Evaluate(ctx, t, dir, in)
	}
	in.Host.ReadOnly = v.opts.ReadOnly
	in.Host.Settings = v.opts.Settings
	if !v.opts.Now.IsZero() {
		in.Host.Now = v.opts.Now.UTC().Format(time.RFC3339)
	}
	for name, value := range v.opts.Data {
		if in.Data == nil {
			in.Data = map[string]Datum{}
		}
		in.Data[name] = Datum{Value: value}
	}
	about := map[string]any(nil)
	if aboutObject(t) {
		i := slices.IndexFunc(objects, func(o map[string]any) bool { return subject(o) == l.Subject && v.takes(t, o) })
		if i < 0 {
			return nil, fmt.Errorf("there is no %s to show %s for: give an object of %s, or write a case", orElse(l.Subject, "object"), l.Template, strings.Join(v.plugin.kinds(t), " or "))
		}
		about = objects[i]
		t = v.plugin.of(t, gvrOf(about))
	}
	b, err := v.plugin.bindings(t, in, about)
	if err != nil {
		return nil, err
	}
	return v.plugin.panel(ctx, t, objects, in, b)
}

func (v *Preview) caseInputs(t *ui.Template, name string) (Inputs, string, error) {
	cases, err := v.plugin.Cases()
	if err != nil {
		return Inputs{}, "", err
	}
	for _, c := range cases {
		if c.Template.File == t.File && c.Name == name {
			in, err := v.plugin.inputs(c.Dir)
			return in, c.Dir, err
		}
		if templateName(c.Template)+"/"+c.Name == name {
			in, err := v.plugin.inputs(c.Dir)
			// The rest is about the other template.
			return Inputs{Object: in.Object, Patch: in.Patch, Objects: in.Objects, Kinds: in.Kinds, Host: in.Host, Wasm: in.Wasm}, c.Dir, err
		}
	}
	return Inputs{}, "", fmt.Errorf("%s has no case %s", templateName(t), name)
}

// force puts b into a state.
func (p *Panel) force(ctx context.Context, state string) {
	b, now := p.bindings, p.bindings.Host.Now
	long := now.Add(-time.Minute)
	var sources []string
	for _, s := range ui.Sources(ctx, p.Template, b) {
		if s.Kind != "const" && !s.Skip {
			sources = append(sources, s.Name)
		}
	}
	const why = "the preview shows it so"
	data := func(r ui.DataResult) {
		b.Data = maps.Clone(b.Data)
		if b.Data == nil {
			b.Data = map[string]ui.DataResult{}
		}
		for _, name := range sources {
			b.Data[name] = r
		}
	}
	switch state {
	case "loading":
		data(ui.DataResult{State: ui.DataPending})
		b.Output, b.Views, b.Tables = ui.Output{State: ui.OutputPending}, nil, nil
	case "error":
		data(ui.DataResult{State: ui.DataError, Error: why})
		b.Output = ui.Output{State: ui.OutputError, Reason: why}
		for name := range b.Views {
			b.Views[name] = ui.ViewSummary{State: "error"}
		}
	case "stale":
		for name, r := range b.Data {
			if r.State == ui.DataReady {
				r.Since = long
				b.Data[name] = r
			}
		}
		if b.Output.State == ui.OutputFresh && b.Output.Value != nil {
			b.Output.State, b.Output.StaleSince = ui.OutputStale, long
		}
	case "readOnly":
		b.Host.ReadOnly = true
	}
}

// bare is an object with nothing in it but what tells it from others.
func bare(o map[string]any) map[string]any {
	if o == nil {
		return nil
	}
	meta := map[string]any{}
	for _, key := range []string{"name", "namespace", "uid", "creationTimestamp", "resourceVersion"} {
		if v := obj(o, "metadata")[key]; v != nil {
			meta[key] = v
		}
	}
	return map[string]any{"apiVersion": o["apiVersion"], "kind": o["kind"], "metadata": meta}
}

// Row is a row of a view table, with a klados.v1.Cell for each of the cells that
// were asked for.
type Row struct {
	UID       string            `json:"uid"`
	Name      string            `json:"name"`
	Namespace string            `json:"namespace,omitempty"`
	Cells     []json.RawMessage `json:"cells"`
}

// asWritten is the query of a model that was JSON, as the evaluator writes it: with
// its lists of texts as []string.
func asWritten(query map[string]any) map[string]any {
	out := maps.Clone(query)
	for key, v := range out {
		switch v := v.(type) {
		case map[string]any:
			out[key] = asWritten(v)
		case []any:
			texts := make([]string, 0, len(v))
			items := slices.Clone(v)
			for i, item := range v {
				switch item := item.(type) {
				case string:
					texts = append(texts, item)
				case map[string]any:
					items[i] = asWritten(item)
				}
			}
			if out[key] = items; len(texts) == len(v) {
				out[key] = texts
			}
		}
	}
	return out
}

// Rows gives the first rows of a view table of the panel, by the query of its
// model.
func (p *Panel) Rows(ctx context.Context, query map[string]any, ids []string) ([]Row, error) {
	out := []Row{}
	if p.world.absent {
		return out, nil
	}
	rows, err := p.world.rows(ctx, asWritten(query), ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		row := Row{r.UID, r.Name, r.Namespace, make([]json.RawMessage, len(ids))}
		for i, c := range r.Cells {
			if row.Cells[i], err = protojson.Marshal(session.Cell(c)); err != nil {
				return nil, err
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// Around is what the blocks that klados fills in (events, related objects, YAML, …)
// find in a preview: the ClusterFixture of the page.
type Around struct {
	Place struct {
		Context string  `json:"context"`
		Object  *ui.Ref `json:"object,omitempty"`
		Access  any     `json:"access"`
	} `json:"place"`
	Objects map[string][]map[string]any `json:"objects"`
}

// Around gives the first objects of each kind, as a panel may see them.
func (p *Panel) Around(permissions any) Around {
	out := Around{Objects: map[string][]map[string]any{}}
	out.Place.Context, out.Place.Access = p.bindings.Host.ClusterID, permissions
	if o := p.bindings.Object; o != nil {
		out.Place.Object = &ui.Ref{GVR: gvrIn(p.world.kinds, o), Namespace: metadata(o, "namespace"), Name: metadata(o, "name")}
	}
	for gvr, objects := range p.world.objects {
		for _, o := range objects[:min(len(objects), maxSubjects)] {
			out.Objects[gvr] = append(out.Objects[gvr], ui.StripObject(gvr, o))
		}
	}
	return out
}

// Does says what the action with that key would do, on the row with that uid if it
// is one of a view table's, or for a bulk action on that row of a table of rows. It
// does nothing.
func (p *Panel) Does(ctx context.Context, key, uid, row string) Action {
	a := Action{Key: key, Row: row}
	if uid == "" {
		return p.resolve(ctx, a, nil)
	}
	for _, objects := range p.world.objects {
		for _, o := range objects {
			if metadata(o, "uid") == uid {
				a.Row = subject(o)
				return p.resolve(ctx, a, p.row(o))
			}
		}
	}
	a.Error = "the row is gone"
	return a
}

// FakeObjects are the objects of a synthetic cluster (--fake-cluster).
func FakeObjects(ctx context.Context, spec string) (out []map[string]any, err error) {
	cfg, err := synthetic.ParseSpec(spec)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, n := range cfg.Count {
		total += n
	}
	if total > maxFakeObjects {
		return nil, fmt.Errorf("a preview takes at most %d objects of the fake cluster, for example pods=200", maxFakeObjects)
	}
	cluster := synthetic.New(cfg)
	for _, gvr := range synthetic.GVRs() {
		if cfg.Count[gvr] == 0 {
			continue
		}
		api, err := cluster.Connector().API(realtime.SourceKey{Context: contextID, GVR: gvr})
		if err != nil {
			return nil, err
		}
		if _, err := api.List(ctx, metav1.ListOptions{}, func(u *unstructured.Unstructured) { out = append(out, u.Object) }); err != nil {
			return nil, err
		}
	}
	return out, nil
}

const maxFakeObjects = 5_000

// Print is a look as text or JSON.
type Print struct {
	Look
	Model json.RawMessage `json:"model,omitempty"`
	// Now is the host's clock, which the drawn ages go by.
	Now     time.Time `json:"now"`
	Hidden  bool      `json:"hidden,omitempty"`
	Message string    `json:"message,omitempty"`
	Outline string    `json:"outline"`
	Actions []Action  `json:"actions"`
	// Failed are the expressions that failed.
	Failed []ui.Diagnostic `json:"failed"`
}

// Print says all of what is there.
func (p *Panel) Print(ctx context.Context, l Look) (*Print, error) {
	outline, err := p.Outline(ctx)
	if err != nil {
		return nil, err
	}
	out := &Print{Look: l, Model: p.JSON, Now: p.bindings.Host.Now, Hidden: p.Hidden, Message: p.Message, Outline: outline, Actions: p.Actions(ctx), Failed: p.Diagnostics}
	if out.Tabs == nil {
		out.Tabs = p.bindings.Tabs
	}
	if out.Actions == nil {
		out.Actions = []Action{}
	}
	if out.Failed == nil {
		out.Failed = []ui.Diagnostic{}
	}
	return out, nil
}
