package look

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestDrawing_Version(t *testing.T) {
	a, b := NewDrawing(), NewDrawing()
	seen := map[uint64]bool{}
	for _, d := range []Drawing{a, b} {
		for x := range uint64(50) {
			for y := range uint64(50) {
				seen[d.Version(x, y)] = true
			}
		}
	}
	testza.AssertEqual(t, 2*50*50, len(seen))
	testza.AssertEqual(t, a.Version(1, 2), a.Version(1, 2))
	testza.AssertEqual(t, 0.0, testing.AllocsPerRun(100, func() { a.Version(1, 2, 3, 4) }))
}
