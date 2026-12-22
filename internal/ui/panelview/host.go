package panelview

import (
	"context"

	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

type backendHost struct {
	ctx   context.Context
	b     backend.Backend
	off   func() string
	shown func() (services.ActionRequest, bool)
}

// NewHost is the ActionHost of a panel over the backend. ctx is that of the
// window, never of the screen the panel is on: a write that is cut off may take
// effect all the same, and the user is to be told what became of it. off and
// shown are those of ActionHost.
func NewHost(ctx context.Context, b backend.Backend, off func() string, shown func() (services.ActionRequest, bool)) ActionHost {
	return backendHost{ctx, b, off, shown}
}

func (h backendHost) Shown() (services.ActionRequest, bool) { return h.shown() }
func (h backendHost) Off() string                           { return h.off() }

func (h backendHost) Run(req services.ActionRequest, done func(services.ActionResult, error)) {
	h.b.RunAction(h.ctx, req, func(res services.ActionResult) { done(res, nil) })
}

func (h backendHost) Preview(req services.ActionRequest, done func(services.ActionResult, error)) {
	h.b.PreviewAction(h.ctx, req, func(res services.ActionResult) { done(res, nil) })
}
