//go:build unix

package editor

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui/backend/soft"

	"github.com/Vilsol/klados/internal/native/budget"
)

// From a key that changes a text of 1 MB to the frame that shows it, at 4K.
func TestBudget_Typing(t *testing.T) {
	budget.Test(t)
	r := newRig(t, big(1<<20), 3840, 2160)
	_, err := soft.NewRenderer(r.w, 1)
	testza.AssertNoError(t, err)
	r.e.SetEditable(r.w, true)
	doc := r.e.S.Doc
	doc.SetCursor(doc.Text().LineEnd(doc.Text().Lines()/2), false)
	r.e.S.RevealPrimary()
	r.w.InvalidateLayout()
	r.w.FrameFn()
	budget.Steps(t, "type", 8, 80, func(i int) time.Duration {
		from := time.Now()
		r.e.change(r.w, func() bool {
			if doc.Type("x"); i%40 == 39 {
				doc.Newline()
			}
			return true
		})
		r.w.FrameFn()
		return time.Since(from)
	})
}
