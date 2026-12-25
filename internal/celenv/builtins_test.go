package celenv_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/resource"
)

func builtinExprs() []string {
	var out []string
	for _, d := range resource.BuiltinDescriptors() {
		for _, c := range d.Columns {
			out = append(out, c.Expr, c.SortExpr)
			for _, in := range c.Inputs {
				out = append(out, in)
			}
		}
		for _, f := range d.OverviewFields {
			out = append(out, f.Expr)
		}
		for _, a := range d.Actions {
			out = append(out, a.DisabledWhen)
		}
	}
	raw, err := os.ReadFile("../resource/testdata/discovery_descriptors.json")
	if err != nil {
		panic(err)
	}
	var f struct {
		JSONPaths  []struct{ Expr string } `json:"jsonPaths"`
		ScalePaths []struct{ Expr string } `json:"scalePaths"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		panic(err)
	}
	for _, p := range append(f.JSONPaths, f.ScalePaths...) {
		out = append(out, p.Expr)
	}
	return out
}

// Every built-in and printer-column expression compiles against the core,
// the Projector's environment as it was before the libraries came: their
// compile cost and meaning cannot change.
func TestBuiltinsStayInTheCore(t *testing.T) {
	e := celenv.Default()
	n := 0
	for _, expr := range builtinExprs() {
		if strings.TrimSpace(expr) == "" {
			continue
		}
		p, err := e.Parse(expr)
		testza.AssertNoError(t, err, expr)
		if err == nil && !celenv.InCore(e, p) {
			t.Errorf("%q compiles against the full environment", expr)
		}
		n++
	}
	testza.AssertGreater(t, n, 300)
}
