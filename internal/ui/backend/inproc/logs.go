package inproc

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/services"
)

func (b *Backend) ReadLog(ctx context.Context, pod logs.Pod, page logs.PageOptions, fn func(logs.Page, error)) {
	read(ctx, b, pod.Context, func(ctx context.Context, id string) (logs.Page, error) {
		pod.Context = id
		return b.app.LogStreamer().ReadPage(ctx, pod, page)
	}, fn)
}

// FollowLog is one read for as long as the log is followed, so that it ends like
// any other when the cluster goes down.
func (b *Backend) FollowLog(ctx context.Context, pod logs.Pod, opts logs.LogOptions, fn func(logs.Batch), ended func(error)) {
	read(ctx, b, pod.Context, func(ctx context.Context, id string) (struct{}, error) {
		pod.Context = id
		return struct{}{}, b.app.LogStreamer().Follow(ctx, pod, opts, func(fn func()) { b.deliver(ctx, fn) }, fn)
	}, func(_ struct{}, err error) { ended(err) })
}

func (b *Backend) SaveLog(ctx context.Context, id cluster.ContextID, of []logs.Whole, times bool, name string, choose func(ctx context.Context, name string) (string, error), told func(logs.Written), fn func(string, logs.Written, error)) {
	type answer struct {
		path string
		logs.Written
		err error
	}
	once(ctx, b, func(ctx context.Context) answer {
		path, err := choose(ctx, name)
		if err != nil || path == "" {
			return answer{err: err}
		}
		written, err := services.Ask(cluster.ReadsOnly(ctx), b.app, cluster.Request{Context: string(id)}, func(ctx context.Context, id string) (logs.Written, error) {
			of := slices.Clone(of)
			for i := range of {
				of[i].Pod.Context = id
			}
			return b.saveLog(ctx, path, of, times, func(w logs.Written) { b.deliver(ctx, func() { told(w) }) })
		})
		return answer{path, written, err}
	}, func(a answer) { fn(a.path, a.Written, a.err) })
}

// saveLog leaves no file that has only a part. The file is for the user alone:
// nobody knows what is in a log.
func (b *Backend) saveLog(ctx context.Context, path string, of []logs.Whole, times bool, told func(logs.Written)) (logs.Written, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return logs.Written{}, err
	}
	written, err := b.app.LogStreamer().WriteAll(ctx, f, of, times, told)
	if err = errors.Join(err, f.Chmod(0o600), f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return written, err
}
