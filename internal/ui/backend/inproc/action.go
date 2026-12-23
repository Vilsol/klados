package inproc

import (
	"context"

	"github.com/Vilsol/klados/internal/plugin"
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

func (b *Backend) PluginAccess(name string) plugin.PermissionSet {
	m, _, ok := b.plugin.ActivePlugin(name)
	if !ok {
		return plugin.PermissionSet{}
	}
	return plugin.NewPermissionSet(m.Permissions)
}

func (b *Backend) PanelText(ctx context.Context, req services.PanelTextRequest, fn func(string, error)) {
	type answer struct {
		text string
		err  error
	}
	once(ctx, b, func(context.Context) answer {
		text, err := b.plugin.PanelText(req)
		return answer{text, err}
	}, func(a answer) { fn(a.text, a.err) })
}
