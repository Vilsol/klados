package plugin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Vilsol/slox"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"github.com/tetratelabs/wazero"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime/projection"
	"github.com/Vilsol/klados/internal/resource"
)

// Report is what klados says of a plugin before any of it runs.
type Report struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// Problems are those of the manifest, of what it names, and of the templates.
	Problems []ui.Problem `json:"problems"`
	// Templates lists every template file with its outcome.
	Templates []ui.FileStatus `json:"templates"`
	Cost      Cost            `json:"cost"`
	// Asks is what the user is asked to agree to at the install, and JavaScript
	// how many parts of the plugin they are asked to trust besides.
	Asks       []Grant `json:"asks"`
	JavaScript int     `json:"javascript,omitempty"`
}

// Cost is what the limits of a plugin bound.
type Cost struct {
	TemplateBytes int64     `json:"templateBytes"`
	Expressions   int       `json:"expressions"`
	Wasm          *WasmCost `json:"wasm,omitempty"`
}

// WasmCost is the size of a module, and of its largest function: compiling that
// takes time in the square of it.
type WasmCost struct {
	File            string `json:"file"`
	Bytes           int    `json:"bytes"`
	Functions       int    `json:"functions"`
	LargestFunction int    `json:"largestFunction"`
}

// Count is how many problems have the severity.
func (r *Report) Count(s ui.Severity) (n int) {
	for _, p := range r.Problems {
		if p.Severity == s {
			n++
		}
	}
	return n
}

const manifestFile = "manifest.json"

type checker struct {
	dir      string
	root     *os.Root
	loader   *Loader
	manifest []byte
	r        *Report
}

