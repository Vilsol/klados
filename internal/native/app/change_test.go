package app

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	pods       = synthetic.GVRPods
	notAllowed = "not possible, this preview was started without --allow-writes"
)

// holding clicks while keys are held down.
func (u *user) holding(mods gui.Modifier, role, name string) {
	u.Helper()
	h := u.point(role, name)
	for _, kind := range []gui.EventType{gui.EventMouseDown, gui.EventMouseUp} {
		u.w.EventFn(&gui.Event{Type: kind, MouseX: h.x, MouseY: h.y, Modifiers: mods})
		u.w.FrameFn()
	}
	u.settle()
}

// off waits for a thing to be there and out of use.
func (u *user) off(role, name string) {
	u.Helper()
	u.wait(role, name, "that cannot be used", func(h thing) bool { return !h.hidden && h.State.Has(gui.AccessStateDisabled) })
}

// writer is a user at the pods of prod, which may be changed.
func writer(t *testing.T, clusters map[string]synthetic.Config) (*user, *uitest.Cluster) {
	t.Helper()
	m := uitest.New(t, clusters)
	m.AllowWrites = true
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	return u, m.Clusters["prod"]
}

// deleted are the names in the DELETEs that a cluster got, sorted.
func deleted(c *uitest.Cluster) []string {
	var out []string
	for _, w := range c.Writes() {
		if path, ok := strings.CutPrefix(w, "DELETE "); ok {
			out = append(out, path[strings.LastIndexByte(path, '/')+1:])
		}
	}
	slices.Sort(out)
	return out
}

