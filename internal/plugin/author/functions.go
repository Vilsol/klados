package author

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// guest is the plugin's Wasm module in the runtime of the app, over a cluster in
// memory.
type guest struct {
	rt      *plugin.WasmRuntime
	cluster *memory
}

func (g *guest) close() { g.rt.Close() }

// run gives the module, started once, over the cluster w.
func (p *Plugin) run(ctx context.Context, w *world, readOnly bool) (*guest, error) {
	if p.guest == nil {
		e := p.Manifest.Extensions
		if e == nil || e.Enrichers == nil {
			return nil, errors.New("the plugin has no Wasm module (extensions.enrichers)")
		}
		module, err := plugin.ReadFile(filepath.Join(p.Dir, e.Enrichers.Wasm), plugin.MaxWasm)
		if err != nil {
			return nil, fmt.Errorf("build the plugin's Wasm module %s first: %w", e.Enrichers.Wasm, err)
		}
		storage, err := plugin.NewPluginStorage(p.Manifest.Name)
		if err != nil {
			return nil, err
		}
		cluster := &memory{}
		rt, err := plugin.NewWasmRuntime(ctx, module, p.Manifest.Name, plugin.NewPermissionSet(p.Manifest.Permissions), storage,
			plugin.HostAPIDeps{K8s: cluster, Contexts: cluster, Invalidate: func(string, json.RawMessage) error { return nil }})
		if err != nil {
			return nil, fmt.Errorf("the plugin's Wasm module does not start: %w", err)
		}
		p.guest = &guest{rt, cluster}
	}
	p.guest.cluster.world, p.guest.cluster.readOnly, p.guest.cluster.writes = w, readOnly, nil
	return p.guest, nil
}

// compute has the module give what in did not: the output for the objects, and the
// results of the template's data functions.
func (p *Plugin) compute(ctx context.Context, t *ui.Template, w *world, b *ui.Bindings, in Inputs) error {
	g, err := p.run(ctx, w, in.Host.ReadOnly)
	if err != nil {
		return err
	}
	for _, gvr := range p.Manifest.Extensions.Enrichers.Gvrs {
		for _, o := range w.objects[gvr] {
			if obj(o, "plugins")[t.OwnKey] != nil {
				continue
			}
			out, err := g.enrich(ctx, gvr, o)
			about := b.Object != nil && gvr == t.GVR && metadata(o, "name") == metadata(b.Object, "name") && metadata(o, "namespace") == metadata(b.Object, "namespace")
			if err != nil {
				if about {
					b.Output = ui.Output{State: ui.OutputError, Reason: err.Error()}
				}
				continue
			}
			if about && in.Output == "" {
				b.Output = ui.Output{State: ui.OutputFresh, Value: out}
			}
			o["plugins"] = map[string]any{t.OwnKey: out}
		}
	}
	settings, _ := json.Marshal(b.Host.Settings)
	for _, req := range ui.Sources(ctx, t, b) {
		if _, given := b.Data[req.Name]; given || req.Kind != "fn" || req.Skip || req.Failed != nil {
			continue
		}
		fn, ok := p.dataFunction(req.Fn)
		if !ok {
			continue
		}
		value, err := g.data(ctx, p.Manifest.Name, fn, req.Args, target(t.GVR, b.Object), settings)
		r := ui.DataResult{State: ui.DataReady, Value: value}
		if err != nil {
			r = ui.DataResult{State: ui.DataError, Error: err.Error()}
		}
		if b.Data == nil {
			b.Data = map[string]ui.DataResult{}
		}
		b.Data[req.Name] = r
	}
	return nil
}

func (p *Plugin) dataFunction(name string) (types.DataFunction, bool) {
	if p.Manifest.Extensions != nil {
		for _, fn := range p.Manifest.Extensions.Data {
			if fn.Name == name {
				return fn, true
			}
		}
	}
	return types.DataFunction{}, false
}

func target(gvr string, o map[string]any) *plugin.Target {
	if o == nil {
		return nil
	}
	u := unstructured.Unstructured{Object: o}
	return &plugin.Target{GVR: gvr, Namespace: u.GetNamespace(), Name: u.GetName(), UID: string(u.GetUID()), ResourceVersion: u.GetResourceVersion()}
}

