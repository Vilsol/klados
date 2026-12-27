package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/fakecluster/kubelet"
	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/shell"
	"github.com/Vilsol/klados/internal/ui/uitest"
	"github.com/Vilsol/klados/internal/volumebrowser"
)

// storage is a cluster with volume claims.
func storage() map[string]synthetic.Config {
	cfg := uitest.Pods(3)
	cfg.BareKinds = 2
	return map[string]synthetic.Config{"prod": cfg, "staging": uitest.Pods(7)}
}

// browsing is a user at the page of a volume claim.
func browsing(t *testing.T, writes bool) (*user, shell.ObjectID) {
	m := uitest.New(t, storage())
	m.AllowWrites = writes
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	claim := u.client.nth(claims, 0)
	u.client.sh.OpenObject(claim)
	u.sees("toolbar", "Actions")
	u.until("the claim", func() bool { u.look(); return u.client.page.o.Detail.Record != nil })
	return u, claim
}

// helper waits for the pod that is on its way in the bottom panel.
func (u *user) helper() (name string) {
	u.Helper()
	u.until("the helper pod", func() bool {
		u.look()
		if v, ok := u.client.belowTab().(*volumeTab); ok {
			name = v.v.Pod()
		}
		return name != ""
	})
	return name
}

func (u *user) podIs(claim shell.ObjectID, name string, status corev1.PodStatus) {
	u.Helper()
	testza.AssertNoError(u, kubelet.SetStatus(u.client.m.Clusters["prod"].API.Handler(), claim.Namespace, name, status))
}

func helperRuns() corev1.PodStatus {
	return kubelet.Running(&corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "browser"}}}})
}

func (u *user) helpers() int { return len(u.client.svc.App.VolumeBrowserManager().ListManaged("")) }

// From the button to a shell in the pod, and to its end, by keyboard.
func TestBrowseAVolume(t *testing.T) {
	u, claim := browsing(t, true)
	tab := "Volume browser of " + claim.Name + ", prod"
	u.press("Ctrl+K")
	u.types("browse volume")
	u.press("Enter")
	u.sees("tab", tab)
	u.isAt("button", "Cancel, and delete the helper pod")
	pod := u.helper()
	u.sees("group", "Waiting for the helper pod to start…")
	u.podIs(claim, pod, corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
		Name: "browser", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull", Message: "no such image"}},
	}}})
	u.sees("group", "The helper pod does not run yet: ErrImagePull. no such image")
	u.sees("button", "Try again with another helper pod")

	u.podIs(claim, pod, helperRuns())
	sh := "sh in browser of pod " + pod
	u.isAt("terminal", sh)
	u.sees("group", "The volume is at /mnt/volume")
	u.types("echo mounted")
	u.press("Enter")
	below := func() string {
		x := u.client.belowTab().(*volumeTab).shells.Model.Shown()
		x.Term.SelectAll()
		defer x.Term.ClearSelection()
		return x.Term.SelectedText()
	}
	u.until("the output", func() bool { return strings.Contains(below(), "\nmounted\n") })

	// There is one for a claim, wherever it is asked for.
	u.press("Ctrl+Shift+M", "F6", "F6")
	u.click("button", "Browse Volume")
	u.isAt("terminal", sh)
	testza.AssertEqual(t, 1, u.helpers())
	u.press("Ctrl+Shift+M", "Alt+S", "Enter")
	u.isAt("terminal", sh)

	// The page of the pod is one like any other: its shells go into that tab.
	u.press("Ctrl+Shift+M")
	u.client.sh.OpenObject(shell.ObjectID{GVR: pods, Namespace: claim.Namespace, Name: pod})
	u.sees("group", "Overview of Pod "+pod)
	u.press("Alt+T")
	u.isAt("button", "Open a shell in browser")
	u.press("Enter")
	u.isAt("terminal", "bash in browser of pod "+pod)
	u.press("Ctrl+Shift+M", "Alt+J")
	u.misses("tab", "Terminal of "+pod+", browser, prod")
	u.isAt("terminal", "bash in browser of pod "+pod)

	u.press("Ctrl+Shift+M", "Ctrl+W")
	u.sees("dialog", "Close "+tab+"?")
	testza.AssertEqual(t, 1, u.helpers())
	u.press("Tab", "Enter")
	u.misses("group", "Bottom panel")
	u.until("the end of the pod", func() bool { return u.helpers() == 0 })
	testza.AssertEqual(t, []string{pod}, deleted(u.client.m.Clusters["prod"]))
}

