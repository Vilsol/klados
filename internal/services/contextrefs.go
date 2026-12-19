package services

import "github.com/Vilsol/klados/internal/cluster"

// ContextID checks a context reference a client sent: the id of a loaded or
// connected context. A context name is no reference. Handlers pass services
// ids only.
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

// emitContext publishes prefix + id + suffix, a per-context topic.
func (a *AppService) emitContext(id, prefix, suffix string, payload any) {
	a.Emit(prefix+id+suffix, payload)
}
