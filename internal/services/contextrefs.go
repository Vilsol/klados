package services

import "github.com/Vilsol/klados/internal/cluster"

// ContextID resolves a context reference a client sent (an id, or
// transitionally a name: the first context of that name in load order) to the
// id of a loaded or connected context. Handlers pass services ids only.
func (a *AppService) ContextID(ref string) (string, bool) {
	if a == nil || a.clusterMgr == nil {
		return ref, true
	}
	id, ok := a.clusterMgr.Resolve(ref)
	return string(id), ok
}

// StateContextID is ContextID for calls that read or write a context's stored
// state, which also exists for contexts that are not loaded: a remembered id
// (one the frontend read from GetConfig) and a held name pass as they are.
// The services key the state by stateKey and writeKey, which keep a held
// name's state in effect for the id it resolves to.
func (a *AppService) StateContextID(ref string) (string, bool) {
	if id, ok := a.ContextID(ref); ok {
		return id, true
	}
	if a.isHeld(ref) || a.clusterMgr.Remembers(cluster.ContextID(ref)) {
		return ref, true
	}
	return "", false
}

// emitContext publishes prefix + context + suffix for the context ref
// resolves to under its id and, while the frontend subscribes by name, its
// transitional key (cluster.Manager.TopicKeys).
func (a *AppService) emitContext(ref, prefix, suffix string, payload any) {
	keys := []string{ref}
	if a.clusterMgr != nil {
		keys = a.clusterMgr.TopicKeys(ref)
	}
	for _, k := range keys {
		a.Emit(prefix+k+suffix, payload)
	}
}
