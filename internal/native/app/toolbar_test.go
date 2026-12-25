package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	"github.com/go-gui-org/go-gui/gui/backend/soft"
	"k8s.io/client-go/kubernetes/scheme"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

const (
	deployments = synthetic.GVRDeployments
	cronJobs    = "batch.v1.cronjobs"
	jobs        = "batch.v1.jobs"
	claims      = "core.v1.persistentvolumeclaims"
	classes     = "storage.k8s.io.v1.storageclasses"
	readOnly    = "this preview was started without --allow-writes"
)

type fields = map[string]any

// sent keeps what changes the cluster: the method, the path below the version
// of the API, and the body.
type sent struct {
	mu  sync.Mutex
	all []string
}

func (s *sent) record(c *uitest.Cluster) *sent {
	c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && !strings.HasPrefix(r.URL.Path, "/apis/authorization.k8s.io/") {
				body, _ := io.ReadAll(r.Body)
				if obj, _, err := scheme.Codecs.UniversalDeserializer().Decode(body, nil, nil); err == nil && r.Method == http.MethodPost {
					body, _ = json.Marshal(obj) // the typed client writes protobuf
					w.Header().Set("Content-Type", "application/json")
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				_, path, _ := strings.Cut(r.URL.Path, "/v1/")
				s.mu.Lock()
				s.all = append(s.all, r.Method+" "+path+" "+string(body))
				s.mu.Unlock()
				if r.Method == http.MethodPatch && r.Header.Get("Content-Type") != "application/merge-patch+json" {
					// The synthetic cluster does not know these.
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"app"}}`)
					return
				}
			}
			api.ServeHTTP(w, r)
		})
	})
	return s
}

func (s *sent) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.all)
}

// at is a user at the page of the first object of a kind, which has this body.
func at(t *testing.T, gvr string, writes bool, body fields) (*user, *sent) {
	t.Helper()
	cluster := all()
	m := uitest.New(t, cluster)
	m.AllowWrites = writes
	u := start(t, m)
	if body != nil {
		u.client.patch(gvr, body)
	}
	s := (&sent{}).record(m.Clusters["prod"])
	u.click("item", "prod")
	u.until("the kinds", func() bool { u.look(); return u.client.sh.Snapshot().KindsKnown })
	u.client.sh.OpenObject(u.client.nth(gvr, 0))
	u.until("the open object", func() bool { return u.client.sh.Object() != nil })
	u.press("Alt+Enter") // there is room for all of them
	u.sees("toolbar", "Actions")
	u.until("the object", func() bool { u.look(); return u.client.page.o.Detail.Record != nil })
	return u, s
}

// uid is that of the open object.
func (u *user) uid() string { return u.client.page.o.Detail.Record.UID }

func (u *user) name() string { return u.client.page.o.ID.Name }

// buttons are the names on the toolbar, in their order.
func (u *user) buttons() (out []string) {
	in := -1
	for i, h := range u.look() {
		switch {
		case h.role == "toolbar" && h.Label == "Actions":
			in = i
		case in >= 0 && h.role == "tab":
			return out
		case in >= 0 && h.role == "button":
			out = append(out, h.Label)
		}
	}
	return out
}

// Each kind has what the web app's toolbar has for it, but for what is not
// there yet, in its order, deleting last.
// The bar above a list has room for its buttons beside an object, too, whatever the
// status says and however large the text is.
func TestTheButtonsOfAListAreNotCutOff(t *testing.T) {
	for _, px := range []int{0, 20, 24} {
		m := uitest.New(t, two())
		m.AllowWrites = true
		prod := m.Clusters["prod"]
		u := start(t, m)
		u.client.setTextSize(u.w, px)
		u.click("item", "prod")
		u.types("/pod-000")
		u.press("Enter")
		u.click("item", pod(28))
		is := func(thing) bool { return true }
		check := func() {
			t.Helper()
			columns, edge := u.wait("button", "Choose columns", "", is), u.wait("splitter", "Width of the object", "", is)
			testza.AssertTrue(t, columns.X+columns.W <= edge.X, columns.X+columns.W, edge.X, px)
		}
		u.sees("text", "Live")
		check()
		clear, status := u.wait("button", "Clear", "", is), u.wait("text", "Live", "", is)
		testza.AssertTrue(t, clear.X+clear.W <= status.X, clear, status)
		if px == 0 { // larger text leaves no room for it
			testza.AssertTrue(t, clear.X+clear.W <= u.wait("text", "30 items", "", is).X)
		}
		prod.Net.Refuse()
		u.reads("grid", "Pods", "Cluster unreachable")
		check()
		u.client.close()
	}
}

func TestToolbar_ActionsOfKinds(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	for _, kind := range []struct {
		gvr  string
		want []string
	}{
		{deployments, []string{"Pause Rollout", "Resume Rollout", "Rollback", "Scale", "Restart", "Forward Port", "Delete"}},
		{"apps.v1.statefulsets", []string{"Rollback", "Scale", "Restart", "Forward Port", "Delete"}},
		{pods, []string{"Forward Port", "Delete", "Force Delete"}},
		{jobs, []string{"Forward Port", "Delete (Cascade)", "Delete (Orphan Pods)", "Delete"}},
		{cronJobs, []string{"Trigger Now", "Suspend", "Resume", "Delete"}},
		{synthetic.GVRNodes, []string{"Cordon", "Uncordon", "Delete"}},
		{claims, []string{"Browse Volume", "Expand", "Delete"}},
		{gvrWidgets, []string{"Delete"}},
	} {
		id := u.client.nth(kind.gvr, 0)
		u.client.sh.OpenObject(id)
		u.until(kind.gvr, func() bool { return slices.Equal(kind.want, u.buttons()) })
	}
}

// Without a question, by the UID, once, and the page says how far it is.
func TestToolbar_PauseAndResume(t *testing.T) {
	u, s := at(t, deployments, true, fields{"spec": fields{"paused": false}})
	u.reads("button", "Resume Rollout", "Rollout is not paused")
	held, release := u.client.m.Clusters["prod"].Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch })
	u.click("button", "Pause Rollout")
	<-held
	doing := "Pausing the rollout of " + u.name() + " in prod"
	u.reads("button", "Pause Rollout", doing+"…")
	u.reads("button", "Restart", doing+"…")
	u.isAt("button", "Pause Rollout")
	u.press("Enter", "Space")
	release()
	u.sees("group", doing+": 1 done")
	u.reads("button", "Pause Rollout", "Rollout is already paused")
	u.press("Enter")
	u.press("Right")
	u.isAt("button", "Resume Rollout")
	u.press("Enter")
	u.sees("group", "Resuming the rollout of "+u.name()+" in prod: 1 done")
	path := "namespaces/" + u.client.page.o.ID.Namespace + "/deployments/" + u.name()
	testza.AssertEqual(t, []string{
		"PATCH " + path + ` {"metadata":{"uid":"` + u.uid() + `"},"spec":{"paused":true}}`,
		"PATCH " + path + ` {"metadata":{"uid":"` + u.uid() + `"},"spec":{"paused":false}}`,
	}, s.list())
}

func TestToolbar_Scale(t *testing.T) {
	u, s := at(t, deployments, true, fields{"spec": fields{"replicas": 2}})
	u.click("button", "Scale")
	u.sees("dialog", "Scale "+u.name())
	u.isAt("textbox", "Replicas")
	u.client.patch(deployments, fields{"spec": fields{"replicas": 3}})
	u.sees("group", "Changed to 3 in the cluster since this dialog opened (was 2).")
	u.press("Ctrl+A")
	u.types("5")
	u.press("Enter")
	u.misses("dialog", "Scale "+u.name())
	u.sees("group", "Scaling "+u.name()+" in prod: 1 done")
	u.isAt("button", "Scale")
	testza.AssertLen(t, s.list(), 1)
	testza.AssertContains(t, s.list()[0], `{"metadata":{"uid":"`+u.uid()+`"},"spec":{"replicas":5}}`)
}

func TestToolbar_Restart(t *testing.T) {
	u, s := at(t, deployments, true, nil)
	u.click("button", "Restart")
	u.sees("dialog", "Restart "+u.name())
	u.isAt("button", "Cancel")
	u.press("Enter")
	u.isAt("button", "Restart")
	testza.AssertLen(t, s.list(), 0)
	u.press("Enter")
	u.isAt("button", "Cancel")
	u.press("Tab", "Enter")
	u.sees("group", "Restarting "+u.name()+" in prod: 1 done")
	testza.AssertLen(t, s.list(), 1)
	testza.AssertContains(t, s.list()[0], "kubectl.kubernetes.io/restartedAt")
}

// What the page has to show comes while a question is there: afterwards the
// keyboard is where it was all the same.
func TestToolbar_KeepsTheKeyboardWhenTheTabComes(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	id := u.client.page.o.ID
	u.click("tab", "YAML")
	u.sees("textarea", "YAML of Deployment "+id.Name)
	u.press("Escape", "Escape")
	u.misses("toolbar", "Actions")
	held, release := u.client.m.Clusters["prod"].Hold(func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/deployments/"+id.Name)
	})
	u.client.sh.OpenObject(id)
	u.until("the read", func() bool {
		u.look()
		return len(held) > 0
	})
	u.click("button", "Delete")
	u.sees("dialog", "Delete "+id.Name)
	release()
	u.until("the YAML", func() bool { u.look(); return u.client.yaml != nil && u.client.yaml.HasText() })
	u.press("Escape")
	u.misses("dialog", "…")
	u.settle()
	u.isAt("button", "Delete")
	u.press("Left")
	u.sees("button", "Delete")
	u.isAt("button", "What else can be done")
}

// history answers for the ReplicaSets of a Deployment.
func history(c *uitest.Cluster, uid string, revisions ...int) {
	var items []string
	for _, n := range revisions {
		items = append(items, fmt.Sprintf(`{"metadata":{"name":"app-%d","namespace":"ns-000","creationTimestamp":"2026-12-0%dT10:00:00Z","annotations":{"deployment.kubernetes.io/revision":"%d"},"ownerReferences":[{"uid":%q}]},
			"spec":{"template":{"spec":{"containers":[{"name":"web","image":"web:v%d"}]}}}}`, n, n, n, uid, n))
	}
	c.Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/replicasets") {
				api.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"kind":"ReplicaSetList","apiVersion":"apps/v1","metadata":{},"items":[`+strings.Join(items, ",")+`]}`)
		})
	})
}

