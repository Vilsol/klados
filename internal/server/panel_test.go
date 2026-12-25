package server

import (
	"context"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
)

// The end of a connection and the answer about an object that was sent may be there at
// the same time: the next object does not go out then.
func TestPanelLoop_DoesNothingAfterItsEnd(t *testing.T) {
	ran := 0
	for range 100 {
		l := newPanelLoop()
		ctx, end := context.WithCancel(t.Context())
		end()
		l.post(func() { ran++ })
		l.run(ctx, func(any) error { return nil }, func() bool { return false }, func() (any, bool) { return nil, false })
	}
	testza.AssertEqual(t, 0, ran)
}

// PanelAsks sets how long a connection may take to say what it is for.
func PanelAsks(t *testing.T, d time.Duration) {
	was := panelAsks.Swap(int64(d))
	t.Cleanup(func() { panelAsks.Store(was) })
}
