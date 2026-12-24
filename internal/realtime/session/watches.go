package session

import (
	"slices"

	"github.com/Vilsol/slox"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

type watchSub struct {
	id            uint32
	includeObject bool
	cells         []string
	redacted      []string
	watch         realtime.ObjectWatch
	release       func()
	cancel        func()
	dirty         bool

	sentAny     bool
	lastUID     string
	lastVersion uint64
	// The newest column set of the Record's kind when it was sent.
	lastCols   *realtime.ColumnSet
	lastStatus realtime.Status
}

func (s *session) watchObject(m *kladosv1.WatchObject) {
	id := m.GetWatchId()
	fail := func(err error) { s.subError(kladosv1.SubKind_SUB_KIND_OBJECT_WATCH, id, err) }
	if s.watches[id] != nil {
		s.unwatch(id)
		fail(realtime.Errorf(realtime.CodeAlreadyExists, "watch %d already exists", id))
		return
	}
	if len(s.watches) >= s.cfg.Limits.MaxObjectWatches {
		fail(realtime.Errorf(realtime.CodeResourceExhausted, "at most %d object watches per window", s.cfg.Limits.MaxObjectWatches))
		return
	}
	if s.h.backend.Objects == nil {
		fail(realtime.Errorf(realtime.CodeUnimplemented, "object watches are not available"))
		return
	}
	need := realtime.FidelityNone
	if m.GetIncludeObject() {
		need = realtime.FidelityFull
	}
	ctx := s.ctx
	if s.h.dbg {
		ctx = slox.With(s.ctx, "session", s.id, "watch", id)
	}
	watch, release, err := s.h.backend.Objects.Watch(ctx, realtime.ObjectRef{
		Context:   m.GetContext(),
		GVR:       m.GetGvr(),
		Namespace: m.GetNamespace(),
		Name:      m.GetName(),
	}, need, m.GetCellIds())
	if err != nil {
		fail(err)
		return
	}
	s.watches[id] = &watchSub{
		id:            id,
		includeObject: m.GetIncludeObject(),
		redacted:      realtime.Redacted(m.GetGvr()),
		cells:         slices.Clone(m.GetCellIds()),
		watch:         watch,
		release:       release,
		cancel:        watch.Subscribe(s.notes.mark(s.notes.watches, id)),
		dirty:         true,
	}
}

func (s *session) unwatch(id uint32) {
	w := s.watches[id]
	if w == nil {
		return
	}
	delete(s.watches, id)
	w.cancel()
	w.release()
}

func (s *session) flushWatches() (blocked bool, err error) {
	for _, id := range s.turn.order(classWatches, keys(s.watches)) {
		w := s.watches[id]
		if !w.dirty {
			continue
		}
		rec, st := w.watch.Current()
		uid, version := "", uint64(0)
		var cols *realtime.ColumnSet
		if rec != nil {
			uid, version, cols = rec.UID, rec.Version, rec.Columns.Latest()
		}
		if w.sentAny && uid == w.lastUID && version == w.lastVersion && (rec == nil || !outdated(rec, w.lastCols, cols, w.cells)) && st.State == w.lastStatus.State && st.Message == w.lastStatus.Message {
			w.dirty = false
			continue
		}
		state := &kladosv1.ObjectState{WatchId: id, State: kladosv1.SourceState(st.State), Message: st.Message}
		if rec != nil {
			state.Exists = true
			state.Uid = rec.UID
			state.ResourceVersion = rec.ResourceVersion
			state.Version = rec.Version
			state.Cells = toCells(rec, cols, w.cells)
			if w.includeObject {
				state.ObjectJson = rec.Object.JSON()
				state.ObjectUnavailable = rec.Object.None()
				state.Fidelity = objectFidelity(rec.Fidelity())
				if !rec.Object.None() {
					state.RedactedFields = w.redacted
				}
			}
		}
		sent, err := s.sendData(&kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_ObjectState{ObjectState: state}})
		if err != nil || !sent {
			return !sent, err
		}
		s.turn.sent(classWatches, id)
		w.dirty, w.sentAny, w.lastUID, w.lastVersion, w.lastCols, w.lastStatus = false, true, uid, version, cols, st
	}
	return false, nil
}

func objectFidelity(f realtime.Fidelity) kladosv1.ObjectFidelity {
	switch f {
	case realtime.FidelityFull:
		return kladosv1.ObjectFidelity_OBJECT_FIDELITY_FULL
	case realtime.FidelityMetadata:
		return kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA
	}
	return kladosv1.ObjectFidelity_OBJECT_FIDELITY_NONE
}
