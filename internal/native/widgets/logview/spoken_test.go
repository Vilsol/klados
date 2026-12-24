//go:build linux

package logview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/readertest"
	core "github.com/Vilsol/klados/internal/ui/logview"
)

func TestSpoken_TheLinesInView(t *testing.T) {
	r := open(t, 600, 200, 500)
	x := readertest.Open(t, r.w, nil)
	log := x.Find("text", "Log of web")
	testza.AssertTrue(t, log.Is(readertest.ReadOnly))
	r.key(gui.KeyHome, 0)
	x.Heard()
	lines := strings.Split(strings.TrimSuffix(log.Text(0, -1), "\n"), "\n")
	testza.AssertEqual(t, min(r.V.Lines(), len(r.V.Rows())), len(lines))
	for i, line := range lines {
		l, _ := r.V.S.Line(int64(i))
		testza.AssertEqual(t, strings.TrimRight(l.Text, " "), strings.TrimRight(line, " "))
	}

	r.key(gui.KeyDown, gui.ModCtrl)
	r.key(gui.KeyUp, gui.ModCtrl)
	r.key(gui.KeyUp, gui.ModCtrl)
	x.Heard()
	line, from, _ := log.Around(log.Caret(), readertest.Line)
	testza.AssertEqual(t, log.Caret(), from)
	testza.AssertContains(t, line, lines[r.V.Here()], "the caret is at the line that the user walked to")
	box := log.Box(from + 2)
	testza.AssertEqual(t, from+2, log.AtPoint(box[0]+1, box[1]+1))
}

func TestSpoken_AFollowedLogIsNoStorm(t *testing.T) {
	r := open(t, 600, 200, 50)
	x := readertest.Open(t, r.w, nil)
	log := x.Find("text", "Log of web")
	_, _ = log.Text(0, -1), log.Description()
	x.Heard()
	say := func(texts ...string) {
		for _, text := range texts {
			r.V.S.Append(core.Line{Text: []byte(text)})
		}
		r.Changed(r.w)
	}
	say("first news", "and more")
	testza.AssertEqual(t, "first news\nand more", x.Hear("object:announcement").Any)
	x.Heard()

	// Ten thousand lines while the clock of the window goes on by four seconds.
	for i := range 200 {
		say(strings.Split(strings.Repeat("noise\n", 49)+fmt.Sprint("the last of ", i), "\n")...)
		x.Step()
	}
	kinds := map[string]int{}
	for _, e := range x.Heard() {
		kinds[e.Kind]++
		if e.Kind == "object:announcement" {
			testza.AssertContains(t, e.Any, " new lines. the last")
		}
	}
	testza.AssertTrue(t, kinds["object:announcement"] >= 3 && kinds["object:announcement"] <= 6, kinds)
	for kind, n := range kinds {
		testza.AssertTrue(t, n <= 12, kind, n)
	}
}