// patches answers PATCH, which a synthetic cluster does not know, and keeps
// what each one says.
func patches(api http.Handler, bodies *[]string) http.Handler {
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			api.ServeHTTP(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		*bodies = append(*bodies, string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"app"}}`)
	})
}

func TestSelection(t *testing.T) {
	u, _ := writer(t, two())
	u.types("/ns:ns-001")
	u.counts(10)
	u.press("Enter")
	rows := u.items()

	u.holding(gui.ModCtrl, "item", rows[1])
	u.sees("group", "1 object selected")
	u.reads("item", rows[1], "in the selection")
	u.misses("group", "Pod "+rows[1]) // a click with Ctrl opens nothing
	u.holding(gui.ModShift, "item", rows[4])
	u.sees("group", "4 objects selected")
	u.holding(gui.ModCtrl, "item", rows[2])
	u.sees("group", "3 objects selected")
	u.press("Space")
	u.sees("group", "4 objects selected")
	u.press("Shift+Up", "Shift+Up")
	u.sees("group", "5 objects selected")
	u.press("Ctrl+Shift+C")
	testza.AssertEqual(t, strings.Join(rows[:5], "\n"), u.desk.clipboard)
	u.press("Escape")
	u.misses("group", "5 objects selected")

	// All that the filter finds, seen or not, by the key and by the box.
	u.press("Ctrl+A")
	u.sees("group", "All 10 objects that match selected")
	u.click("checkbox", "Clear the selection")
	u.click("checkbox", "Select all 10 that match")
	u.press("Shift+Up")
	u.click("button", "Clear the selection")
	u.click("checkbox", "Select all 10 that match")
	u.click("button", "Clear") // the filter
	u.counts(30)
	u.sees("checkbox", "Select all 30 that match")
}

// What is deleted is what the question named, to the last object, whatever the
// list does while it is there.
func TestDeleteUnderChurn(t *testing.T) {
	churn := uitest.Pods(60)
	churn.Churn = 200
	u, prod := writer(t, map[string]synthetic.Config{"prod": churn})
	prod.API.Start(t.Context())
	u.types("/ns:ns-001")
	u.press("Escape", "Enter")
	u.isAt("grid", "Pods")
	u.until("the filter", func() bool {
		u.look()
		rows, others := 0, 0
		u.client.sh.List().Table.Rows(func(_ int, _ float32, r *list.Row) {
			if rows++; r.Key.Namespace != "ns-001" {
				others++
			}
		})
		return rows > 0 && others == 0
	})
	u.press("Ctrl+A")
	u.until("the selection", func() bool { u.look(); return len(u.client.sh.List().Chosen()) > 0 })
	u.press("Delete")
	c := u.client.change
	var named, uids []string
	for _, o := range c.Objects {
		testza.AssertEqual(t, "ns-001", o.Namespace)
		named, uids = append(named, o.Name), append(uids, o.UID)
	}
	slices.Sort(named)
	n := len(named)
	testza.AssertTrue(t, n > 10, n)
	u.sees("dialog", "Delete resources in prod")
	u.isAt("textbox", fmt.Sprintf("Type %d to confirm", n))
	u.client.shot("delete-typed", 1)
	testza.AssertLen(t, deleted(prod), 0)

	changes := prod.API.Changes()
	u.until("the list to change", func() bool { u.look(); return prod.API.Changes() > changes+200 })
	u.off("button", "Delete")
	u.types(fmt.Sprint(n))
	u.press("Enter")
	u.until("the end", func() bool { u.look(); return u.client.change == nil || c.Finished })
	testza.AssertEqual(t, named, deleted(prod))
	for i, r := range c.Results {
		testza.AssertEqual(t, uids[i], r.UID)
	}
}

func TestDeleteOne(t *testing.T) {
	u, prod := writer(t, two())
	row := u.items()[2]
	u.holding(gui.ModCtrl, "item", row)
	u.press("Space") // selected, not picked
	u.press("Delete")
	u.sees("dialog", "Delete "+row)
	// The dangerous button does not have the keyboard, and it stays inside.
	u.isAt("button", "Cancel")
	u.press("Tab")
	u.isAt("button", "Delete")
	u.press("Tab")
	u.isAt("checkbox", "Force (grace period 0)")
	u.press("Shift+Tab", "Shift+Tab")
	u.isAt("button", "Cancel")
	u.press("Ctrl+K", "Ctrl+A", "Delete", "Alt+Left")
	u.sees("dialog", "Delete "+row)
	u.press("Enter")
	u.misses("dialog", "Delete "+row)
	u.isAt("grid", "Pods")
	u.press("Delete", "Escape")
	u.misses("dialog", "Delete "+row)
	u.isAt("grid", "Pods")
	testza.AssertLen(t, prod.Writes(), 0)

	u.press("Delete", "Tab", "Enter")
	u.sees("group", "Deleting "+row+" in prod: 1 done")
	u.misses("dialog", "Delete "+row)
	u.isAt("grid", "Pods")
	u.counts(29)
	testza.AssertEqual(t, []string{row}, deleted(prod))
}

// An object that was made again under the name of one that was selected is
// another object.
func TestDeleteLeavesWhatTookItsPlace(t *testing.T) {
	u, prod := writer(t, two())
	rows := u.items()
	u.holding(gui.ModCtrl, "item", rows[0])
	u.holding(gui.ModCtrl, "item", rows[1])
	u.press("Delete")
	u.sees("dialog", "Delete resources in prod")
	var i int
	_, _ = fmt.Sscanf(rows[0], "pod-%d", &i)
	must(t, prod.API.Delete(pods, i))
	must(t, prod.API.Create(pods, i))
	u.press("Tab", "Enter")
	u.sees("group", "2 of 2  ·  1 done  ·  1 replaced")
	testza.AssertContains(t, u.client.texts(), "replaced since selection, not touched")
	u.client.shot("delete-problems", 1)
	u.isAt("button", "Close")
	u.press("Enter")
	u.isAt("grid", "Pods")
	u.counts(29)
	u.sees("item", rows[0])
}

func TestDeleteOfWhatTakesMoreWithIt(t *testing.T) {
	u, prod := writer(t, two())
	held, release := prod.Hold(func(r *http.Request) bool { return r.URL.Path == "/api/v1/namespaces/ns-001/services" })
	u.click("treeitem", "Cluster")
	u.click("treeitem", "Namespaces")
	u.reads("grid", "Namespaces", "3 items, Live")
	u.clickWith(gui.MouseRight, "item", "ns-001")
	u.click("menuitem", "Delete…")
	u.sees("dialog", "Delete ns-001")
	<-held
	u.sees("group", "Finding out what goes with it…")
	u.types("ns-00")
	u.press("Enter")
	testza.AssertLen(t, prod.Writes(), 0)
	u.off("button", "Delete")
	release()
	u.sees("group", "Goes with it: 10 Pods…")
	u.client.shot("delete-namespace", 1)
	u.types("1")
	u.click("button", "Delete")
	u.sees("group", "Deleting ns-001 in prod: 1 done")
	testza.AssertEqual(t, []string{"ns-001"}, deleted(prod))
}

func TestRowMenu(t *testing.T) {
	u, prod := writer(t, two())
	rows := u.items()
	u.clickWith(gui.MouseRight, "item", rows[3])
	for _, item := range []string{"Open", "View YAML beside the list", "Copy name", "Copy YAML", "Labels…", "Annotations…", "Delete…"} {
		u.sees("menuitem", item)
	}
	u.press("Escape")
	u.misses("menu", "")
	u.isAt("grid", "Pods")
	u.press("Shift+F10")
	u.click("menuitem", "Copy name")
	testza.AssertEqual(t, rows[3], u.desk.clipboard)
	u.isAt("grid", "Pods")
	u.clickWith(gui.MouseRight, "item", rows[3])
	u.click("menuitem", "Copy YAML")
	u.until("the YAML", func() bool { u.look(); return strings.Contains(u.desk.clipboard, "\n  name: "+rows[3]) })
	u.clickWith(gui.MouseRight, "item", rows[3])
	u.click("menuitem", "View YAML beside the list")
	u.sees("textarea", "YAML of Pod "+rows[3])
	u.sees("grid", "Pods")
	u.clickWith(gui.MouseRight, "item", rows[4])
	u.click("menuitem", "Open")
	u.sees("textarea", "YAML of Pod "+rows[4])
	u.misses("grid", "Pods")
	u.press("Alt+Left")
	u.sees("grid", "Pods")

	// Of a row in the selection it is that of all of it; of another, not.
	u.holding(gui.ModCtrl, "item", rows[0])
	u.holding(gui.ModCtrl, "item", rows[1])
	u.clickWith(gui.MouseRight, "item", rows[1])
	u.off("menuitem", "2 objects selected")
	u.click("menuitem", "Copy the names")
	testza.AssertEqual(t, rows[0]+"\n"+rows[1], u.desk.clipboard)
	u.clickWith(gui.MouseRight, "item", rows[5])
	u.click("menuitem", "Delete…")
	u.sees("dialog", "Delete "+rows[5])
	u.press("Escape")
	u.sees("group", "2 objects selected")

	// Where there is no room for its buttons the bar opens it.
	u.click("item", rows[6])
	u.click("button", "What else can be done")
	u.off("menuitem", "2 objects selected")
	u.click("menuitem", "Labels…")
	u.sees("dialog", "Edit labels in prod")
	u.press("Escape")
	testza.AssertLen(t, prod.Writes(), 0)
}

// As a click on these cells does in the web app, where here one opens the row.
func TestRowMenu_ItsNamespaceAndItsContainers(t *testing.T) {
	u, prod := writer(t, few())
	prod.SetPod(t, 1, func(*corev1.Pod) {})
	namespace, name := prod.Pod(1)
	prod.Logs.Container(namespace, name, "app").Write("of the app")
	prod.Logs.Container(namespace, name, "sidecar").Write("of the sidecar")
	for _, container := range []string{"sidecar", "app"} {
		u.clickWith(gui.MouseRight, "item", name)
		u.point("menuitem", "Logs of a container")
		u.settle()
		u.click("menuitem", container)
		u.sees("tab", "Logs of "+name+", "+container+", prod")
		u.reads("textarea", "Log of pod "+name, "of the "+container)
	}
	u.clickWith(gui.MouseRight, "item", name)
	u.click("menuitem", "Show only namespace "+namespace)
	u.sees("combobox", "Namespaces: "+namespace)
	u.counts(1)
	u.clickWith(gui.MouseRight, "item", name)
	u.sees("menuitem", "Copy name")
	u.misses("menuitem", "Show only namespace "+namespace)
}

// In a corner the menu is in the window as a whole.
func TestRowMenu_InsideTheWindow(t *testing.T) {
	u, _ := writer(t, two())
	u.client.resize(900, 420)
	rows := u.items()
	last := u.wait("item", rows[len(rows)-2], "in view", func(h thing) bool { return !h.hidden })
	u.mouse(gui.EventMouseDown, gui.MouseRight, 880, last.y)
	u.mouse(gui.EventMouseUp, gui.MouseRight, 880, last.y)
	menu := u.wait("menu", "", "open", func(h thing) bool { return !h.hidden })
	testza.AssertTrue(t, menu.X >= 0 && menu.Y >= 0 && menu.X+menu.W <= 900 && menu.Y+menu.H <= 420, menu)
	u.sees("menuitem", "Open")
	u.sees("menuitem", "Delete…")
}

// Without --allow-writes all of it is there, says why it does nothing, and does
// nothing (rig.close asks the clusters).
func TestWithoutAllowWrites(t *testing.T) {
	u := start(t, uitest.New(t, two()))
	testza.AssertTrue(t, u.client.shows("Native preview, read-only"))
	u.click("item", "prod")
	u.counts(30)
	u.holding(gui.ModCtrl, "item", u.items()[0])
	for _, op := range []string{"Delete", "Labels", "Annotations"} {
		u.off("button", op+": "+notAllowed)
	}
	u.press("Delete")
	u.sees("group", "Nothing was changed: this preview was started without --allow-writes")
	u.misses("dialog", "…")
	u.press("Shift+F10")
	u.off("menuitem", "Not possible: this preview was started without --allow-writes")
	u.off("menuitem", "Delete…")
	u.client.shot("menu-read-only", 1)
	u.press("Escape")
	u.press("Ctrl+K")
	u.types("Delete the selection")
	u.misses("item", "Delete the selection…")
}

func TestAClusterThatIsReadOnly(t *testing.T) {
	u, prod := writer(t, two())
	testza.AssertTrue(t, u.client.shows("Native preview, changes clusters"))
	readOnly := func(on bool) {
		must(t, u.client.svc.Settings.Update(func(c *config.Config) {
			c.Clusters = map[string]*config.ClusterPrefs{string(prod.ID): {ReadOnly: &on}}
		}))
	}
	readOnly(true)
	u.holding(gui.ModCtrl, "item", u.items()[0])
	u.off("button", "Delete: not possible, cluster prod is read-only in your settings")
	u.press("Delete")
	u.misses("dialog", "…")

	// It becomes so while the question is there.
	readOnly(false)
	u.press("Delete", "Tab")
	readOnly(true)
	u.press("Enter")
	u.sees("group", `deleting refused: cluster "prod" is read-only`)
	u.isAt("button", "Close")
	testza.AssertLen(t, prod.Writes(), 0)
}

func TestStopAndAnOutage(t *testing.T) {
	u, prod := writer(t, two())
	hold := func() (<-chan string, func()) {
		return prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodDelete })
	}
	held, release := hold()
	u.press("Ctrl+A", "Delete")
	u.types("30")
	u.press("Enter")
	for range 8 {
		<-held
	}
	u.sees("group", "0 of 30…")
	u.isAt("button", "Stop: begin with no more of them")
	u.press("Escape")
	release()
	u.sees("group", "30 of 30  ·  8 done  ·  22 not begun")
	testza.AssertLen(t, deleted(prod), 8)
	u.isAt("button", "Close")
	u.press("Escape")
	u.misses("dialog", "…")
	u.counts(22)

	held, release = hold()
	defer release()
	u.press("Ctrl+A", "Delete")
	u.types("22")
	u.press("Enter")
	for range 8 {
		<-held
	}
	prod.Net.Silence()
	u.sees("group", "22 of 22  ·  0 done  ·  14 refused  ·  8 uncertain")
	testza.AssertTrue(t, u.client.shows("may still take effect"))
	testza.AssertLen(t, deleted(prod), 16)
}

func TestScaleAndLabels(t *testing.T) {
	u, prod := writer(t, map[string]synthetic.Config{"prod": {Count: map[string]int{pods: 1, synthetic.GVRDeployments: 3}, Namespaces: 1}})
	var bodies []string
	prod.Wrap(func(api http.Handler) http.Handler { return patches(api, &bodies) })
	u.click("treeitem", "Deployments")
	u.reads("grid", "Deployments", "3 items, Live")
	u.isAt("grid", "Deployments")
	u.press("Ctrl+A")
	u.click("button", "Scale")
	u.isAt("textbox", "Replicas")
	u.off("button", "Scale")
	u.types("4")
	u.press("Enter")
	u.sees("group", "Scaling 3 objects in prod: 3 done")
	u.isAt("grid", "Deployments")
	testza.AssertLen(t, bodies, 3)
	testza.AssertContains(t, bodies[0], `"spec":{"replicas":4}`)

	u.clickWith(gui.MouseRight, "item", u.items()[0])
	u.click("menuitem", "Labels…")
	u.isAt("textbox", "Key")
	u.types("team")
	u.press("Tab")
	u.types("a")
	u.click("button", "One more")
	u.isAt("textbox", "Key 2")
	u.types("tier")
	u.click("button", "Apply")
	u.misses("dialog", "…")
	testza.AssertContains(t, bodies[3], `"labels":{"team":"a","tier":""}`)

	u.press("Ctrl+A")
	u.click("button", "Restart")
	u.isAt("button", "Cancel")
	u.press("Tab", "Enter")
	u.sees("group", "Restarting 3 objects in prod: 3 done")
	testza.AssertLen(t, bodies, 7)
}
