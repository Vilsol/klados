package plugin

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Vilsol/slox"
)

// Contexts is the host's directory of kubeconfig contexts, which plugins
// address by context id (docs/KUBECONFIG_IDENTITY.md). The plugin service
// implements it over cluster.Manager.
type Contexts interface {
	// Resolve turns an id, or a context name, into the id of a loaded or
	// connected context (cluster.Manager.Resolve).
	Resolve(ref string) (id string, ok bool)
	// Ambiguous reports whether more than one loaded context has this name.
	Ambiguous(name string) bool
	// Name is the kubeconfig name of the context with this id; "" when none.
	Name(id string) string
	// ReadOnly is the effective read-only setting of the context with this id.
	ReadOnly(id string) bool
}

// nameWarnInterval spaces the deprecation warnings for one context name
// passed by one plugin.
const nameWarnInterval = 10 * time.Minute

// pluginContext resolves a context reference the plugin passed: an id, or
// for one release a name that exactly one loaded context has (decision 5).
func (h *hostAPI) pluginContext(ref string) (string, error) {
	c := h.deps.Contexts
	if c == nil {
		return ref, nil
	}
	id, ok := c.Resolve(ref)
	if !ok {
		return "", fmt.Errorf("unknown cluster context %q", ref)
	}
	if id != ref {
		if c.Ambiguous(ref) {
			return "", fmt.Errorf("cluster context name %q is ambiguous: several kubeconfig files define it; pass the context id", ref)
		}
		h.warnName(ref, id)
	}
	return id, nil
}

func (h *hostAPI) warnName(name, id string) {
	now := time.Now()
	h.mu.Lock()
	last, seen := h.namesWarned[name]
	if seen && now.Sub(last) < nameWarnInterval {
		h.mu.Unlock()
		return
	}
	h.namesWarned[name] = now
	h.mu.Unlock()
	slox.Warn(h.ctx, "plugin passed a cluster context name; pass the context id instead, names stop working in a later release",
		"plugin", h.rt.name, "contextName", name, "contextId", id)
}

// hostContext resolves a reference the host chose (the scope of an enricher
// or command, the active cluster) to its id, silently; one that resolves to
// nothing stays as it is.
func (h *hostAPI) hostContext(ref string) string {
	if c := h.deps.Contexts; c != nil && ref != "" {
		if id, ok := c.Resolve(ref); ok {
			return id
		}
	}
	return ref
}

func (h *hostAPI) contextName(id string) string {
	if c := h.deps.Contexts; c != nil && id != "" {
		return c.Name(id)
	}
	return ""
}

// refuseWrite is the read-only guard of every host method that can change a
// cluster or a pod. Without a directory nothing says the cluster is writable.
func (h *hostAPI) refuseWrite(method, id string) error {
	c := h.deps.Contexts
	if c == nil {
		return fmt.Errorf("%s refused: cannot check whether cluster %q is read-only", method, id)
	}
	if !c.ReadOnly(id) {
		return nil
	}
	if name := c.Name(id); name != "" && name != id {
		return fmt.Errorf("%s refused: cluster %q (%s) is read-only", method, name, id)
	}
	return fmt.Errorf("%s refused: cluster %q is read-only", method, id)
}

// NormalizeEventPayload gives a lifecycle event's payload "context" (the
// context id) and "contextName" (its kubeconfig name), whichever of them the
// emitter sent. A context that no longer resolves (its file was removed)
// keeps the reference it was sent with, which then also fills a missing
// contextName. A payload without a context comes back unchanged.
func NormalizeEventPayload(c Contexts, payload []byte) []byte {
	var m map[string]any
	if c == nil || json.Unmarshal(payload, &m) != nil {
		return payload
	}
	ref, _ := m["context"].(string)
	if ref == "" {
		return payload
	}
	if id, ok := c.Resolve(ref); ok {
		m["context"] = id
		if name := c.Name(id); name != "" {
			m["contextName"] = name
		}
	}
	if _, ok := m["contextName"].(string); !ok {
		m["contextName"] = ref
	}
	b, err := json.Marshal(m)
	if err != nil {
		return payload
	}
	return b
}
