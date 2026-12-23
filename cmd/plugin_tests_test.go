package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"

	"github.com/Vilsol/klados/internal/plugin/author"
)

func TestPluginTest(t *testing.T) {
	const pod = "apiVersion: v1\nkind: Pod\nmetadata: {name: a, namespace: b}\nstatus: {phase: Running}\n"
	files := podPlugin(`"get"`)
	files["testdata/ui/detailTab/pod/running/object.yaml"] = pod
	dir := folder(t, files)
	at := filepath.Join(dir, "testdata/ui/detailTab/pod/running")

	out, status := run(t, newPluginTestCmd(), dir)
	testza.AssertEqual(t, 1, status)
	testza.AssertContains(t, out, "FAIL "+at+"\n     nothing is expected of it")
	out, status = run(t, newPluginTestCmd(), dir, "--update")
	testza.AssertEqual(t, 0, status)
	testza.AssertContains(t, out, "new  "+at+"  (outline.txt, actions.yaml, model.json)")
	outline, err := os.ReadFile(filepath.Join(at, "outline.txt"))
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "detailTab \"Pod\"\n  field \"Phase\": Running\n", string(outline))
	out, status = run(t, newPluginTestCmd(), dir)
	testza.AssertEqual(t, 0, status)
	testza.AssertContains(t, out, "1 case passed")

	write(t, filepath.Join(at, "object.yaml"), strings.Replace(pod, "Running", "Failed", 1))
	out, status = run(t, newPluginTestCmd(), dir, "--json")
	testza.AssertEqual(t, 1, status)
	var outcomes []author.Outcome
	testza.AssertNoError(t, json.Unmarshal([]byte(out), &outcomes))
	testza.AssertContains(t, outcomes[0].Problem, "-   field \"Phase\": Running\n+   field \"Phase\": Failed")
	_, status = run(t, newPluginTestCmd(), dir, "--run", "nothing")
	testza.AssertEqual(t, 0, status)

	for _, args := range [][]string{{t.TempDir()}, {dir, "--run", "("}, {filepath.Join(dir, "ui")}} {
		_, status = run(t, newPluginTestCmd(), args...)
		testza.AssertEqual(t, 2, status)
	}
	_, err = os.Stat(filepath.Join(xdg.DataHome, "klados"))
	testza.AssertTrue(t, os.IsNotExist(err))
}
