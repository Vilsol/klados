package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/blang/semver/v4"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"k8s.io/apimachinery/pkg/util/validation"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/plugin/schema"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/resource"
)

type LoadedPlugin struct {
	Dir         string
	Manifest    *types.ManifestV1Json
	Descriptors []*resource.Descriptor
	// UI is the plugin's templates as the loader read them (nil without
	// extensions.ui): the ones that passed every check, held inactive, and
	// every problem. Immutable once loaded; a reload builds a new one.
	UI               *ui.Set
	Status           PluginStatus
	ErrorMessage     string
	ConflictWarnings []string
	// NoComponents: the user does not trust the plugin's JavaScript with the
	// whole of klados, so none of its components is registered.
	NoComponents bool
	// ComponentsChanged: the user trusted other JavaScript than there is now.
	ComponentsChanged bool
}

type Loader struct {
	pluginsDir string
	schema     *jsonschema.Schema
}

func NewLoader(pluginsDir string) (*Loader, error) {
	var schemaDoc any
	if err := json.Unmarshal(schema.Manifest, &schemaDoc); err != nil {
		return nil, fmt.Errorf("parsing manifest schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("manifest.v1.json", schemaDoc); err != nil {
		return nil, fmt.Errorf("adding manifest schema: %w", err)
	}
	compiled, err := compiler.Compile("manifest.v1.json")
	if err != nil {
		return nil, fmt.Errorf("compiling manifest schema: %w", err)
	}
	return &Loader{pluginsDir: pluginsDir, schema: compiled}, nil
}

// LoadError is a plugin directory that failed to load.
type LoadError struct {
	Dir string
	Err error
}

func (e *LoadError) Error() string { return fmt.Sprintf("plugin %s: %v", filepath.Base(e.Dir), e.Err) }
func (e *LoadError) Unwrap() error { return e.Err }

// Failed is the entry a plugin that cannot load keeps in the plugin list:
// errored with err, contributing nothing. Its name, version and display
// name come from manifest.json when that much of it parses; a name that is
// missing or not allowed is the directory's.
func Failed(dir string, err error) *LoadedPlugin {
	m := &types.ManifestV1Json{Name: filepath.Base(dir)}
	if data, rerr := ReadFile(filepath.Join(dir, "manifest.json"), maxManifest); rerr == nil {
		var id struct {
			Name        string  `json:"name"`
			Version     string  `json:"version"`
			DisplayName string  `json:"displayName"`
			Description *string `json:"description"`
		}
		if json.Unmarshal(data, &id) == nil {
			// The name becomes part of paths.
			if pluginNamePattern.MatchString(id.Name) {
				m.Name = id.Name
			}
			m.Version, m.DisplayName, m.Description = id.Version, id.DisplayName, id.Description
		}
	}
	return &LoadedPlugin{Dir: dir, Manifest: m, Status: StatusErrored, ErrorMessage: err.Error()}
}

// Load scans pluginsDir and loads all valid plugins. Returns partial results
// alongside any per-plugin errors (*LoadError) so callers can warn without
// aborting.
func (l *Loader) Load() ([]*LoadedPlugin, []error) {
	dirs, err := l.Dirs()
	if err != nil {
		return nil, []error{err}
	}

	var plugins []*LoadedPlugin
	var errs []error

	for _, dir := range dirs {
		p, err := l.LoadPlugin(dir)
		if err != nil {
			errs = append(errs, &LoadError{Dir: dir, Err: err})
			continue
		}
		plugins = append(plugins, p)
	}
	return plugins, errs
}

// Dirs lists the directories of the installed plugins, by name. One that has
// nothing but klados' own storage is none: a plugin was there, or is called
// otherwise than its folder.
func (l *Loader) Dirs() ([]string, error) {
	entries, err := os.ReadDir(l.pluginsDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading plugins dir: %w", err)
	}
	var dirs []string
	for _, entry := range entries {
		dir := filepath.Join(l.pluginsDir, entry.Name())
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") && !onlyStorage(dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

func onlyStorage(dir string) bool {
	files, err := os.ReadDir(dir)
	return err == nil && len(files) == 1 && files[0].Name() == storageFile
}

// Limits on the files of a plugin; a template's are the ui package's.
const (
	maxManifest   = 1 << 20
	maxDescriptor = 1 << 20
	// MaxWasm bounds a plugin's Wasm module.
	MaxWasm = 256 << 20
)

// ReadFile reads a file of a plugin: a regular one (opening a named pipe
// waits for a writer) of at most limit bytes.
func ReadFile(path string, limit int64) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("%s is %d bytes; at most %d are read", filepath.Base(path), fi.Size(), limit)
	}
	return os.ReadFile(path)
}

// Manifest reads and checks the plugin's manifest.json, and nothing else.
func (l *Loader) Manifest(dir string) (*types.ManifestV1Json, error) {
	data, err := ReadFile(filepath.Join(dir, "manifest.json"), maxManifest)
	if err != nil {
		return nil, fmt.Errorf("reading manifest.json: %w", err)
	}

	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parsing manifest.json: %w", err)
	}
	if err := l.schema.Validate(raw); err != nil {
		return nil, fmt.Errorf("invalid manifest.json: %s; update the plugin or fix its manifest, then reload it", schemaViolations(err))
	}

	var manifest types.ManifestV1Json
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("unmarshaling manifest: %w", err)
	}
	if err := checkAsked(manifest.Permissions); err != nil {
		return nil, err
	}
	return &manifest, nil
}

