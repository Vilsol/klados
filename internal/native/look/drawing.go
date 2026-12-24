package look

import "sync/atomic"

// Drawing tells what a widget draws from what another one drew under its ID. go-gui
// keeps the picture of a canvas for as long as its ID and its version stay, and the
// log of one pod follows that of another in the same place: with versions that each
// counts from 0, the picture of the pod before may stay.
type Drawing uint64

var drawings atomic.Uint64

// NewDrawing is for one widget, for as long as it lives.
func NewDrawing() Drawing { return Drawing(drawings.Add(1)) }

// Version is one for a canvas, another one for every widget and whenever one of of,
// by which the widget knows that it looks different, is another number.
func (d Drawing) Version(of ...uint64) uint64 {
	h := uint64(14695981039346656037)
	mix := func(n uint64) {
		for range 8 {
			h = (h ^ n&0xff) * 1099511628211
			n >>= 8
		}
	}
	mix(uint64(d))
	for _, n := range of {
		mix(n)
	}
	return h
}
