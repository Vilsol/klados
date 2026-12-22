package plugin

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

// A shell of a command opens in the pod that the user saw, not in another one
// that has its name by now.
func TestActionOpensNoShellInAnotherPodOfTheName(t *testing.T) {
	f := newHostFixture(t)
	writes := &Writes{}
	defer f.h.enterWaited("kdev0000001", "", &waited{ctx: t.Context(), target: &Target{GVR: "core.v1.pods", Namespace: "default", Name: "p", UID: "u1"}, writes: writes})()
	out := f.call(t, "exec.open", map[string]any{"namespace": "default", "pod": "p"})
	testza.AssertEqual(t, "exec.open refused: "+errOtherObject.Error(), out["error"])
	testza.AssertTrue(t, writes.List()[0].Refused)
	testza.AssertNil(t, f.call(t, "exec.open", map[string]any{"namespace": "default", "pod": "other"})["error"])
}
