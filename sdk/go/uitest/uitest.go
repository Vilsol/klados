// Package uitest runs the test cases beside a plugin (klados plugin test) from
// Go tests, and shows what its templates tell the user.
//
// It runs the klados named by $KLADOS, or the one on the PATH, so that a plugin is
// tested by the version that it is for. With KLADOS_UPDATE=1 Run writes what is
// expected of the cases.
package uitest

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Build builds the plugin's Wasm module, dist/plugin.wasm in dir, with the go
// command.
func Build(t testing.TB, dir string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", "dist/plugin.wasm", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the plugin: %v\n%s", err, out)
	}
}

// Run runs every case of the plugin in dir as a test of its own.
func Run(t *testing.T, dir string) {
	t.Helper()
	args := []string{"test", dir, "--json"}
	if os.Getenv("KLADOS_UPDATE") != "" {
		args = append(args, "--update")
	}
	var outcomes []struct {
		Name    string `json:"name"`
		OK      bool   `json:"ok"`
		Problem string `json:"problem"`
	}
	klados(t, &outcomes, args...)
	if len(outcomes) == 0 {
		t.Fatalf("%s has no test cases (klados plugin test --help)", dir)
	}
	for _, o := range outcomes {
		t.Run(strings.TrimPrefix(o.Name, "testdata/"), func(t *testing.T) {
			if !o.OK {
				t.Error(o.Problem)
			}
		})
	}
}

// Panel is what a template shows.
type Panel struct {
	// Outline is what the user is told, a line for each thing.
	Outline string `json:"outline"`
	Hidden  bool   `json:"hidden"`
	// Model is what is drawn (schemas/ui-model.v1.json).
	Model   json.RawMessage `json:"model"`
	Actions []Action        `json:"actions"`
	// Failed are the expressions that failed.
	Failed []struct {
		File, Expr, Message string
		Line, Column        int
	} `json:"failed"`
}

// Action is an action of a panel and what it would do.
type Action struct {
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// Disabled is why it cannot be used, "" when it can.
	Disabled string         `json:"disabled"`
	Target   map[string]any `json:"target"`
	Effect   map[string]any `json:"effect"`
	Error    string         `json:"error"`
}

// Evaluate gives the panel of a template, named as detailTab/health, for one of
// its cases.
func Evaluate(t testing.TB, dir, template, name string) Panel {
	t.Helper()
	return evaluate(t, dir, template, "case "+name)
}

// EvaluateObject gives it for the object of a YAML file, which may have more: the
// first of the template's kind is taken, and the others are the cluster.
func EvaluateObject(t testing.TB, dir, template, file string) Panel {
	t.Helper()
	return evaluate(t, dir, template, "", "--object", file)
}

func evaluate(t testing.TB, dir, template, subject string, more ...string) Panel {
	t.Helper()
	args := append([]string{"preview", dir, "--json", "--template", template}, more...)
	if subject != "" {
		args = append(args, "--for", subject)
	}
	var panels []struct {
		Panel
		Subject string `json:"subject"`
	}
	klados(t, &panels, args...)
	for _, p := range panels {
		if subject != "" || !strings.HasPrefix(p.Subject, "case ") {
			return p.Panel
		}
	}
	t.Fatalf("%s is shown for nothing", template)
	return Panel{}
}

// Says fails the test unless the outline has text.
func (p Panel) Says(t testing.TB, text string) {
	t.Helper()
	if !strings.Contains(p.Outline, text) {
		t.Errorf("the panel does not say %q:\n%s", text, p.Outline)
	}
}

// Action gives the action with that label.
func (p Panel) Action(t testing.TB, label string) Action {
	t.Helper()
	for _, a := range p.Actions {
		if a.Label == label {
			return a
		}
	}
	t.Fatalf("the panel has no action %q:\n%s", label, p.Outline)
	return Action{}
}

// klados runs a plugin command and reads its JSON. Exit status 1 says that there are
// problems, which the JSON has.
func klados(t testing.TB, into any, args ...string) {
	t.Helper()
	bin := os.Getenv("KLADOS")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("klados"); err != nil {
			t.Fatalf("no klados to test the plugin with: put one on the PATH, or name it in KLADOS: %v", err)
		}
	}
	cmd := exec.Command(bin, append([]string{"plugin"}, args...)...)
	var out, says bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &says
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		t.Fatalf("klados plugin %s: %v\n%s", strings.Join(args, " "), err, says.String())
	}
	if err := json.Unmarshal(out.Bytes(), into); err != nil {
		t.Fatalf("klados plugin %s: %v\n%s%s", strings.Join(args, " "), err, out.String(), says.String())
	}
}
