package inproc

import (
	"context"
	"errors"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
)

func (b *Backend) BrowseVolume(ctx context.Context, claim realtime.ObjectRef, with config.VolumeBrowserConfig, instead string, fn func(backend.VolumePod, error)) {
	type answer struct {
		pod backend.VolumePod
		err error
	}
	once(ctx, b, func(ctx context.Context) answer {
		volumes, req := b.volumes.For(ctx), services.SpawnRequestDTO{ContextName: claim.Context, Namespace: claim.Namespace, PVCName: claim.Name, Overrides: overrides(with)}
		var made services.SpawnResult
		var err error
		if instead == "" {
			made, err = volumes.Spawn(req)
		} else {
			made, err = volumes.Replace(instead, req)
		}
		if there, ok := errors.AsType[*services.CollisionError](err); ok {
			made, err = services.SpawnResult{ID: there.ExistingID, Namespace: claim.Namespace, PodName: there.ExistingPodName}, nil
		}
		return answer{backend.VolumePod{ID: made.ID, Ref: realtime.ObjectRef{Context: claim.Context, GVR: "core.v1.pods", Namespace: made.Namespace, Name: made.PodName}}, err}
	}, func(a answer) { fn(a.pod, a.err) })
}

func overrides(with config.VolumeBrowserConfig) *services.SpawnOverridesDTO {
	o := &services.SpawnOverridesDTO{ReadOnly: with.ReadOnly, ActiveDeadlineSeconds: with.ActiveDeadlineSeconds, Resources: with.Resources, NodeSelector: with.NodeSelector, Tolerations: with.Tolerations}
	if with.Image != "" {
		o.Image = &with.Image
	}
	if with.MountPath != "" {
		o.MountPath = &with.MountPath
	}
	return o
}

func (b *Backend) LeaveVolume(ctx context.Context, id string, fn func(error)) {
	once(ctx, b, func(ctx context.Context) error { return b.volumes.For(ctx).Stop(id) }, fn)
}

func (b *Backend) Leftovers(ctx context.Context, id cluster.ContextID, fn func([]services.OrphanPodDTO, error)) {
	type answer struct {
		pods []services.OrphanPodDTO
		err  error
	}
	once(ctx, b, func(ctx context.Context) answer {
		pods, err := b.volumes.For(ctx).TriggerOrphanScan(string(id))
		return answer{pods, err}
	}, func(a answer) { fn(a.pods, a.err) })
}

func (b *Backend) DeleteLeftovers(ctx context.Context, id cluster.ContextID, asked []string, fn func(error)) {
	once(ctx, b, func(ctx context.Context) error { return b.volumes.For(ctx).CleanupOrphans(string(id), asked) }, fn)
}
