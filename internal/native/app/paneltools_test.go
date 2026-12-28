package app

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/fakecluster/podlogs"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const toolsTab = `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - logs: {pod: self, container: "'app'", timestamps: true}
  - terminal: {pod: self}
  - terminal: {pod: self, container: "'app'"}
  - terminal: {pod: self, command: [sh]}
`

// toolsAt is a user at a template about a pod whose containers have written
// nothing yet.
func toolsAt(t *testing.T, writes bool, template string) (*user, *uitest.Cluster, string, *podlogs.Container) {
	t.Helper()
	u, prod := templatedAt(t, writes, template, 1280, 1600)
	namespace, name := prod.Pod(1)
	app := prod.Logs.Container(namespace, name, "app")
	prod.SetPod(t, 1, func(*corev1.Pod) {})
	u.click("item", name)
	u.sees("group", "Mark of Pod "+name)
	return u, prod, name, app
}

// A log and shells in a template, without a mouse: into them, out of them, and
// back to a shell that ran on.
func TestAUserAtToolsOfATemplate(t *testing.T) {
	u, prod, name, app := toolsAt(t, true, toolsTab)
	log := "Log of pod " + name
	app.Write("hello")
	u.reads("textarea", log, "hello")
	testza.AssertEqual(t, 0, prod.Shells.Running(), "a shell never opens by itself")

	u.click("button", "Search the log")
	u.types("hel/b?")
	testza.AssertEqual(t, "marker/mark", u.client.page.on, "it is typed")
	u.press("Escape")
	u.isAt("textarea", log)
	u.press("Tab")
	u.isAt("button", "Shell: Automatic")

	bash := "bash in app of pod " + name
	u.tabTo("Open a shell in app")
	u.press("Enter")
	u.reads("terminal", bash, "app@"+name+":/$")
	u.isAt("terminal", bash)
	testza.AssertEqual(t, 1, u.count(bash), "the second block of the pod does not draw it again")
	testza.AssertEqual(t, 1, u.count("It is shown above."))
	u.types("echo a/b?")
	u.press("Ctrl+K")
	u.reads("terminal", bash, "$ echo a/b?")
	testza.AssertEqual(t, "marker/mark", u.client.page.on)
	u.misses("dialog", "…")
	u.press("Ctrl+Shift+M", "Tab")
	testza.AssertNotEqual(t, bash, u.at(), "the keyboard is out of it")

	// The one with a command of its own has only that.
	u.tabTo("Open sh in app")
	u.sees("text", "Runs sh")
	u.press("Enter")
	u.isAt("terminal", "sh in app of pod "+name)
	u.until("both shells", func() bool { return prod.Shells.Running() == 2 })

	// They are those of the window: they run on, and the Terminal tab has them.
	u.press("Ctrl+Shift+M", "Alt+T")
	u.sees("terminal", "sh in app of pod "+name)
	u.sees("tab", "bash in app")
	u.click("tab", "Mark")
	u.until("the shell in the template", func() bool { return u.count(bash) == 1 })
}

// The template says how much of a log there is, and whether it goes on.
func TestALogAsItsTemplateWantsIt(t *testing.T) {
	u, prod, name, app := toolsAt(t, false, `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - logs: {pod: self, container: "'app'", tail: 2, follow: false}
  - logs: {pod: self, container: "'sidecar'", tail: 1}
