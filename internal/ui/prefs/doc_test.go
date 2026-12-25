package prefs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/testenv"
)

const doc = "../../../docs/CONFIG.md"

// keyed says what the keys of a map are.
var keyed = map[string]string{
	"clusters": "<id>", "metrics": "<id>", "portForwards": "<id>",
	"columnPrefs": "<kind>", "savedFilters": "<kind>", "realtime.userColumns": "<kind>",
	"columnPrefs.<kind>.columns": "<column>",
}

// forItself are what klados keeps there for itself: one row each.
var forItself = []string{"schemaVersion", "knownContexts", "heldContextNames", "heldContexts", "parkedOutcomes", "legacyContexts", "tlsNotice", "filterCopiesDropped"}

// configKeys is every key of config.json with its type, each struct where it
// comes first; where it comes again its key is an "object" or a "list".
func configKeys(t *testing.T) map[string]string {
	type at struct {
		path string
		of   reflect.Type
	}
	out, seen := map[string]string{}, map[reflect.Type]bool{}
	next := []at{{"", reflect.TypeFor[config.Config]()}}
	for ; len(next) > 0; next = next[1:] {
		path, of := next[0].path, next[0].of
		if path == "clusters" && len(next) > 1 { // it repeats the others, so it comes last
			next = append(next, next[0])
			continue
		}
		for of.Kind() == reflect.Pointer {
			of = of.Elem()
		}
		inner := of
		for slices.Contains([]reflect.Kind{reflect.Pointer, reflect.Map, reflect.Slice}, inner.Kind()) {
			inner = inner.Elem()
		}
		opens := inner.Kind() == reflect.Struct && !seen[inner] && !slices.Contains(forItself, path)
		switch of.Kind() {
		case reflect.Struct:
			if !opens {
				out[path] = "object"
				continue
			}
			seen[of] = true
			for f := range of.Fields() {
				if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); f.IsExported() && name != "" {
					next = append(next, at{strings.TrimPrefix(path+"."+name, "."), f.Type})
				}
			}
		case reflect.Map:
			if !opens {
				out[path] = "object"
				continue
			}
			testza.AssertNotEqual(t, "", keyed[path], "what are the keys of "+path+"?")
			next = append(next, at{path + "." + keyed[path], of.Elem()})
		case reflect.Slice:
			if !opens {
				out[path] = "list"
				continue
			}
			next = append(next, at{path + "[]", of.Elem()})
		case reflect.Bool:
			out[path] = "boolean"
		case reflect.String:
			out[path] = "string"
		default:
			out[path] = "number"
		}
	}
	return out
}

// docs/CONFIG.md has every key of config.json, with its type, its default and what
// it can be. A test that fails here wants a row there.
func TestDoc(t *testing.T) {
	key := regexp.MustCompile("^`([^`]+)`$")
	rows, types := map[string][]string{}, map[string]string{}
	for _, table := range testenv.DocTables(t, doc, "") {
		if table[0][0] != "Key" {
			continue
		}
		for _, row := range table[1:] {
			name := key.FindStringSubmatch(row[0])[1]
			testza.AssertNil(t, rows[name], "twice: "+name)
			rows[name], types[name] = row, row[1]
		}
	}
	keys := configKeys(t)
	for name, typ := range keys {
		if types[name] != typ {
			t.Errorf("%s has no row `%s` of type %s", doc, name, typ)
		}
	}
	for name := range types {
		if keys[name] == "" {
			t.Errorf("%s has `%s`, which config.json has not", doc, name)
		}
	}

	if t.Failed() {
		return
	}

	is := func(name string, def any) {
		if s := fmt.Sprint(def); s != "" {
			testza.AssertEqual(t, "`"+s+"`", rows[name][2], "the default of "+name)
		}
	}
	for _, s := range All {
		name := strings.ReplaceAll(s.Path, "/", ".")
		if s.For == OneCluster {
			name = "clusters.<id>." + name
		} else if s.Default != nil {
			is(name, s.Default)
		}
		for _, c := range s.Choices {
			if v, ok := c.Value.(string); ok {
				testza.AssertContains(t, rows[name][3], "`"+v+"`", name)
			}
		}
	}
	is("realtime.cacheBudgetBytes", config.DefaultCacheBudgetBytes)
	is("realtime.graceSeconds", config.DefaultGraceSeconds)

	src, err := os.ReadFile(doc)
	testza.AssertNoError(t, err)
	_, example, _ := strings.Cut(string(src), "```json\n")
	example, _, _ = strings.Cut(example, "```")
	in := json.NewDecoder(bytes.NewBufferString(example))
	in.DisallowUnknownFields()
	testza.AssertNoError(t, in.Decode(&config.Config{}))
}
