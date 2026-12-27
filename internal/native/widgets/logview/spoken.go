package logview

import (
	"strings"
	"time"

	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/widgets/term"
	core "github.com/Vilsol/klados/internal/ui/logview"
)

const (
	// newsEvery is how often a log that is followed tells what came, and
	// newsLines how many lines it says then: of more it says the last.
	newsEvery = time.Second
	newsLines = 3
)

// spoken is the lines in view for a screen reader. The text of a log that is
// followed stays for a second, whatever comes in: nobody can hear more, and the
// caret would run on with every line.
type spoken struct {
	gui.A11yString
	l     *Log
	shown *core.Shown
	of    core.Drawn // that shown is of
	// follows is whether the log was followed then, up to line end.
	follows bool
	end     int64
	known   bool // Changed was asked before
	pace    term.Pace
}

func (s *spoken) now() *core.Shown {
	v := s.l.V
	if drawn := v.Drawn(); s.shown == nil || drawn != s.of {
		s.pace.Every = newsEvery
		if s.shown != nil && s.follows && v.Follow() && !s.pace.Due(s.l.w) {
			return s.shown
		}
		s.shown, s.of, s.follows = v.Shown(), drawn, v.Follow()
		s.Set(s.shown.Text)
	}
	return s.shown
}

func (s *spoken) Len() int                   { s.now(); return s.A11yString.Len() }
func (s *spoken) Range(from, to int) string  { s.now(); return s.A11yString.Range(from, to) }
func (s *spoken) Line(at int) (from, to int) { return s.now().Row(at) }

// Caret is at the line that the user is at.
func (s *spoken) Caret() (caret, anchor int) {
	shown := s.now()
	if from, to, ok := s.l.V.Selection(); ok {
		a, first := shown.Char(from)
		c, last := shown.Char(to)
		if first && last {
			return c, a
		}
	}
	at, ok := shown.Char(core.Pos{Line: s.l.V.Here()})
	if !ok {
		at = 0
		if s.follows {
			at, _ = s.A11yString.Line(max(s.A11yString.Len()-1, 0))
		}
	}
	return at, at
}

// Select selects what is between, or goes to a line.
func (s *spoken) Select(caret, anchor int) bool {
	shown := s.now()
	to, ok := shown.Pos(caret)
	if !ok {
		return false
	}
	unit, from := core.WholeLines, to
	if caret != anchor {
		unit = core.Cells
		if caret > anchor {
			caret--
		} else {
			anchor--
		}
		to, _ = shown.Pos(caret)
		from, _ = shown.Pos(anchor)
	}
	s.l.V.Select(from, to, unit)
	s.l.Changed(s.l.w)
	return true
}

func (s *spoken) Bounds(at int) (x, y, w, h float32) {
	shown, l := s.now(), s.l
	p, _ := shown.Pos(at)
	col, row, ok := l.V.Spot(p)
	if !ok {
		return 0, 0, 0, 0
	}
	if next, _ := shown.Pos(at + 1); next.Line == p.Line {
		w = float32(next.Cell-p.Cell) * l.p.CellW
	}
	return l.x + gutter() + float32(col)*l.p.CellW, l.y + float32(row)*l.p.CellH, w, l.p.CellH
}

func (s *spoken) At(x, y float32) int {
	at, ok := s.now().Char(s.l.at(x-s.l.x, y-s.l.y))
	if !ok {
		return -1
	}
	return at
}

func (s *spoken) Replace(int, int, string) bool { return false }

// Changed also has the new lines of a log that is followed said, while the
// keyboard is on it.
func (s *spoken) Changed() []gui.A11yTextChange {
	s.now()
	changes := s.A11yString.Changed()
	_, end := s.l.V.S.Range()
	n, known := int(end-s.end), s.known
	if s.end, s.known = end, true; known && s.follows && s.l.focused && n > 0 && len(changes) > 0 {
		news := strings.Split(strings.TrimSuffix(s.shown.Text, "\n"), "\n")
		says := strings.Join(news[max(len(news)-n, 0):], "\n")
		if n > newsLines {
			says = counted(n, "new line") + ". " + news[len(news)-1]
		}
		s.l.w.Announce(brief(says))
	}
	return changes
}
