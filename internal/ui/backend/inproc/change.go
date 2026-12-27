package inproc

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
)

func (b *Backend) AllowsWrites() bool { return b.writes }

func (b *Backend) ReadOnly(id cluster.ContextID) bool { return b.app.ReadOnly(string(id)) }

func (b *Backend) Refused(id cluster.ContextID, action, gvr string, objects ...services.ObjectName) string {
	return b.app.RefusalNow(string(id), action, gvr, objects...)
}

func (b *Backend) AskRefused(ctx context.Context, id cluster.ContextID, action, gvr string, object services.ObjectName, fn func(string)) {
	once(ctx, b, func(ctx context.Context) string {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		return b.app.Refusal(ctx, string(id), action, gvr, object)
	}, fn)
}

func (b *Backend) RefusedSome(id cluster.ContextID, action, gvr string, objects ...services.ObjectName) string {
	return b.app.RefusalOfSomeNow(string(id), action, gvr, objects...)
}

func (b *Backend) WatchRights(ctx context.Context, id cluster.ContextID, fn func()) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		defer b.hub.On("cluster:"+string(id)+":permissions", func([]byte) { p.poke() })()
		follow(ctx, b, p, func() struct{} { return struct{}{} }, func(_, _ struct{}) bool { return false }, func(struct{}) { fn() })
	})
}

func (b *Backend) Dependents(ctx context.Context, id cluster.ContextID, gvr string, targets []services.BulkTarget, fn func([]services.Dependents, error)) {
	targets = slices.Clone(targets)
	read(ctx, b, string(id), func(ctx context.Context, id string) ([]services.Dependents, error) {
		return b.bulk.Dependents(ctx, id, gvr, targets)
	}, fn)
}

func (b *Backend) Revisions(ctx context.Context, ref realtime.ObjectRef, fn func([]services.RolloutRevision, error)) {
	read(ctx, b, ref.Context, func(ctx context.Context, id string) ([]services.RolloutRevision, error) {
		return b.resource.For(ctx).GetRolloutHistory(id, ref.GVR, ref.Namespace, ref.Name)
	}, fn)
}

func (b *Backend) Change(ctx context.Context, op services.BulkOp, req services.BulkRequest, progress func([]services.BulkResult), done func([]services.BulkResult, error)) (stop func()) {
	req.Targets = slices.Clone(req.Targets)
	// Nothing more begins once stop has returned.
	var stopped atomic.Bool
	var running atomic.Pointer[context.CancelFunc]
	stop = func() {
		stopped.Store(true)
		if cancel := running.Load(); cancel != nil {
			(*cancel)()
		}
	}
	soFar := newest[[]services.BulkResult]{b: b, ctx: ctx, fn: progress}
	var mu sync.Mutex
	var ended []services.BulkResult
	req.Each = func(r services.BulkResult) {
		mu.Lock()
		defer mu.Unlock()
		ended = append(ended, r)
		soFar.give(ended[:len(ended):len(ended)])
	}
	type answer struct {
		results []services.BulkResult
		err     error
	}
	once(ctx, b, func(ctx context.Context) answer {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if running.Store(&cancel); stopped.Load() {
			cancel()
		}
		results, err := b.bulk.Run(ctx, op, req)
		return answer{results, err}
	}, func(a answer) { done(a.results, a.err) })
	return stop
}