// Check reads the plugin in dir as the app does and reports everything that the
// app would say of it, without running any of it. The error is for a folder that
// is no plugin at all.
func Check(ctx context.Context, dir string) (*Report, error) {
	loader, err := NewLoader(filepath.Dir(dir))
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	c := &checker{dir: dir, root: root, loader: loader, r: &Report{Problems: []ui.Problem{}, Templates: []ui.FileStatus{}, Asks: []Grant{}}}
	if c.manifest, err = ReadFile(filepath.Join(dir, manifestFile), maxManifest); err != nil {
		return nil, fmt.Errorf("%s is no plugin: %w", dir, err)
	}
	if m := c.readManifest(); m != nil {
		c.r.Name, c.r.Version = m.Name, m.Version
		// The registry logs what it finds; the report has all of it.
		c.plugin(slox.Into(ctx, slog.New(slog.DiscardHandler)), m)
	}
	slices.SortStableFunc(c.r.Problems, func(a, b ui.Problem) int {
		return cmp.Or(-cmp.Compare(btoi(a.File == manifestFile), btoi(b.File == manifestFile)), cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
	return c.r, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (c *checker) add(sev ui.Severity, pointer, message, fix string) {
	line, col := ui.Locate(c.manifest, pointer)
	c.r.Problems = append(c.r.Problems, ui.Problem{File: manifestFile, Line: line, Column: col, Path: pointer, Message: message, Fix: fix, Severity: sev})
}

func (c *checker) readManifest() *types.ManifestV1Json {
	var raw any
	if err := json.Unmarshal(c.manifest, &raw); err != nil {
		p := ui.Problem{File: manifestFile, Message: err.Error(), Fix: "write it as JSON", Severity: ui.SeverityError}
		if se, ok := errors.AsType[*json.SyntaxError](err); ok {
			before := c.manifest[:min(max(int(se.Offset)-1, 0), len(c.manifest))]
			p.Line, p.Column = 1+bytes.Count(before, []byte("\n")), len(before)-bytes.LastIndexByte(before, '\n')
		}
		c.r.Problems = append(c.r.Problems, p)
		return nil
	}
	if err := c.loader.schema.Validate(raw); err != nil {
		c.violations(err)
		return nil
	}
	var m types.ManifestV1Json
	if err := json.Unmarshal(c.manifest, &m); err != nil {
		c.add(ui.SeverityError, "", err.Error(), "")
		return nil
	}
	return &m
}

func (c *checker) violations(err error) {
	ve, ok := errors.AsType[*jsonschema.ValidationError](err)
	if !ok {
		c.add(ui.SeverityError, "", err.Error(), "")
		return
	}
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		for _, cause := range e.Causes {
			walk(cause)
		}
		if len(e.Causes) > 0 {
			return
		}
		at := "/" + strings.Join(e.InstanceLocation, "/")
		if extra, ok := e.ErrorKind.(*kind.AdditionalProperties); ok {
			for _, name := range extra.Properties {
				c.add(ui.SeverityError, strings.TrimSuffix(at, "/")+"/"+name, "is no field of a manifest", "remove it, or fix its name")
			}
			return
		}
		c.add(ui.SeverityError, at, e.ErrorKind.LocalizedString(schemaPrinter), "")
	}
	walk(ve)
}

func (c *checker) plugin(ctx context.Context, m *types.ManifestV1Json) {
	p, err := c.loader.LoadPlugin(c.dir)
	if err != nil {
		c.add(ui.SeverityError, c.blame(m, err), err.Error(), "")
		return
	}
	if p.UI != nil {
		c.r.Problems = append(c.r.Problems, p.UI.Problems...)
		c.r.Templates = append(c.r.Templates, p.UI.Files...)
		for _, t := range p.UI.Templates {
			c.r.Cost.Expressions += len(t.Exprs)
		}
		for _, f := range p.UI.Files {
			if fi, err := c.root.Stat(f.File); err == nil {
				c.r.Cost.TemplateBytes += fi.Size()
			}
		}
	}
	c.register(ctx, p)
	c.r.Asks = append(c.r.Asks, Grants(p, PermissionKeys(m.Permissions), nil)...)
	c.r.JavaScript = p.Components()
	// What a template that does not load would use is not known.
	if !slices.ContainsFunc(c.r.Problems, func(p ui.Problem) bool { return p.Severity == ui.SeverityError }) {
		c.unused(m)
	}
	c.unpacked(m)
	c.components(p)
	if hasWasm(m) {
		c.wasm(ctx, m)
	}
}

// blame is the place in the manifest that an error of the loader is about.
func (c *checker) blame(m *types.ManifestV1Json, err error) string {
	if strings.Contains(err.Error(), "host >=") || strings.Contains(err.Error(), "minHostVersion") {
		return "/minHostVersion"
	}
	if m.Extensions != nil {
		for i, rel := range m.Extensions.Descriptors {
			if strings.HasPrefix(err.Error(), fmt.Sprintf("loading descriptor %q", rel)) || strings.HasPrefix(err.Error(), fmt.Sprintf("%q is not in", rel)) {
				return fmt.Sprintf("/extensions/descriptors/%d", i)
			}
		}
		if ec := m.Extensions.Enrichers; ec != nil && strings.HasPrefix(err.Error(), fmt.Sprintf("%q is not in", ec.Wasm)) {
			return "/extensions/enrichers/wasm"
		}
	}
	return "/extensions"
}

// register does what the app does with a plugin that it read: that is where
// descriptors and columns are checked.
func (c *checker) register(ctx context.Context, p *LoadedPlugin) {
	kinds, err := resource.NewRegistry()
	if err == nil {
		err = resource.RegisterBuiltin(kinds, resource.NewEnricherRegistry(), nil)
	}
	if err == nil {
		err = NewRegistry(ctx).Register(p, kinds)
	}
	if err != nil {
		c.add(ui.SeverityError, "/extensions", err.Error(), "")
		return
	}
	for _, w := range p.ConflictWarnings {
		c.add(ui.SeverityWarning, "/extensions", w, "")
	}
	if p.Manifest.Extensions != nil {
		for i, rel := range p.Manifest.Extensions.Descriptors {
			c.descriptor(rel, fmt.Sprintf("/extensions/descriptors/%d", i), kinds)
		}
	}
}

// descriptor says what the app passes over in a descriptor that it took.
func (c *checker) descriptor(rel, at string, kinds *resource.Registry) {
	const where = "docs/PLUGIN_ARCHITECTURE.md, Descriptor Registration, has the fields of a descriptor"
	src, err := c.root.ReadFile(rel)
	if err != nil {
		return
	}
	var d descriptorFile
	if err := k8syaml.UnmarshalStrict(src, &d); err != nil {
		what := err.Error()
		if i := strings.LastIndex(what, "json: "); i >= 0 {
			what = what[i+len("json: "):]
		}
		c.add(ui.SeverityWarning, at, rel+": "+what, where)
		return
	}
	compiles := func(what, expr string) {
		if err := projection.CheckExpr(expr); err != nil {
			why, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), "ERROR: <input>:"), "\n")
			c.add(ui.SeverityError, at, fmt.Sprintf("%s: %s: %s (%s)", rel, what, expr, why), "write CEL over the fields of the object")
		}
	}
	for _, col := range d.Columns {
		compiles("the column "+col.Name, col.Expr)
		compiles("the sortExpr of "+col.Name, col.SortExpr)
		for _, name := range slices.Sorted(maps.Keys(col.Inputs)) {
			compiles("the input "+name+" of "+col.Name, col.Inputs[name])
		}
	}
	for _, f := range d.OverviewFields {
		compiles("the overview field "+f.Label, f.Expr)
	}
	tabs := append(slices.Clone(resource.UniversalPanels), "status")
	for _, own := range resource.BuiltinDescriptors() {
		tabs = resource.AddPanels(tabs, own.DetailPanels)
	}
	for _, name := range d.DetailPanels {
		if !slices.Contains(tabs, name) {
			c.add(ui.SeverityWarning, at, rel+": klados has no tab "+plainMessage(name), "a tab of the plugin's own is a detailTab template; klados has "+strings.Join(resource.UniversalPanels, ", ")+", and those of single kinds")
		}
	}
	of, err := d.of()
	if err != nil {
		return // the loader said so
	}
	for _, one := range of {
		if _, known := kinds.Get(one.GVR()); known && len(d.Without) > 0 {
			what := ""
			if len(of) > 1 {
				what = " for " + one.GVR()
			}
			c.add(ui.SeverityWarning, at, rel+": without is passed over"+what+", for the tabs and actions of a kind that klados knows itself stay", "remove it")
			return
		}
	}
	own := append(leavableTabs(), leavableActions...)
	for _, name := range d.Without {
		switch {
		case name == "yaml":
			c.add(ui.SeverityWarning, at, rel+": the tab yaml stays: it shows what an object really is", "take it out of without")
		case name == "delete":
			c.add(ui.SeverityWarning, at, rel+": the action delete stays: whoever may delete an object can do it on its page", "take it out of without")
		case !slices.Contains(own, name):
			c.add(ui.SeverityWarning, at, rel+": without names "+plainMessage(name)+", which klados does not have on such a page", "it takes "+strings.Join(own, ", "))
		case slices.Contains(d.DetailPanels, name) || slices.ContainsFunc(d.Actions, func(a resource.Action) bool { return a.Name == name }):
			c.add(ui.SeverityWarning, at, rel+" has "+name+" and leaves it out, so it is there", "name it in one place")
		}
	}
}

