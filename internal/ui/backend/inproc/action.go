package inproc

import (
	"context"

	"github.com/Vilsol/klados/internal/services"
)

// clientName is what the log of klados calls this window.
const clientName = "native client"

func (b *Backend) RunAction(ctx context.Context, req services.ActionRequest, fn func(services.ActionResult)) {
	req.Client = clientName
	once(ctx, b, func(ctx context.Context) services.ActionResult { return b.plugin.RunAction(ctx, req) }, fn)
}

func (b *Backend) PreviewAction(ctx context.Context, req services.ActionRequest, fn func(services.ActionResult)) {
	req.Client = clientName
	once(ctx, b, func(ctx context.Context) services.ActionResult { return b.plugin.PreviewAction(ctx, req) }, fn)
}
