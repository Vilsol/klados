package inproc

import (
	"context"

	"github.com/Vilsol/klados/internal/logs"
)

// logBatch is how many bytes of a log the UI goroutine takes at once: about a
// millisecond's work.
const logBatch = 512 << 10

func (b *Backend) ReadLog(ctx context.Context, pod logs.Pod, page logs.PageOptions, fn func(logs.Page, error)) {
	read(ctx, b, pod.Context, func(ctx context.Context, id string) (logs.Page, error) {
		pod.Context = id
		return b.app.LogStreamer().ReadPage(ctx, pod, page)
	}, fn)
}

// FollowLog is one read for as long as the log is followed, so that it ends like
// any other when the cluster goes down.
func (b *Backend) FollowLog(ctx context.Context, pod logs.Pod, container string, after *logs.Mark, fn func(logs.Batch), ended func(error)) {
	read(ctx, b, pod.Context, func(ctx context.Context, id string) (struct{}, error) {
		pod.Context = id
		opts := logs.LogOptions{Container: container, Follow: true, Timestamps: true, After: after}
		stream, err := b.app.LogStreamer().Open(ctx, pod, opts)
		if err != nil {
			return struct{}{}, err
		}
		for batch, ok := stream.Lines(logBatch); ok; batch, ok = stream.Lines(logBatch) {
			taken := make(chan struct{})
			b.deliver(ctx, func() {
				fn(batch)
				close(taken)
			})
			select {
			case <-taken:
			case <-ctx.Done():
				return struct{}{}, ctx.Err()
			}
		}
		return struct{}{}, stream.Err()
	}, func(_ struct{}, err error) { ended(err) })
}
