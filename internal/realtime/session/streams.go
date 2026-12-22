package session

import (
	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

// streamBatch is how many events one ObjectEvents carries at most.
const streamBatch = 200

type streamSub struct {
	id     uint32
	stream realtime.ObjectStream
	dirty  bool
	// held is a batch taken from the stream that the credit did not let
	// out; it goes first next time, so nothing is lost.
	held *kladosv1.ObjectEvents
}

var eventTypes = map[string]kladosv1.ObjectEvent_Type{
	realtime.ObjectAdded:    kladosv1.ObjectEvent_TYPE_ADDED,
	realtime.ObjectModified: kladosv1.ObjectEvent_TYPE_MODIFIED,
	realtime.ObjectDeleted:  kladosv1.ObjectEvent_TYPE_DELETED,
}

func (s *session) watchObjects(m *kladosv1.WatchObjects) {
	id := m.GetStreamId()
	fail := func(err error) { s.subError(kladosv1.SubKind_SUB_KIND_OBJECT_STREAM, id, err) }
	if s.streams[id] != nil {
		s.unwatchObjects(id)
		fail(realtime.Errorf(realtime.CodeAlreadyExists, "object stream %d already exists", id))
		return
	}
	if len(s.streams) >= s.cfg.Limits.MaxObjectStreams {
		fail(realtime.Errorf(realtime.CodeResourceExhausted, "at most %d object streams per window", s.cfg.Limits.MaxObjectStreams))
		return
	}
	if s.h.backend.ObjectStreams == nil {
		fail(realtime.Errorf(realtime.CodeUnimplemented, "object streams are not available"))
		return
	}
	stream, err := s.h.backend.ObjectStreams.Open(s.ctx, m.GetPlugin(), realtime.SourceKey{
		Context:   m.GetContext(),
		GVR:       m.GetGvr(),
		Namespace: m.GetNamespace(),
	}, s.notes.mark(s.notes.streams, id))
	if err != nil {
		fail(err)
		return
	}
	s.streams[id] = &streamSub{id: id, stream: stream, dirty: true}
}

func (s *session) unwatchObjects(id uint32) {
	if sub := s.streams[id]; sub != nil {
		delete(s.streams, id)
		sub.stream.Close()
	}
}

func (s *session) flushStreams() (blocked bool, err error) {
	for _, id := range s.turn.order(classStreams, keys(s.streams)) {
		sub := s.streams[id]
		for sub.held != nil || sub.dirty {
			msg := sub.held
			if msg == nil {
				events, snapshotEnd, err := sub.stream.Next(streamBatch)
				if err != nil {
					s.unwatchObjects(id)
					s.subError(kladosv1.SubKind_SUB_KIND_OBJECT_STREAM, id, err)
					break
				}
				if len(events) == 0 && !snapshotEnd {
					sub.dirty = false
					break
				}
				msg = &kladosv1.ObjectEvents{StreamId: id, SnapshotEnd: snapshotEnd}
				for _, ev := range events {
					msg.Events = append(msg.Events, &kladosv1.ObjectEvent{
						Type: eventTypes[ev.Type], Uid: ev.UID, Namespace: ev.Namespace, Name: ev.Name, ObjectJson: ev.Object,
						Fidelity: objectFidelity(ev.Fidelity),
					})
				}
			}
			sent, err := s.sendData(&kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_ObjectEvents{ObjectEvents: msg}})
			if err != nil {
				return false, err
			}
			if !sent {
				sub.held = msg
				return true, nil
			}
			s.turn.sent(classStreams, id)
			sub.held = nil
		}
	}
	return false, nil
}
