package plugin

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// A plugin changes a cluster with nobody waiting for it only when the user
// agreed to that: in a lifecycle event, plugin_init, a watch handler, also of a
// watch that a command started, and an operation after its first step.
func TestBackgroundWritesNeedThePermission(t *testing.T) {
	const why = " refused: no user asked for it, and the plugin may not change clusters by itself (permission backgroundWrites)"
	background := map[string]func(h *hostAPI) func(){
		"init": func(*hostAPI) func() { return func() {} },
		"event": func(h *hostAPI) func() {
			h.enterEvent(eventPayload{Name: "cluster:connected", Data: []byte(`{"context":"kdev0000001"}`)})
			return h.leaveEvent
		},
		"watch": func(h *hostAPI) func() {
			h.enterEvent(eventPayload{Name: "k8s.watch", Context: "kdev0000001"})
			return h.leaveEvent
		},
		"watch of a command": func(h *hostAPI) func() {
			h.enterEvent(eventPayload{Name: "k8s.watch", Context: "kdev0000001", Command: "kdev0000001"})
			return h.leaveEvent
		},
		"operation": func(h *hostAPI) func() {
			return h.enterWaited("kdev0000001", "", &waited{ctx: t.Context(), writes: &Writes{}})
		},
	}
	asked := map[string]func(h *hostAPI) func(){
		"command": func(h *hostAPI) func() { h.setCommand("kdev0000001", false); return func() { h.setCommand("", false) } },
		"action": func(h *hostAPI) func() {
			return h.enterWaited("kdev0000001", "", &waited{ctx: t.Context(), writes: &Writes{}, clicked: true})
		},
	}
	try := func(may bool, enter func(h *hostAPI) func()) (map[string]any, []string) {
		f := newHostFixture(t)
		*f.h.perms.p.BackgroundWrites = may
		var said []string
		f.h.deps.Warn = func(text string) { said = append(said, text) }
		out := map[string]any{}
		for range 2 {
			leave := enter(f.h)
			for _, m := range []string{"k8s.create", "k8s.update", "k8s.delete", "exec.open"} {
				out[m] = f.call(t, m, map[string]any{"context": "kdev0000001", "gvr": "core.v1.configmaps", "namespace": "default", "name": "cm", "pod": "p", "object": map[string]any{}})["error"]
			}
			testza.AssertNil(t, f.call(t, "k8s.list", k8sReq("kdev0000001"))["error"])
			leave()
		}
		return out, said
	}
	for name, enter := range background {
		out, said := try(false, enter)
		for m, err := range out {
			testza.AssertEqual(t, m+why, err, name)
		}
		testza.AssertEqual(t, []string{"It tried to change a cluster by itself, which you did not agree to; klados refused it."}, said, name)
		out, said = try(true, enter)
		for m, err := range out {
			testza.AssertNil(t, err, name+" "+m)
		}
		testza.AssertEqual(t, 0, len(said))
	}
	for name, enter := range asked {
		out, _ := try(false, enter)
		for m, err := range out {
			testza.AssertNil(t, err, name+" "+m)
		}
	}
}
