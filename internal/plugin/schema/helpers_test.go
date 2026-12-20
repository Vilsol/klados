package schema

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	k8syaml "sigs.k8s.io/yaml"
)

// repoRoot is the module root, from this file's location.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Join(filepath.Dir(self), "..", "..", "..")
}

var (
	compiled   = map[string]*jsonschema.Schema{}
	compiledMu sync.Mutex
)

// compile returns the schema at loc, such as "ui.v1.json" or
// "ui.v1.json#/$defs/Block".
func compile(t *testing.T, loc string) *jsonschema.Schema {
	t.Helper()
	compiledMu.Lock()
	defer compiledMu.Unlock()
	if s, ok := compiled[loc]; ok {
		return s
	}
	c, err := NewCompiler()
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile(loc)
	if err != nil {
		t.Fatalf("compiling %s: %v", loc, err)
	}
	compiled[loc] = s
	return s
}

// fromYAML reads YAML as the loader does (YAML 1.1 scalars included) into
// a value the validator takes.
func fromYAML(t *testing.T, src []byte) any {
	t.Helper()
	js, err := k8syaml.YAMLToJSON(src)
	if err != nil {
		t.Fatalf("not YAML: %v\n%s", err, src)
	}
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

var printer = message.NewPrinter(language.English)

// violation is one leaf of a validation error: where and what.
type violation struct{ Path, Msg string }

func (v violation) String() string { return fmt.Sprintf("%s: %s", v.Path, v.Msg) }

// violations flattens a validation error into its leaves, as the plugin
// page lists manifest errors.
func violations(err error) []violation {
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return []violation{{"", err.Error()}}
	}
	var out []violation
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				walk(c)
			}
			return
		}
		out = append(out, violation{"/" + strings.Join(e.InstanceLocation, "/"), e.ErrorKind.LocalizedString(printer)})
	}
	walk(ve)
	return out
}

func validate(t *testing.T, loc string, v any) []violation {
	t.Helper()
	return violations(compile(t, loc).Validate(v))
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
