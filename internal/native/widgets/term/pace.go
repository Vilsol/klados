package term

import (
	"time"

	"github.com/go-gui-org/go-gui/gui"
)

// Pace has something that changes all the time be told of not more often than each
// Every.
type Pace struct {
	Every   time.Duration
	last    time.Time
	waiting bool
}

// Due reports whether it may be told again, and takes that as done. If not, the
// window draws a frame when it is.
func (p *Pace) Due(w *gui.Window) bool {
	now := w.Now()
	if wait := p.Every - now.Sub(p.last); wait > 0 {
		if !p.waiting {
			p.waiting = true
			time.AfterFunc(wait, func() {
				w.QueueCommand(func(w *gui.Window) {
					p.waiting = false
					w.InvalidateLayout()
				})
			})
		}
		return false
	}
	p.last = now
	return true
}
