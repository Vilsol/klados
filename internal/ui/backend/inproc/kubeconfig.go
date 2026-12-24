package inproc

import (
	"context"
	"os"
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
		b.keepTheirs(into, own)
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

// keepTheirs has the port-forwards that came to own be with those of config.json,
// where they are from.
func (b *Backend) keepTheirs(id cluster.ContextID, own []config.SavedPortForward) {
	now := b.forwardsOf(id)
	if len(now) == len(own) {
		return
	}
	came := slices.DeleteFunc(now, func(f config.SavedPortForward) bool {
		return slices.ContainsFunc(own, func(o config.SavedPortForward) bool { return o.ID == f.ID })
	})
	b.theirsMu.Lock()
	if b.theirs == nil {
		b.theirs = map[string][]config.SavedPortForward{}
	}
	b.theirs[string(id)] = append(slices.Clone(b.theirs[string(id)]), came...)
	b.theirsMu.Unlock()
	_ = b.settings.Update(func(c *config.Config) { c.PortForwards[string(id)] = own })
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
