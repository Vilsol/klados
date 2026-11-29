package session

import (
	"maps"
	"slices"
	"sync"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

// topicEventOverhead approximates the framing bytes of one queued event.
const (
	topicEventOverhead = 16
	topicBatchBytes    = 64 << 10
)

type topicSub struct {
	names    []string
	gen      uint64
	cancel   func()
	events   []realtime.TopicEvent
	bytes    int
	overflow bool
	notified bool
}

// topicQueue is the Session's one real queue (section 7.5): events from the
// Hub wait here for credit, bounded by bytes across all subscriptions.
type topicQueue struct {
	mu    sync.Mutex
	limit int
	bytes int
	gen   uint64
	subs  map[uint32]*topicSub
	poke  func()
}

func newTopicQueue(limit int, poke func()) *topicQueue {
	return &topicQueue{limit: limit, subs: map[uint32]*topicSub{}, poke: poke}
}

func (s *session) subscribeTopics(m *kladosv1.SubscribeTopics) {
	id := m.GetSubId()
	names := slices.Compact(slices.Sorted(slices.Values(m.GetTopics())))
	fail := func(err error) {
		s.topics.remove(id)
		s.subError(kladosv1.SubKind_SUB_KIND_TOPICS, id, err)
	}
	if s.h.backend.Topics == nil {
		fail(realtime.Errorf(realtime.CodeUnimplemented, "topics are not available"))
		return
	}
	if s.topics.countExcept(id)+len(names) > s.cfg.Limits.MaxTopics {
		fail(realtime.Errorf(realtime.CodeResourceExhausted, "at most %d topics per window", s.cfg.Limits.MaxTopics))
		return
	}
	gen := s.topics.nextGen()
	cancel := s.h.backend.Topics.Subscribe(names, func(ev realtime.TopicEvent) { s.topics.push(id, gen, ev) })
	s.topics.install(id, gen, names, cancel)
	s.control = append(s.control, &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_TopicsSubscribed{
		TopicsSubscribed: &kladosv1.TopicsSubscribed{SubId: id},
	}})
}

func (q *topicQueue) nextGen() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.gen++
	return q.gen
}

func (q *topicQueue) countExcept(id uint32) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for sid, sub := range q.subs {
		if sid != id {
			n += len(sub.names)
		}
	}
	return n
}

// install makes gen the live generation of id. Callbacks of an older
// generation are dropped from here on; during the swap an event on a topic in
// both sets can arrive twice, which consumers of hint payloads tolerate.
func (q *topicQueue) install(id uint32, gen uint64, names []string, cancel func()) {
	q.mu.Lock()
	sub := q.subs[id]
	var old func()
	if sub == nil {
		sub = &topicSub{}
		q.subs[id] = sub
	} else {
		old = sub.cancel
		kept := sub.events[:0]
		for _, ev := range sub.events {
			if _, ok := slices.BinarySearch(names, ev.Name); ok && !sub.overflow {
				kept = append(kept, ev)
				continue
			}
			size := len(ev.Name) + len(ev.Payload) + topicEventOverhead
			sub.bytes -= size
			q.bytes -= size
		}
		sub.events = kept
	}
	sub.names, sub.gen, sub.cancel = names, gen, cancel
	sub.overflow, sub.notified = false, false
	q.mu.Unlock()
	if old != nil {
		old()
	}
}

func (q *topicQueue) push(id uint32, gen uint64, ev realtime.TopicEvent) {
	q.mu.Lock()
	sub := q.subs[id]
	if sub == nil || gen < sub.gen || sub.overflow {
		q.mu.Unlock()
		return
	}
	size := len(ev.Name) + len(ev.Payload) + topicEventOverhead
	if q.bytes+size > q.limit {
		sub.overflow = true
		q.bytes -= sub.bytes
		sub.events, sub.bytes = nil, 0
	} else {
		sub.events = append(sub.events, ev)
		sub.bytes += size
		q.bytes += size
	}
	q.mu.Unlock()
	q.poke()
}

func (q *topicQueue) remove(id uint32) {
	q.mu.Lock()
	sub := q.subs[id]
	if sub != nil {
		delete(q.subs, id)
		q.bytes -= sub.bytes
	}
	q.mu.Unlock()
	if sub != nil && sub.cancel != nil {
		sub.cancel()
	}
}

func (q *topicQueue) closeAll() {
	q.mu.Lock()
	ids := slices.Collect(maps.Keys(q.subs))
	q.mu.Unlock()
	for _, id := range ids {
		q.remove(id)
	}
}

// take removes up to maxBytes of queued events for id, reporting an overflow
// the client has not been told about yet.
func (q *topicQueue) take(id uint32, maxBytes int) (events []realtime.TopicEvent, overflowed bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	sub := q.subs[id]
	if sub == nil {
		return nil, false
	}
	if sub.overflow && !sub.notified {
		sub.notified = true
		return nil, true
	}
	n, bytes := 0, 0
	for n < len(sub.events) {
		size := len(sub.events[n].Name) + len(sub.events[n].Payload) + topicEventOverhead
		if n > 0 && bytes+size > maxBytes {
			break
		}
		bytes += size
		n++
	}
	events = sub.events[:n:n]
	sub.events = sub.events[n:]
	sub.bytes -= bytes
	q.bytes -= bytes
	return events, false
}

// putBack returns events take handed out that could not be sent.
func (q *topicQueue) putBack(id uint32, events []realtime.TopicEvent) {
	q.mu.Lock()
	defer q.mu.Unlock()
	sub := q.subs[id]
	if sub == nil || sub.overflow {
		return
	}
	bytes := 0
	for _, ev := range events {
		bytes += len(ev.Name) + len(ev.Payload) + topicEventOverhead
	}
	sub.events = append(slices.Clone(events), sub.events...)
	sub.bytes += bytes
	q.bytes += bytes
}

func (q *topicQueue) ids() []uint32 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Sorted(maps.Keys(q.subs))
}

func (s *session) flushTopics() (blocked bool, err error) {
	for _, id := range s.topics.ids() {
		for {
			events, overflowed := s.topics.take(id, topicBatchBytes)
			if overflowed {
				err := s.sendControl(&kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_TopicOverflow{TopicOverflow: &kladosv1.TopicOverflow{SubId: id}}})
				if err != nil {
					return false, err
				}
				break
			}
			if len(events) == 0 {
				break
			}
			out := &kladosv1.TopicEvents{SubId: id, Events: make([]*kladosv1.TopicEvent, len(events))}
			for i, ev := range events {
				out.Events[i] = &kladosv1.TopicEvent{Name: ev.Name, PayloadJson: ev.Payload}
			}
			sent, err := s.sendData(&kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_TopicEvents{TopicEvents: out}})
			if err != nil {
				return false, err
			}
			if !sent {
				s.topics.putBack(id, events)
				return true, nil
			}
		}
	}
	return false, nil
}