`)
	namespace, _ := prod.Pod(1)
	sidecar := prod.Logs.Container(namespace, name, "sidecar")
	for _, c := range []*podlogs.Container{app, sidecar} {
		c.Write("one", "two", "three")
	}
	// What the pod is opened with is there from the start.
	u.click("item", pod(2))
	u.sees("group", "Mark of Pod "+pod(2))
	u.click("item", name)
	u.sees("group", "Mark of Pod "+name)
	logs := func() (out []string) {
		for _, h := range u.look() {
			if h.role == "textarea" && h.Label == "Log of pod "+name {
				out = append(out, h.Value+h.Description)
			}
		}
		return out
	}
	u.until("both logs", func() bool {
		l := logs()
		return len(l) == 2 && strings.Contains(l[0], "three") && strings.Contains(l[1], "three")
	})
	testza.AssertContains(t, logs()[0], "2 lines")
	testza.AssertContains(t, logs()[1], "1 line")
	app.Write("four")
	sidecar.Write("four")
	u.until("what is written after that", func() bool { return strings.Contains(logs()[1], "four") })
	testza.AssertContains(t, logs()[0], "2 lines")
}

// at is the name of what has the keyboard.
func (u *user) at() string {
	for _, h := range u.look() {
		if h.focused {
			return h.Label
		}
	}
	return ""
}

// count is how many things have a name, in view or not.
func (u *user) count(name string) (n int) {
	for _, h := range u.look() {
		if h.Label == name {
			n++
		}
	}
	return n
}

// tabTo goes on with Tab until something of that name has the keyboard.
func (u *user) tabTo(name string) {
	u.Helper()
	var seen []string
	for range 60 {
		if u.at() == name {
			return
		}
		seen = append(seen, u.at())
		u.press("Tab")
	}
	u.Fatalf("Tab does not get to %q, only to %q", name, seen)
}

// A shell is in a template, on the page of its pod or in the bottom panel, in one
// place at a time, and has all keys in each. A log can be in all of them.
func TestToolsInTheirThreePlaces(t *testing.T) {
	u, prod, name, app := toolsAt(t, true, toolsTab)
	bash, log := "bash in app of pod "+name, "Log of pod "+name
	app.Write("hello")
	u.reads("textarea", log, "hello")
	has := func(place, said string) {
		t.Helper()
		u.isAt("terminal", bash)
		testza.AssertTrue(t, u.client.shellHasKeys(u.w), place)
		testza.AssertEqual(t, 1, u.count(bash), place)
		u.press("Ctrl+K")
		u.misses("dialog", "…")
		u.press("Enter")
		u.types("echo " + said)
		u.reads("terminal", bash, "echo "+said)
		u.press("Enter")
	}
	u.tabTo("Open a shell in app")
	u.press("Enter")
	has("template", "one")
	u.press("Ctrl+Shift+M", "Alt+T")
	testza.AssertEqual(t, "terminal", u.client.page.on)
	has("page", "two")
	u.press("Ctrl+Shift+M", "Alt+J")
	testza.AssertEqual(t, "marker/mark", u.client.page.on)
	has("bottom panel", "three")
	testza.AssertEqual(t, 1, prod.Shells.Running())

	// The template has one of its own beside it, and says where the other one is.
	u.until("the way to it from both blocks, each a button and its text", func() bool { return u.count("Go to the shell in the bottom panel") == 4 })
	u.press("Ctrl+Shift+M", "Alt+L", "Alt+J")
	u.until("both logs", func() bool { return u.count(log) == 2 })
	u.client.shot("tools-three-places-dark", 1)
	u.isAt("textarea", log)
	u.press("Tab")
	u.tabTo("Open a shell in app")
	u.press("Enter")
	second := "bash in app, 2 of pod " + name
	u.isAt("terminal", second)
	testza.AssertTrue(t, u.client.shellHasKeys(u.w))
	u.press("Ctrl+Shift+M", "Alt+S")
	u.sees("item", "bash in app, Open "+name+", prod, in the bottom panel")
	u.press("Enter")
	has("bottom panel again", "four")
	testza.AssertEqual(t, 1, u.count(second))
}

// Nothing of it opens a shell where nothing may be changed, and logs are read.
func TestToolsOnAReadOnlyCluster(t *testing.T) {
	u, _, name, app := toolsAt(t, false, toolsTab)
	app.Write("hello")
	u.until("the reason in every terminal", func() bool { return u.count("Read-only mode is on for prod") == 3 })
	u.sees("textarea", "Log of pod "+name)
	testza.AssertEqual(t, 0, u.count("Open a shell in app"))
}

// A log that nobody looks at is not read, and is where it was when they do.
func TestALogOfATemplateRests(t *testing.T) {
	u, _, name, app := toolsAt(t, true, toolsTab)
	app.Write("one")
	u.reads("textarea", "Log of pod "+name, "1 line, following. one")
	u.click("tab", "Events")
	u.sees("group", "Events of Pod "+name)
	reads := app.Reads()
	app.Write("two")
	u.click("tab", "Mark")
	u.reads("textarea", "Log of pod "+name, "2 lines, following. two")
	testza.AssertGreater(t, app.Reads(), reads, "it was not followed meanwhile")
}

const editTab = `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - yaml: {for: self, editable: true}
`

// The YAML of a template is edited as that of the YAML tab: by the keyboard,
// asked about before it is lost, and saved.
func TestEditingTheYAMLOfATemplate(t *testing.T) {
	u, prod := templated(t, true, editTab)
	name := pod(0)
	text := "YAML of Pod " + name
	u.sees("textarea", text)
	u.click("button", "Edit")
	u.isAt("textarea", text)
	doc := u.client.page.open["marker/mark"].(*panelTab).p.Tool(u.client.w).(yamlTool).Model.Session.Doc
	u.press("Ctrl+Home")
	u.types("# mine?")
	u.press("Enter")
	testza.AssertTrue(t, strings.HasPrefix(doc.Text().String(), "# mine?\n"))
	u.press("Escape", "Tab")
	testza.AssertNotEqual(t, text, u.at(), "the keyboard is out of it")

	u.click("button", "Close the object")
	u.sees("dialog", "Discard what you entered?")
	u.press("Escape")
	u.misses("dialog", "Discard what you entered?")
	u.click("tab", "Events")
	u.sees("group", "Events of Pod "+name)
	u.click("tab", "Mark")
	u.sees("textarea", text)
	testza.AssertTrue(t, strings.HasPrefix(doc.Text().String(), "# mine?\n"))

	u.click("button", "Stop editing")
	u.sees("dialog", "Discard your changes?")
	u.click("button", "Discard")
	u.misses("dialog", "Discard your changes?")
	u.click("button", "Edit")
	u.isAt("textarea", text)
	u.press("Ctrl+F")
	u.isAt("textbox", "Find")
	u.types(thirty)
	u.press("Enter")
	u.until(thirty, func() bool { return doc.SelectedText() == thirty })
	u.press("Escape")
	u.types(sixty)
	u.press("Ctrl+S")
	u.sees("text", "Saved at…")
	testza.AssertLen(t, prod.Writes(), 1)
}

const goingTab = `schema: ui/1.0
slot: detailTab
id: mark
label: Mark
gvr: core.v1.pods
blocks:
  - actions:
      - {id: logs, label: Its logs, openPanel: logs, container: "'sidecar'"}
      - {id: shell, label: Its shell, openPanel: terminal, container: "'sidecar'"}
      - {id: edit, label: Change it, openPanel: edit}
      - {id: other, label: Logs of another, openPanel: logs, container: "'sidecar'", target: "{'gvr': 'core.v1.pods', 'namespace': 'ns-002', 'name': 'pod-0000002'}"}
      - {id: forward, label: Forward it, openPanel: portForward, port: "80"}
      - {id: overview, label: The cluster, navigate: {to: overview}}
      - {id: web, label: The docs, external: "'https://example.com/docs'"}
  - fields:
      items: [{label: Uid, value: metadata.uid}]
