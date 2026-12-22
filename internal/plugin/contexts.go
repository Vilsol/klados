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
	// Resolve reports whether ref is the id of a loaded or connected context
	// (cluster.Manager.Resolve); a context name is not.
	Resolve(ref string) (id string, ok bool)
	// ByName lists the ids of the loaded contexts with this kubeconfig name,
	// in load order.
	ByName(name string) []string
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
// This is the one place a context name still resolves.
func (h *hostAPI) pluginContext(ref string) (string, error) {
	c := h.deps.Contexts
	if c == nil {
		return ref, nil
	}
	if id, ok := c.Resolve(ref); ok {
		return id, nil
	}
	switch ids := c.ByName(ref); len(ids) {
	case 0:
		return "", fmt.Errorf("unknown cluster context %q", ref)
	case 1:
		h.warnName(ref, ids[0])
		return ids[0], nil
	default:
		return "", fmt.Errorf("cluster context name %q is ambiguous: several kubeconfig files define it; pass the context id", ref)
	}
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

func (h *hostAPI) contextName(id string) string {
	if c := h.deps.Contexts; c != nil && id != "" {
		return c.Name(id)
	}
	return ""
}

// refuseWrite is the guard of every host method that can change a
// cluster or a pod. Without a directory nothing says the cluster is writable.
func (h *hostAPI) refuseWrite(method, id string) error {
	c := h.deps.Contexts
	if c == nil {
		return fmt.Errorf("%s refused: cannot check whether cluster %q is read-only", method, id)
	}
	if err := h.bound.refuse(c, method, id); err != nil {
		return err
	}
	if !c.ReadOnly(id) {
		return nil
	}
	if name := c.Name(id); name != "" && name != id {
		return fmt.Errorf("%s refused: cluster %q (%s) is read-only", method, name, id)
	}
	return fmt.Errorf("%s refused: cluster %q is read-only", method, id)
}

// writeBinding bounds the writes of the call in progress. command is the
// cluster of the command it comes from: the command itself (R6), or the
// command that started the watch whose event it handles. watch is the
// watched cluster of a k8s.watch handler. A command the user ran on one
// cluster changes no other, also through the watches it starts, and a
// watch handler changes only the cluster it watches (review N6). readOnly is
// why the call changes nothing at all, "" when it may.
type writeBinding struct {
	command, watch string
	readOnly       string
}

const (
	// The user was told so.
	commandReads = "the command was declared to change nothing (mutates: false)"
	// Nobody asked for more than to look.
	dataReads = "a data function only reads"
)

func (b writeBinding) refuse(c Contexts, method, id string) error {
	switch {
	case b.readOnly != "":
		return fmt.Errorf("%s refused: %s", method, b.readOnly)
	case b.watch != "" && b.command != "" && b.command != b.watch:
		return fmt.Errorf("%s refused: a handler of a watch on cluster %s that a command run on cluster %s started changes no cluster", method, labelOf(c, b.watch), labelOf(c, b.command))
	case b.watch != "" && id != b.watch:
		return fmt.Errorf("%s refused: a handler of a watch on cluster %s changes only that cluster, not %s", method, labelOf(c, b.watch), labelOf(c, id))
	case b.watch == "" && b.command != "" && id != b.command:
		return fmt.Errorf("%s refused: a command run on cluster %s changes only that cluster, not %s", method, labelOf(c, b.command), labelOf(c, id))
	}
	return nil
}

// labelOf names a cluster in a refusal: "name" (id), or "id".
func labelOf(c Contexts, id string) string {
	if name := c.Name(id); name != "" && name != id {
		return fmt.Sprintf("%q (%s)", name, id)
	}
	return fmt.Sprintf("%q", id)
}

// NormalizeEventPayload fills a lifecycle event's payload "contextName" (the
// kubeconfig name) from its "context" (the context id). A context that is no
// longer loaded (its file was removed) keeps its id, which then also fills a
// missing contextName. A payload without a context comes back unchanged.
func NormalizeEventPayload(c Contexts, payload []byte) []byte {
	var m map[string]any
	if c == nil || json.Unmarshal(payload, &m) != nil {
		return payload
	}
	id, _ := m["context"].(string)
	if id == "" {
		return payload
	}
	if name := c.Name(id); name != "" {
		m["contextName"] = name
	}
	if _, ok := m["contextName"].(string); !ok {
		m["contextName"] = id
	}
	b, err := json.Marshal(m)
	if err != nil {
		return payload
	}
	return b
}
