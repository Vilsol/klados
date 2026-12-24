package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/adrg/xdg"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// goEnv has the go command's caches, read before testenv moves HOME.
var goEnv = func() (env []string) {
	out, _ := exec.Command("go", "env", "-json", "GOCACHE", "GOMODCACHE", "GOPATH").Output()
	vals := map[string]string{}
	_ = json.Unmarshal(out, &vals)
	for k, v := range vals {
		env = append(env, k+"="+v)
	}
	return env
}()

// annotated is a user with the example examples/plugin-node-annotator, whose
// program is built, and whose JavaScript is not.
func annotated(t testing.TB, writes bool) (*user, *uitest.Cluster) {
	t.Helper()
	from, err := filepath.Abs("../../../examples/plugin-node-annotator")
	testza.AssertNoError(t, err)
	m := uitest.New(t, map[string]synthetic.Config{"prod": {Count: map[string]int{synthetic.GVRPods: 20, synthetic.GVRNodes: 60}, Namespaces: 1}})
	m.AllowWrites, m.Plugins = writes, true
	to := filepath.Join(xdg.DataHome, "klados", "plugins", "node-annotator")
	for _, pattern := range []string{"manifest.json", "descriptors/*.yaml", "ui/*.yaml"} {
		files, err := filepath.Glob(filepath.Join(from, pattern))
		testza.AssertNoError(t, err)
		for _, f := range files {
			data, err := os.ReadFile(f)
			testza.AssertNoError(t, err)
			rel, err := filepath.Rel(from, f)
			testza.AssertNoError(t, err)
			pluginFiles{rel: string(data)}.write(t, to)
		}
	}
	build := exec.Command("go", "build", "-buildmode=c-shared", "-o", filepath.Join(to, "dist", "plugin.wasm"), ".")
	build.Dir = from
	build.Env = append(append(os.Environ(), goEnv...), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the example: %v\n%s", err, out)
	}
	u := start(t, m)
	u.click("item", "prod")
	u.client.sh.OpenKind(synthetic.GVRNodes)
	u.sees("grid", "Nodes")
	// Its program is compiled first, which is no step of the user's: on a machine
	// with other work it takes longer than one may.
	was := u.patience
	u.patience = 5 * time.Minute
	u.until("the plugin's program", func() bool {
		return slices.ContainsFunc(u.look(), func(h thing) bool {
			return h.role == "item" && strings.Contains(h.Value+h.Description, "Taints 0 taints")
		})
	})
	u.patience = was
	return u, m.Clusters["prod"]
}

// The example plugin, as its user has it.
func TestAUserWithTheNodeAnnotator(t *testing.T) {
	u, prod := annotated(t, true)
	from := "From the plugin node-annotator"
	node := "node-0000000"
	u.check("its column has what its program computes", func(u *user) {
		// First that it is there: its notice above the list moves the header.
		u.reads("button", "Taints", "from the plugin node-annotator")
		u.sees("group", "The plugin node-annotator chose the columns")
		u.click("button", "Name")
		u.reads("item", node, "Taints 0 taints")
	})
	u.check("it chose the columns, which can be klados' own again", func(u *user) {
		u.sees("group", "The plugin node-annotator chose the columns")
		u.click("button", "Show klados' own")
		u.misses("group", "The plugin node-annotator chose the columns")
		u.sees("button", "Roles")
	})
	u.check("a click on a cell is about the node of its row", func(u *user) {
		row, column := u.point("item", node), u.point("button", "Taints")
		u.mouse(gui.EventMouseMove, gui.MouseInvalid, column.x, row.y)
		u.mouse(gui.EventMouseDown, gui.MouseLeft, column.x, row.y)
		u.mouse(gui.EventMouseUp, gui.MouseLeft, column.x, row.y)
		u.sees("dialog", "Taints of "+node)
		u.press("Escape")
		u.misses("dialog", "Taints of "+node)
	})
	u.check("its tab stands where its order says", func(u *user) {
		u.click("item", node)
		u.reads("tab", "Annotations", from)
		u.click("tab", "Annotations")
		u.sees("group", "Taint Count")
	})
	u.check("an operation goes on elsewhere, and is cancelled", func(u *user) {
		u.client.sh.OpenPlugin(pageOf("node-annotator", "nodes"))
		u.click("button", "Check all nodes")
		u.agrees("Run")
		u.sees("button", "Cancel Check all nodes")
		u.client.sh.OpenKind(synthetic.GVRPods)
		u.sees("grid", "Pods")
		u.client.shot("operation", 1)
		testza.AssertNotContains(t, u.outline(), "may have taken effect", "that it goes on is no doubt about it")
		u.click("button", "Cancel Check all nodes")
		u.sees("group", "Check all nodes, …")
		u.click("button", "Dismiss Check all nodes")
		u.misses("button", "Dismiss Check all nodes")
		testza.AssertGreater(t, patched(prod), 0)
	})
	u.check("nothing of it is missing: a template takes the place of each component", func(u *user) {
		u.toPlugins()
		u.reads("group", "Plugin node-annotator", "Active")
		testza.AssertNotContains(t, u.outline(), "JavaScript, which this client does not run")
	})
}