func (g *guest) enrich(ctx context.Context, gvr string, o map[string]any) (any, error) {
	js, err := json.Marshal(ui.StripObject(gvr, o))
	if err != nil {
		return nil, err
	}
	out, err := g.rt.Enrich(ctx, contextID, gvr, js)
	if err != nil || out == nil {
		return nil, err
	}
	var v any
	return v, utiljson.Unmarshal(out, &v)
}

func (g *guest) data(ctx context.Context, name string, fn types.DataFunction, args json.RawMessage, about *plugin.Target, settings []byte) (any, error) {
	call := plugin.DataCall{Plugin: name, Context: contextID, Fn: fn, Args: args}
	if about != nil {
		call.Shown = about.GVR
		if fn.DependsOn == types.DataFunctionDependsOnObject {
			call.Target = about
		}
	}
	out, err := g.rt.Data(ctx, call, string(settings))
	if err != nil {
		return nil, err
	}
	var v any
	return v, utiljson.Unmarshal(out, &v)
}

// maxSteps bounds an operation, as the app does.
const maxSteps = 1_000

// Ran is what became of a command.
type Ran struct {
	Message string `json:"message,omitempty"`
	// Failed: the plugin says that it did not work.
	Failed      bool              `json:"failed,omitempty"`
	FieldErrors map[string]string `json:"fieldErrors,omitempty"`
	Data        map[string]any    `json:"data,omitempty"`
	// Refresh are the data functions whose results are out of date.
	Refresh []string `json:"refresh,omitempty"`
	// Progress is what an operation said after each step but the last.
	Progress []string `json:"progress,omitempty"`
	// Writes is what it changed, in order.
	Writes []Write `json:"writes,omitempty"`
}

func (g *guest) command(ctx context.Context, call plugin.ActionCall) (Ran, error) {
	var out Ran
	call.Invocation, call.Context, call.Writes = "invocation", contextID, &plugin.Writes{}
	for step := 1; ; step++ {
		ans, err := g.rt.Action(ctx, call)
		if err != nil {
			return out, err
		}
		if ans.Operation == nil {
			out.Message, out.Failed, out.FieldErrors, out.Data, out.Refresh = ans.Message, ans.Failed, ans.FieldErrors, ans.Data, ans.Refresh
			out.Writes = g.cluster.writes
			for _, w := range call.Writes.Close() {
				if w.Refused {
					out.Writes = append(out.Writes, Write{Method: w.Method, GVR: w.GVR, Namespace: w.Namespace, Name: w.Name, Refused: fmt.Sprint(w.Err)})
				}
			}
			return out, nil
		}
		if step == maxSteps {
			return out, fmt.Errorf("the operation goes on after %d steps", step)
		}
		out.Progress = append(out.Progress, ans.Message)
		call.Operation = &plugin.OperationStep{ID: ans.Operation.ID, Step: step}
	}
}

// Write is a change that the module made to the cluster in memory, or that klados
// refused.
type Write struct {
	Method    string `json:"method"`
	GVR       string `json:"gvr"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty"`
	// Body is the patch or the object.
	Body    any    `json:"body,omitempty"`
	Refused string `json:"refused,omitempty"`
}

// memory is a world as the module's host API reads and changes it. The module has
// one call at a time.
type memory struct {
	world    *world
	readOnly bool
	writes   []Write
}

var _ plugin.K8sAPI = (*memory)(nil)

func (m *memory) ListRaw(_ context.Context, _, gvr, namespace string) (out []map[string]any, _ error) {
	for _, o := range m.world.objects[gvr] {
		if namespace == "" || metadata(o, "namespace") == namespace {
			out = append(out, raw(o))
		}
	}
	return out, nil
}

// raw is an object as the API server has it: with its Secret's values, and without
// what plugins say of it.
func raw(o map[string]any) map[string]any {
	out := maps.Clone(o)
	delete(out, "plugins")
	return out
}

func (m *memory) GetRaw(_ context.Context, _, gvr, namespace, name string) (map[string]any, error) {
	o := m.world.find(gvr, namespace, name)
	if o == nil {
		return nil, notFound(gvr, name)
	}
	return raw(o), nil
}

