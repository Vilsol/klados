package panelview_test

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/panelview"
)

// As frontend/src/lib/plugins/ui/graph/__tests__/graph.test.ts has it.
func TestGraph_AlongTheLines(t *testing.T) {
	g := &model.Graph{Edges: []model.GraphEdge{{From: 0, To: 0}, {From: 0, To: 2}, {From: 0, To: 3}, {From: 1, To: 2}}}
	testza.AssertEqual(t, []int{2, 0, 2, 3}, []int{panelview.Along(g, 0, true), panelview.Along(g, 2, false), panelview.Along(g, 2, true), panelview.Along(g, 3, true)})
	testza.AssertEqual(t, 0, panelview.Along(g, 0, false))
}

func TestGraph_Arrow(t *testing.T) {
	testza.AssertEqual(t, [6]float32{30, 5, 23, 8.5, 23, 1.5}, panelview.Arrow([]int{0, 0, 10, 0, 20, 5, 30, 5}))
	testza.AssertEqual(t, [6]float32{5, 30, 1.5, 23, 8.5, 23}, panelview.Arrow([]int{0, 0, 0, 10, 5, 20, 5, 30}))
	testza.AssertEqual(t, [6]float32{0, 0, 7, -3.5, 7, 3.5}, panelview.Arrow([]int{30, 5, 20, 5, 10, 0, 0, 0}))
}