// A volume in a window of its own, from before its pod runs to the end.
func TestAVolumeInAWindow(t *testing.T) {
	u, claim := browsing(t, true)
	tab := "Volume browser of " + claim.Name + ", prod"
	u.click("button", "Browse Volume")
	pod := u.helper()
	u.isAt("button", "Cancel, and delete the helper pod")
	u.click("button", "Open "+tab+", in a window of its own")
	p := u.opened()
	testza.AssertEqual(t, tab+". "+Title(true), p.w.Config.Title)
	u.misses("group", "Bottom panel")
	p.isAt("button", "Cancel, and delete the helper pod")
	p.sees("group", "Waiting for the helper pod to start…")

	// The keyboard goes to the shell in the window that it is in.
	u.podIs(claim, pod, helperRuns())
	sh := "sh in browser of pod " + pod
	p.isAt("terminal", sh)
	p.sees("group", "The volume is at /mnt/volume")
	p.types("echo mounted")
	p.press("Enter")
	p.press("Ctrl+W")
	testza.AssertFalse(t, p.w.CloseRequested(), "all keys are the shell's")

	// It is found from the main window, and comes back with what runs in it.
	u.press("Alt+S")
	u.sees("item", "sh in browser, Open "+pod+", prod, in a window of its own")
	u.press("Escape")
	u.click("button", "Browse Volume")
	p.shut()
	u.isAt("terminal", sh)
	testza.AssertEqual(t, 1, u.helpers())
	testza.AssertEqual(t, 1, u.client.m.Clusters["prod"].Shells.Running())

	u.press("Ctrl+Shift+M", "Alt+W")
	p = u.opened()
	p.isAt("terminal", sh)
	p.press("Ctrl+Shift+M", "Ctrl+W")
	p.sees("dialog", "Close "+tab+"?")
	u.misses("dialog", "…")
	p.press("Escape")
	p.isAt("terminal", sh)
	p.press("Ctrl+Shift+M", "Ctrl+W", "Tab", "Enter")
	p.shut()
	u.until("the end of the pod", func() bool { return u.helpers() == 0 })
	testza.AssertEqual(t, []string{pod}, deleted(u.client.m.Clusters["prod"]))
}

// Cancelled in its window, the pod does not stay; one that ends says so there, and
// another one takes its place.
func TestAVolumeInAWindowEnds(t *testing.T) {
	u, claim := browsing(t, true)
	u.click("button", "Browse Volume")
	first := u.helper()
	u.press("Alt+W")
	p := u.opened()
	p.isAt("button", "Cancel, and delete the helper pod")
	u.podIs(claim, first, corev1.PodStatus{Phase: corev1.PodFailed})
	p.click("button", "Try again with another helper pod")
	p.isAt("button", "Cancel, and delete the helper pod")
	v := u.client.popped[0].t.tab.(*volumeTab)
	u.until("another pod", func() bool { return v.v.Pod() != "" && v.v.Pod() != first })
	p.press("Enter")
	p.shut()
	u.until("the end of the pods", func() bool { return u.helpers() == 0 })
	testza.AssertLen(t, u.client.popped, 0)
}

// The main window says what ends with it; without its cluster the window says so.
func TestAVolumeInAWindowWithoutItsCluster(t *testing.T) {
	u, claim := browsing(t, true)
	u.click("button", "Browse Volume")
	u.podIs(claim, u.helper(), helperRuns())
	u.isAt("terminal", "sh in browser…")
	u.press("Ctrl+Shift+M", "Alt+W")
	p := u.opened()
	p.sees("terminal", "sh in browser…")
	gui.DispatchCloseRequest(u.w)
	u.sees("dialog", "Quit klados?")
	u.press("Escape")
	u.client.m.WriteKubeconfig(t, "staging")
	p.sees("group", "The shell ended with the connection to its cluster")
	p.w.EventFn(&gui.Event{Type: gui.EventResized, WindowWidth: 1200, WindowHeight: 600}) // there is room for all of it
	p.sees("text", "Volume browser of "+claim.Name+", prod (not in your kubeconfigs any more)")
	p.press("Ctrl+W")
	p.shut()
	testza.AssertLen(t, u.client.popped, 0)
}