func (m *memory) Create(ctx context.Context, _, gvr, namespace string, o map[string]any) (map[string]any, error) {
	return m.put(ctx, "k8s.create", gvr, namespace, o)
}

func (m *memory) Update(ctx context.Context, _, gvr, namespace string, o map[string]any) (map[string]any, error) {
	return m.put(ctx, "k8s.update", gvr, namespace, o)
}

func (m *memory) put(ctx context.Context, method, gvr, namespace string, o map[string]any) (map[string]any, error) {
	name := metadata(o, "name")
	if there := m.world.find(gvr, namespace, name) != nil; there == (method == "k8s.create") {
		if there {
			return nil, fmt.Errorf("%s %s exists already", gvr, name)
		}
		return nil, notFound(gvr, name)
	}
	if err := plugin.LetOut(ctx); err != nil {
		return nil, err
	}
	m.writes = append(m.writes, Write{Method: method, GVR: gvr, Namespace: namespace, Name: name, Body: o})
	m.remove(gvr, namespace, name)
	m.world.objects[gvr] = append(m.world.objects[gvr], o)
	return o, nil
}

func (m *memory) remove(gvr, namespace, name string) {
	m.world.objects[gvr] = slices.DeleteFunc(slices.Clone(m.world.objects[gvr]), func(o map[string]any) bool {
		return metadata(o, "namespace") == namespace && metadata(o, "name") == name
	})
}

func (m *memory) Delete(ctx context.Context, _, gvr, namespace, name, _ string) error {
	if m.world.find(gvr, namespace, name) == nil {
		return notFound(gvr, name)
	}
	if err := plugin.LetOut(ctx); err != nil {
		return err
	}
	m.writes = append(m.writes, Write{Method: "k8s.delete", GVR: gvr, Namespace: namespace, Name: name})
	m.remove(gvr, namespace, name)
	return nil
}

func (m *memory) Patch(ctx context.Context, _ string, req plugin.PatchRequest) (map[string]any, error) {
	was := m.world.find(req.GVR, req.Namespace, req.Name)
	if was == nil {
		return nil, notFound(req.GVR, req.Name)
	}
	doc, err := json.Marshal(was)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(req.Body)
	if err != nil {
		return nil, err
	}
	if req.Type == "json" {
		var patch jsonpatch.Patch
		if patch, err = jsonpatch.DecodePatch(body); err == nil {
			doc, err = patch.Apply(doc)
		}
	} else {
		doc, err = jsonpatch.MergePatch(doc, body)
	}
	if err != nil {
		return nil, err
	}
	var is map[string]any
	if err := utiljson.Unmarshal(doc, &is); err != nil {
		return nil, err
	}
	if err := plugin.LetOut(ctx); err != nil {
		return nil, err
	}
	m.writes = append(m.writes, Write{Method: "k8s.patch", GVR: req.GVR, Namespace: req.Namespace, Name: req.Name, Body: req.Body})
	m.world.objects[req.GVR] = slices.Clone(m.world.objects[req.GVR])
	for i, o := range m.world.objects[req.GVR] {
		if metadata(o, "namespace") == metadata(was, "namespace") && metadata(o, "name") == req.Name {
			m.world.objects[req.GVR][i] = is
		}
	}
	return raw(is), nil
}

func notFound(gvr, name string) error { return fmt.Errorf("%s %q not found", gvr, name) }

// The one context, as plugin.Contexts.

func (m *memory) Resolve(ref string) (string, bool) { return contextID, ref == contextID || ref == "" }
func (m *memory) ByName(name string) []string {
	if name == contextName {
		return []string{contextID}
	}
	return nil
}
func (m *memory) Name(string) string      { return contextName }
func (m *memory) ReadOnly(id string) bool { return m.readOnly }

// CallInputs is the inputs.yaml of a case of the module.
type CallInputs struct {
	// Object is the file of the object that it is about, as in Inputs.
	Object string         `json:"object"`
	Patch  map[string]any `json:"patch"`
	// Objects are files with the other objects of the cluster.
	Objects  []string          `json:"objects"`
	Kinds    map[string]kindOf `json:"kinds"`
	GVR      string            `json:"gvr"`
	Args     map[string]any    `json:"args"`
	Input    map[string]any    `json:"input"`
	Settings map[string]any    `json:"settings"`
	ReadOnly bool              `json:"readOnly"`
	Mutates  *bool             `json:"mutates"`
}

