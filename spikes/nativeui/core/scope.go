package core

import (
	"slices"

	"github.com/Vilsol/klados/internal/realtime"
)

// OpenTableIn is OpenTable for any connected context and a namespace
// selection (empty is all namespaces), as the list page opens its View
// (the shell spike uses it; the other spikes keep OpenTable).
func (e *Engine) OpenTableIn(ctxID, gvr string, namespaces []string, onChange func(), extra ...string) *Table {
	t := &Table{eng: e, gvr: gvr, onChange: onChange}
	t.Columns = columnsOf(e.descriptor(gvr), extra)
	t.query = realtime.Query{Scope: realtime.Scope{Context: ctxID, GVR: gvr, Namespaces: slices.Clone(namespaces)}}
	t.acquire(t.query)
	return t
}

// SetNamespaces changes the table's namespace selection; it reacquires
// the View only when the selection changed.
func (t *Table) SetNamespaces(namespaces []string) {
	t.mu.Lock()
	if slices.Equal(t.query.Scope.Namespaces, namespaces) {
		t.mu.Unlock()
		return
	}
	q := t.query
	q.Scope.Namespaces = slices.Clone(namespaces)
	t.query = q
	t.mu.Unlock()
	t.acquire(q)
}

// OpenObjectIn is OpenObject in any connected context.
func (e *Engine) OpenObjectIn(ctxID, gvr string, key realtime.ObjectKey, onChange func()) (*ObjectPane, error) {
	ref := realtime.ObjectRef{Context: ctxID, GVR: gvr, Namespace: key.Namespace, Name: key.Name}
	w, release, err := e.Objects.Watch(e.ctx, ref, realtime.FidelityFull, nil)
	if err != nil {
		return nil, err
	}
	p := &ObjectPane{Key: key, watch: w, release: release}
	p.cancel = w.Subscribe(onChange)
	return p, nil
}

// Columns are the kind's visible descriptor columns.
func (e *Engine) Columns(gvr string) []Column { return columnsOf(e.descriptor(gvr), nil) }

// Raw is the object's JSON as the watch holds it and its Record version
// (0 and nil while there is none).
func (p *ObjectPane) Raw() ([]byte, uint64) {
	rec, _ := p.watch.Current()
	if rec == nil {
		return nil, 0
	}
	return rec.Object.JSON(), rec.Version
}
