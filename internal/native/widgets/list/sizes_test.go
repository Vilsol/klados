package list

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/list"
)

// What is drawn with the rows grows with their text, and so do the columns, those of the
// user too, whose widths are kept as they are at the usual size.
func TestSizes_GrowWithTheText(t *testing.T) {
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	kept := 0
	r := newRig(t, 1600, 400, core.Options{Layout: core.Layout{Shown: []core.Column{
		{ID: core.NameID, Pinned: true, Fixed: true, Width: 200}, {ID: "a", Fixed: true, Width: 100}, {ID: "b"},
	}}})
	at := func(size int) (sizes, []core.Span) {
		gui.SetTheme(look.Theme(true, size, look.Own{}))
		r.w.InvalidateLayout()
		r.w.FrameFn()
		r.w.FrameFn()
		return r.l.px, r.l.T.Spans()
	}
	usual, _ := at(16)
	for _, size := range []int{12, 20, 24, 16} {
		k := float64(size) / 16
		now, spans := at(size)
		for i := range reflect.TypeFor[sizes]().NumField() {
			name := reflect.TypeFor[sizes]().Field(i).Name
			was, is := reflect.ValueOf(usual).Field(i).Float(), reflect.ValueOf(now).Field(i).Float()
			if want := was * k; !strings.HasSuffix(name, "Line") && math.Abs(is-want) > 2 {
				t.Errorf("text of %d: %s is %v and was %v", size, name, is, was)
			}
		}
		testza.AssertEqual(t, float32(200*k), spans[0].W, size)
		testza.AssertEqual(t, float32(100*k), spans[1].W, size)
		testza.AssertEqual(t, now.gutter, spans[0].X, size)
		r.l.T.Resize("a", spans[1].W) // to what it is
		testza.AssertEqual(t, float32(100), r.l.T.Layout().Shown[1].Width, size)
		kept++
	}
	testza.AssertEqual(t, 4, kept)
}
