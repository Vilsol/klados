package ui

import (
	"time"
)

// OverviewField is a field of the overview of the panel's object, computed by
// the engine from the descriptors of its kind (Bindings.Overview).
type OverviewField struct {
	Label string
	// Plugin is whose descriptor has it; empty for klados' own.
	Plugin string
	// Expr is the field as the descriptor writes it.
	Expr string
	// As is badge or age, else the value is text.
	As string
	// Value is what Expr gave, as JSON has it, or a time.
	Value any
	// State is pending or unavailable while there is no value.
	State string
}

// links are the fields of an overview that name another object, by their
// expression: its kind, and whether it is in the namespace of the object.
var links = map[string]struct {
	gvr   string
	local bool
}{
	"metadata.namespace":                    {"core.v1.namespaces", false},
	"spec.nodeName":                         {"core.v1.nodes", false},
	"spec.serviceAccountName":               {"core.v1.serviceaccounts", true},
	"spec.template.spec.serviceAccountName": {"core.v1.serviceaccounts", true},
	"spec.serviceName":                      {"core.v1.services", true},
	"spec.volumeName":                       {"core.v1.persistentvolumes", false},
	"spec.storageClassName":                 {"storage.k8s.io.v1.storageclasses", false},
	"spec.ingressClassName":                 {"networking.k8s.io.v1.ingressclasses", false},
}

// overview resolves the overview block: what is known of the object at once. The
// renderer adds the owners of its owner and what the templates of plugins say.
func (ev *ev) overview(b *Block, s *bind) {
	b.Owner = ev.owner(s, b.For)
	items := make([]OverviewItem, 0, len(ev.in.Overview))
	for _, f := range ev.in.Overview {
		if !ev.node() {
			break
		}
		items = append(items, OverviewItem{Label: ev.out(f.Label), Value: ev.overviewValue(f, b.For), Plugin: f.Plugin})
	}
	b.Items = items
}

func (ev *ev) overviewValue(f OverviewField, of *Ref) *Value {
	if f.State != "" {
		return &Value{T: "text", State: f.State}
	}
	text := ev.out(ev.textOf(f.Value))
	if text == "" {
		return &Value{T: "text", State: stateEmpty, Empty: "—"}
	}
	switch f.As {
	case "age":
		if at, err := readTime(f.Value); err == nil {
			v := &Value{T: "time", At: at.Format(time.RFC3339), Format: "relative"}
			v.Copy = v.At
			return v
		}
	case "badge":
		return &Value{T: "badge", Text: text, Tone: toneOf(f.Value), Copy: text}
	}
	if to, ok := links[f.Expr]; ok && (ev.in.Kinds == nil || ev.in.Kinds.Served(to.gvr)) && checkNames("ref", text) == nil {
		ref := &Ref{GVR: to.gvr, Name: text}
		if to.local {
			ref.Namespace = of.Namespace
		}
		return &Value{T: "ref", Ref: ref, Text: text, Copy: text}
	}
	return &Value{T: "text", Text: text, Copy: text}
}

// owner is what controls the object, or else the first of its owners.
func (ev *ev) owner(s *bind, of *Ref) *Ref {
	meta, _ := s.self["metadata"].(map[string]any)
	owners, _ := meta["ownerReferences"].([]any)
	var owner map[string]any
	for _, o := range owners {
		if m, ok := o.(map[string]any); ok && (owner == nil || m["controller"] == true) {
			if owner = m; m["controller"] == true {
				break
			}
		}
	}
	if owner == nil {
		return nil
	}
	ref, err := ev.anyRef(map[string]any{"apiVersion": owner["apiVersion"], "kind": owner["kind"], "name": owner["name"], "namespace": of.Namespace})
	if err != nil || checkNames("ref", ref.GVR, ref.Group, ref.Kind, ref.Namespace, ref.Name) != nil {
		return nil
	}
	if ev.clusterScoped(ref.GVR) {
		ref.Namespace = ""
	}
	return ref
}
