package ui

import (
	"fmt"
	"strconv"
)

// More of a list than the template shows at first (docs/PLUGIN_UI.md, 4.2.1).
// Whoever wants it asks for a number of entries, under the list's key in
// Bindings.Tabs; the model says which number shows more (next).

const (
	// MaxShown bounds the entries of one list that a window can ask for.
	MaxShown = 2_000
	// What a list that was asked for more leaves of the model for the rest of
	// the view.
	spareNodes = 1_000
	spareBytes = 64 << 10
)

// shows is how much of a list is drawn.
type shows struct {
	k            string
	total, first int
	limit        int
}

// shows reads how many of total entries of the list k are asked for; first is
// how many the template shows by itself.
func (ev *ev) shows(k string, total, first int) shows {
	s := shows{k: k, total: total, first: min(max(first, 1), MaxListItems)}
	s.limit = s.first
	if n, err := strconv.Atoi(ev.in.Tabs[k]); err == nil && n > s.first && total > s.first {
		if ev.noMore {
			ev.notice("Showing more of a list is too expensive in this view.")
		} else {
			s.limit, ev.asked = min(n, MaxShown), true
		}
	}
	return s
}

// draws tells whether entry i is drawn.
func (ev *ev) draws(s shows, i int) bool {
	return i < s.limit && (i < s.first || ev.nodes < MaxModelNodes-spareNodes && ev.bytes < MaxModelBytes-modelSlack-spareBytes)
}

// rest is how many entries are not drawn, and the number to ask for to see more
// of them; 0 when no more can be shown.
func (ev *ev) rest(s shows, drawn int) (more, next int) {
	more = s.total - drawn
	switch {
	case more <= 0:
		return 0, 0
	case drawn < s.limit || drawn >= MaxShown:
		ev.notice(fmt.Sprintf("No more than %d entries of a list fit in this view.", drawn))
	case !ev.noMore:
		next = min(s.total, drawn+max(drawn, MaxListItems), MaxShown)
	}
	return more, next
}

// moreOf is rest for a value, which has a key only when there is something to
// ask for.
func (ev *ev) moreOf(v *Value, s shows, drawn int) {
	d := v.d()
	if d.More, d.Next = ev.rest(s, drawn); d.Next > 0 {
		v.K = ev.ident(s.k)
	}
}
