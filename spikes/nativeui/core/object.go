package core

import (
	"sync"

	"sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/realtime"
)

// ObjectPane follows one object through realtime.Objects (the drawer's path:
// served from the list's Store when it holds the object) and keeps its YAML.
type ObjectPane struct {
	Key realtime.ObjectKey

	mu      sync.Mutex
	yaml    string
	version uint64
	watch   realtime.ObjectWatch
	release func()
	cancel  func()
	closed  bool
}

// OpenObject watches key of gvr; onChange runs on engine goroutines and must
// only schedule a redraw.
func (e *Engine) OpenObject(gvr string, key realtime.ObjectKey, onChange func()) (*ObjectPane, error) {
	ref := realtime.ObjectRef{Context: e.Context, GVR: gvr, Namespace: key.Namespace, Name: key.Name}
	w, release, err := e.Objects.Watch(e.ctx, ref, realtime.FidelityFull, nil)
	if err != nil {
		return nil, err
	}
	p := &ObjectPane{Key: key, watch: w, release: release}
	p.cancel = w.Subscribe(onChange)
	return p, nil
}

// YAML is the object's current YAML, converted once per Record version.
func (p *ObjectPane) YAML() string {
	rec, st := p.watch.Current()
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case rec == nil:
		return "# " + StateName(st.State) + ": no object yet"
	case rec.Version == p.version:
		return p.yaml
	case rec.Object.None():
		p.yaml = "# rows-only Store: no object bytes"
	default:
		out, err := yaml.JSONToYAML(rec.Object.JSON())
		if err != nil {
			p.yaml = "# " + err.Error()
		} else {
			p.yaml = string(out)
		}
	}
	p.version = rec.Version
	return p.yaml
}

// Close ends the watch; idempotent.
func (p *ObjectPane) Close() {
	p.mu.Lock()
	closed := p.closed
	p.closed = true
	p.mu.Unlock()
	if !closed {
		p.cancel()
		p.release()
	}
}
