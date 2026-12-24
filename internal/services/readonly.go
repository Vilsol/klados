package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/Vilsol/klados/internal/cluster"
)

// The read-only guard, for every frontend. A service method that changes a
// cluster runs through AppService.Serve (or Ask) by itself, with the name of
// what it does as cluster.Request.Write: it is refused on a read-only cluster
// with a *ReadOnlyError before it starts, and again before each write that it
// sends once read-only was turned on. Frontends name nothing and check
// nothing. A write that comes another way goes to no cluster at all: the gate
// of the connection refuses what is not named (cluster.WriteRefusedError).
//
// These name their writes themselves (cluster.Writing). They check on their
// own, because they are no request:
//
//   - a drain, before each eviction (drainGuard), and a shell, on attach and on
//     every input (execGuard);
//   - a plugin's calls: the host refuses each write (plugin.Contexts.ReadOnly),
//     so a plugin command itself is allowed.
//
// PluginService.RunAction goes through Ask, and names a write only for an
// action that is one, which it knows once it has evaluated it. PreviewAction
// names its dry run one, so a read-only cluster gets none.
//
// And these are exempt:
//
//   - port-forwards, saved and running: a tunnel to a pod changes no object
//     (docs/HEALTH_READONLY_SPEC.md);
//   - stopping klados's own volume browser pod, also when klados closes: the
//     pod is not the user's, and would be left behind;
//   - the steps of a Helm action that was let through (wholeAction): stopped
//     between two, it would leave the release half changed.
//
// ResourceService.TryApply, TryManifest and TryCreate only try a write out (cluster.DryRuns),
// so they are reads, and a read-only cluster answers them. None is sent to an API
// server that may not know dry runs (canTry).
//
// Cancelling a drain changes nothing on the cluster. Cancelling an operation of a
// plugin does no more than its next step would have: the plugin may clean up, and
// each write of that is checked as any of it.
// TestServiceMethods_EveryOneIsClassified has every method.

// ReadOnlyError refuses a change to a read-only cluster. Cluster is its
// display name.
type ReadOnlyError struct{ Action, Cluster string }

func (e *ReadOnlyError) Error() string {
	return fmt.Sprintf("%s refused: cluster %q is read-only", e.Action, e.Cluster)
}

// Is makes every refusal errors.Is ErrReadOnly.
func (e *ReadOnlyError) Is(target error) bool { return target == ErrReadOnly }

// ReadOnly reports whether the context is in read-only mode: always after
// ForceReadOnly, else by its own setting, else the global one, or, while its
// name is held, the parked settings of that name (config.Config.HeldReadOnly),
// whichever file the context comes from. Nothing else changes it.
func (a *AppService) ReadOnly(ref string) bool {
	if a == nil || a.config == nil {
		return false
	}
	return a.forcedReadOnly || a.config.ResolveForCluster(ref).ReadOnly ||
		a.clusterMgr != nil && a.config.HeldReadOnly(a.clusterMgr.NameOf(ref))
}

// CheckWritable is nil, or the *ReadOnlyError that refuses action.
func (a *AppService) CheckWritable(ref, action string) error {
	if !a.ReadOnly(ref) {
		return nil
	}
	return a.readOnlyError(ref, action)
}

// writing is the context of the calls of action, which was let through. The
// gate asks again before each write: read-only may be on by then.
func (a *AppService) writing(ctx context.Context, id, action string) context.Context {
	return cluster.Writing(ctx, func() error { return a.CheckWritable(id, action) })
}

// plainRefusal is the guard's refusal in err, without the request that
// client-go puts around it; else err.
func plainRefusal(err error) error {
	if refused, ok := errors.AsType[*ReadOnlyError](err); ok {
		return refused
	}
	return err
}

func (a *AppService) readOnlyError(ref, action string) *ReadOnlyError {
	name := ref
	if a != nil && a.clusterMgr != nil {
		name = a.clusterMgr.DisplayName(ref)
	}
	return &ReadOnlyError{Action: action, Cluster: name}
}

// execGuard ends an open shell once its cluster is read-only, however that
// came about (the settings, the header's lock, a held name's flag after a
// kubeconfig reload): exec.Manager asks it on attach, on every input and
// while the shell runs. The answer is the reason the terminal shows.
func (a *AppService) execGuard(id string) string {
	if !a.ReadOnly(id) {
		return ""
	}
	return fmt.Sprintf("shell closed: cluster %q is read-only", a.clusterMgr.DisplayName(id))
}