`

// What a template opens of its object is a tab of that page.
func TestWhereATemplateLeads(t *testing.T) {
	u, _ := templatedAt(t, true, goingTab, 1280, 800)
	back := func() {
		u.click("tab", "Mark")
		u.sees("group", "Mark of Pod "+pod(0))
	}
	more := func(label string) {
		u.click("button", "More actions")
		u.click("menuitem", label)
	}
	u.click("button", "Its logs")
	u.sees("button", "Container: sidecar")
	u.sees("group", "Pod "+pod(0))
	back()
	u.click("button", "Its shell")
	u.reads("terminal", "bash in sidecar of pod "+pod(0), "$")
	back()
	u.click("button", "Change it")
	u.isAt("textarea", "YAML of Pod "+pod(0))
	u.sees("button", "Stop editing")
	back()
	u.click("button", "Its logs") // the tab is open by now
	u.sees("button", "Container: sidecar")
	back()

	more("Forward it")
	u.sees("dialog", "Forward a port of Pod "+pod(0))
	u.press("Escape")
	more("The cluster")
	u.sees("group", "Overview of cluster prod")
	u.press("Alt+Left")
	u.sees("group", "Mark of Pod "+pod(0))
	more("The docs")
	testza.AssertEqual(t, "https://example.com/docs", <-u.desk.opened)
	// Of another object it is in the bottom panel, and the user stays.
	more("Logs of another")
	u.sees("tab", "Logs of "+pod(2)+", sidecar, prod")
	u.sees("group", "Mark of Pod "+pod(0))
}

// A log in a template goes to the bottom panel, and from there into a window.
func TestALogOfATemplateBelow(t *testing.T) {
	u, _, name, app := toolsAt(t, false, toolsTab)
	app.Write("hello")
	u.click("button", "Open in the bottom panel")
	u.sees("tab", "Logs of "+name+", app, prod")
	u.sees("group", "Mark of Pod "+name)
	u.press("Alt+W")
	p := u.opened()
	p.reads("textarea", "Log of pod "+name, "hello")
	u.misses("group", "Bottom panel")
}

// The cluster is gone in the middle of an edit in a template: the text can still
// be had.
func TestATemplateEditOfAClusterThatGoesAway(t *testing.T) {
	u, _ := templated(t, true, editTab)
	text := "YAML of Pod " + pod(0)
	u.click("button", "Edit")
	u.isAt("textarea", text)
	u.press("Ctrl+Home")
	u.types("# mine")
	u.client.m.WriteKubeconfig(t, "staging")
	u.sees("dialog", "The cluster went away while you edited")
	u.click("button", "Copy the text")
	u.misses("dialog", "The cluster went away while you edited")
	testza.AssertTrue(t, strings.HasPrefix(u.desk.clipboard, "# mine"))
}
