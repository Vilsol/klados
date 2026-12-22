package services

import (
	"context"

	"github.com/Vilsol/klados/internal/cluster"
)

// Serve is the one way in for what a user asks of a cluster, for the RPC
// layer and for a frontend in the same process alike: it checks r.Context,
// refuses a write (r.Write names it, "deleting a resource") on a read-only
// cluster, and has cluster.Manager.Serve run fn, which answers at once when
// the cluster is down or goes down. The refusals are an *UnknownContextError,
// a *ReadOnlyError and a *cluster.UnavailableError; an
// *cluster.UncertainWriteError says that the write may take effect.
//
// A service method that writes calls it by itself (readonly.go), so a frontend
// calls it for its reads only.
//
// fn gets the context's id and must use the context it is given for its
// calls: the gate refuses a write of any other. It may outlive Serve.
func (a *AppService) Serve(ctx context.Context, r cluster.Request, fn func(ctx context.Context, id string) error) error {
	_, err := Ask(ctx, a, r, func(ctx context.Context, id string) (struct{}, error) { return struct{}{}, fn(ctx, id) })
	return err
}

// Ask is AppService.Serve for something with a result: fn's, or the zero
// value when it was refused or answered early.
func Ask[T any](ctx context.Context, a *AppService, r cluster.Request, fn func(ctx context.Context, id string) (T, error)) (T, error) {
	id, err := a.Admit(r.Context, r.Write)
	if err != nil {
		var none T
		return none, err
	}
	if a == nil || a.clusterMgr == nil {
		return fn(ctx, id)
	}
	r.Context = id
	return cluster.Ask(ctx, a.clusterMgr, r, func(ctx context.Context) (T, error) {
		if r.Write != "" {
			ctx = a.writing(ctx, id, r.Write)
		}
		v, err := fn(ctx, id)
		return v, plainRefusal(err)
	})
}

// Admit is Serve's part that does not concern the state of the cluster: the
// id that ref stands for, if write (empty for a read) may be done there. An
// empty ref passes; it means none, or all, to those who accept it.
func (a *AppService) Admit(ref, write string) (id string, err error) {
	if ref != "" {
		var ok bool
		if id, ok = a.ContextID(ref); !ok {
			return "", &UnknownContextError{Ref: ref}
		}
	}
	if write != "" {
		if err := a.CheckWritable(id, write); err != nil {
			return "", err
		}
	}
	return id, nil
}
