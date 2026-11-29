package realtimetest

import (
	"sync"
	"sync/atomic"
)

// fanout delivers values to subscribers by the package rules of
// internal/realtime: outside any lock of the publisher, one call at a time in
// publish order, cancel idempotent and safe from inside a callback, no new
// call after cancel returns.
type fanout[T any] struct {
	mu          sync.Mutex
	subs        map[int]*fanSub[T]
	next        int
	queue       []T
	dispatching bool
}

type fanSub[T any] struct {
	fn   func(T)
	dead atomic.Bool
}

func (f *fanout[T]) Subscribe(fn func(T)) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subs == nil {
		f.subs = map[int]*fanSub[T]{}
	}
	id := f.next
	f.next++
	sub := &fanSub[T]{fn: fn}
	f.subs[id] = sub
	return func() {
		sub.dead.Store(true)
		f.mu.Lock()
		delete(f.subs, id)
		f.mu.Unlock()
	}
}

// Publish queues v and, unless another goroutine is already delivering,
// delivers everything queued before returning.
func (f *fanout[T]) Publish(v T) {
	f.mu.Lock()
	f.queue = append(f.queue, v)
	if f.dispatching {
		f.mu.Unlock()
		return
	}
	f.dispatching = true
	for len(f.queue) > 0 {
		next := f.queue[0]
		f.queue = f.queue[1:]
		subs := make([]*fanSub[T], 0, len(f.subs))
		for _, s := range f.subs {
			subs = append(subs, s)
		}
		f.mu.Unlock()
		for _, s := range subs {
			if !s.dead.Load() {
				s.fn(next)
			}
		}
		f.mu.Lock()
	}
	f.dispatching = false
	f.mu.Unlock()
}

func (f *fanout[T]) Len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}