// unused names the permissions that nothing in the plugin uses, at their verbs.
func (c *checker) unused(m *types.ManifestV1Json) {
	const fix = "remove it: the user is asked to agree to all that the manifest names"
	for _, g := range c.r.Asks {
		for _, key := range g.Unused {
			gvr, verb, ok := strings.Cut(key, ":")
			if !ok {
				c.add(ui.SeverityWarning, "/permissions/"+strings.ReplaceAll(key, ".", "/"), "nothing in the plugin uses this permission", fix)
				continue
			}
			for i, r := range m.Permissions.Resources {
				if gvrKey(r) != gvr {
					continue
				}
				if j := slices.IndexFunc(r.Verbs, func(v types.ResourcePermissionVerbsElem) bool { return string(v) == verb }); j >= 0 {
					c.add(ui.SeverityWarning, fmt.Sprintf("/permissions/resources/%d/verbs/%d", i, j), fmt.Sprintf("nothing in the plugin uses %s of %s", verb, gvr), fix)
				}
			}
		}
	}
}

// unpacked names the files that klados plugin pack leaves behind.
func (c *checker) unpacked(m *types.ManifestV1Json) {
	if m.Extensions == nil {
		return
	}
	for list, files := range map[string][]string{"ui": m.Extensions.Ui, "descriptors": m.Extensions.Descriptors} {
		for i, file := range files {
			if !packed(file) {
				c.add(ui.SeverityWarning, fmt.Sprintf("/extensions/%s/%d", list, i), fmt.Sprintf("klados plugin pack does not take %s along", file), "put templates into ui/, descriptors into descriptors/ and images into assets/")
			}
		}
	}
}

