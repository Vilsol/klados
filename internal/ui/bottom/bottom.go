// Package bottom is the panel below the list and the object without its drawing:
// its tabs, which of them is shown, how high it is, and whether it is open. What
// is in a tab is the window's.
package bottom

import "slices"

const (
	// first is the height of a panel that was never sized, if that is no more than
	// half of the room.
	first = 300
	// Lowest is the least height, and most the part of the room it may take,
	// both as in the web app.
	Lowest = 120
	most   = 0.8
	// Step is what a key makes it higher or lower.
	Step = 40
)

// Panel has tabs of type T. It belongs to the UI goroutine.
type Panel[T comparable] struct {
	// Whole: it has the room of the list and the object too.
	Whole bool

	tabs   []T
	on     T
	open   bool
	height float32 // 0 until it was sized
	save   func(height int, open bool)
}

// New is a panel without tabs, as the last run left it: height is 0 for one that
// was never sized. save keeps the height,
// and whether it is open, after each change.
func New[T comparable](height int, open bool, save func(height int, open bool)) *Panel[T] {
	return &Panel[T]{height: float32(height), open: open, save: save}
}

// Open says whether what a tab shows is there. A panel that is not open is a bar
// with its tabs, or nothing at all if it has none.
func (p *Panel[T]) Open() bool { return p.open }

func (p *Panel[T]) SetOpen(open bool) {
	if p.open != open {
		p.open, p.Whole = open, p.Whole && open
		p.save(int(p.height), open)
	}
}

// Shown says whether there is anything to see of it.
func (p *Panel[T]) Shown() bool { return p.open || len(p.tabs) > 0 }

// Tabs are in the order they came.
func (p *Panel[T]) Tabs() []T { return p.tabs }

// On is the tab that is shown when the panel is open, the zero T for none.
func (p *Panel[T]) On() T { return p.on }

// Go shows a tab, which is a new one if it is not there yet.
func (p *Panel[T]) Go(t T) {
	if !slices.Contains(p.tabs, t) {
		p.tabs = append(slices.Clone(p.tabs), t)
	}
	p.on = t
	p.SetOpen(true)
}

// Choose makes a tab the one that is shown while the panel is open.
func (p *Panel[T]) Choose(t T) { p.on = t }

// Beside is the tab by places further on, going round.
func (p *Panel[T]) Beside(by int) T {
	n := len(p.tabs)
	return p.tabs[(slices.Index(p.tabs, p.on)+by+n)%n]
}

// Remove takes a tab out. The one after it takes its place, or the one before;
// the panel closes with its last one.
func (p *Panel[T]) Remove(t T) {
	at := slices.Index(p.tabs, t)
	p.tabs = slices.Delete(slices.Clone(p.tabs), at, at+1)
	var none T
	switch {
	case len(p.tabs) == 0:
		p.on = none
		p.SetOpen(false)
	case p.on == t:
		p.on = p.tabs[min(at, len(p.tabs)-1)]
	}
}

// Height is what it takes of the room there is.
func (p *Panel[T]) Height(room float32) float32 {
	if p.Whole {
		return room
	}
	if p.height == 0 {
		return max(min(first, room/2), Lowest)
	}
	return min(max(p.height, Lowest), max(room*most, Lowest))
}

// SetHeight makes it as high as the user wants it, within bounds.
func (p *Panel[T]) SetHeight(height, room float32) {
	p.Whole = false
	p.height = min(max(height, Lowest), max(room*most, Lowest))
	p.save(int(p.height), p.open)
}
