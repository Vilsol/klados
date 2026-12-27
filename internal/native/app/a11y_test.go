package app

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/editor/diff"
	"github.com/Vilsol/klados/internal/ui/prefs"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

var update = flag.Bool("update", false, "rewrite testdata/a11y")

// changing is what differs from one run to the next.
var changing = []struct {
	is *regexp.Regexp
	as string
}{
	{regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?Z?`), "‹date›"},
	{regexp.MustCompile(`\b\d\d:\d\d(:\d\d)?\b`), "‹time›"},
	{regexp.MustCompile(`\b(\d+(s|m|h|d|mo|y))+( ago)?\b|\b\d+ (second|minute|hour|day|month|year)s? ago\b`), "‹age›"},
	{regexp.MustCompile(`\b127(\.\d+){3}:\d+`), "‹address›"},
	{regexp.MustCompile(`(following\. ).*\)`), "$1‹line›)"},
}

var states = []struct {
	is gui.AccessState
	as string
}{
	{gui.AccessStateDisabled, "disabled"}, {gui.AccessStateExpanded, "expanded"}, {gui.AccessStateSelected, "selected"},
	{gui.AccessStateChecked, "checked"}, {gui.AccessStateReadOnly, "read-only"}, {gui.AccessStateLive, "live"},
}

// says compares what the accessibility tree has in a thing, or in the window if
// role is empty, with testdata/a11y: a line for each part that is in view, with
// its role, its name, what it says of itself and whether it has the keyboard.
func (u *user) says(screen, role, name string) {
	u.Helper()
	if role != "" {
		u.sees(role, name)
	}
	u.settle()
	all := u.look()
	within := func(i int) bool {
		for ; i >= 0; i = all[i].ParentIdx {
			switch h := all[i]; {
			case h.called(role, name):
				return true
			case role == "" && screen != "list" && (h.called("toolbar", "Header") || h.called("tree", "Kinds")):
				return false // the same on every screen
			}
		}
		return role == ""
	}
	var out strings.Builder
	rows := 0
	for i, h := range all {
		if h.hidden || !within(i) {
			continue
		}
		// Lines and pictures without a name are for who sees them; wait takes none
		// for a thing that can be used. What is on a thing is in its name.
		if h.Label == "" || (h.ParentIdx >= 0 && (all[h.ParentIdx].Label == h.Label || (h.role == "text" && slices.Contains([]string{"button", "checkbox", "item", "link", "menuitem", "switch", "tab", "textbox", "treeitem"}, all[h.ParentIdx].role)))) {
			continue
		}
		// The first two rows of a list are enough.
		if h.role != "item" {
			rows = 0
		} else if rows++; rows > 2 {
			continue
		}
		if h.role == "" {
			h.role = fmt.Sprintf("role-%d", h.Role)
		}
		fmt.Fprintf(&out, "%s %q", h.role, h.Label)
		if more := strings.TrimSpace(h.Value + " " + h.Description); more != "" {
			fmt.Fprintf(&out, " (%s)", more)
		}
		for _, state := range states {
			if h.State.Has(state.is) {
				out.WriteString(" " + state.as)
			}
		}
		if h.focused {
			out.WriteString(" focused")
		}
		out.WriteByte('\n')
	}
	got := out.String()
	for _, c := range changing {
		got = c.is.ReplaceAllString(got, c.as)
	}
	path := filepath.Join("testdata", "a11y", screen+".txt")
	if *update {
		testza.AssertNoError(u, os.MkdirAll(filepath.Dir(path), 0o755))
		testza.AssertNoError(u, os.WriteFile(path, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	testza.AssertNoError(u, err)
	if got != string(want) {
		u.Errorf("the accessibility tree of %q is not that of %s. If it is meant to be: go test -run %s ./app -update\n%s", screen, path, u.Name(), unlike(string(want), got))
	}
}

// unlike are the lines that differ.
func unlike(want, got string) string {
	var out strings.Builder
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	for _, e := range diff.Lines(a, b) {
		if e.Op != diff.Equal {
			for _, line := range a[e.A0:e.A1] {
				out.WriteString("- " + line + "\n")
			}
			for _, line := range b[e.B0:e.B1] {
				out.WriteString("+ " + line + "\n")
			}
		}
	}
	return out.String()
}

// asRecorded has texts as wide as they were for testdata/a11y. The fonts, which the
// client has for pictures, leave more of a text that is cut.
func asRecorded(t *testing.T) { t.Setenv("NATIVE_SCREENSHOTS", "") }

// What a screen reader has of each screen (docs/NATIVE_PORT_PLAN.md 8.4). A name
// or a role that goes missing is a line that changes in testdata/a11y.
func TestAccessibility_Reading(t *testing.T) {
	asRecorded(t)
	m := uitest.New(t, map[string]synthetic.Config{"prod": all()["prod"], "staging": uitest.Pods(7)})
	namespace, pod := m.Clusters["prod"].Pod(0)
	log := m.Clusters["prod"].Logs.Container(namespace, pod, "app") // by itself it would go on writing
	for i := range 1000 {
		log.Write(fmt.Sprint("line ", i))
	}
	u := start(t, m)
	u.sees("item", "prod")
	u.says("clusters", "", "")

	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.until("the kinds", func() bool { return u.client.sh.Snapshot().KindsKnown })
	u.says("list", "", "")
	for _, over := range []struct{ name, keys, typed string }{
		{"palette", "Ctrl+K", ""},
		{"palette-query", "Ctrl+K", "pod"},
		{"clusters-switch", "Alt+C", ""},
		{"namespaces", "Alt+N", ""},
		{"columns", "Alt+O", ""},
		{"filters", "Alt+F", ""},
	} {
		u.press(over.keys)
		if over.typed != "" {
			u.types(over.typed)
		}
		u.says(over.name, "", "")
		u.press("Escape")
	}
	u.types("?")
	u.says("keys", "", "")
	u.press("Escape")
	u.click("button", "Export")
	u.says("export", "", "")
	u.press("Escape")

	u.client.sh.OpenObject(u.client.nth(pods, 0))
	u.sees("group", "Overview of Pod "+pod)
	for _, tab := range []string{"Overview", "Logs", "Terminal", "Events", "Metrics", "YAML", "Drift"} {
		u.click("tab", tab)
		u.until("the tab "+tab, func() bool { return settled(u.client.tab()) })
		if tab == "Terminal" {
			u.sees("button", "Container: app") // which it does not wait for
		}
		u.says("pod-"+strings.ToLower(tab), "group", "Pod "+pod)
	}
	u.press("Alt+Enter")
	u.says("pod-full", "", "")

	u.press("Alt+Enter")
	u.client.sh.CloseObject()
	u.click("treeitem", "Event Stream")
	u.reads("grid", "Event Stream", "Live")
	u.says("events", "", "")

	u.client.openSettings("", prefs.Components)
	u.sees("group", "Components")
	u.says("components", "", "")
	u.press("Escape")

	m.Clusters["prod"].Net.Refuse()
	u.click("button", "Connection: unreachable. What can be done")
	u.says("unreachable", "", "")
}

// The same for what changes a cluster.
func TestAccessibility_Changing(t *testing.T) {
	asRecorded(t)
	u, _ := at(t, deployments, true, nil)
	u.isAt("group", "Overview of Deployment "+u.name())
	u.says("deployment", "group", "Deployment "+u.name())
	u.click("button", "Scale")
	u.sees("dialog", "Scale …")
	u.says("scale", "", "")
	u.press("Escape")
	u.click("button", "Delete")
	u.sees("dialog", "Delete …")
	u.misses("group", "Finding out what goes with it…")
	u.says("delete", "", "")
	u.press("Escape")
	u.click("tab", "YAML")
	u.click("button", "Edit")
	u.types("x")
	u.sees("button", "Go to the next problem")
	u.says("yaml-edit", "group", "Deployment "+u.name())
	u.press("Ctrl+Q")
	u.says("yaml-unsaved", "", "")
	u.press("Escape")
}

// And for the windows within the window.
func TestAccessibility_Dialogs(t *testing.T) {
	asRecorded(t)
	m := installed(t, uitest.New(t, two()), map[string]pluginFiles{"notes": notes("1.0.0", `"storage": true`, nil)})
	m.AllowWrites = true
	u := start(t, m)
	u.toPlugins()
	u.says("plugins", "group", "Plugins")
	u.desk.openFrom = notes("1.1.0", `"storage": true, "logs": true`, nil).write(t, t.TempDir())
	u.click("button", "Install a plugin from a file")
	u.sees("dialog", "Upgrade …")
	u.says("plugin-upgrade", "", "")
	u.press("Escape", "Alt+Home")

	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.press("Ctrl+O")
	u.sees("dialog", "Apply a manifest to prod")
	u.says("apply", "", "")
	m.Clusters["prod"].Others(t, "/api/v1/namespaces/ns-000/configmaps/web", "{apiVersion: v1, kind: ConfigMap, metadata: {name: web, namespace: ns-000}, data: {size: '5', mode: slow}}", map[string]string{"data.size": "hpa", "data.more": "argocd"})
	u.desk.clipboard = "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: web, namespace: ns-000}\ndata: {size: '3', more: x}\n"
	u.press("Ctrl+V", "Ctrl+Enter")
	u.click("button", "ConfigMap ns-000/web: Take them over")
	u.sees("group", "Apply 1 object to prod?")
	u.says("apply-others", "dialog", "Apply a manifest to prod")
	u.press("Escape", "Tab", "Enter")
	u.press("Ctrl+N")
	u.sees("dialog", "Create …")
	u.types("config") // the synthetic cluster has its kinds in no order
	u.says("create", "", "")
	u.press("Escape", "Escape")

	u.press("Down", "Shift+F10")
	u.says("row-menu", "", "")
	u.press("Escape")
	u.press("Space", "Down", "Space", "Delete")
	u.sees("dialog", "Delete …")
	u.misses("group", "Finding out what goes with it…")
	u.says("delete-many", "", "")
	u.press("Escape")

	_, pod := m.Clusters["prod"].Pod(0)
	u.client.sh.OpenObject(u.client.nth(pods, 0))
	u.sees("group", "Overview of Pod "+pod)
	u.press("Alt+T")
	u.until("the shell", func() bool { return settled(u.client.tab()) })
	u.says("shell", "group", "Pod "+pod)
	u.press("Ctrl+Shift+M", "Alt+J")
	u.until("what the page has instead", func() bool { return settled(u.client.tab()) })
	u.says("bottom-panel", "", "")
}
