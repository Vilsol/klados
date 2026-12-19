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

// ReadOnly reports whether the context is in read-only mode: its own
// setting, else the global one. While a held name is pinned to the context
// (placeHeld), the more protective of that and the held entry's: read-only
// when either resolves to read-only, whether the held state is in effect
// for the context or the context keeps settings of its own (review N2).
func (a *AppService) ReadOnly(ref string) bool {
	if a == nil || a.config == nil {
		return false
	}
	cfg := a.Config()
	return a.readOnlyBy(func(key string) bool { return cfg.ResolveForCluster(key).ReadOnly }, ref)
}

// readOnlyBy is ReadOnly over resolve, which tells whether the settings
// under a state key resolve to read-only.
func (a *AppService) readOnlyBy(resolve func(key string) bool, ref string) bool {
	if name, ok := a.pinnedHeld(ref); ok {
		return resolve(ref) || resolve(name)
	}
	return resolve(a.stateKey(ref))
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
