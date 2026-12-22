package services

import "fmt"

// ReadOnlyError refuses a change to a read-only cluster. Cluster is its
// display name.
type ReadOnlyError struct{ Action, Cluster string }

func (e *ReadOnlyError) Error() string {
	return fmt.Sprintf("%s refused: cluster %q is read-only", e.Action, e.Cluster)
}

// Is makes every refusal errors.Is ErrReadOnly.
func (e *ReadOnlyError) Is(target error) bool { return target == ErrReadOnly }

// ReadOnly reports whether the context is in read-only mode: always after
// ForceReadOnly, else by its own setting, else the global one, or, while its name is held, the parked
// settings of that name (config.Config.HeldReadOnly), whichever file the
// context comes from. Nothing else changes it.
func (a *AppService) ReadOnly(ref string) bool {
	if a == nil || a.config == nil {
		return false
	}
	return a.readOnlyIn(a.config, ref)
}

// readOnlyIn is ReadOnly over cfg (*config.Config).
func (a *AppService) readOnlyIn(cfg configResolver, ref string) bool {
	if a != nil && a.forcedReadOnly || cfg.ResolveForCluster(ref).ReadOnly {
		return true
	}
	held, ok := cfg.(interface{ HeldReadOnly(name string) bool })
	return ok && a != nil && a.clusterMgr != nil && held.HeldReadOnly(a.clusterMgr.NameOf(ref))
}

// CheckWritable is the read-only check of every change the app makes to a
// cluster on request: the server's interceptor, bulk actions, the volume
// browser, exec and the plugin host all read ReadOnly. Nil, or a
// *ReadOnlyError naming the cluster and action.
func (a *AppService) CheckWritable(ref, action string) error {
	if !a.ReadOnly(ref) {
		return nil
	}
	return a.readOnlyError(ref, action)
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
