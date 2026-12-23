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
	b.text(ctx, func(context.Context) (string, error) { return b.plugin.PanelText(req) }, fn)
}

func (b *Backend) RevealSecret(ctx context.Context, req services.SecretRequest, fn func(string, error)) {
	req.Client = clientName
	b.text(ctx, func(ctx context.Context) (string, error) { return b.plugin.RevealSecret(ctx, req) }, fn)
}

func (b *Backend) text(ctx context.Context, read func(context.Context) (string, error), fn func(string, error)) {
	type answer struct {
		text string
		err  error
	}
	once(ctx, b, func(ctx context.Context) answer {
		text, err := read(ctx)
		return answer{text, err}
	}, func(a answer) { fn(a.text, a.err) })
}
