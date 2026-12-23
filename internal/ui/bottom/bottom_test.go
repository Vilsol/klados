package bottom

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

type kept struct {
	height int
	open   bool
}

func panel(height int, open bool) (*Panel[string], *[]kept) {
	saved := &[]kept{}
	return New[string](height, open, func(height int, open bool) { *saved = append(*saved, kept{height, open}) }), saved
}

func TestTabs(t *testing.T) {
	p, saved := panel(0, false)
	testza.AssertFalse(t, p.Shown())
	p.Go("a")
	p.Go("b")
	p.Go("c")
	testza.AssertEqual(t, []string{"a", "b", "c"}, p.Tabs())
	testza.AssertEqual(t, "c", p.On())
	testza.AssertEqual(t, "a", p.Beside(1))
	testza.AssertEqual(t, "b", p.Beside(-1))

	p.Go("a")
	testza.AssertEqual(t, "c", p.Beside(-1))
	p.Go("b")
	p.Remove("b")
	testza.AssertEqual(t, "c", p.On())
	p.Remove("c")
	testza.AssertEqual(t, "a", p.On())
	p.Go("d")
	p.Remove("a")
	testza.AssertEqual(t, "d", p.On())

	p.SetOpen(false)
	p.Choose("d")
	testza.AssertTrue(t, p.Shown())
	testza.AssertFalse(t, p.Open())
	p.Go("d")
	testza.AssertTrue(t, p.Open())
	p.Whole = true
	p.Remove("d")
	testza.AssertFalse(t, p.Shown())
	testza.AssertFalse(t, p.Whole)
	testza.AssertEqual(t, "", p.On())
	testza.AssertEqual(t, []kept{{0, true}, {0, false}, {0, true}, {0, false}}, *saved)
}

func TestHeight(t *testing.T) {
	p, saved := panel(0, true)
	testza.AssertEqual(t, float32(300), p.Height(1000))
	testza.AssertEqual(t, float32(150), p.Height(300)) // a low window
	testza.AssertEqual(t, float32(300), p.Height(1000))
	testza.AssertEqual(t, float32(Lowest), p.Height(100))
	p.SetHeight(5000, 1000)
	testza.AssertEqual(t, float32(800), p.Height(1000))
	testza.AssertEqual(t, float32(240), p.Height(300))
	p.SetHeight(10, 1000)
	testza.AssertEqual(t, float32(Lowest), p.Height(1000))
	p.Whole = true
	testza.AssertEqual(t, float32(1000), p.Height(1000))
	p.SetHeight(200, 1000)
	testza.AssertEqual(t, float32(200), p.Height(1000))
	testza.AssertEqual(t, []kept{{800, true}, {Lowest, true}, {200, true}}, *saved)

	p, _ = panel(200, true)
	testza.AssertTrue(t, p.Shown()) // with nothing in it yet
	testza.AssertEqual(t, float32(200), p.Height(1000))
}
