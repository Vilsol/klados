package plugin

import (
	"context"
	"sync/atomic"
	"time"
)

// budget is the context of a guest's call, which ends as context.WithTimeout
// does when the call had its time. A machine that swaps stops all of klados for
// longer than that, which is no fault of the plugin and must not switch it off:
// the time is dealt out in ticks, and such a pause takes one.
type budget struct {
	context.Context
	cancel context.CancelFunc
	end    time.Time
	tick   time.Duration
	timer  *time.Timer
	ticks  atomic.Int32
	spent  atomic.Bool
}

const budgetTicks = 10

func withBudget(parent context.Context, d time.Duration) (*budget, context.CancelFunc) {
	b := &budget{tick: d / budgetTicks, end: time.Now().Add(d)}
	b.Context, b.cancel = context.WithCancel(parent)
	started := make(chan struct{})
	b.timer = time.AfterFunc(b.tick, func() {
		<-started
		b.pass()
	})
	close(started)
	return b, func() {
		b.timer.Stop()
		b.cancel()
	}
}

// pass is the end of a tick, however late it comes.
func (b *budget) pass() {
	if b.ticks.Add(1) < budgetTicks {
		if b.Context.Err() == nil {
			b.timer.Reset(b.tick)
		}
		return
	}
	b.spent.Store(true)
	b.cancel()
}

// Deadline is when the time is up without a pause: what the host does for a call
// ends before (HostAPI), so that the guest can say that it came to nothing.
func (b *budget) Deadline() (time.Time, bool) {
	if end, ok := b.Context.Deadline(); ok && end.Before(b.end) {
		return end, true
	}
	return b.end, true
}

func (b *budget) Err() error {
	if err := b.Context.Err(); err == nil || !b.spent.Load() {
		return err
	}
	return context.DeadlineExceeded
}
