package panel

import (
	"testing"
	"time"
)

const chainTab = `data:
  bound: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: "data.claim.spec.secret"}}
  claim: {lookup: {gvr: core.v1.secrets, namespace: metadata.namespace, name: spec.secret}}
blocks:
  - text: "${data.claim.metadata.name}"
  - text: "${data.bound.metadata.name}"
`

// A source that reads another one follows what that one says, and waits for it.
func TestASourceFollowsAnotherOne(t *testing.T) {
	scene(t, map[string]string{"t": chainTab}, func(t *testing.T, w *world) {
		w.put(pod("web"), "u1", map[string]any{"spec": map[string]any{"secret": "claim"}})
		win := w.open(tab("t", "web"))
		win.expect("live: (pending) | (pending)")
		w.put(secretRef("claim"), "u2", map[string]any{"spec": map[string]any{"secret": "one"}})
		w.put(secretRef("one"), "u3", nil)
		w.put(secretRef("two"), "u4", nil)
		time.Sleep(Interval)
		win.expect("live: claim | one")
		w.put(secretRef("claim"), "u2", map[string]any{"spec": map[string]any{"secret": "two"}})
		time.Sleep(Interval)
		win.expect("live: claim | two")
	})
}
