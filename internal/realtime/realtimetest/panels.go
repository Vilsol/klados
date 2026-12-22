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
// (task T11) until it exists: one panel per realtime.PanelRequest.ShareKey,
// shared by the windows that need it, as the manager shares evaluations. A
// panel starts LOADING with no model; Publish, Echo and End drive every panel
// of a PanelKey, whatever load and host they are for, and every change
// notifies every window holding one. It evaluates nothing.
type Panels struct {
	mu sync.Mutex
	// By ShareKey.
	panels   map[string]*scriptedPanel
	refuse   map[string]error
	versions []string
	onOpen   func()
	opens    int
	closes   int
	inputs   []realtime.PanelInput
}

type scriptedPanel struct {
	name string
	req  realtime.PanelRequest
	// How many states it had, for EchoModel.
	n     uint64
	state realtime.PanelState
	// The windows holding it, and whether each hides it.
	holders map[*panelHandle]bool
}

type panelHandle struct {
	p      *Panels
	req    realtime.PanelRequest
	panel  *scriptedPanel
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

// OnOpen has every Open call fn first, under the lock; nil clears it.
func (p *Panels) OnOpen(fn func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onOpen = fn
}

func (p *Panels) Open(_ context.Context, req realtime.PanelRequest, notify func()) (realtime.Panel, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.onOpen != nil {
		p.onOpen()
	}
	if err := p.refuse[req.Plugin]; err != nil {
		return nil, err
	}
	h := &panelHandle{p: p, req: req, notify: notify}
	h.join()
	p.opens++
	return h, nil
}

// join makes h hold the panel of its request. p.mu held.
func (h *panelHandle) join() {
	key := h.req.ShareKey()
	sp := h.p.panels[key]
	if sp == nil {
		sp = &scriptedPanel{name: PanelKey(h.req), req: h.req, n: 1, holders: map[*panelHandle]bool{},
			state: realtime.PanelState{Revision: realtime.NextVersion(), Status: realtime.PanelLoading}}
		h.p.panels[key] = sp
	}
	h.panel = sp
	sp.holders[h] = h.req.Host.Hidden
}

// leave lets go of h's panel. p.mu held.
func (h *panelHandle) leave() {
	delete(h.panel.holders, h)
	if key := h.panel.req.ShareKey(); len(h.panel.holders) == 0 && h.p.panels[key] == h.panel {
		delete(h.p.panels, key)
	}
}

func (h *panelHandle) Current() realtime.PanelState {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	return h.panel.state
}

func (h *panelHandle) Update(host realtime.PanelHost) {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	if h.closed {
		return
	}
	h.leave()
	h.req.Host = host
	h.join()
}

func (h *panelHandle) SetInput(in realtime.PanelInput) {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	h.p.inputs = append(h.p.inputs, in)
}

func (h *panelHandle) Close() {
	h.p.mu.Lock()
	defer h.p.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	h.p.closes++
	h.leave()
}

// update changes the state of the panels of key under the lock, naming the
// new one, and notifies their holders after it; false when nobody holds one.
func (p *Panels) update(key string, fn func(sp *scriptedPanel)) bool {
	p.mu.Lock()
	var notify []func()
	for _, sp := range p.panels {
		if sp.name != key {
			continue
		}
		sp.n++
		fn(sp)
		sp.state.Revision = realtime.NextVersion()
		for h := range sp.holders {
			notify = append(notify, h.notify)
		}
	}
	p.mu.Unlock()
	for _, fn := range notify {
		fn()
	}
	return len(notify) > 0
}

// Publish sets key's state, about the same object; false when no window
// holds it.
func (p *Panels) Publish(key string, status realtime.PanelStatus, message string, model []byte) bool {
	return p.update(key, func(sp *scriptedPanel) {
		sp.state = realtime.PanelState{Status: status, Message: message, Model: model, TargetUID: sp.state.TargetUID}
	})
}

// Echo publishes key LIVE with EchoModel of how many states it had: "#2" is
// the first after LOADING.
func (p *Panels) Echo(key string) bool {
	return p.update(key, func(sp *scriptedPanel) {
		sp.state = realtime.PanelState{Status: realtime.PanelLive, Model: EchoModel(sp.req, sp.n), TargetUID: sp.state.TargetUID}
	})
}

// SetTarget makes key's state be about the object with uid, as when it is
// created or created again.
func (p *Panels) SetTarget(key, uid string) bool {
	return p.update(key, func(sp *scriptedPanel) { sp.state.TargetUID = uid })
}

// End ends key with err, as the gate does when its context goes away.
func (p *Panels) End(key string, err error) bool {
	return p.update(key, func(sp *scriptedPanel) { sp.state = realtime.PanelState{Ended: err} })
}

// Requests are the requests of the panels of key some window holds, one per
// evaluation.
func (p *Panels) Requests(key string) []realtime.PanelRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []realtime.PanelRequest
	for _, sp := range p.panels {
		if sp.name == key {
			out = append(out, sp.req)
		}
	}
	return out
}

// Holders is how many windows hold a panel of key.
func (p *Panels) Holders(key string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, sp := range p.panels {
		if sp.name == key {
			n += len(sp.holders)
		}
	}
	return n
}

// Hidden reports whether every window holding a panel of key hides it, as
// the manager decides whether it ticks.
func (p *Panels) Hidden(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, sp := range p.panels {
		if sp.name == key {
			for _, hidden := range sp.holders {
				if !hidden {
					return false
				}
			}
		}
	}
	return true
}

// Inputs are what the windows have put into forms, in order.
func (p *Panels) Inputs() []realtime.PanelInput {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.inputs)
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
	for _, sp := range p.panels {
		keys = append(keys, sp.name)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}
