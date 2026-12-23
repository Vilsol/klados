package app

import (
	"strings"
	"testing"

	"github.com/go-gui-org/go-gui/gui"
	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// What a cell has no room for: under the pointer, in the words of a row, and in
// its menu.
func TestCells(t *testing.T) {
	m := uitest.New(t, map[string]synthetic.Config{"prod": uitest.Pods(30)})
	m.Clusters["prod"].SetPod(t, 29, func(p *corev1.Pod) {
		p.OwnerReferences[0].Kind, p.OwnerReferences[0].Name = "Deployment", "web"
		p.Status.ContainerStatuses[0].RestartCount = 4
		p.Status.ContainerStatuses[0].Ready = false
		p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
	})
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "30 items, Live")
	u.reads("item", pod(29), "CrashLoopBackOff, restarted ×4, sidecar healthy")

	over := func(column string) {
		row, title := u.wait("item", pod(29), "in view", func(h thing) bool { return !h.hidden }), u.wait("button", column, "in view", func(h thing) bool { return !h.hidden })
		u.mouse(gui.EventMouseMove, gui.MouseInvalid, title.X+20, row.Y+row.H/2)
		u.settle()
	}
	over("Containers")
	u.sees("group", "app: waiting · CrashLoopBackOff, restarted ×4…")
	u.client.shot("tip", 1)
	over("Controlled By")
	u.sees("group", "Deployment/web")
	u.misses("group", "app: waiting · CrashLoopBackOff, restarted ×4…")
	over("Namespace")
	u.misses("group", "Deployment/web")

	u.clickWith(gui.MouseRight, "item", pod(29))
	u.client.shot("row-menu", 1)
	u.click("menuitem", "Go to Deployment web")
	u.sees("group", "Deployment web")
	u.click("button", "Go back")
	u.clickWith(gui.MouseRight, "item", pod(28))
	u.sees("menuitem", "Copy name")
	for _, h := range u.look() {
		if h.role == "menuitem" && strings.HasPrefix(h.Label, "Go to") {
			t.Fatal("the cluster serves no ReplicaSets")
		}
	}
}
