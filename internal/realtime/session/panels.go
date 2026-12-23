package session

import (
	"maps"
	"math"
	"slices"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/util/json"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

// FeaturePanels in Welcome.features: OpenPanel, UpdatePanelHost, ClosePanel and
// PanelState, with the versions of realtime.Panels.Versions next to it.
const FeaturePanels = "panels"

// FeaturePanelInput in Welcome.features: UpdatePanelInput.
const FeaturePanelInput = "panel_input"

// panelSub is one OpenPanel of this Session. The Session keeps no model:
// it reads the panel's newest state when it may send, so a window out of
// credit costs the server nothing but the revision it last sent.
type panelSub struct {
	id     uint32
	plugin string
	panel  realtime.Panel
	dirty  bool
	// fresh holds until the window has been sent a state that is not
	// LOADING. While it holds, the panel's notifications flush at once
	// instead of at the next tick (docs/PLUGIN_UI.md 14.2.1: a cold tab is
	// then one evaluation, not one evaluation plus a tick). Read by notify
	// on the provider's goroutine.
	fresh   atomic.Bool
	sentAny bool
	lastRev uint64
}

// partInput is an input whose values are not all here yet. The client sends the
// parts one after another, so a Session has one at most.
type partInput struct {
	panel uint32
	data  []byte
}

func (s *session) openPanel(m *kladosv1.OpenPanel) {
	id := m.GetPanelId()
	fail := func(err error) { s.subError(kladosv1.SubKind_SUB_KIND_PANEL, id, err) }
	if s.panels[id] != nil {
		s.closePanel(id)
		fail(realtime.Errorf(realtime.CodeAlreadyExists, "panel %d is already open", id))
		return
	}
	if s.h.backend.Panels == nil {
		fail(realtime.Errorf(realtime.CodeUnimplemented, "plugin panels are not available"))
		return
	}
	if len(s.panels) >= s.cfg.Limits.MaxPanels {
		fail(realtime.Errorf(realtime.CodeResourceExhausted, "at most %d plugin panels per window", s.cfg.Limits.MaxPanels))
		return
	}
	n := 0
	for _, p := range s.panels {
		if p.plugin == m.GetPlugin() {
			n++
		}
	}
	if n >= s.cfg.Limits.MaxPanelsPerPlugin {
		fail(realtime.Errorf(realtime.CodeResourceExhausted, "at most %d panels of plugin %q per window", s.cfg.Limits.MaxPanelsPerPlugin, m.GetPlugin()))
		return
	}
	sub := &panelSub{id: id, plugin: m.GetPlugin(), dirty: true}
	sub.fresh.Store(true)
	panel, err := s.providePanel(panelRequest(m), func() { s.notes.markPanel(id, sub.fresh.Load()) })
	if err != nil {
		fail(err)
		return
	}
	sub.panel = panel
	s.panels[id] = sub
}

// The provider evaluates plugin templates over cluster data. A panic in it
// ends the panel it happened for; the window's others go on.

func (s *session) providePanel(req realtime.PanelRequest, notify func()) (panel realtime.Panel, err error) {
	defer s.h.contain("panel open", func(error) { panel, err = nil, errPanelPanicked })
	return s.h.backend.Panels.Open(s.ctx, req, notify)
}

func (s *session) panelState(p *panelSub) (st realtime.PanelState) {
	defer s.h.contain("panel state", func(error) { st = realtime.PanelState{Ended: errPanelPanicked} })
	return p.panel.Current()
}

// panelRequest is m as the gate takes it, which checks it.
func panelRequest(m *kladosv1.OpenPanel) realtime.PanelRequest {
	req := realtime.PanelRequest{
		Plugin:     m.GetPlugin(),
		Slot:       m.GetSlot(),
		TemplateID: m.GetTemplateId(),
		Context:    m.GetContext(),
		Params:     m.GetParamsJson(),
		Caps:       realtime.RendererCaps{Model: m.GetCaps().GetModel(), Missing: m.GetCaps().GetMissing()},
		Host:       panelHost(m.GetHost()),
	}
	if t := m.GetTarget(); t != nil {
		req.Target = &realtime.PanelTarget{GVR: t.GetGvr(), Namespace: t.GetNamespace(), Name: t.GetName()}
	}
	return req
}

func panelHost(m *kladosv1.PanelHost) realtime.PanelHost {
	host := realtime.PanelHost{Namespaces: m.GetNamespaces(), Locale: m.GetLocale(), Hidden: m.GetHidden(), Tabs: m.GetTabs()}
	for k, t := range m.GetTables() {
		if host.Tables == nil {
			host.Tables = map[string]realtime.PanelTable{}
		}
		host.Tables[k] = realtime.PanelTable{
			Offset: int(min(t.GetOffset(), math.MaxInt32)), Count: int(min(t.GetCount(), math.MaxInt32)), Sort: t.GetSort(), Search: t.GetSearch(), Again: t.GetAgain(), Expanded: t.GetExpanded(),
		}
	}
	return host
}

func (s *session) updatePanelHost(m *kladosv1.UpdatePanelHost) {
	id := m.GetPanelId()
	p := s.panels[id]
	if p == nil {
		return
	}
	p.dirty = true
	defer s.h.contain("panel update", func(error) { s.endPanel(id, errPanelPanicked) })
	p.panel.Update(panelHost(m.GetHost()))
}

func (s *session) updatePanelInput(m *kladosv1.UpdatePanelInput) {
	id := m.GetPanelId()
	p := s.panels[id]
	data := m.GetValuesJson()
	if part := s.part; part.panel == id {
		data = append(part.data, data...)
	}
	s.part = partInput{}
	switch {
	case p == nil:
		return
	case len(data) > realtime.MaxPanelInputBytes:
		s.endPanel(id, realtime.Errorf(realtime.CodeInvalidArgument, "a form's values are larger than %d MiB", realtime.MaxPanelInputBytes>>20))
		return
	case m.GetMore():
		s.part = partInput{panel: id, data: data}
		return
	}
	in := realtime.PanelInput{Form: m.GetForm(), Rev: m.GetInputRev()}
	if len(data) > 0 {
		// Not the decoder's error: it may quote a value.
		if err := json.Unmarshal(data, &in.Values); err != nil || in.Values == nil {
			s.endPanel(id, realtime.Errorf(realtime.CodeInvalidArgument, "a form's values are not a JSON object"))
			return
		}
	}
	p.dirty = true
	defer s.h.contain("panel input", func(error) { s.endPanel(id, errPanelPanicked) })
	p.panel.SetInput(in)
}

func (s *session) closePanel(id uint32) {
	if p := s.panels[id]; p != nil {
		delete(s.panels, id)
		if s.part.panel == id {
			s.part = partInput{}
		}
		defer s.h.contain("panel close", nil)
		p.panel.Close()
	}
}

// endPanel closes a panel that can no longer be served and queues why.
func (s *session) endPanel(id uint32, err error) {
	s.closePanel(id)
	s.subError(kladosv1.SubKind_SUB_KIND_PANEL, id, err)
}

// queuePanelEnds closes the dirty panels that ended and queues their
// SubErrors, whatever the credit: a panel whose context went away frees its
// evaluation at once, not when a slow window next acks.
func (s *session) queuePanelEnds() {
	for _, id := range slices.Sorted(maps.Keys(s.panels)) {
		p := s.panels[id]
		if !p.dirty {
			continue
		}
		if err := s.panelState(p).Ended; err != nil {
			s.endPanel(id, err)
		}
	}
}

// flushPanels sends the newest state of every dirty panel whose revision
// the window has not seen. blocked is true when the credit ran out; the
// panel stays dirty and its then newest state goes out after the next Ack.
func (s *session) flushPanels() (blocked bool, err error) {
	for _, id := range s.turn.order(classPanels, keys(s.panels)) {
		p := s.panels[id]
		if !p.dirty {
			continue
		}
		st := s.panelState(p)
		if st.Ended != nil {
			// Ended after queuePanelEnds; the flush sends the SubError last.
			s.endPanel(id, st.Ended)
			continue
		}
		if p.sentAny && st.Revision == p.lastRev {
			p.dirty = false
			continue
		}
		// Cleared before the send, so a change the window causes after
		// seeing this state is coalesced.
		settles := st.Status != realtime.PanelLoading && p.fresh.Swap(false)
		sent, err := s.sendData(&kladosv1.ServerMessage{Msg: &kladosv1.ServerMessage_PanelState{PanelState: &kladosv1.PanelState{
			PanelId:   id,
			Revision:  st.Revision,
			Status:    kladosv1.PanelStatus(st.Status),
			Message:   st.Message,
			ModelJson: st.Model,
			TargetUid: st.TargetUID,
		}}})
		if err != nil || !sent {
			if settles {
				p.fresh.Store(true)
			}
			return !sent, err
		}
		s.turn.sent(classPanels, id)
		p.dirty, p.sentAny, p.lastRev = false, true, st.Revision
	}
	return false, nil
}