func TestToolbar_Rollback(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	prod := u.client.m.Clusters["prod"]
	history(prod, u.uid(), 1, 3, 2)
	held, release := prod.Hold(func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/replicasets") })
	u.click("button", "Rollback")
	<-held
	u.sees("dialog", "Rollback "+u.name())
	u.sees("group", "Reading the history…")
	u.off("button", "Rollback")
	release()
	u.off("radio", "Revision 3, which is there now")
	u.reads("radio", "Revision 2…", "")
	u.click("radio", "Revision 1…")
	before := len(prod.Writes())
	u.press("Shift+Tab")
	u.click("button", "Rollback")
	u.until("the patch", func() bool { u.look(); return len(prod.Writes()) > before })
	testza.AssertEqual(t, before+1, len(prod.Writes()))
}

func TestToolbar_RollbackWithoutHistory(t *testing.T) {
	u, s := at(t, deployments, true, nil)
	history(u.client.m.Clusters["prod"], u.uid(), 1)
	u.click("button", "Rollback")
	u.sees("group", "There is no earlier revision to go back to")
	u.off("button", "Rollback")
	testza.AssertLen(t, s.list(), 0)
}

func TestToolbar_Expand(t *testing.T) {
	claim := fields{"spec": fields{"storageClassName": "class-0000000"}, "status": fields{"phase": "Bound", "capacity": fields{"storage": "10Gi"}}}
	u, s := at(t, claims, true, claim)
	u.click("button", "Expand")
	u.sees("group", "This StorageClass does not allow volume expansion")
	u.off("button", "Expand")
	u.press("Escape")
	u.client.patch(classes, fields{"allowVolumeExpansion": true})
	u.click("button", "Expand")
	u.isAt("textbox", "New size, e.g. 20Gi")
	u.off("button", "Expand")
	u.types("5Gi")
	u.press("Enter")
	u.sees("group", "1 of 1  ·  0 done  ·  1 failed")
	testza.AssertContains(t, u.client.texts(), "new size 5Gi must be larger than current size 10Gi")
	u.isAt("button", "Close") // until all is over it is Stop
	u.press("Enter")
	testza.AssertLen(t, s.list(), 0)
	u.click("button", "Expand")
	u.isAt("textbox", "New size, e.g. 20Gi")
	u.types("20Gi")
	u.press("Enter")
	u.sees("group", "Expanding "+u.name()+" in prod: 1 done")
	testza.AssertLen(t, s.list(), 1)
	testza.AssertContains(t, s.list()[0], `"spec":{"resources":{"requests":{"storage":"20Gi"}}}`)
}

func TestToolbar_CronJob(t *testing.T) {
	u, s := at(t, cronJobs, true, fields{"spec": fields{"schedule": "* * * * *", "jobTemplate": fields{"spec": fields{"template": fields{"spec": fields{}}}}}})
	u.click("button", "Trigger Now")
	u.sees("dialog", "Trigger "+u.name())
	u.press("Tab", "Enter")
	u.sees("group", "Triggering "+u.name()+" in prod: 1 done")
	u.click("button", "Suspend")
	u.sees("dialog", "Suspend "+u.name())
	u.press("Tab", "Enter")
	u.reads("button", "Suspend", "CronJob is already suspended")
	u.click("button", "Resume")
	u.reads("button", "Resume", "CronJob is not suspended")
	all := s.list()
	testza.AssertLen(t, all, 3)
	testza.AssertContains(t, all[0], "POST namespaces/"+u.client.page.o.ID.Namespace+"/jobs ")
	testza.AssertContains(t, all[0], u.name()+"-manual-")
	testza.AssertContains(t, all[1], `"spec":{"suspend":true}`)
	testza.AssertContains(t, all[2], `"spec":{"suspend":false}`)
}

func TestToolbar_Node(t *testing.T) {
	u, s := at(t, synthetic.GVRNodes, true, nil)
	u.click("button", "Cordon")
	u.sees("dialog", "Cordon "+u.name())
	u.press("Tab", "Enter")
	u.reads("button", "Cordon", "Node is already cordoned")
	u.click("button", "Uncordon")
	u.reads("button", "Uncordon", "Node is not cordoned")
	testza.AssertLen(t, s.list(), 2)
	testza.AssertContains(t, s.list()[0], `"spec":{"unschedulable":true}`)
	testza.AssertContains(t, s.list()[1], `"spec":{"unschedulable":false}`)
}

// The four ways to delete differ in what the request says of what goes along.
func TestToolbar_Deletes(t *testing.T) {
	for _, tc := range []struct{ gvr, button, title, asks, body string }{
		{jobs, "Delete (Cascade)", "Delete ", "Delete", `"propagationPolicy":"Foreground"`},
		{jobs, "Delete (Orphan Pods)", "Delete ", "Delete", `"propagationPolicy":"Orphan"`},
		{jobs, "Delete", "Delete ", "Delete", `"propagationPolicy":"Background"`},
		{pods, "Force Delete", "Force Delete ", "Force Delete", `"gracePeriodSeconds":0`},
	} {
		t.Run(tc.button, func(t *testing.T) {
			u, s := at(t, tc.gvr, true, nil)
			name, uid := u.name(), u.uid()
			u.click("button", tc.button)
			u.sees("dialog", tc.title+name)
			u.isAt("button", "Cancel")
			if tc.button != "Delete" { // the others are a choice already made
				u.misses("checkbox", "Force (grace period 0)")
				u.misses("button", "Orphan…")
			}
			u.press("Tab")
			u.isAt("button", tc.asks)
			u.press("Enter")
			u.sees("group", "Deleting "+name+" in prod: 1 done")
			// The page stays, says so, and offers nothing more.
			u.sees("group", gone)
			u.reads("button", tc.button, "the object no longer exists")
			u.press("Enter")
			testza.AssertLen(t, s.list(), 1)
			testza.AssertContains(t, s.list()[0], "DELETE ")
			testza.AssertContains(t, s.list()[0], tc.body)
			testza.AssertContains(t, s.list()[0], `"preconditions":{"uid":"`+uid+`"}`)
		})
	}
}

// What took the name of the object is another one: nothing is done to it,
// whether the question or the palette was open when it came.
func TestToolbar_OfWhatWasReplaced(t *testing.T) {
	u, s := at(t, pods, true, nil)
	api := u.client.m.Clusters["prod"].API
	again := func() {
		must(t, api.Delete(pods, 0))
		must(t, api.Create(pods, 0))
	}
	u.click("button", "Delete")
	again()
	u.press("Tab", "Enter")
	u.sees("group", "1 of 1  ·  0 done  ·  1 replaced")
	testza.AssertContains(t, u.client.texts(), "another object has taken its name, which was not touched")
	u.isAt("button", "Close")
	u.press("Enter")
	u.sees("group", "The object was deleted and created again under this name. This is the new one.")

	uid := u.uid()
	u.press("Ctrl+K")
	u.types("Force Delete: Pod")
	again()
	u.until("the next one", func() bool { u.look(); return u.uid() != uid })
	u.press("Enter")
	u.sees("group", "Nothing was changed: another object has taken its name")
	u.misses("dialog", "…")
	for _, one := range s.list() {
		testza.AssertNotContains(t, one, u.uid())
	}
	testza.AssertLen(t, s.list(), 1)
}

// The keyboard is on its way to what the page has loaded when the user clicks
// something: it stays there.
func TestAClickBeatsTheWayHome(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	u.isAt("group", "Overview of Deployment "+u.name())
	u.press("Shift+Tab")
	u.client.home = true
	u.w.InvalidateLayout()
	u.w.FrameFn()
	u.client.w.SetFocus("object:act-restart") // as a press on it does
	u.settle()
	u.isAt("button", "Restart")
}

func TestToolbar_WhereNothingMayBeChanged(t *testing.T) {
	u, s := at(t, deployments, false, nil)
	for _, label := range []string{"Restart", "Delete"} {
		u.reads("button", label, readOnly)
	}
	off := u.wait("button", "Restart", "in view", func(h thing) bool { return !h.hidden })
	u.mouse(gui.EventMouseDown, gui.MouseLeft, off.x, off.y)
	u.mouse(gui.EventMouseUp, gui.MouseLeft, off.x, off.y)
	u.isAt("button", "Restart")
	u.press("Enter", "Right", "Space")
	u.misses("dialog", "…")
	u.press("Ctrl+K")
	u.types("Restart: Deployment")
	u.sees("item", "Restart: Deployment "+u.name()+", Command not possible: "+readOnly+"…")
	u.press("Enter")
	u.sees("group", "Nothing was changed: "+readOnly)
	testza.AssertLen(t, s.list(), 0)
}

// A cluster that becomes read-only while the question is there gets nothing.
func TestToolbar_OfAClusterThatIsReadOnly(t *testing.T) {
	u, s := at(t, deployments, true, nil)
	on := true
	u.click("button", "Restart")
	must(t, u.client.svc.Settings.Update(func(c *config.Config) {
		c.Clusters = map[string]*config.ClusterPrefs{string(u.client.id("prod")): {ReadOnly: &on}}
	}))
	u.press("Tab", "Enter")
	u.sees("group", `restarting refused: cluster "prod" is read-only`)
	u.press("Enter")
	u.reads("button", "Restart", "cluster prod is read-only in your settings")
	testza.AssertLen(t, s.list(), 0)
}

// Tab goes through the toolbar, and so do the arrows; what has no room is in
// the menu at its end, and Delete always has.
func TestToolbar_ByTheKeyboardAndInANarrowWindow(t *testing.T) {
	u, s := at(t, deployments, true, nil)
	u.click("button", "Pause Rollout")
	u.reads("button", "Pause Rollout", "Rollout is already paused")
	u.press("Tab", "Tab")
	u.isAt("button", "Rollback")
	u.press("End")
	u.isAt("button", "Delete")
	u.press("Home", "Right", "Right", "Right")
	u.isAt("button", "Scale")

	u.client.resize(480, 700)
	u.until("the menu", func() bool { return slices.Contains(u.buttons(), "What else can be done") })
	got := u.buttons()
	testza.AssertEqual(t, "Delete", got[len(got)-1])
	u.click("button", "What else can be done")
	u.click("menuitem", "Restart")
	u.sees("dialog", "Restart "+u.name())
	u.press("Escape")
	u.isAt("button", "What else can be done")
	testza.AssertLen(t, s.list(), 1)
}

// The palette has every action while the object is open.
func TestToolbar_InThePalette(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	name := u.name()
	u.press("Ctrl+K")
	u.types("Deployment " + name)
	for _, label := range []string{"Pause Rollout", "Resume Rollout", "Rollback", "Scale", "Restart", "Delete"} {
		u.sees("item", label+": Deployment "+name+"…")
	}
	u.press("Escape")
	u.press("Ctrl+K")
	u.types("Scale: Deployment")
	u.press("Enter")
	u.sees("dialog", "Scale "+name)
	u.press("Escape", "Escape")
	u.press("Ctrl+K")
	u.types("Restart: Deployment")
	u.misses("item", "Restart: Deployment "+name+"…")
}

// A write that went out and was not answered may take effect: that is said, and
// it is not sent again.
func TestToolbar_WithoutAnAnswer(t *testing.T) {
	u, _ := at(t, deployments, true, nil)
	prod := u.client.m.Clusters["prod"]
	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch })
	defer release()
	u.click("button", "Pause Rollout")
	<-held
	prod.Net.Silence()
	u.sees("group", "Pausing the rollout of "+u.name()+" in prod: 1 uncertain")
	u.sees("group", "Pausing the rollout of "+u.name()+" in prod: 1 uncertain. …")
	u.reads("button", "Pause Rollout", "the cluster cannot be reached")
	release()
	testza.AssertEqual(t, 1, patched(prod))
}