// The pod is made for a user who changed their mind, and does not stay.
func TestCancelBrowsing(t *testing.T) {
	u, _ := browsing(t, true)
	prod := u.client.m.Clusters["prod"]
	held, release := prod.Hold(func(r *http.Request) bool {
		return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pods")
	})
	defer release()
	u.click("button", "Browse Volume")
	<-held
	u.sees("group", "Making a helper pod that has the volume mounted…")
	u.press("Enter")
	u.misses("group", "Bottom panel")
	testza.AssertLen(t, deleted(prod), 0)
	release()
	u.until("the end of the pod", func() bool { return len(deleted(prod)) == 1 && u.helpers() == 0 })
}

// A pod that ended says why, and another one takes its place.
func TestTheHelperPodEnds(t *testing.T) {
	u, claim := browsing(t, true)
	u.click("button", "Browse Volume")
	first := u.helper()
	u.podIs(claim, first, helperRuns())
	u.isAt("terminal", "sh in browser of pod "+first)
	u.podIs(claim, first, corev1.PodStatus{Phase: corev1.PodFailed, Message: "Pod was active on the node longer than the specified deadline"})
	u.sees("group", "The helper pod has ended: Pod was active on the node longer than the specified deadline")
	u.click("button", "Try again with another helper pod")
	u.until("another pod", func() bool { return u.helper() != first })
	second := u.helper()
	u.podIs(claim, second, helperRuns())
	u.isAt("terminal", "sh in browser of pod "+second)
	testza.AssertEqual(t, 1, u.helpers())

	// It goes with the window.
	u.client.close()
	both := []string{first, second}
	slices.Sort(both)
	testza.AssertEqual(t, both, deleted(u.client.m.Clusters["prod"]))
}

func TestNoVolumeWhereNothingMayBeChanged(t *testing.T) {
	u, claim := browsing(t, false)
	u.reads("button", "Browse Volume", readOnly)
	u.click("treeitem", "Pods")
	u.client.sh.OpenKind(claims)
	u.clickWith(gui.MouseRight, "item", claim.Name)
	u.off("menuitem", "Browse Volume")
}

// The settings may want a question before a pod is made.
func TestAskBeforeAHelperPodIsMade(t *testing.T) {
	u, claim := browsing(t, true)
	yes := true
	must(t, u.client.svc.Settings.Update(func(c *config.Config) { c.VolumeBrowser.PromptBeforeSpawn = &yes }))
	u.click("button", "Browse Volume")
	u.sees("dialog", "Browse the volume of "+claim.Name+"?")
	u.isAt("textbox", "Image")
	u.press("Escape")
	u.misses("dialog", "…")
	u.misses("group", "Bottom panel")
	u.click("button", "Browse Volume")
	u.press("Ctrl+Enter")
	u.sees("tab", "Volume browser of "+claim.Name+", prod")
}

func TestScreensOfVolumeOptions(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS names no directory")
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			u, claim := browsing(t, true)
			u.client.setTheme(u.w, theme)
			u.client.browseWith(u.w, realtime.ObjectRef{Context: string(u.client.sh.Place().Context), GVR: shell.Claims, Namespace: "ns-000", Name: claim.Name})
			u.isAt("textbox", "Image")
			u.client.shot("volume-options-"+theme, 1)
		})
	}
}

// What the helper pod is can be said for one, and the settings stay.
func TestBrowseAVolumeWithOtherOptions(t *testing.T) {
	u, claim := browsing(t, true)
	var made sync.Map
	u.client.m.Clusters["prod"].Wrap(func(api http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pods") {
				body, _ := io.ReadAll(r.Body)
				made.Store("pod", body)
				r.Body = io.NopCloser(bytes.NewReader(body))
			}
			api.ServeHTTP(w, r)
		})
	})
	u.press("Ctrl+K")
	u.types("volume of the claim with")
	u.press("Enter")
	u.isAt("textbox", "Image")
	u.sees("text", "alpine:3.25")
	u.press("Ctrl+A")
	u.types("busybox:1")
	u.click("textbox", "Mounted at")
	u.press("Ctrl+A")
	u.types("data")
	u.off("button", "Browse")
	u.press("Home")
	u.types("/")
	u.click("button", "Mount read-only: On")
	u.click("textbox", "Node selector")
	u.types("disk=ssd")
	u.click("button", "Browse")
	u.sees("tab", "Volume browser of "+claim.Name+", prod")
	u.until("the pod", func() bool { _, ok := made.Load("pod"); return ok })
	body, _ := made.Load("pod")
	var pod corev1.Pod
	testza.AssertNoError(t, json.Unmarshal(body.([]byte), &pod))
	testza.AssertEqual(t, "busybox:1", pod.Spec.Containers[0].Image)
	testza.AssertEqual(t, "/data", pod.Spec.Containers[0].VolumeMounts[0].MountPath)
	testza.AssertTrue(t, pod.Spec.Containers[0].VolumeMounts[0].ReadOnly || pod.Spec.Volumes[0].PersistentVolumeClaim.ReadOnly)
	testza.AssertEqual(t, map[string]string{"disk": "ssd"}, pod.Spec.NodeSelector)
	testza.AssertEqual(t, int64(3600), *pod.Spec.ActiveDeadlineSeconds)
	testza.AssertEqual(t, "alpine:3.25", u.client.b.Settings("").VolumeBrowser.Image)
}

