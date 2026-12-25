package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/ui/yamledit"
)

const lastApplied = `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"annotations":{},"name":"app"},"spec":{"replicas":2,"minReadySeconds":3,"paused":false}}`

// What is there is compared with what was applied, as it changes, without what
// the cluster fills in.
func TestDrift(t *testing.T) {
	u, sent := at(t, deployments, false, fields{
		"metadata": fields{"annotations": fields{yamledit.LastApplied: lastApplied}},
		"spec":     fields{"replicas": 7, "minReadySeconds": 3, "paused": false},
	})
	name := "Deployment " + u.name()
	u.click("tab", "Drift")
	u.isAt("textarea", "Drift of "+name)
	u.reads("textarea", "Drift of "+name, "2 added, 2 removed") // the names and the replicas
	u.sees("text", "Lines since it was last applied: 2 added, 2 removed")
	u.sees("checkbox", "What was not applied (…")
	u.client.shot("drift", 1)
	u.click("button", "Copy")
	testza.AssertTrue(t, strings.HasPrefix(u.desk.clipboard, "@@ -1,"), u.desk.clipboard)
	testza.AssertContains(t, u.desk.clipboard, "\n-  replicas: 2\n+  replicas: 7\n")
	testza.AssertNotContains(t, u.desk.clipboard, "status")

	u.click("checkbox", "What was not applied (…")
	u.click("button", "Copy")
	testza.AssertContains(t, u.desk.clipboard, "+  selector:")
	u.click("checkbox", "Unchanged lines")
	u.click("checkbox", "What was not applied (…")

	u.client.patch(deployments, fields{"spec": fields{"replicas": 2}})
	u.reads("textarea", "Drift of "+name, "1 added, 1 removed")
	u.press("Ctrl+F")
	u.isAt("textbox", "Find")
	u.press("Escape")
	testza.AssertLen(t, sent.list(), 0)

	// The next one was never applied.
	u.client.sh.OpenObject(u.client.nth(pods, 0))
	u.sees("tab", "Terminal") // which a Deployment has not
	u.click("tab", "Drift")
	u.sees("group", "No last applied configuration. …")
}

// The YAML can be saved in a file of the user's own.
func TestExportOfYAML(t *testing.T) {
	u, _ := at(t, deployments, false, nil)
	u.click("tab", "YAML")
	u.click("button", "Save the YAML in a file")
	path := filepath.Join(os.Getenv("HOME"), "Downloads", u.name()+".yaml")
	u.sees("group", "Saved to ~/Downloads/"+u.name()+".yaml")
	text, err := os.ReadFile(path)
	must(t, err)
	testza.AssertEqual(t, u.yaml(), string(text))
	about, err := os.Stat(path)
	must(t, err)
	testza.AssertEqual(t, os.FileMode(0o600), about.Mode().Perm())
	must(t, os.Remove(path))
}
