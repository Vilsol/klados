package editor

import (
	"slices"
	"time"

	"github.com/Vilsol/klados/spikes/nativeui/editor/text"
)

// Undo keeps whole versions: the rope is persistent, so a step costs the
// O(log n) nodes its edit created, not a copy of the text. A group is one
// or more consecutive edits undone together.
//
// Grouping: consecutive steps of kind "type" (or of kind "delete") merge
// when each starts where the previous one left the selections and follows
// within groupDelay; a newline typed after other characters starts a new
// group, as do motions, clicks and any other kind of edit.

const (
	groupDelay = time.Second
	maxSteps   = 1000
)

type step struct {
	before, after         text.Rope
	selsBefore, selsAfter []Selection
	change                Change
	kind                  string
	at                    time.Time
}

type history struct {
	done, undone []step
	open         bool // the last step may absorb the next
}

func mergeable(kind string) bool { return kind == "type" || kind == "delete" }

func (h *history) record(s step) {
	h.undone = nil
	if n := len(h.done); n > 0 && h.open {
		last := &h.done[n-1]
		if last.kind == s.kind && mergeable(s.kind) && s.at.Sub(last.at) < groupDelay &&
			slices.Equal(last.selsAfter, s.selsBefore) && last.after.Same(s.before) {
			last.after, last.selsAfter = s.after, s.selsAfter
			last.change = last.change.Then(s.change)
			last.at = s.at
			return
		}
	}
	h.done = append(h.done, s)
	if len(h.done) > maxSteps {
		h.done = slices.Delete(h.done, 0, len(h.done)-maxSteps)
	}
	h.open = mergeable(s.kind)
}

// breakGroup ends the open group (a motion or click happened).
func (h *history) breakGroup() { h.open = false }

func (h *history) undo() (step, bool) {
	h.open = false
	if len(h.done) == 0 {
		return step{}, false
	}
	s := h.done[len(h.done)-1]
	h.done = h.done[:len(h.done)-1]
	h.undone = append(h.undone, s)
	return s, true
}

func (h *history) redo() (step, bool) {
	h.open = false
	if len(h.undone) == 0 {
		return step{}, false
	}
	s := h.undone[len(h.undone)-1]
	h.undone = h.undone[:len(h.undone)-1]
	h.done = append(h.done, s)
	return s, true
}