// left makes a pod in a cluster as another klados of this user did.
func left(t *testing.T, c *uitest.Cluster, name, session, purpose string) {
	t.Helper()
	pod, err := json.Marshal(corev1.Pod{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{
		volumebrowser.LabelPurpose: purpose, volumebrowser.LabelPVC: "data", volumebrowser.LabelSession: session,
		volumebrowser.LabelHost: volumebrowser.CurrentHostLabel(), volumebrowser.LabelUser: volumebrowser.CurrentUserLabel(),
	}}})
	testza.AssertNoError(t, err)
	w := httptest.NewRecorder()
	c.API.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/namespaces/ns-000/pods", bytes.NewReader(pod)))
	testza.AssertEqual(t, http.StatusCreated, w.Code)
}

// What nothing is known of is asked about, by its name, and goes when the user says
// so; the palette has it once the toast is gone.
func TestLeftoverHelperPods(t *testing.T) {
	m := uitest.New(t, few())
	m.AllowWrites = true
	prod := m.Clusters["prod"]
	left(t, prod, "older", "a-session", "pvc-browser")
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.sees("group", "1 volume browser pod in prod may be left over. ns-000/older…")
	testza.AssertLen(t, deleted(prod), 0)
	u.click("button", "Dismiss")
	u.press("Ctrl+K")
	u.types("may be left over")
	u.press("Enter")
	u.sees("group", "Deleted: 1 volume browser pod in prod may be left over")
	testza.AssertEqual(t, []string{"older"}, deleted(prod))
}

// Whoever may not delete them is not asked, and looks for none.
func TestNoLeftoversWhereNothingMayBeChanged(t *testing.T) {
	m := uitest.New(t, few())
	left(t, m.Clusters["prod"], "older", "a-session", "pvc-browser")
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.settle()
	u.misses("button", "Dismiss")
}

// How it looks (NATIVE_SCREENSHOTS).
func TestScreensOfVolumes(t *testing.T) {
	u, claim := browsing(t, true)
	left(t, u.client.m.Clusters["staging"], "klados-pvc-data-0a1b2c3d", "a-session", "pvc-browser")
	u.click("button", "Browse Volume")
	pod := u.helper()
	u.sees("group", "Waiting for the helper pod to start…")
	u.client.w.SetTheme(look.ThemeLight)
	u.client.shot("volume-waits-light", 1)
	u.podIs(claim, pod, corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
		Name: "browser", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull", Message: "rpc error: code = NotFound desc = failed to pull and unpack image \"docker.io/library/alpine:edgy\": not found"}},
	}}})
	u.sees("button", "Try again with another helper pod")
	u.client.w.SetTheme(look.ThemeDark)
	u.client.shot("volume-stuck-dark", 1)
	u.client.resize(640, 480)
	u.client.shot("volume-stuck-narrow-dark", 1)
	u.client.resize(1280, 800)
	u.podIs(claim, pod, helperRuns())
	u.isAt("terminal", "sh in browser of pod "+pod)
	u.client.shot("volume-shell-dark", 1)
	u.press("Ctrl+Shift+M", "Alt+W")
	p := u.opened()
	p.isAt("terminal", "sh in browser of pod "+pod)
	p.types("help")
	p.press("Enter")
	for theme, of := range map[string]gui.Theme{"dark": look.ThemeDark, "light": look.ThemeLight} {
		u.client.w.SetTheme(of)
		u.settle()
		for _, width := range []int{1280, 700} {
			p.w.EventFn(&gui.Event{Type: gui.EventResized, WindowWidth: width, WindowHeight: 600})
			p.shot(fmt.Sprintf("volume-window-%s-%d", theme, width))
		}
	}
	u.press("Alt+C")
	u.types("staging")
	u.press("Enter")
	u.sees("group", "1 volume browser pod in staging may be left over…")
	u.client.w.SetTheme(look.ThemeLight)
	u.client.shot("volume-leftovers-light", 1)
}
