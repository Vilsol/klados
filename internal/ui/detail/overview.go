package detail

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/tone"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/list"
)

// links are the fields of an overview that name another object, by their
// expression: its kind, and whether it is in the namespace of the object.
var links = map[string]struct {
	gvr   string
	local bool
}{
	"metadata.namespace":                    {"core.v1.namespaces", false},
	"spec.nodeName":                         {gvrNodes, false},
	"spec.serviceAccountName":               {"core.v1.serviceaccounts", true},
	"spec.template.spec.serviceAccountName": {"core.v1.serviceaccounts", true},
	"spec.serviceName":                      {"core.v1.services", true},
	"spec.volumeName":                       {"core.v1.persistentvolumes", false},
}

type node = map[string]any

// OverviewReady says whether every value of the overview was computed.
func OverviewReady(d backend.Detail) bool {
	return d.Record != nil && !slices.ContainsFunc(d.Descriptor.OverviewFields, func(f resource.OverviewField) bool {
		c, ok := d.Record.Cell(backend.OverviewCell(f))
		return ok && c.Kind() == realtime.CellPending && !d.Record.MetadataOnly
	})
}

// OverviewModel is the overview as a panel's model (schemas/ui-model.v1.json):
// what OverviewPanel.svelte shows, until it is a template of its own
// (NATIVE_PORT_PLAN.md, N4.23). served is Site.Served.
func OverviewModel(ref realtime.ObjectRef, d backend.Detail, served func(apiVersion, kind string) (backend.Kind, bool)) []byte {
	var o overviewed
	_ = json.Unmarshal(d.Record.Object, &o) // stored without its JSON: the cells are there
	items := make([]node, 0, len(d.Descriptor.OverviewFields)+1)
	for _, f := range d.Descriptor.OverviewFields {
		items = append(items, node{"label": f.Label, "value": valueOf(ref, d.Record, f)})
	}
	if i := slices.IndexFunc(o.Metadata.Owners, func(r OwnerRef) bool { return r.Controller }); i >= 0 {
		r := o.Metadata.Owners[i]
		value := text(r.Kind + "/" + r.Name)
		if kind, ok := served(r.APIVersion, r.Kind); ok {
			to := node{"gvr": kind.GVR, "kind": r.Kind, "name": r.Name}
			if kind.Namespaced {
				to["namespace"] = ref.Namespace
			}
			value = node{"t": "ref", "ref": to, "text": r.Kind + "/" + r.Name, "copy": r.Name}
		}
		items = append(items, node{"label": "Controlled By", "value": value})
	}
	blocks := []node{section("details", "Details", node{"t": "fields", "k": "fields", "items": items})}

	if all := append(o.Spec.Tolerations, o.Spec.Template.Spec.Tolerations...); len(all) > 0 {
		rows := make([]node, len(all))
		for i, t := range all {
			rows[i] = node{"k": strconv.Itoa(i), "title": t.String()}
		}
		s := section("tolerations", fmt.Sprintf("Tolerations (%d)", len(all)), node{"t": "list", "k": "tolerations", "items": rows})
		s["collapsible"] = true
		blocks = append(blocks, s)
	}
	has := func(panel string) bool { return slices.Contains(d.Descriptor.DetailPanels, panel) }
	if has("labels") || has("metadata") {
		blocks = append(blocks, section("metadata", "Labels & Annotations", node{"t": "metadata", "k": "metadata", "for": node{"gvr": ref.GVR, "namespace": ref.Namespace, "name": ref.Name}}))
	}
	if has("containers") {
		if len(o.Status.Conditions) > 0 {
			blocks = append(blocks, section("conditions", "Conditions", node{"t": "conditions", "k": "conditions", "columns": []string{"type", "status", "reason", "lastTransitionTime"}, "rows": o.Status.Conditions}))
		}
		if rows := o.containers(); len(rows) > 0 {
			column := func(id, label string) node { return node{"id": id, "label": label} }
			blocks = append(blocks, section("containers", "Containers", node{
				"t": "table", "k": "containers", "source": "rows", "rows": rows,
				"columns": []node{column("name", "Name"), column("state", "State"), column("ready", "Ready"), column("restarts", "Restarts"), column("image", "Image"), column("ports", "Ports")},
			}))
		}
	}
	out, _ := json.Marshal(node{"model": "model/1.0", "slot": "detailTab", "template": Overview, "blocks": blocks})
	return out
}

