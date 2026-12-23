//go:build !wasip1

package main_test

import (
	"testing"

	"github.com/Vilsol/klados-plugin-sdk/uitest"
)

// The cases in testdata, with the klados of $KLADOS or of the PATH.
func TestPlugin(t *testing.T) {
	uitest.Build(t, ".")
	uitest.Run(t, ".")
}

// Whatever the enricher says of a node, the button marks the one that it is shown for.
func TestMarkChecked(t *testing.T) {
	uitest.Build(t, ".")
	panel := uitest.EvaluateObject(t, ".", "objectAction/node-check", "testdata/worker-c.yaml")
	mark := panel.Action(t, "Mark checked")
	if mark.Kind != "patch" || mark.Target["name"] != "worker-c" {
		t.Errorf("%+v", mark)
	}
}