// Pictures of the toolbar and its questions, for whoever changes them.
func TestScreensOfToolbar(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for theme, th := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		screen := func(gvr string, writes bool, body fields) (*user, func(string)) {
			u, _ := at(t, gvr, writes, body)
			_, err := soft.NewRenderer(u.w, 1)
			testza.AssertNoError(t, err)
			// Another theme and back: what was measured before is drawn anew.
			for _, th := range []gui.Theme{look.ThemeLight, look.ThemeDark, th} {
				u.w.SetTheme(th)
				u.settle()
			}
			return u, func(name string) { u.client.shot("act-"+name+"-"+theme, 1) }
		}
		u, shot := screen(deployments, false, nil)
		shot("read-only")
		u.press("Alt+Enter")
		shot("read-only-beside")

		u, shot = screen(deployments, true, fields{"spec": fields{"replicas": 2, "paused": true}})
		history(u.client.m.Clusters["prod"], u.uid(), 1, 2, 3)
		shot("page")
		u.click("button", "Rollback")
		u.sees("radio", "Revision 2…")
		shot("rollback")
		u.press("Escape")
		u.click("button", "Scale")
		shot("scale")
		u.press("Escape")
		u.client.resize(480, 640)
		u.click("button", "What else can be done")
		shot("menu")

		u, shot = screen(claims, true, fields{"status": fields{"capacity": fields{"storage": "10Gi"}}})
		u.click("button", "Expand")
		shot("expand")

		u, shot = screen(jobs, true, nil)
		u.click("button", "Delete (Orphan Pods)")
		shot("delete-orphan")
		u.press("Tab", "Enter")
		u.sees("group", gone)
		shot("gone")

		u, shot = screen(cronJobs, true, fields{"spec": fields{"suspend": false}})
		off := u.wait("button", "Resume", "in view", func(h thing) bool { return !h.hidden })
		u.mouse(gui.EventMouseMove, gui.MouseInvalid, off.x, off.y)
		u.settle()
		shot("tip")
		prod := u.client.m.Clusters["prod"]
		held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodPatch })
		u.client.patch(cronJobs, fields{"spec": fields{"suspend": true}})
		u.click("button", "Resume")
		<-held
		shot("doing")
		prod.Net.Silence()
		u.sees("group", "Resuming "+u.name()+" in prod: 1 uncertain. …")
		shot("uncertain")
		release()
	}
}