// components looks for the JavaScript that the manifest names and no template
// takes the place of.
func (c *checker) components(p *LoadedPlugin) {
	for _, use := range p.componentFiles() {
		c.add(ui.SeverityWarning, use.pointer, "a component of the plugin's own is JavaScript with the whole of klados in reach: it runs only when the user trusts it", "draw it with a template (docs/PLUGIN_UI.md, 9.4)")
		if _, err := c.file(use.file); err != nil {
			c.add(ui.SeverityError, use.pointer, fmt.Sprintf("%s cannot be read: %v", use.file, err), "build the components, or fix the path")
		}
	}
}

// file finds a file of the plugin, which cannot be outside its folder.
func (c *checker) file(rel string) (fs.FileInfo, error) {
	fi, err := c.root.Stat(path.Clean(rel))
	if err != nil {
		if pe, ok := errors.AsType[*fs.PathError](err); ok {
			err = pe.Err
		}
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("it is not a regular file")
	}
	return fi, nil
}

func (c *checker) wasm(ctx context.Context, m *types.ManifestV1Json) {
	const at = "/extensions/enrichers/wasm"
	ec := m.Extensions.Enrichers
	perms := NewPermissionSet(m.Permissions)
	for i, gvr := range ec.Gvrs {
		if !perms.AllowsResource(gvr, "get") {
			c.add(ui.SeverityError, fmt.Sprintf("/extensions/enrichers/gvrs/%d", i), fmt.Sprintf("the plugin computes nothing for %s: it has no permission to get it", gvr), "add the verb get for it to permissions.resources")
		}
	}
	if _, err := c.file(ec.Wasm); err != nil {
		c.add(ui.SeverityError, at, fmt.Sprintf("%s cannot be read: %v", ec.Wasm, err), "build the module, or fix the path")
		return
	}
	module, err := ReadFile(filepath.Join(c.dir, ec.Wasm), MaxWasm)
	if err != nil {
		c.add(ui.SeverityError, at, err.Error(), "build a smaller module")
		return
	}
	functions, largest := functionSizes(module)
	c.r.Cost.Wasm = &WasmCost{File: ec.Wasm, Bytes: len(module), Functions: functions, LargestFunction: largest}
	if err := checkCompileCost(module); err != nil {
		c.add(ui.SeverityError, at, err.Error(), "split the function, or keep the compiler from inlining into it")
		return
	}
	// The interpreter's compiler validates as much, in a fraction of the time.
	cfg := wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(DefaultLimits().MemoryPages)
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	defer rt.Close(ctx)
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		c.add(ui.SeverityError, at, "it does not compile: "+err.Error(), "")
		return
	}
	if err := checkABIExport(compiled); err != nil {
		c.add(ui.SeverityError, at, err.Error(), "")
		return
	}
	c.exports(m, compiled)
}

var hostFunctions = []string{"host_call", "host_read_response", "host_log"}

// exports holds what the module offers to what the manifest promises.
func (c *checker) exports(m *types.ManifestV1Json, compiled wazero.CompiledModule) {
	const at = "/extensions/enrichers/wasm"
	for _, f := range compiled.ImportedFunctions() {
		module, name, _ := f.Import()
		if module != "wasi_snapshot_preview1" && (module != "klados_host" || !slices.Contains(hostFunctions, name)) {
			c.add(ui.SeverityError, at, fmt.Sprintf("it imports %s.%s, which klados does not have", module, name), "build it with the plugin SDK of this klados")
		}
	}
	has := compiled.ExportedFunctions()
	for _, need := range []struct{ export, pointer, says string }{
		{"plugin_alloc", at, "klados cannot hand it anything"},
		{"plugin_free", at, "klados cannot hand it anything"},
		{"plugin_enrich", "/extensions/enrichers/gvrs", "it computes nothing for objects"},
		{"plugin_data", "/extensions/data", "it has no data functions"},
	} {
		wanted := need.pointer == at || need.export == "plugin_enrich" && len(m.Extensions.Enrichers.Gvrs) > 0 || need.export == "plugin_data" && len(m.Extensions.Data) > 0
		if wanted && has[need.export] == nil {
			c.add(ui.SeverityError, need.pointer, fmt.Sprintf("the module does not export %s: %s", need.export, need.says), "build it with the plugin SDK of this klados")
		}
	}
}
