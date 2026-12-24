package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/session"
	"github.com/Vilsol/klados/internal/statefile"
)

// Several klados may run at once (two windows, `klados serve` beside the app), and
// each saves the whole of config.json and session.json. So one of them has both
// files, by a lock that ends with the process. Another one is a second klados: it
// works as any, but what it changes stays in memory, and it says so (Second). It
// follows config.json, and once it gets the lock, it takes over: both files are read
// again, and of its own only what the user changed there goes into them. The native
// client has nothing to do with this: it never writes these files
// (config.LoadDetached, session.LoadNative).

// statePoll is how often a second klados looks after the first; a variable for tests.
var statePoll = 2 * time.Second

func ownState() (*statefile.Owner, error) {
	return statefile.Own(config.LockFile(), session.LockFile())
}

// LoadState reads config.json and session.json for a klados that writes them, or, if
// another one has them, for a second klados. release is for the end of the process,
// after everything that may still save.
func LoadState(ctx context.Context) (cfg *config.Config, sess *session.Session, release func(), err error) {
	loadConfig, loadSession := config.Load, session.Load
	owner, err := ownState()
	switch {
	case errors.Is(err, statefile.ErrOwned):
		slox.Warn(ctx, "another klados is running and saves the settings; what is changed in this one is not saved while that one runs")
		loadConfig, loadSession = config.LoadSecond, session.LoadSecond
	case err != nil:
		slox.Warn(ctx, "klados cannot tell whether another klados is running; if one is, the last to save its settings wins", "error", err)
	}
	if cfg, err = loadConfig(); err != nil {
		owner.Release()
		return nil, nil, nil, fmt.Errorf("loading config: %w", err)
	}
	if sess, err = loadSession(); err != nil {
		owner.Release()
		return nil, nil, nil, fmt.Errorf("loading session: %w", err)
	}
	return cfg, sess, owner.Release, nil
}

// Second says whether another klados has the settings, so that changes are not saved.
func (a *AppService) Second() bool { return a.config.Second() }

// followState is the life of a second klados, and then of the one that took over,
// which has the lock until ctx ends.
func (a *AppService) followState(ctx context.Context) {
	var owner *statefile.Owner
	var told string
	for a.Second() {
		select {
		case <-ctx.Done():
			owner.Release()
			return
		case <-time.After(statePoll):
		}
		if owner == nil {
			owner, _ = ownState()
		}
		if err := a.rereadState(owner != nil); err != nil && err.Error() != told {
			told = err.Error()
			slox.Warn(a.ctx, "reading what another klados saved failed", "error", err)
		}
	}
	slox.Info(a.ctx, "the other klados has ended; this one saves the settings from now on")
	a.Emit("app:second", false)
	<-ctx.Done()
	owner.Release()
}

// rereadState takes in what the other klados saved, for good if that one has ended.
func (a *AppService) rereadState(own bool) error {
	paths := func() (p []string) {
		a.config.Read(func(c *config.Config) { p = slices.Clone(c.KubeconfigPaths) })
		return p
	}
	before := paths()
	a.parkMu.Lock()
	if own {
		// First, as it is the config that says whether this is still a second one.
		if err := a.session.TakeOver(); err != nil {
			a.parkMu.Unlock()
			return err
		}
	}
	changed, err := a.config.Reread(own)
	a.parkMu.Unlock()
	if err != nil || !changed {
		return err
	}
	if after := paths(); own || !slices.Equal(before, after) {
		a.clusterMgr.SetContextMemory(configMemory{cfg: a.config, sess: a.session})
		stale := a.clusterMgr.ReloadKubeconfigs(after)
		a.Emit("kubeconfigs:updated", a.clusterMgr.ListContexts())
		a.reconnectChangedContexts(stale)
	}
	a.splitSkipTLSVerify() // there again, or the first one ended before it came to it
	a.FollowTLSVerify()
	if a.portForwardManager != nil {
		for _, kc := range a.clusterMgr.ListContexts() {
			if _, err := a.clusterMgr.GetConnection(string(kc.ID)); err == nil {
				a.portForwardManager.ConnectContext(string(kc.ID))
			}
		}
	}
	if own {
		a.connectClusters("")
	}
	return nil
}
