package panel

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync/atomic"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/realtime"
)

// Local shows panels in a window of this process, the native client's: what
// the Session is for a window in a browser. It opens them through the same gate
// (server.Deps.Panels), so both share evaluations.
//
// It keeps the rules of internal/ui/backend. Call its methods on the UI
// goroutine: none waits. The functions given to it run there too, later, never
// inside the call. A panel ends with its ctx: once that was cancelled on the UI
// goroutine its function does not run again.
type Local struct {
	ctx    context.Context
	panels realtime.Panels
	post   func(fn func())
	open   map[*LocalPanel]struct{}
	closed bool // the UI goroutine only
}

// NewLocal returns a window's panels. post runs a function on the UI goroutine,
// soon, and may be called from any (backend.Post); ctx carries the logger.
func NewLocal(ctx context.Context, panels realtime.Panels, post func(fn func())) *Local {
	return &Local{ctx: ctx, panels: panels, post: post, open: map[*LocalPanel]struct{}{}}
}

// Close closes every panel, also those whose ctx goes on; no function runs
// after it. Call it on the UI goroutine, or once that is gone.
func (l *Local) Close() {
	l.closed = true
	for p := range l.open {
		p.close()
	}
}

// LocalPanel is an open panel.
type LocalPanel struct {
	l      *Local
	plugin string
	ctx    context.Context
	fn     func(realtime.PanelState)
	posted atomic.Bool // an update is on its way to the UI goroutine

	// The UI goroutine only.
	panel realtime.Panel // nil once closed
	last  uint64
	stop  func() bool
}

// Open shows the panel of req until ctx ends: fn gets its state now, and again
// after every change, skipping those that the next one overtakes. A state with
// Ended set, a refusal included, is the last: open the panel again if the user
// asks for it. The state is shared: never modify it.
func (l *Local) Open(ctx context.Context, req realtime.PanelRequest, fn func(realtime.PanelState)) *LocalPanel {
	p := &LocalPanel{l: l, plugin: req.Plugin, ctx: ctx, fn: fn}
	if ctx.Err() != nil || l.closed {
		return p
	}
	err := p.guard("open", func() (err error) {
		p.panel, err = l.panels.Open(ctx, req, p.changed)
		return err
	})
	if err != nil {
		l.post(func() { p.give(realtime.PanelState{Ended: err}) })
		return p
	}
	l.open[p] = struct{}{}
	p.stop = context.AfterFunc(ctx, func() { l.post(p.close) })
	p.changed()
	return p
}

// SetHost replaces what the window contributes: its namespaces, its locale and
// whether it shows the panel now. A hidden panel is not evaluated.
func (p *LocalPanel) SetHost(host realtime.PanelHost) {
	p.ask(func() { p.panel.Update(host) })
}

func (p *LocalPanel) ask(fn func()) {
	if p.panel == nil || p.ctx.Err() != nil {
		return
	}
	if err := p.guard("update", func() error { fn(); return nil }); err != nil {
		p.close()
		p.l.post(func() { p.give(realtime.PanelState{Ended: err}) })
		return
	}
	p.changed()
}

// SetInput takes what the user has put into a form (realtime.Panel). The form's
// inputRev in a later model says that it is the answer.
func (p *LocalPanel) SetInput(in realtime.PanelInput) {
	p.ask(func() { p.panel.SetInput(in) })
}

// changed may run on any goroutine.
func (p *LocalPanel) changed() {
	if !p.posted.Swap(true) {
		p.l.post(p.update)
	}
}

func (p *LocalPanel) update() {
	p.posted.Store(false)
	if p.panel == nil || p.ctx.Err() != nil {
		return
	}
	var st realtime.PanelState
	if err := p.guard("state", func() error { st = p.panel.Current(); return nil }); err != nil {
		st = realtime.PanelState{Ended: err}
	}
	if st.Ended != nil {
		p.close()
	} else if st.Revision == p.last {
		return
	}
	p.last = st.Revision
	p.give(st)
}

func (p *LocalPanel) give(st realtime.PanelState) {
	if p.ctx.Err() == nil && !p.l.closed {
		p.fn(st)
	}
}

func (p *LocalPanel) close() {
	if p.panel == nil {
		return
	}
	panel := p.panel
	p.panel = nil
	p.stop()
	delete(p.l.open, p)
	_ = p.guard("close", func() error { panel.Close(); return nil })
}

// guard stops a panic of the provider at the panel, as the Session does.
func (p *LocalPanel) guard(what string, fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slox.Error(p.l.ctx, "plugin panel panicked", "in", what, "plugin", p.plugin, "panic", fmt.Sprintf("%T", r), "stack", string(debug.Stack()))
			err = errPanicked
		}
	}()
	return fn()
}
