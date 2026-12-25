package term

import (
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/caught"
)

// What klados panics at empties the screen, and what comes after it is there.
func TestTerminal_APanicResetsIt(t *testing.T) {
	count := caught.Expect(t)
	x := New(Options{Cols: 20, Rows: 4})
	_, _ = x.WriteString("before")
	x.dirty, x.scr.lines = nil, nil
	_, err := x.WriteString("lost")
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, 1, count())
	_, _ = x.WriteString("after")
	x.SelectAll()
	testza.AssertContains(t, x.SelectedText(), "after")
}
