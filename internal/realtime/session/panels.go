package session

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/util/validation"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

// FeaturePanels in Welcome.features: OpenPanel, UpdatePanelHost, ClosePanel and PanelState,
// with the versions of realtime.Panels.Versions next to it.
const FeaturePanels = "panels"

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
	req, err := s.panelRequest(m)
	if err != nil {
		fail(err)
		return
	}
	sub := &panelSub{id: id, plugin: m.GetPlugin(), dirty: true}
	sub.fresh.Store(true)
	panel, err := s.providePanel(req, func() { s.notes.markPanel(id, sub.fresh.Load()) })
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

// panelRequest checks what the Session can check itself: the fields every
// panel needs, and that the server produces the renderer's model major.
func (s *session) panelRequest(m *kladosv1.OpenPanel) (realtime.PanelRequest, error) {
	if m.GetPlugin() == "" || m.GetSlot() == "" || m.GetTemplateId() == "" || m.GetContext() == "" {
		return realtime.PanelRequest{}, realtime.Errorf(realtime.CodeInvalidArgument, "a panel needs a plugin, slot, template id and context")
	}
	model := m.GetCaps().GetModel()
	major, ok := modelMajor(model)
	if !ok {
		return realtime.PanelRequest{}, realtime.Errorf(realtime.CodeInvalidArgument, "caps.model %q is not a model version (model/1.N)", model)
	}
	var produced []string
	supported := false
	for _, v := range s.h.backend.Panels.Versions() {
		if m, ok := modelMajor(v); ok {
			produced = append(produced, v)
			supported = supported || m == major
		}
	}
	if !supported {
		return realtime.PanelRequest{}, realtime.Errorf(realtime.CodeInvalidArgument,
			"this window draws %s; this klados produces %s", model, strings.Join(produced, ", "))
	}
	missing := slices.Clone(m.GetCaps().GetMissing())
	if len(missing) > realtime.MaxPanelMissing || slices.ContainsFunc(missing, func(e string) bool { return len(e) > realtime.MaxPanelMissingLen }) {
		return realtime.PanelRequest{}, realtime.Errorf(realtime.CodeInvalidArgument, "caps.missing takes at most %d entries of %d bytes", realtime.MaxPanelMissing, realtime.MaxPanelMissingLen)
	}
	slices.Sort(missing)
	host, err := panelHost(m.GetHost())
	if err != nil {
		return realtime.PanelRequest{}, err
	}
	req := realtime.PanelRequest{
		Plugin:     m.GetPlugin(),
		Slot:       m.GetSlot(),
		TemplateID: m.GetTemplateId(),
		Context:    m.GetContext(),
		Params:     m.GetParamsJson(),
		Caps:       realtime.RendererCaps{Model: model, Missing: slices.Compact(missing)},
		Host:       host,
	}
	if t := m.GetTarget(); t != nil {
		req.Target = &realtime.PanelTarget{GVR: t.GetGvr(), Namespace: t.GetNamespace(), Name: t.GetName()}
	}
	return req, nil
}

// localeTag is the shape of a BCP 47 tag; what the tag means is the
// evaluator's business.
var localeTag = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8}){0,8}$`)

const defaultLocale = "en"

// panelHost checks a window's inputs and brings them into canonical form.
func panelHost(m *kladosv1.PanelHost) (realtime.PanelHost, error) {
	host := realtime.PanelHost{Locale: cmp.Or(m.GetLocale(), defaultLocale), Hidden: m.GetHidden()}
	if !localeTag.MatchString(host.Locale) {
		return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.locale is not a language tag")
	}
	if len(m.GetNamespaces()) > realtime.MaxPanelNamespaces {
		return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.namespaces takes at most %d namespaces", realtime.MaxPanelNamespaces)
	}
	for _, ns := range m.GetNamespaces() {
		if len(validation.IsDNS1123Label(ns)) > 0 {
			return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.namespaces holds a malformed name")
		}
	}
	host.Namespaces = slices.Compact(slices.Sorted(slices.Values(m.GetNamespaces())))
	return host, nil
}

func (s *session) updatePanelHost(m *kladosv1.UpdatePanelHost) {
	id := m.GetPanelId()
	p := s.panels[id]
	if p == nil {
		return
	}
	host, err := panelHost(m.GetHost())
	if err != nil {
		s.endPanel(id, err)
		return
	}
	p.dirty = true
	defer s.h.contain("panel update", func(error) { s.endPanel(id, errPanelPanicked) })
	p.panel.Update(host)
}

// modelMajor reads the major of "model/<major>.<minor>".
func modelMajor(v string) (int, bool) {
	rest, ok := strings.CutPrefix(v, "model/")
	if !ok {
		return 0, false
	}
	majorText, minorText, ok := strings.Cut(rest, ".")
	if !ok {
		return 0, false
	}
	major, err := strconv.Atoi(majorText)
	if err != nil || major < 1 {
		return 0, false
	}
	if minor, err := strconv.Atoi(minorText); err != nil || minor < 0 {
		return 0, false
	}
	return major, true
}

func (s *session) closePanel(id uint32) {
	if p := s.panels[id]; p != nil {
		delete(s.panels, id)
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
