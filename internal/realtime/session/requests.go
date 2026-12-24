package session

import (
	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

const (
	keysPerPage     = 1000
	objectPageBytes = 256 << 10
	defaultFacets   = 50
	maxFacets       = 1000
)

// request is a computed answer waiting for credit, sent as pages.
type request struct {
	viewID uint32
	pages  func() (msg *kladosv1.ServerMessage, last bool)
	next   *kladosv1.ServerMessage
	last   bool
}

func (s *session) startRequest(id, viewID uint32) (*viewSub, bool) {
	fail := func(err error) { s.subError(kladosv1.SubKind_SUB_KIND_REQUEST, id, err) }
	if s.requests[id] != nil {
		s.endRequest(id)
		fail(realtime.Errorf(realtime.CodeAlreadyExists, "request %d is already in flight", id))
		return nil, false
	}
	if len(s.requests) >= s.cfg.Limits.MaxInflightRequests {
		fail(realtime.Errorf(realtime.CodeResourceExhausted, "at most %d requests in flight", s.cfg.Limits.MaxInflightRequests))
		return nil, false
	}
	v := s.views[viewID]
	if v == nil {
		fail(realtime.Errorf(realtime.CodeNotFound, "view %d is not open", viewID))
		return nil, false
	}
	return v, true
}

func (s *session) endRequest(id uint32) { delete(s.requests, id) }

// endViewRequests ends viewID's requests, telling the client why when err is
// set.
func (s *session) endViewRequests(viewID uint32, err error) {
	for id, r := range s.requests {
		if r.viewID != viewID {
			continue
		}
		delete(s.requests, id)
		if err != nil {
			s.subError(kladosv1.SubKind_SUB_KIND_REQUEST, id, err)
		}
	}
}

func (s *session) resolveKeys(m *kladosv1.ResolveKeys) {
	id := m.GetRequestId()
	v, ok := s.startRequest(id, m.GetViewId())
	if !ok {
		return
	}
	if m.GetQueryRev() != v.rev {
		s.subError(kladosv1.SubKind_SUB_KIND_REQUEST, id, realtime.Errorf(realtime.CodeFailedPrecondition, "view %d is at query_rev %d", v.id, v.rev))
		return
	}
	maxKeys := s.cfg.Limits.MaxResolveKeys
	limit := int(m.GetLimit())
	if limit == 0 || limit > maxKeys {
		limit = maxKeys + 1
	}
	keys, total, version := v.view.Keys(int(m.GetOffset()), limit)
	if len(keys) > maxKeys {
		s.subError(kladosv1.SubKind_SUB_KIND_REQUEST, id, realtime.Errorf(realtime.CodeResourceExhausted, "at most %d keys per request", maxKeys))
		return
	}
	s.requests[id] = &request{viewID: v.id, pages: func() (*kladosv1.ServerMessage, bool) {
		n := min(len(keys), keysPerPage)
		page := &kladosv1.KeysPage{RequestId: id, ViewVersion: version, Total: uint32(total), Keys: make([]*kladosv1.ObjectKey, n)}
		for i, k := range keys[:n] {
			page.Keys[i] = &kladosv1.ObjectKey{Uid: k.UID, Namespace: k.Namespace, Name: k.Name}
		}
		keys = keys[n:]
		page.Last = len(keys) == 0
		return &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_KeysPage{KeysPage: page}}, page.Last
	}}
}

func (s *session) fetchObjects(m *kladosv1.FetchObjects) {
	id := m.GetRequestId()
	v, ok := s.startRequest(id, m.GetViewId())
	if !ok {
		return
	}
	if len(m.GetRowIds()) > s.cfg.Limits.MaxFetchObjects {
		s.subError(kladosv1.SubKind_SUB_KIND_REQUEST, id, realtime.Errorf(realtime.CodeResourceExhausted, "at most %d objects per request", s.cfg.Limits.MaxFetchObjects))
		return
	}
	type wanted struct {
		rowID uint32
		uid   string
	}
	rows := make([]wanted, len(m.GetRowIds()))
	for i, rowID := range m.GetRowIds() {
		rows[i] = wanted{rowID: rowID, uid: v.held[rowID].uid}
	}
	view := v.view
	s.requests[id] = &request{viewID: v.id, pages: func() (*kladosv1.ServerMessage, bool) {
		page := &kladosv1.ObjectsPage{RequestId: id}
		bytes := 0
		for len(rows) > 0 && (len(page.Objects) == 0 || bytes < objectPageBytes) {
			row := rows[0]
			rows = rows[1:]
			obj := &kladosv1.FetchedObject{RowId: row.rowID, Uid: row.uid, Unavailable: true}
			if rec := view.Get(row.uid); row.uid != "" && rec != nil && !rec.Object.None() {
				obj.Version, obj.ResourceVersion, obj.ObjectJson, obj.Unavailable = rec.Version, rec.ResourceVersion, rec.Object.JSON(), false
				obj.Fidelity = objectFidelity(rec.Fidelity())
				bytes += len(obj.ObjectJson)
			}
			page.Objects = append(page.Objects, obj)
		}
		page.Last = len(rows) == 0
		return &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_ObjectsPage{ObjectsPage: page}}, page.Last
	}}
}

func (s *session) getFacets(m *kladosv1.GetFacets) {
	id := m.GetRequestId()
	v, ok := s.startRequest(id, m.GetViewId())
	if !ok {
		return
	}
	reqs := make([]realtime.FacetRequest, len(m.GetFacets()))
	for i, f := range m.GetFacets() {
		limit := int(f.GetLimit())
		if limit == 0 {
			limit = defaultFacets
		}
		reqs[i] = realtime.FacetRequest{Kind: realtime.FacetKind(f.GetKind()), Key: f.GetKey(), Prefix: f.GetPrefix(), Limit: min(limit, maxFacets)}
	}
	results := v.view.Facets(reqs)
	out := &kladosv1.Facets{RequestId: id, Last: true, Results: make([]*kladosv1.FacetResult, len(results))}
	for i, r := range results {
		res := &kladosv1.FacetResult{Kind: kladosv1.FacetRequest_Kind(r.Kind), Key: r.Key, Truncated: r.Truncated, Rows: uint32(r.Rows)}
		if r.Rest != (realtime.FacetRest{}) {
			res.Rest = &kladosv1.FacetRest{Pending: uint32(r.Rest.Pending), Unavailable: uint32(r.Rest.Unavailable), Error: uint32(r.Rest.Error), Other: uint32(r.Rest.Other)}
		}
		for _, fv := range r.Values {
			res.Values = append(res.Values, &kladosv1.FacetValue{Value: fv.Value, Count: uint32(fv.Count)})
		}
		out.Results[i] = res
	}
	msg := &kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_Facets{Facets: out}}
	s.requests[id] = &request{viewID: v.id, pages: func() (*kladosv1.ServerMessage, bool) { return msg, true }}
}

func (s *session) flushRequests() (blocked bool, err error) {
	for _, id := range s.turn.order(classRequests, keys(s.requests)) {
		r := s.requests[id]
		for {
			if r.next == nil {
				r.next, r.last = r.pages()
			}
			sent, err := s.sendData(r.next)
			if err != nil || !sent {
				return !sent, err
			}
			s.turn.sent(classRequests, id)
			r.next = nil
			if r.last {
				delete(s.requests, id)
				break
			}
		}
	}
	return false, nil
}
