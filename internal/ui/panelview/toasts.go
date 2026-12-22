package panelview

import (
	"slices"
	"time"
)

// maxToasts bounds what covers the window.
const maxToasts = 4

// Shown is a toast on the screen.
type Shown struct {
	Toast
	// N tells it from the others of the window.
	N     int
	until time.Time
}

// Toasts are the news of a window, the newest last.
type Toasts struct {
	n    int
	list []*Shown
}

// Tell adds one, in place of the oldest if there is no room.
func (t *Toasts) Tell(now time.Time, toast Toast) {
	t.n++
	t.list = append(t.list, &Shown{Toast: toast, N: t.n, until: now.Add(toast.For)})
	if len(t.list) > maxToasts {
		t.list = t.list[1:]
	}
}

// At is what is shown now, and when that changes by itself, zero for never.
func (t *Toasts) At(now time.Time) (shown []*Shown, until time.Time) {
	t.list = slices.DeleteFunc(t.list, func(s *Shown) bool { return !now.Before(s.until) })
	for _, s := range t.list {
		if until.IsZero() || s.until.Before(until) {
			until = s.until
		}
	}
	return slices.Clone(t.list), until
}

// Hold keeps one for a while more: the user is at it.
func (t *Toasts) Hold(s *Shown, now time.Time) {
	if more := now.Add(shortToast / 2); s.until.Before(more) {
		s.until = more
	}
}

// Close takes one away.
func (t *Toasts) Close(s *Shown) {
	t.list = slices.DeleteFunc(t.list, func(o *Shown) bool { return o == s })
}