// checkAsked bounds what a plugin asks for to what somebody can read before they
// agree to it. The names are as long as the API server allows.
func checkAsked(p *types.Permissions) error {
	const most = 200
	if p == nil {
		return nil
	}
	if n := len(p.Resources); n > most {
		return fmt.Errorf("it asks for %d kinds; at most %d are allowed", n, most)
	}
	for _, r := range p.Resources {
		if n := max(len(r.Group), len(r.Resource), len(r.Version)); n > validation.DNS1123SubdomainMaxLength {
			return fmt.Errorf("no kind has a name of %d letters", n)
		}
	}
	return nil
}

// Disabled is the entry of a plugin that is not to be loaded: what its
// manifest says it is. No other file of it is read.
func (l *Loader) Disabled(dir string) *LoadedPlugin {
	m, err := l.Manifest(dir)
	if err != nil {
		return Failed(dir, err)
	}
	return &LoadedPlugin{Dir: dir, Manifest: m, Status: StatusDisabled}
}

// LoadPlugin loads and validates a single plugin from the given directory.
func (l *Loader) LoadPlugin(dir string) (*LoadedPlugin, error) {
	manifest, err := l.Manifest(dir)
	if err != nil {
		return nil, err
	}

	hostSemver, err := semver.ParseTolerant(HostVersion)
	if err != nil {
		return nil, fmt.Errorf("parsing host version: %w", err)
	}
	minSemver, err := semver.ParseTolerant(manifest.MinHostVersion)
	if err != nil {
		return nil, fmt.Errorf("parsing minHostVersion %q: %w", manifest.MinHostVersion, err)
	}
	if minSemver.GT(hostSemver) {
		return nil, fmt.Errorf("requires host >= %s (current: %s)", manifest.MinHostVersion, HostVersion)
	}

	var descriptors []*resource.Descriptor
	if manifest.Extensions != nil {
		files := slices.Clone(manifest.Extensions.Descriptors)
		if manifest.Extensions.Enrichers != nil {
			files = append(files, manifest.Extensions.Enrichers.Wasm)
		}
		for _, relPath := range files {
			if !filepath.IsLocal(relPath) {
				return nil, fmt.Errorf("%q is not in the plugin's folder", relPath)
			}
		}
		for _, relPath := range manifest.Extensions.Descriptors {
			of, several, err := loadDescriptor(filepath.Join(dir, relPath))
			if err == nil && several && minSemver.LT(semver.MustParse(descriptorKinds)) {
				err = fmt.Errorf("kinds needs klados %s or later: write \"minHostVersion\": %q in the manifest, so that an older one says so", descriptorKinds, descriptorKinds)
			}
			if err != nil {
				return nil, fmt.Errorf("loading descriptor %q: %w", relPath, err)
			}
			descriptors = append(descriptors, of...)
		}
	}

	if err := checkColumnWork(manifest, descriptors); err != nil {
		return nil, err
	}

	// Templates load before any Wasm runs. A template with problems is left
	// out of the set; the plugin loads either way.
	uiSet := ui.Load(ui.Input{Dir: dir, Manifest: manifest, OwnKey: PluginKey(manifest.Name)})

	return &LoadedPlugin{
		Dir:         dir,
		Manifest:    manifest,
		Descriptors: descriptors,
		UI:          uiSet,
	}, nil
}

// maxColumnCheckWork bounds what compiling the list columns and overview
// fields of one plugin takes, in the units of celenv.Env.CheckWork: a few
// seconds. The Projector compiles them, holding up every other list that
// opens meanwhile. A hundred ordinary columns are a hundredth
// of it.
const maxColumnCheckWork = 2 * celenv.MaxCheckWork

// maxCellsPerKind bounds what the columns of a plugin add to each object of a
// kind, which is computed and kept for every object of every list.
const maxCellsPerKind = 200

