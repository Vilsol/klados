//go:build linux

package term

import (
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/native/readertest"
)

func TestSpoken_WhatAProgramWrites(t *testing.T) {
	win, tw, _, _ := newTestTerminal(t, 640, 200)
	testza.AssertNoError(t, win.TestFocus("term"))
	x := readertest.Open(t, win, nil)
	write := func(s string) {
		_, _ = tw.T.WriteString(s)
		tw.Wake()
	}
	write("\x1b[2J\x1b[Hroot@pod:/# ")
	shell := x.Find("terminal", "")
	x.Heard()
	testza.AssertEqual(t, "root@pod:/# ", shell.Text(0, -1), "with the blank before the cursor")
	testza.AssertEqual(t, 12, shell.Caret())
	testza.AssertFalse(t, shell.Is(readertest.Editable))

	write("l")
	testza.AssertEqual(t, readertest.Event{Kind: "object:text-changed:insert", Path: shell.Path, A: 12, B: 1, Any: "l"}, x.Hear("object:text-changed:insert"))
	testza.AssertEqual(t, int32(13), x.Hear("object:text-caret-moved").A)
	write("s\r\n日本.txt\r\nroot@pod:/# ")
	testza.AssertEqual(t, "s\n日本.txt\nroot@pod:/# ", x.Hear("object:text-changed:insert").Any)
	line, from, to := shell.Around(15, readertest.Line)
	testza.AssertEqual(t, []any{"日本.txt\n", 15, 22}, []any{line, from, to})
	one, two := shell.Box(15), shell.Box(16)
	testza.AssertTrue(t, two[0]-one[0] > one[2]+one[2]/2, "a wide character has two cells")
	testza.AssertEqual(t, 16, shell.AtPoint(two[0]+1, two[1]+1))
}

func TestSpoken_AScreenThatScrollsIsNotSaidAgain(t *testing.T) {
	win, tw, _, size := newTestTerminal(t, 640, 200)
	testza.AssertNoError(t, win.TestFocus("term"))
	x := readertest.Open(t, win, nil)
	shell := x.Find("terminal", "")
	_, _ = tw.T.WriteString("\x1b[2J\x1b[H")
	for i := range size[1] {
		_, _ = fmt.Fprintf(tw.T, "\r\nline %d", i)
	}
	tw.Wake()
	x.Heard()
	_, _ = tw.T.WriteString("\r\nnews")
	tw.Wake()
	testza.AssertEqual(t, "line 0\n", x.Hear("object:text-changed:delete").Any)
	testza.AssertEqual(t, "\nnews", x.Hear("object:text-changed:insert").Any)

	// Much of it, for two seconds by the clock of the window.
	x.Heard()
	for i := range 100 {
		for j := range 200 {
			_, _ = fmt.Fprintf(tw.T, "\r\nflood %d", i*200+j)
		}
		tw.Wake()
		x.Step()
	}
	told := 0
	for _, e := range x.Heard() {
		if e.Kind == "object:text-changed:insert" {
			told++
		}
	}
	testza.AssertTrue(t, told >= 5 && told <= 25, told)
	testza.AssertContains(t, shell.Text(0, -1), "flood 19999")
}
