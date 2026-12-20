package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/blang/semver/v4"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	k8syaml "sigs.k8s.io/yaml"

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
// name come from manifest.json when that much of it parses, else the name
// is the directory's.
func Failed(dir string, err error) *LoadedPlugin {
	m := &types.ManifestV1Json{Name: filepath.Base(dir)}
	if data, rerr := os.ReadFile(filepath.Join(dir, "manifest.json")); rerr == nil {
		var id struct {
			Name        string  `json:"name"`
			Version     string  `json:"version"`
			DisplayName string  `json:"displayName"`
			Description *string `json:"description"`
		}
		if json.Unmarshal(data, &id) == nil {
			if id.Name != "" {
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
	entries, err := os.ReadDir(l.pluginsDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{fmt.Errorf("reading plugins dir: %w", err)}
	}

	var plugins []*LoadedPlugin
	var errs []error

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dir := filepath.Join(l.pluginsDir, entry.Name())
		p, err := l.loadPlugin(dir)
		if err != nil {
			errs = append(errs, &LoadError{Dir: dir, Err: err})
			continue
		}
		plugins = append(plugins, p)
	}
	return plugins, errs
}

// LoadPlugin loads and validates a single plugin from the given directory.
func (l *Loader) LoadPlugin(dir string) (*LoadedPlugin, error) {
	return l.loadPlugin(dir)
}

func (l *Loader) loadPlugin(dir string) (*LoadedPlugin, error) {
	manifestPath := filepath.Join(dir, "manifest.json")
	data, err := os.ReadFile(manifestPath)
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
		for _, relPath := range manifest.Extensions.Descriptors {
			d, err := loadDescriptor(filepath.Join(dir, relPath))
			if err != nil {
				return nil, fmt.Errorf("loading descriptor %q: %w", relPath, err)
			}
			descriptors = append(descriptors, d)
		}
	}

	// Templates load before any Wasm runs. A template with problems is left
	// out of the set; the plugin loads either way.
	uiSet := ui.Load(ui.Input{Dir: dir, Manifest: &manifest, OwnKey: PluginKey(manifest.Name)})

	return &LoadedPlugin{
		Dir:         dir,
		Manifest:    &manifest,
		Descriptors: descriptors,
		UI:          uiSet,
	}, nil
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

func loadDescriptor(path string) (*resource.Descriptor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	jsonData, err := k8syaml.YAMLToJSON(data)
	if err != nil {
		return nil, fmt.Errorf("converting YAML to JSON: %w", err)
	}
	var d resource.Descriptor
	if err := json.Unmarshal(jsonData, &d); err != nil {
		return nil, fmt.Errorf("unmarshaling descriptor: %w", err)
	}
	return &d, nil
}
