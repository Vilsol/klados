package app

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

// A user drains a node: what it deletes is said first and in the question, and the
// tab says how it went.
func TestAUserAtADrain(t *testing.T) {
	clusters := all()
	clusters["prod"].Count[synthetic.GVRNodes] = 1
	m := uitest.New(t, clusters)
	m.AllowWrites = true
	r := open(t, m, 1280, 1000)
	r.sh.OpenCluster(r.id("prod"))
	r.rows(30)
	r.until("the kinds", func() bool { return r.sh.Snapshot().KindsKnown })
	r.patch(synthetic.GVRPods, map[string]any{"spec": map[string]any{"volumes": []any{map[string]any{"name": "scratch", "emptyDir": map[string]any{}}}}})
	r.sh.OpenObject(r.nth(synthetic.GVRNodes, 0))
	r.until("the node", func() bool { return r.page != nil && r.held.page == nil && settled(r.tab()) })
	u := sit(t, r.w)
	u.client = r
	node, pod := "node-0000000", "ns-000/pod-0000000"
	button := "Drain " + node

	u.check("what an eviction deletes, before there is one", func(u *user) {
		u.click("tab", "Drain")
		u.sees("button", button)
		testza.AssertContains(u, u.outline(), "1 pod has data in emptyDir volumes")
	})
	u.check("the question names the pod", func(u *user) {
		u.click("button", button)
		u.sees("dialog", button+"?")
		testza.AssertContains(u, u.outline(), "This deletes the emptyDir data of 1 pod: "+pod)
		testza.AssertNotContains(u, u.outline(), "The plugin says")
		u.press("Escape")
		u.misses("dialog", button+"?")
	})
	u.check("left on the node at once after the choice", func(u *user) {
		u.click("checkbox", "Leave pods with emptyDir data on the node")
		u.click("button", button)
		u.sees("dialog", button+"?")
		testza.AssertContains(u, u.outline(), "1 pod with emptyDir data stay there: "+pod)
		u.press("Tab")
		u.isAt("button", button)
		// It takes no yes at once.
		u.until("the end", func() bool {
			if strings.Contains(u.outline(), "What klados will do") {
				u.press("Enter")
			}
			return strings.Contains(u.outline(), "Pods with emptyDir data were left on it")
		})
		testza.AssertContains(u, u.outline(), "Every pod to evict left the node")
	})
	u.check("it is among the operations, as klados' own, without --plugins", func(u *user) {
		u.sees("text", "klados · prod · "+node)
		u.client.shot("drain", 1)
		u.sees("button", "Dismiss "+button)
		testza.AssertNotContains(u, u.outline(), "Plugin ")
		u.click("button", "Dismiss "+button)
		u.misses("text", "klados · prod · "+node)
	})
}