// Call is one test case of the Wasm module: a folder
// testdata/<data|commands|enrichers>/<name>/<case>.
type Call struct {
	Dir, Kind, Name string
}

// Calls finds the cases of the plugin's module.
func (p *Plugin) Calls() (out []Call, err error) {
	for _, kind := range []string{"data", "commands", "enrichers"} {
		dirs, err := fs.Glob(p.files, "testdata/"+kind+"/*/*")
		if err != nil {
			return nil, err
		}
		for _, dir := range dirs {
			if fi, err := fs.Stat(p.files, dir); err == nil && fi.IsDir() {
				out = append(out, Call{dir, kind, path.Base(path.Dir(dir))})
			}
		}
	}
	return out, nil
}

// Call runs a case of the module. What the function says of its failure is a part
// of the answer.
func (p *Plugin) Call(ctx context.Context, c Call) (any, error) {
	src, err := p.readFile(c.Dir, inputsFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var in CallInputs
	if err := k8syaml.UnmarshalStrict(src, &in); err != nil {
		return nil, fmt.Errorf("%s: %w", path.Join(c.Dir, inputsFile), err)
	}
	if _, err := fs.Stat(p.files, path.Join(c.Dir, objectFile)); err == nil && in.Object == "" {
		in.Object = objectFile
	}
	var objects []map[string]any
	for _, file := range in.Objects {
		more, err := p.objects(c.Dir, file)
		if err != nil {
			return nil, err
		}
		objects = append(objects, more...)
	}
	var about map[string]any
	if in.Object != "" {
		one, err := p.objects(c.Dir, in.Object)
		if err != nil {
			return nil, err
		}
		if len(one) != 1 {
			return nil, fmt.Errorf("%s has %d objects; a call is about one", in.Object, len(one))
		}
		patch, _ := whole(in.Patch).(map[string]any)
		about = mergePatch(one[0], patch)
		objects = append(objects, about)
	}
	w, err := newWorld(ctx, objects, in.Kinds)
	if err != nil {
		return nil, err
	}
	defer w.close()
	g, err := p.run(ctx, w, in.ReadOnly)
	if err != nil {
		return nil, err
	}
	of := in.GVR
	if u := (unstructured.Unstructured{Object: about}); of == "" && about != nil {
		of, _ = w.Resolve(u.GroupVersionKind().Group, u.GetKind())
	}
	settings, _ := json.Marshal(p.settings(in.Settings))
	args, _ := json.Marshal(orEmpty(in.Args))
	switch c.Kind {
	case "enrichers":
		if about == nil {
			return nil, fmt.Errorf("an enricher is given an object: add %s", objectFile)
		}
		return said(g.enrich(ctx, c.Name, about))
	case "data":
		fn, ok := p.dataFunction(c.Name)
		if !ok {
			return nil, fmt.Errorf("the manifest has no data function %s", c.Name)
		}
		return said(g.data(ctx, p.Manifest.Name, fn, args, target(of, about), settings))
	default:
		input, _ := whole(in.Input).(map[string]any)
		given, _ := whole(in.Args).(map[string]any)
		ran, err := g.command(ctx, plugin.ActionCall{ID: c.Name, Mutates: in.Mutates == nil || *in.Mutates, Target: target(of, about), Args: given, Input: input, Settings: string(settings)})
		return said(ran, err)
	}
}

// said is what a call gave, or the error that it ended with.
func said(v any, err error) (any, error) {
	if err != nil {
		return map[string]any{"error": err.Error()}, nil
	}
	return v, nil
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// firstRow is the object of the first row of a view.
func (w *world) firstRow(ctx context.Context, query map[string]any) map[string]any {
	rows, err := w.rows(ctx, query, nil)
	if err != nil || len(rows) == 0 {
		return nil
	}
	gvr, _ := query["gvr"].(string)
	return w.find(gvr, rows[0].Namespace, rows[0].Name)
}