func checkColumnWork(m *types.ManifestV1Json, descriptors []*resource.Descriptor) error {
	var exprs []string
	cells := map[string]int{}
	add := func(gvr string, more ...string) {
		for _, expr := range more {
			if expr != "" {
				exprs = append(exprs, expr)
				cells[gvr]++
			}
		}
	}
	columns := func(gvr string, cols ...resource.Column) {
		for _, c := range cols {
			add(gvr, append(slices.Collect(maps.Values(c.Inputs)), c.Expr, c.SortExpr)...)
		}
	}
	if m.Extensions != nil {
		for _, lc := range m.Extensions.ListColumns {
			columns(lc.Gvr, toListColumnEntry(m.Name, lc).Column())
		}
	}
	for _, d := range descriptors {
		columns(d.GVR(), d.Columns...)
		for _, f := range d.OverviewFields {
			add(d.GVR(), f.Expr)
		}
		for _, a := range d.Actions {
			add(d.GVR(), a.DisabledWhen)
		}
	}
	for gvr, n := range cells {
		if n > maxCellsPerKind {
			return fmt.Errorf("its columns, overview fields and actions of %s have %d expressions; at most %d are allowed", gvr, n, maxCellsPerKind)
		}
	}
	work := int64(0)
	for _, expr := range exprs {
		// The least an expression takes, however short, is 0.1 ms.
		if work += 1_000 + celenv.Default().CheckWork(expr); work > maxColumnCheckWork {
			return errors.New("the expressions of its list columns take too long to compile; shorten them")
		}
	}
	return nil
}

var schemaPrinter = message.NewPrinter(language.English)

// schemaViolations lists every field a manifest fails on, on one line: the
// plugin page shows it as is.
func schemaViolations(err error) string {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return err.Error()
	}
	var out []string
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				walk(c)
			}
			return
		}
		loc := "/" + strings.Join(e.InstanceLocation, "/")
		out = append(out, fmt.Sprintf("at %s: %s", loc, e.ErrorKind.LocalizedString(schemaPrinter)))
	}
	walk(ve)
	return strings.Join(out, "; ")
}

// descriptorFile is a descriptor as a plugin writes it: of one kind, or the same for
// each of several.
type descriptorFile struct {
	resource.Descriptor
	Kinds []string `json:"kinds"`
}

// maxDescriptorKinds is what a template takes, too.
const maxDescriptorKinds = 16

// of gives one descriptor for each kind of the file.
func (f *descriptorFile) of() ([]*resource.Descriptor, error) {
	switch {
	case f.Kinds == nil:
		return []*resource.Descriptor{&f.Descriptor}, nil
	case f.Group+f.Version+f.Resource+f.Kind != "":
		return nil, errors.New("it has kinds, and group, version, resource or kind besides: write the one or the other")
	case len(f.Kinds) == 0 || len(f.Kinds) > maxDescriptorKinds:
		return nil, fmt.Errorf("kinds takes 1 to %d kinds", maxDescriptorKinds)
	}
	var out []*resource.Descriptor
	for i, kind := range f.Kinds {
		gvr, err := resource.ParseGVR(kind)
		if err != nil || slices.Contains(f.Kinds[:i], kind) {
			return nil, fmt.Errorf("kinds: %q is no kind, or stands there twice; one is written as apps.v1.deployments", kind)
		}
		d := f.Descriptor
		d.Group, d.Version, d.Resource = gvr.Group, gvr.Version, gvr.Resource
		// What is made of one is not made of the others.
		d.Columns, d.OverviewFields = slices.Clone(d.Columns), slices.Clone(d.OverviewFields)
		d.Actions, d.DetailPanels, d.Without = slices.Clone(d.Actions), slices.Clone(d.DetailPanels), slices.Clone(d.Without)
		if d.LoadPlan != nil {
			d.LoadPlan = new(*d.LoadPlan)
		}
		out = append(out, &d)
	}
	return out, nil
}

// loadDescriptor reads a file of descriptors. several: it has kinds.
func loadDescriptor(path string) (of []*resource.Descriptor, several bool, err error) {
	data, err := ReadFile(path, maxDescriptor)
	if err != nil {
		return nil, false, err
	}
	jsonData, err := k8syaml.YAMLToJSON(data)
	if err != nil {
		return nil, false, fmt.Errorf("converting YAML to JSON: %w", err)
	}
	var f descriptorFile
	if err := json.Unmarshal(jsonData, &f); err != nil {
		return nil, false, fmt.Errorf("unmarshaling descriptor: %w", err)
	}
	of, err = f.of()
	return of, f.Kinds != nil, err
}
