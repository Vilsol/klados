// Command preview is what `klados plugin preview` could be: it validates a
// template, evaluates it against an object (YAML or JSON, plugin output
// under `plugins`) and a data function result, and prints the resolved view
// model and every failing expression. Nothing runs but the host evaluator.
//
//	preview [-object obj.yaml] [-result result.json] [-read-only] template.yaml
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/spikes/pluginui/tmpl"
)

func readYAML(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, yaml.Unmarshal(data, &m)
}

func main() {
	object := flag.String("object", "", "the object, as the API server returns it, with enricher output under plugins")
	result := flag.String("result", "", "the data function's result")
	readOnly := flag.Bool("read-only", false, "evaluate as if read-only mode were on")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: preview [-object obj.yaml] [-result result.json] [-read-only] template.yaml")
		os.Exit(2)
	}
	c, err := tmpl.LoadFile(filepath.Base(filepath.Dir(filepath.Dir(flag.Arg(0)))), flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	env := &tmpl.Env{Host: tmpl.Host{Cluster: "preview", Now: time.Now(), ReadOnly: *readOnly}, Views: tmpl.FixtureViews{}}
	for path, dst := range map[string]*map[string]any{*object: &env.Object} {
		if path != "" {
			if *dst, err = readYAML(path); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	if *result != "" {
		r, err := readYAML(*result)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		env.Result = r
	}
	v, diags := c.Evaluate(env)
	out, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(out))
	for _, d := range diags {
		fmt.Fprintf(os.Stderr, "expression failed: %s: %s\n", d.Expr, d.Err)
	}
	if len(diags) > 0 {
		os.Exit(1)
	}
}
