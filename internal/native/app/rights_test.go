package app

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	notLet  = "the cluster does not let you "
	reviews = "/apis/authorization.k8s.io/"
)

func mayDo(verbs, resources string) authv1.ResourceRule {
	return authv1.ResourceRule{Verbs: strings.Fields(verbs), APIGroups: []string{"*"}, Resources: strings.Fields(resources)}
}

// limited is a user at the pods of prod who may read everything there, and patch
// deployments.
func limited(t *testing.T, writes bool) (*user, *uitest.Cluster) {
	t.Helper()
	m := uitest.New(t, all())
	m.AllowWrites = writes
	prod := m.Clusters["prod"]
	prod.API.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{mayDo("get list watch", "*"), mayDo("patch", "deployments")}})
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.until("the kinds", func() bool { u.look(); return u.client.sh.Snapshot().KindsKnown })
	return u, prod
}

// namespaceOf is that of the pod of a row.
func (u *user) namespaceOf(row string) string {
	for i := range 30 {
		if id := u.client.nth(pods, i); id.Name == row {
			return id.Namespace
		}
	}
	u.Fatalf("there is no pod %s", row)
	return ""
}

func asksForRights(c *uitest.Cluster) (n int) {
	for _, asked := range c.Asked() {
		if strings.HasPrefix(asked, "POST "+reviews) {
			n++
		}
	}
	return n
}

// Until the cluster answers everything is on; then what it does not let the user
// do is off, with why, and nothing has moved. One request tells what is allowed, and
// one for each of the others that it is not.
func TestRights_OfAnObject(t *testing.T) {
	u, prod := limited(t, true)
	asked := asksForRights(prod)
	held, release := prod.Hold(func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, reviews) })
	id := u.client.nth(deployments, 0)
	u.client.sh.OpenObject(id)
	u.press("Alt+Enter")
	u.sees("toolbar", "Actions")
	u.until("the object", func() bool { u.look(); return u.client.page.o.Detail.Record != nil })
	<-held
	is := func(on bool) func(thing) bool {
		return func(h thing) bool { return !h.hidden && h.State.Has(gui.AccessStateDisabled) != on }
	}
	names := u.buttons()
	remove := u.wait("button", "Delete", "that is on", is(true))
	release()
	why := notLet + "delete deployments in namespace " + id.Namespace
	u.reads("button", "Delete", why)
	now := u.wait("button", "Delete", "", func(thing) bool { return true })
	testza.AssertEqual(t, []float32{remove.X, remove.Y, remove.W}, []float32{now.X, now.Y, now.W})
	testza.AssertEqual(t, names, u.buttons())
	u.mouse(gui.EventMouseMove, gui.MouseInvalid, now.x, now.y)
	u.mouse(gui.EventMouseDown, gui.MouseLeft, now.x, now.y)
	u.mouse(gui.EventMouseUp, gui.MouseLeft, now.x, now.y)
	u.settle()
	u.misses("dialog", "")
	u.reads("button", "Forward Port", notLet+"forward ports of pods in namespace "+id.Namespace)
	u.click("tab", "YAML")
	u.off("button", "Edit: "+notLet+"change deployments in namespace "+id.Namespace)
	testza.AssertEqual(t, asked+1+3, asksForRights(prod), "to delete, to forward ports, and to edit")

	u.click("button", "Restart")
	u.sees("dialog", "Restart "+id.Name)
	u.press("Escape")
	testza.AssertLen(t, prod.Writes(), 0)
}

// The menu of a row says what is off as it was known when it was opened, and
// never changes under the pointer. The keys, the bar and the dialog say it too.
func TestRights_InAList(t *testing.T) {
	u, prod := limited(t, true)
	rows := u.items()
	namespace := u.namespaceOf(rows[3])
	why := notLet + "delete pods in namespace " + namespace
	held, release := prod.Hold(func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, reviews) })
	u.clickWith(gui.MouseRight, "item", rows[3])
	u.sees("menuitem", "Delete…")
	<-held
	release()
	u.until("the answers", func() bool {
		u.look()
		refused := func(action string) bool {
			return u.client.sh.Refused(u.client.id("prod"), action, pods, realtime.ObjectKey{Namespace: namespace, Name: rows[3]}) != ""
		}
		return refused("delete") && refused("exec")
	})
	u.click("menuitem", "Delete…")
	u.sees("group", "Nothing was changed: "+why)
	u.misses("dialog", "")
	u.clickWith(gui.MouseRight, "item", rows[3])
	u.off("menuitem", "Delete…: "+why)
	u.off("menuitem", "Terminal in the bottom panel: "+notLet+"open a shell in pods in namespace "+namespace)
	u.sees("menuitem", "Copy name")
	u.press("Escape")

	u.holding(gui.ModCtrl, "item", rows[0])
	u.holding(gui.ModCtrl, "item", rows[1])
	u.reads("button", "Delete", notLet+"delete pods in these namespaces")
	u.reads("button", "Labels", notLet+"change pods in these namespaces")
	u.press("Delete")
	u.misses("dialog", "")
	u.press("Ctrl+A", "Ctrl+A") // of all only the selected namespaces are known, and none is
	u.wait("button", "Delete", "that is on", func(h thing) bool { return !h.hidden && !h.State.Has(gui.AccessStateDisabled) })
	testza.AssertLen(t, prod.Writes(), 0)
}

