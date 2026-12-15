package services

import "fmt"

// ReadOnlyError refuses a change to a read-only cluster. Cluster is its
// display name.
type ReadOnlyError struct{ Action, Cluster string }

func (e *ReadOnlyError) Error() string {
	return fmt.Sprintf("%s refused: cluster %q is read-only", e.Action, e.Cluster)
}

// ReadOnly reports whether the context is in read-only mode: its own
// setting, else the global one, read through the state key so that a held
// name's setting applies.
func (a *AppService) ReadOnly(ref string) bool {
	return a.Config().ResolveForCluster(a.stateKey(ref)).ReadOnly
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
