package inproc

import (
	"context"
	"slices"

	"github.com/Vilsol/klados/internal/cluster"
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

func (b *Backend) PreviewKept(ctx context.Context, name string, into cluster.ContextID, fn func(services.MergeSummary, error)) {
	type answer struct {
		sum services.MergeSummary
		err error
	}
	once(ctx, b, func(context.Context) (a answer) {
		a.sum, a.err = b.clusters.PreviewParkedState(name, string(into))
		return a
	}, func(a answer) { fn(a.sum, a.err) })
}

func (b *Backend) DecideKept(ctx context.Context, name string, into cluster.ContextID, fn func(error)) {
	once(ctx, b, func(context.Context) error {
		if into == "" {
			err := b.clusters.DiscardParkedState(name)
			b.connections.changed.poke()
			return err
		}
		own := b.forwardsOf(into)
		err := b.clusters.ApplyParkedState(name, string(into))
		// Those that were kept are config.json's, which shows them.
		_ = b.settings.Update(func(c *config.Config) {
			if delete(c.PortForwards, string(into)); own != nil {
				c.PortForwards[string(into)] = own
			}
		})
		b.connections.changed.poke()
		return err
	}, fn)
}

func (b *Backend) DismissTLSNotice() {
	_ = b.SaveSetting("", "tlsNotice", nil)
	b.connections.changed.poke()
}

func (b *Backend) forwardsOf(id cluster.ContextID) (out []config.SavedPortForward) {
	b.settings.Read(func(c *config.Config) { out = slices.Clone(c.PortForwards[string(id)]) })
	return out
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
		b.connections.changed.poke()
		return a
	}, func(a answer) { fn(a.n, a.err) })
}

func (b *Backend) RemoveKubeconfig(ctx context.Context, path string, fn func(error)) {
	once(ctx, b, func(context.Context) error {
		_, err := b.clusters.RemoveKubeconfigPath(path)
		b.connections.changed.poke()
		return err
	}, fn)
}

func (b *Backend) PreviewKubeconfigRemoval(ctx context.Context, path string, fn func(string)) {
	once(ctx, b, func(context.Context) string { return b.clusters.PreviewKubeconfigRemoval(path) }, fn)
}

func (b *Backend) DeleteKubeconfigCopy(ctx context.Context, path string, fn func(error)) {
	once(ctx, b, func(context.Context) error {
		err := b.clusters.DeleteKubeconfigCopy(path)
		b.connections.changed.poke()
		return err
	}, fn)
}

// OwnKubeconfig says whether a file was added here.
func (b *Backend) OwnKubeconfig(path string) (own bool) {
	b.session.Read(func(s *session.Session) { own = slices.Contains(s.KubeconfigPaths, path) })
	return own
}

// keepPaths saves those of all listed files that config.json does not have.
func (b *Backend) keepPaths(all []string) error {
	theirs := inFile[[]string](b, "kubeconfigPaths") // with those that were added here before the start
	b.session.Update(func(s *session.Session) {
		s.KubeconfigPaths = slices.DeleteFunc(all, func(p string) bool { return slices.Contains(theirs, p) && !slices.Contains(s.KubeconfigPaths, p) })
	})
	return b.session.Save()
}
