package tmpl

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/detail"
)

// The events of many objects: a time chosen in the timeline and the warnings
// narrow them, and another query of the host keeps what is there until its answer.
func TestEventsOfMany(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "..", "testdata", "ui-conformance", "models", "core-ui", "events", "busy")
	data, err := os.ReadFile(filepath.Join(dir, "model.json"))
	testza.AssertNoError(t, err)
	r := newRigIn(t, 1200, 800, string(data), dir)
	block := func() *hosted {
		for key, h := range r.p.hosts {
			if key.block == detail.Events {
				return h
			}
		}
		return nil
	}
	h := block()
	testza.AssertEqual(t, 5, h.Total)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleButton, "Deployment/web"))

	// The last step of the time, and two more: both warnings are in the last two minutes.
	r.key("panel:0:time", gui.KeyLeft)
	r.frames(3)
	testza.AssertFalse(t, h.chosen.IsZero())
	testza.AssertNil(t, r.hears(gui.AccessRoleButton, "Deployment/web"))
	testza.AssertEqual(t, 5, h.Total, "it narrows what is shown, not what is asked for")
	r.key("panel:0:time", gui.KeyEscape)
	r.frames(3)
	testza.AssertTrue(t, h.chosen.IsZero())
	testza.AssertNotNil(t, r.hears(gui.AccessRoleButton, "Deployment/web"))
	testza.AssertEqual(t, h, block())
}
