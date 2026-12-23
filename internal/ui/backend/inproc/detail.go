package inproc

import (
	"context"
	"reflect"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
)

func (b *Backend) OpenPanel(ctx context.Context, req realtime.PanelRequest, fn func(realtime.PanelState)) backend.Panel {
	return b.panels.Open(ctx, req, fn)
}

func (b *Backend) WatchDetail(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Detail)) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		// Told by the Projector, so the descriptor changes with the cells; and
		// by discovery, from which a kind nobody described has its panels.
		defer b.rt.Columns.OnColumnsChanged(func(of string) {
			if of == ref.GVR {
				p.poke()
			}
		})()
		defer b.rt.Info.OnChange(func(changed string) {
			if changed == ref.Context {
				p.poke()
			}
		})()
		var (
			desc  *resource.Descriptor
			watch realtime.ObjectWatch
			err   error
			drop  = func() {}
		)
		defer func() { drop() }()
		p.poke()
		follow(ctx, b, p, func() backend.Detail {
			if now := shown(ref.GVR, b.rt.Descriptor(ref.GVR)); !reflect.DeepEqual(desc, now) {
				desc = now
				var cells []string
				for _, f := range desc.OverviewFields {
					cells = append(cells, backend.OverviewCell(f))
				}
				for _, a := range desc.Actions {
					if a.DisabledWhen != "" {
						cells = append(cells, backend.ActionCell(a))
					}
				}
				before := drop
				var release func()
				if watch, release, err = b.objects.Watch(b.ctx, ref, realtime.FidelityFull, cells); err == nil {
					end := watch.Subscribe(p.poke)
					drop = func() { end(); release() }
				} else {
					drop = func() {}
				}
				before()
			}
			out := backend.Detail{Descriptor: desc}
			if err != nil {
				out.Status = failed(err)
				return out
			}
			out.Record, out.Status = watch.Current()
			return out
		}, func(a, b backend.Detail) bool { return a == b }, fn)
	})
}
