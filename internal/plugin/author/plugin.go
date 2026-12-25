package author

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	utiljson "k8s.io/apimachinery/pkg/util/json"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// Plugin is a plugin in its author's folder, as the app loads it.
type Plugin struct {
	*plugin.LoadedPlugin
	root  *os.Root
	files fs.FS
	// guest is its module while something runs in it (functions.go).
	guest *guest
}

// Open loads the plugin in dir. Its files, and those that its cases name, are
// read through the folder and cannot be outside of it.
func Open(dir string) (*Plugin, error) {
	loader, err := plugin.NewLoader(filepath.Dir(dir))
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	loaded, err := loader.LoadPlugin(dir)
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return &Plugin{LoadedPlugin: loaded, root: root, files: root.FS()}, nil
}

func (p *Plugin) Close() {
	if p.guest != nil {
		p.guest.close()
	}
	_ = p.root.Close()
}

// Template finds a template that loaded by "<slot>/<id>", or by its id when no
// other has that. Of one for several kinds it is that of the first (of).
func (p *Plugin) Template(name string) (*ui.Template, error) {
	if p.UI == nil {
		return nil, errors.New("the plugin has no templates")
	}
	var found []*ui.Template
	for _, t := range p.UI.Templates {
		if (templateName(t) == name || t.ID == name) && !slices.ContainsFunc(found, func(f *ui.Template) bool { return f.File == t.File }) {
			found = append(found, t)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return nil, fmt.Errorf("no template %s loaded; klados plugin check says why", name)
	}
	return nil, fmt.Errorf("several templates are called %s: name one as %s", name, templateName(found[0]))
}

// of is t for objects of gvr, when it is for several kinds.
func (p *Plugin) of(t *ui.Template, gvr string) *ui.Template {
	return p.UI.TemplateFor(t.Slot, t.ID, gvr)
}

// kinds are all that the template t is for.
func (p *Plugin) kinds(t *ui.Template) (gvrs []string) {
	for _, o := range p.UI.Templates {
		if o.File == t.File && o.GVR != "" {
			gvrs = append(gvrs, o.GVR)
		}
	}
	return gvrs
}

// maxFile bounds a file that a case reads.
const maxFile = 16 << 20

// readFile reads a file of the plugin that a file of it names, from the folder of
// that one.
func (p *Plugin) readFile(from, name string) ([]byte, error) {
	rel := path.Join(from, name)
	if !fs.ValidPath(rel) {
		return nil, fmt.Errorf("%s is outside of the plugin", name)
	}
	return readLimited(p.files, rel, maxFile)
}

func readLimited(files fs.FS, name string, limit int64) ([]byte, error) {
	fi, err := fs.Stat(files, name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	f, err := files.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is too large: at most %d MiB are read", name, limit>>20)
	}
	return data, err
}

// Objects reads the objects of a YAML or JSON file, which may hold several
// documents and lists.
func Objects(data []byte) (out []map[string]any, err error) {
	docs := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(data)))
	for {
		doc, err := docs.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		obj, err := decode(doc)
		if err != nil {
			return nil, err
		}
		if obj == nil {
			continue
		}
		items, isList := obj["items"].([]any)
		if kind, _ := obj["kind"].(string); !isList || !strings.HasSuffix(kind, "List") {
			items = []any{obj}
		}
		for _, item := range items {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
	}
}

// decode reads one YAML or JSON document as the engine has objects: whole numbers
// are int64.
func decode(doc []byte) (map[string]any, error) {
	js, err := k8syaml.YAMLToJSONStrict(doc)
	if err != nil {
		return nil, err
	}
	var v map[string]any
	err = utiljson.Unmarshal(js, &v)
	return v, err
}