// Of many objects the question says beforehand which will be refused.
func TestRights_OfSomeOfThem(t *testing.T) {
	u, prod := limited(t, true)
	rows := u.items()
	mine := u.namespaceOf(rows[0])
	theirs := slices.IndexFunc(rows, func(row string) bool { return u.namespaceOf(row) != mine })
	prod.API.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{mayDo("get list watch", "*")}, In: map[string][]authv1.ResourceRule{mine: {mayDo("*", "*")}}})
	u.holding(gui.ModCtrl, "item", rows[0])
	u.holding(gui.ModCtrl, "item", rows[theirs])
	u.press("Delete")
	u.sees("dialog", "Delete resources in prod")
	u.sees("group", "The "+notLet[4:]+"delete pods in namespace "+u.namespaceOf(rows[theirs])+": 1 of these 2 objects will be refused")
	u.wait("button", "Delete", "that is on", func(h thing) bool { return !h.hidden && !h.State.Has(gui.AccessStateDisabled) })
	u.press("Escape")
}

// A dialog that was opened before the cluster answered says why it is no use.
func TestRights_InAnOpenDialog(t *testing.T) {
	u, prod := limited(t, true)
	held, release := prod.Hold(func(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, reviews) })
	rows := u.items()
	u.click("item", rows[2])
	u.press("Alt+Left", "Delete")
	u.sees("dialog", "Delete "+rows[2])
	<-held
	release()
	u.off("button", "Delete")
	u.sees("text", "The "+notLet[4:]+"delete pods in namespace "+u.namespaceOf(rows[2])+"…")
	u.press("Escape")
	testza.AssertLen(t, prod.Writes(), 0)
}

func TestRights_OfAShell(t *testing.T) {
	u, prod := limited(t, true)
	id := u.client.nth(pods, 0)
	u.client.sh.OpenObject(id)
	u.click("tab", "Terminal")
	u.sees("group", "No shell can be opened: "+notLet+"open a shell in pods in namespace "+id.Namespace)
	u.misses("button", "Open a shell in app")
	testza.AssertEqual(t, 0, prod.Shells.Running())
}

func TestRights_OfALog(t *testing.T) {
	u, prod := limited(t, true)
	prod.API.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{{Verbs: []string{"get", "list", "watch"}, APIGroups: []string{"*"}, Resources: []string{"pods", "events", "namespaces"}}}})
	id := u.client.nth(pods, 0)
	prod.Logs.Container(id.Namespace, id.Name, "app").Refuse(http.StatusForbidden, metav1.StatusReasonForbidden, "pods is forbidden")
	u.client.sh.OpenObject(id)
	u.click("tab", "Logs")
	u.sees("group", "The "+notLet[4:]+"read the logs of pods in namespace "+id.Namespace)
}

// Read-only is the reason that comes first, and the cluster is not asked then.
func TestRights_OfAReadOnlyCluster(t *testing.T) {
	u, prod := limited(t, false)
	asked := asksForRights(prod)
	u.client.sh.OpenObject(u.client.nth(deployments, 0))
	u.reads("button", "Delete", readOnly)
	testza.AssertEqual(t, asked, asksForRights(prod))
}

func TestScreensOfRights(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		for _, width := range []int{1280, 700} {
			u, prod := limited(t, true)
			_, err := soft.NewRenderer(u.w, 1)
			testza.AssertNoError(t, err)
			u.client.resize(width, 800)
			for _, th := range []gui.Theme{look.ThemeLight, look.ThemeDark, th} {
				u.w.SetTheme(th)
				u.settle()
			}
			shot := func(name string) { u.client.shot(fmt.Sprintf("rights-%s-%s-%d", name, theme, width), 1) }
			row := u.items()[2]
			u.clickWith(gui.MouseRight, "item", row)
			u.press("Escape")
			u.until("the answer", func() bool {
				u.look()
				return u.client.sh.Refused(u.client.id("prod"), "delete", pods, realtime.ObjectKey{Namespace: u.namespaceOf(row), Name: row}) != ""
			})
			u.clickWith(gui.MouseRight, "item", row)
			shot("menu")
			u.press("Escape")
			theirs := u.namespaceOf(row)
			rows := u.items()
			mine := rows[slices.IndexFunc(rows, func(row string) bool { return u.namespaceOf(row) != theirs })]
			prod.API.Restrict(&synthetic.Rules{Everywhere: []authv1.ResourceRule{mayDo("get list watch", "*")}, In: map[string][]authv1.ResourceRule{u.namespaceOf(mine): {mayDo("*", "*")}}})
			u.holding(gui.ModCtrl, "item", row)
			u.holding(gui.ModCtrl, "item", mine)
			u.press("Delete")
			u.sees("group", "The "+notLet[4:]+"delete pods in namespace "+theirs+": 1 of these 2 objects will be refused")
			shot("some")
			u.press("Escape", "Escape")
			u.client.sh.OpenObject(u.client.nth(deployments, 0))
			u.press("Alt+Enter")
			u.reads("button", "Delete", notLet)
			h := u.wait("button", "Delete", "in view", func(h thing) bool { return !h.hidden })
			u.mouse(gui.EventMouseMove, gui.MouseInvalid, h.x, h.y)
			u.settle()
			shot("page")
		}
	}
}
