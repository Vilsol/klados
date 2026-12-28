package editor

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	core "github.com/Vilsol/klados/internal/ui/editor"
	"github.com/Vilsol/klados/internal/ui/list"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// NewDiff is the widget for a comparison (yamledit.Compare): beside each line
// are its numbers in the old and the new version, and "+" or "-" if only one of
// them has it.
func NewDiff(lines []yamledit.Line, opt Options) *Editor {
	e := New(core.NewSession(diffText(lines)), opt)
	e.lines = append([]yamledit.Line{}, lines...) // never nil
	return e
}

// SetLines shows another comparison in place of this one, at the same place.
func (e *Editor) SetLines(w *gui.Window, lines []yamledit.Line) {
	e.lines = append([]yamledit.Line{}, lines...) // never nil
	if text := diffText(lines); text != e.S.Doc.Text().String() {
		e.S.Reload(text)
	}
	e.Changed(w)
}

func diffText(lines []yamledit.Line) string {
	var text strings.Builder
	for i, l := range lines {
		if i > 0 {
			text.WriteByte('\n')
		}
		if l.Sign() == 0 {
			fmt.Fprintf(&text, "⋯ %d more lines are the same", l.Same)
		} else {
			text.WriteString(l.Text)
		}
	}
	return text.String()
}

// Counted says how much of a comparison is new and how much is gone.
func Counted(lines []yamledit.Line) string {
	added, removed := 0, 0
	for _, l := range lines {
		switch l.Sign() {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	return fmt.Sprintf("%d added, %d removed", added, removed)
}

func (e *Editor) sign(line int) byte {
	if line < len(e.lines) {
		return e.lines[line].Sign()
	}
	return ' '
}

func (e *Editor) signColor(line int) (gui.Color, bool) {
	switch e.sign(line) {
	case '+':
		return e.c.Tones[list.OK].Text, true
	case '-':
		return e.c.Bad, true
	case 0:
		return e.c.Muted, true
	}
	return gui.Color{}, false
}

// numbers is how many digits the greatest one has on either side.
func (e *Editor) numbers() int {
	last := 0
	for _, l := range e.lines {
		last = max(last, l.Old, l.New)
	}
	return max(3, len(strconv.Itoa(last)))
}

// drawSign draws the numbers and the sign of a line beside it.
func (e *Editor) drawSign(dc *gui.DrawContext, r core.Row, y float32, style gui.TextStyle) {
	if r.Line >= len(e.lines) {
		return
	}
	v, l := &e.S.View, e.lines[r.Line]
	if color, ok := e.signColor(r.Line); ok {
		dc.FilledRect(0, y, dc.Width-1, v.LineHeight, color.WithOpacity(0.13))
		style.Color = color
	}
	if !r.First() || l.Sign() == 0 {
		return
	}
	y = look.Snap(dc, y+(v.LineHeight-e.fontH)/2)
	right := dc.Width - e.foldWidth - e.numberPad
	for _, n := range []int{l.New, l.Old} {
		if n != 0 {
			s := strconv.Itoa(n)
			dc.Text(right-float32(len(s))*v.CharWidth, y, s, style)
		}
		right -= float32(e.numbers())*v.CharWidth + e.numberPad
	}
	dc.Text(dc.Width-e.foldWidth+2, y, string(l.Sign()), style)
}
