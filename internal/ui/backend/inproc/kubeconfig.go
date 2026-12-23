package inproc

import (
	"context"
	"os"
	"slices"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/ui/backend"
)

func (b *Backend) WatchIssues(ctx context.Context, fn func(services.KubeconfigIssues)) {
	b.watch(ctx, func(ctx context.Context) {
		p := newPoker()
		defer b.connections.subscribe(p)()
		follow(ctx, b, p, b.clusters.ListKubeconfigIssues, deepEqual, fn)
	})
}

func (b *Backend) AddKubeconfig(ctx context.Context, from backend.NewKubeconfig, fn func(int, error)) {
	type answer struct {
		n   int
		err error
	}
	once(ctx, b, func(context.Context) (a answer) {
		before := len(b.clusters.ListContexts())
		if from.Text != "" {
			_, a.err = b.clusters.ImportKubeconfigContent(from.Text)
		} else {
			_, a.err = b.clusters.AddKubeconfigPath(from.Path)
		}
		a.n = len(b.clusters.ListContexts()) - before
		b.keepPaths()
		return a
	}, func(a answer) { fn(a.n, a.err) })
}

func (b *Backend) RemoveKubeconfig(ctx context.Context, path string, fn func(error)) {
	once(ctx, b, func(context.Context) error {
		_, err := b.clusters.RemoveKubeconfigPath(path)
		b.keepPaths()
		if err != nil {
			return err
		}
		if b.app.Imported(path) {
			return os.Remove(path)
		}
		return nil
	}, fn)
}

// OwnKubeconfig says whether a file was added here, and whether it is a copy.
func (b *Backend) OwnKubeconfig(path string) (own, imported bool) {
	b.session.Read(func(s *session.Session) { own = slices.Contains(s.KubeconfigPaths, path) })
	return own, b.app.Imported(path)
}

// keepPaths keeps the files that config.json does not have, and has the contexts read
// again.
func (b *Backend) keepPaths() {
	var own []string
	b.settings.Read(func(c *config.Config) {
		for _, p := range c.KubeconfigPaths {
			if !slices.Contains(b.theirPaths, p) {
				own = append(own, p)
			}
		}
	})
	b.session.Update(func(s *session.Session) { s.KubeconfigPaths = own })
	b.connections.changed.poke()
}
