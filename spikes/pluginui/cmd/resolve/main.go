// Command resolve evaluates every gallery template against its fixtures and
// prints the view models as JSON (the web harness's input), or with -check
// only the diagnostics.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/Vilsol/klados/spikes/pluginui/plugins"
)

func main() {
	check := flag.Bool("check", false, "print diagnostics only; exit 1 if any")
	flag.Parse()
	rs, err := plugins.ResolveAll()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *check {
		bad := false
		for _, r := range rs {
			for _, d := range r.Diags {
				bad = true
				fmt.Printf("%s: %s: %s\n", r.Name, d.Expr, d.Err)
			}
		}
		if bad {
			os.Exit(1)
		}
		fmt.Printf("%d views, no diagnostics\n", len(rs))
		return
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", " ")
	if err := enc.Encode(rs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
