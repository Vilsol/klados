package inproc

import (
	"context"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
)

func (b *Backend) FindKinds(ctx context.Context, id cluster.ContextID, names []backend.KindName, fn func(map[backend.KindName]backend.Found, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) (map[backend.KindName]backend.Found, error) {
		return backend.FindKinds(b.resource.For(ctx), id, names)
	}, fn)
}

func (b *Backend) Try(ctx context.Context, id cluster.ContextID, m backend.Manifest, fn func(backend.Trial, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) (backend.Trial, error) {
		return backend.TryManifest(b.resource.For(ctx), id, m)
	}, fn)
}

func (b *Backend) Send(ctx context.Context, id cluster.ContextID, m backend.Manifest, ticket string, fn func(backend.Kept, error)) {
	type answer struct {
		kept backend.Kept
		err  error
	}
	once(ctx, b, func(ctx context.Context) answer {
		kept, err := backend.SendManifest(b.resource.For(ctx), string(id), m, ticket)
		return answer{kept, err}
	}, func(a answer) { fn(a.kept, a.err) })
}

func (b *Backend) Templates(ctx context.Context, id cluster.ContextID, kind backend.Kind, fn func([]resource.Template, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) ([]resource.Template, error) {
		return b.resource.For(ctx).GetTemplates(id, kind.GVR)
	}, fn)
}

func (b *Backend) Schema(ctx context.Context, id cluster.ContextID, kind backend.Kind, fn func(map[string]any, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) (map[string]any, error) {
		return b.schema.For(ctx).GetSchema(id, kind.GVR, kind.Kind)
	}, fn)
}
