package session

import "sync"

// notifier collects Backend change callbacks, which run on publisher
// goroutines, for the Session loop to pick up.
type notifier struct {
	mu      sync.Mutex
	views   map[uint32]struct{}
	watches map[uint32]struct{}
	streams map[uint32]struct{}
	wake    chan struct{}
}

func newNotifier() *notifier {
	return &notifier{views: map[uint32]struct{}{}, watches: map[uint32]struct{}{}, streams: map[uint32]struct{}{}, wake: make(chan struct{}, 1)}
}

func (n *notifier) poke() {
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

func (n *notifier) mark(set map[uint32]struct{}, id uint32) func() {
	return func() {
		n.mu.Lock()
		set[id] = struct{}{}
		n.mu.Unlock()
		n.poke()
	}
}

func (n *notifier) take() (views, watches, streams []uint32) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for id := range n.views {
		views = append(views, id)
	}
	for id := range n.watches {
		watches = append(watches, id)
	}
	for id := range n.streams {
		streams = append(streams, id)
	}
	clear(n.views)
	clear(n.watches)
	clear(n.streams)
	return views, watches, streams
}

func (s *session) collectNotes() {
	views, watches, streams := s.notes.take()
	for _, id := range streams {
		if sub := s.streams[id]; sub != nil {
			sub.dirty = true
		}
	}
	for _, id := range views {
		if v := s.views[id]; v != nil {
			if v.diag != nil {
				v.diag.marks++
				v.diag.markDirty(v.dirty)
			}
			v.dirty = true
		}
	}
	for _, id := range watches {
		if w := s.watches[id]; w != nil {
			w.dirty = true
		}
	}
}
