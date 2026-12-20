package realtimetest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Vilsol/klados/internal/realtime"
)

// Panels is a scripted realtime.Panels, the stand-in for the panel manager
// (task T11) until it exists: one panel per request key, shared by every
// window that opens it, as the manager shares evaluations. A panel starts
// LOADING with no model; Publish, Echo and End drive it, and every change
// notifies every window holding it. It evaluates nothing.
type Panels struct {
	mu       sync.Mutex
	panels   map[string]*scriptedPanel
	refuse   map[string]error
	versions []string
	opens    int
	closes   int
}

type scriptedPanel struct {
	req     realtime.PanelRequest
	state   realtime.PanelState
	holders map[*panelHandle]struct{}
}

type panelHandle struct {
	p      *Panels
	key    string
	notify func()
	closed bool
}

func NewPanels() *Panels {
	return &Panels{panels: map[string]*scriptedPanel{}, refuse: map[string]error{}, versions: []string{"model/1.0", "ui/1.0"}}
}

// PanelKey identifies the panel a request opens: plugin, slot, template,
// context and target.
func PanelKey(req realtime.PanelRequest) string {
	key := fmt.Sprintf("%s/%s/%s@%s", req.Plugin, req.Slot, req.TemplateID, req.Context)
	if t := req.Target; t != nil {
		key += "/" + strings.Join([]string{t.GVR, t.Namespace, t.Name}, "/")
	}
	return key
}

// EchoModel is a PanelModel (schemas/ui-model.v1.json) of one text block
// naming the request and n.
func EchoModel(req realtime.PanelRequest, n uint64) []byte {
	text := fmt.Sprintf("%s %s on %s", req.Plugin, req.TemplateID, req.Context)
	if t := req.Target; t != nil {
		text += fmt.Sprintf(" for %s %s/%s", t.GVR, t.Namespace, t.Name)
	}
	model, _ := json.Marshal(map[string]any{
		"model":    "model/1.0",
		"slot":     req.Slot,
		"template": req.TemplateID,
		"label":    req.TemplateID,
		"blocks":   []any{map[string]any{"t": "text", "k": "echo", "text": fmt.Sprintf("%s #%d", text, n)}},
	})
	return model
}

func (p *Panels) Versions() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.versions)
}

// SetVersions replaces what Versions reports.
func (p *Panels) SetVersions(v ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.versions = v
}

// Refuse makes Open fail with err for plugin; nil clears it.
func (p *Panels) Refuse(plugin string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		delete(p.refuse, plugin)
		return
	}
	p.refuse[plugin] = err
}

func (p *Panels) Open(_ context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.refuse[req.Plugin]; err != nil {
		return nil, err
	}
	key := PanelKey(req)
	sp := p.panels[key]
	if sp == nil {
		sp = &scriptedPanel{req: req, state: realtime.PanelState{Revision: 1, Status: realtime.PanelLoading}, holders: map[*panelHandle]struct{}{}}
		p.panels[key] = sp
	}
	h := &panelHandle{p: p, key: key, notify: notify}
	sp.holders[h] = struct{}{}
	p.opens++
	return h, nil
}

func (h *panelHandle) Current() realtime.PanelState {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	if sp := h.p.panels[h.key]; sp != nil {
		return sp.state
	}
	return realtime.PanelState{}
}

func (h *panelHandle) Close() {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	h.p.closes++
	sp := h.p.panels[h.key]
	if sp == nil {
		return
	}
	delete(sp.holders, h)
	if len(sp.holders) == 0 {
		delete(h.p.panels, h.key)
	}
}

// update changes key's state under the lock and notifies its holders after
// it; false when nobody holds the panel.
func (p *Panels) update(key string, fn func(sp *scriptedPanel)) bool {
	p.mu.Lock()
	sp := p.panels[key]
	if sp == nil {
		p.mu.Unlock()
		return false
	}
	fn(sp)
	var notify []func()
	for h := range sp.holders {
		notify = append(notify, h.notify)
	}
	p.mu.Unlock()
	for _, fn := range notify {
		fn()
	}
	return true
}

// Publish sets key's state and bumps its revision; false when no window
// holds it.
func (p *Panels) Publish(key string, status realtime.PanelStatus, message string, model []byte) bool {
	return p.update(key, func(sp *scriptedPanel) {
		sp.state = realtime.PanelState{Revision: sp.state.Revision + 1, Status: status, Message: message, Model: model}
	})
}

// Echo publishes key LIVE with EchoModel of its next revision.
func (p *Panels) Echo(key string) bool {
	return p.update(key, func(sp *scriptedPanel) {
		rev := sp.state.Revision + 1
		sp.state = realtime.PanelState{Revision: rev, Status: realtime.PanelLive, Model: EchoModel(sp.req, rev)}
	})
}

// End ends key with err, as the gate does when its context goes away.
func (p *Panels) End(key string, err error) bool {
	return p.update(key, func(sp *scriptedPanel) { sp.state = realtime.PanelState{Ended: err} })
}

// State is key's current state, and whether any window holds it.
func (p *Panels) State(key string) (realtime.PanelState, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	sp := p.panels[key]
	if sp == nil {
		return realtime.PanelState{}, false
	}
	return sp.state, true
}

// Holders is how many windows hold key.
func (p *Panels) Holders(key string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if sp := p.panels[key]; sp != nil {
		return len(sp.holders)
	}
	return 0
}

// Counts are the Opens that succeeded and the Closes, over the fake's life.
func (p *Panels) Counts() (opens, closes int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opens, p.closes
}

// Keys are the panels some window holds, sorted.
func (p *Panels) Keys() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	keys := make([]string, 0, len(p.panels))
	for k := range p.panels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