// Panel is the model of a page that is one host block on the object itself.
func Panel(block string, ref realtime.ObjectRef) []byte {
	out, _ := json.Marshal(node{"model": "model/1.0", "slot": "detailTab", "template": block, "blocks": []node{{"t": block, "k": block, "for": node{"gvr": ref.GVR, "namespace": ref.Namespace, "name": ref.Name}}}})
	return out
}

func section(k, title string, blocks ...node) node {
	return node{"t": "section", "k": k, "title": title, "collapsible": false, "blocks": blocks}
}

func text(s string) node { return node{"t": "text", "text": s, "copy": s} }

// valueOf is a field as the Projector computed it.
func valueOf(ref realtime.ObjectRef, rec *realtime.Record, f resource.OverviewField) node {
	cell, ok := rec.Cell(backend.OverviewCell(f))
	switch {
	case !ok, cell.Kind() == realtime.CellUnavailable, cell.Kind() == realtime.CellError:
		return node{"t": "text", "state": "unavailable"}
	case cell.Kind() == realtime.CellPending:
		return node{"t": "text", "state": "pending"}
	}
	s := list.CellText(cell)
	if s == "" {
		return node{"t": "text", "state": "empty", "empty": "—"}
	}
	if f.RenderType == resource.RenderAge {
		if at, ok := list.CellTime(cell); ok {
			return node{"t": "time", "at": at.Format(time.RFC3339)}
		}
	}
	if f.RenderType == resource.RenderBadge {
		return node{"t": "badge", "text": s, "tone": tone.Of(s), "copy": s}
	}
	if to, ok := links[f.Expr]; ok {
		target := node{"gvr": to.gvr, "name": s}
		if to.local {
			target["namespace"] = ref.Namespace
		}
		return node{"t": "ref", "ref": target, "text": s, "copy": s}
	}
	return text(s)
}

// overviewed is what the overview reads of one besides its cells.
type overviewed struct {
	Metadata Meta
	Spec     struct {
		Tolerations                []toleration
		Containers, InitContainers []container
		Template                   struct {
			Spec struct{ Tolerations []toleration }
		}
	}
	Status struct {
		Conditions                               []any
		ContainerStatuses, InitContainerStatuses []containerStatus
	}
}

type toleration struct {
	Key, Operator, Value, Effect string
	TolerationSeconds            *int64
}

func (t toleration) String() string {
	or := func(s, other string) string {
		if s == "" {
			return other
		}
		return s
	}
	out := or(t.Key, "*")
	if t.Operator == "Exists" {
		out += " Exists"
	} else {
		out += " =" + t.Value
	}
	out += " — " + or(t.Effect, "All")
	if t.TolerationSeconds != nil {
		out += fmt.Sprintf(" (%ds)", *t.TolerationSeconds)
	}
	return out
}

type container struct {
	Name, Image string
	Ports       []struct {
		Name, Protocol string
		ContainerPort  int
	}
}

type containerStatus struct {
	Name         string
	Ready        bool
	RestartCount int
	State        map[string]struct{ Reason string }
}

// containers are the rows of the containers of a pod, first those that prepare
// it.
func (o *overviewed) containers() []node {
	var rows []node
	add := func(containers []container, statuses []containerStatus, prepares bool) {
		for _, c := range containers {
			var ports []string
			for _, p := range c.Ports {
				port := strconv.Itoa(p.ContainerPort)
				if p.Protocol != "" {
					port += "/" + p.Protocol
				}
				ports = append(ports, port)
			}
			state, ready, restarts := text("Waiting"), node{"t": "text", "state": "empty", "empty": "—"}, text("0")
			if i := slices.IndexFunc(statuses, func(s containerStatus) bool { return s.Name == c.Name }); i >= 0 {
				for kind, s := range statuses[i].State {
					said := strings.ToUpper(kind[:1]) + kind[1:]
					if s.Reason != "" {
						said = s.Reason
					}
					state = node{"t": "badge", "text": said, "tone": tone.Of(said)}
				}
				ready, restarts = node{"t": "bool", "value": statuses[i].Ready}, text(strconv.Itoa(statuses[i].RestartCount))
			}
			name := text(c.Name)
			if prepares {
				name["text"] = c.Name + " (init)"
			}
			rows = append(rows, node{"k": fmt.Sprint(len(rows), " ", c.Name), "cells": []node{name, state, ready, restarts, text(c.Image), text(strings.Join(ports, ", "))}})
		}
	}
	add(o.Spec.InitContainers, o.Status.InitContainerStatuses, true)
	add(o.Spec.Containers, o.Status.ContainerStatuses, false)
	return rows
}
