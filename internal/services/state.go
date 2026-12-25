package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Vilsol/slox"

	"github.com/Vilsol/klados/internal/caught"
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
// client never writes these files (config.LoadDetached, session.LoadNative), and
// follows config.json for as long as it runs (FollowConfig).

// statePoll is how often a second klados looks after the first; a variable for tests.
var statePoll = 2 * time.Second

// LoadState reads config.json and session.json for a klados that writes them, or, if
// another one has them, for a second klados. release is for the end of the process,
// after everything that may still save.
func LoadState(ctx context.Context) (cfg *config.Config, sess *session.Session, release func(), err error) {
	loadConfig, loadSession := config.Load, session.Load
	owner := statefile.NewOwner(config.LockFile(), session.LockFile())
	mark, err := owner.Check()
	switch {
	case errors.Is(err, statefile.ErrOwned):
		slox.Warn(ctx, "another klados is running and saves the settings; what is changed in this one is not saved while that one runs")
		loadConfig, loadSession = config.LoadSecond, session.LoadSecond
	case err != nil:
		slox.Warn(ctx, "klados cannot tell whether another klados is running; if one is, of two changes of one setting the last to be saved wins", "error", err)
	}
	if cfg, err = loadConfig(); err != nil {
		owner.Release()
		return nil, nil, nil, fmt.Errorf("loading config: %w", err)
	}
	if sess, err = loadSession(); err != nil {
		owner.Release()
		return nil, nil, nil, fmt.Errorf("loading session: %w", err)
	}
	cfg.SetOwner(owner, mark)
	sess.SetOwner(owner, mark)
	return cfg, sess, owner.Release, nil
}

// Second says whether another klados has the settings, so that changes are not saved.
func (a *AppService) Second() bool { return a.config.Second() }

// followState is the life of a klados beside others: of a second one until it takes
// over, and of the one that has the files until it finds that they are no longer its
// own, as somebody removed the lock files or a network home let go of the locks.
func (a *AppService) followState(ctx context.Context) {
	owner := a.config.Owner()
	var told string
	for {
		if !a.Second() {
			select {
			case <-ctx.Done():
				return
			case <-owner.Lost():
				a.lostState()
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(statePoll):
		}
		_, err := owner.Check()
		if err := a.rereadState(err == nil); err != nil && err.Error() != told {
			told = err.Error()
			slox.Warn(a.ctx, "reading what another klados saved failed", "error", err)
		}
		if !a.Second() {
			slox.Info(a.ctx, "the other klados has ended; this one saves the settings from now on")
			a.Emit("app:second", false)
		}
	}
}

// lostState is for after a save that found the lock files gone or another klados'.
// What that one saved is in the file of that save, and with these in both.
func (a *AppService) lostState() {
	if err := errors.Join(a.config.Save(), a.session.Save()); err != nil {
		slox.Warn(a.ctx, "saving the settings failed", "error", err)
	}
	if a.Second() {
		slox.Warn(a.ctx, "the lock files of the settings were removed, and another klados has the settings now; what is changed in this one is not saved while that one runs")
		a.Emit("app:second", true)
	} else {
		slox.Warn(a.ctx, "the lock files of the settings were removed; this klados has made new ones")
	}
	a.useState(true)
}

// rereadState takes in what the other klados saved, for good if that one has ended.
func (a *AppService) rereadState(own bool) error {
	changed, err := a.takeIn(own, func() (bool, error) {
		if own {
			// First, as it is the config that says whether this is still a second one.
			if err := a.session.TakeOver(); err != nil {
				return false, err
			}
		}
		return a.config.Reread(own)
	})
	if changed && own {
		a.connectClusters("")
	}
	return err
}

// takeIn has klados work by what reread took into the config, if that was anything.
func (a *AppService) takeIn(reload bool, reread func() (bool, error)) (bool, error) {
	paths := func() (p []string) {
		a.config.Read(func(c *config.Config) { p = slices.Clone(c.KubeconfigPaths) })
		return p
	}
	before := paths()
	changed, err := func() (bool, error) {
		a.parkMu.Lock()
		defer a.parkMu.Unlock()
		return reread()
	}()
	if err != nil || !changed {
		return false, err
	}
	a.useState(reload || !slices.Equal(before, paths()))
	return true, nil
}

// FollowConfig has a klados that never writes config.json work by what another one
// saves there, which reread takes in (config.Layered.Follow), until Shutdown. Each time
// "config:followed" says so. Call it after Startup.
func (a *AppService) FollowConfig(reread func() (bool, error)) {
	ctx, cancel := context.WithCancel(a.ctx)
	var done sync.WaitGroup
	var told string
	follow := func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(statePoll):
			}
			changed, err := a.takeIn(false, reread)
			if err != nil && err.Error() != told {
				told = err.Error()
				slox.Warn(a.ctx, "reading what another klados saved failed", "error", err)
			}
			if changed {
				a.Emit("config:followed", nil)
			}
		}
	}
	done.Go(func() { caught.Loop(ctx, "following the settings", follow) })
	a.unfollow = func() { cancel(); done.Wait() }
}

// useState has klados work by a config that another one changed, with reload by its
// kubeconfigs too.
func (a *AppService) useState(reload bool) {
	if reload {
		var paths []string
		a.config.Read(func(c *config.Config) { paths = slices.Clone(c.KubeconfigPaths) })
		a.clusterMgr.SetContextMemory(configMemory{cfg: a.config, sess: a.session})
		stale := a.clusterMgr.ReloadKubeconfigs(paths)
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
}
