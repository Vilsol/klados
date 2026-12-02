package resource

import (
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/Vilsol/klados/internal/cluster"
)

// This file ports frontend/src/lib/registry/generator.ts, which builds the
// descriptor of a discovered kind without a built-in or plugin descriptor
// (CRDs above all): the realtime engine computes those columns on the
// server, under the same ids (column names) the frontend's list asks for.
// testdata/discovery_descriptors.json, written from generator.ts, keeps the
// two identical; change both together.

var universalPanels = []string{"overview", "yaml", "events", "conditions", "metadata", "related", "drift"}

// JSONPathToCEL is generator.ts's jsonPathToCEL: a printer column's JSONPath
// as a CEL expression, or "" for a path with an index, filter or quoted key
// ("[", "?" or "@"), whose column is then left out. Anything else passes
// through with its leading "$." or "." removed, so the result is cluster
// input that must be compiled like any other untrusted expression.
func JSONPathToCEL(jsonPath string) string {
	if jsonPath == "" {
		return ""
	}
	p := strings.TrimPrefix(jsonPath, "$.")
	p = strings.TrimPrefix(p, ".")
	if strings.ContainsAny(p, "[?@") {
		return ""
	}
	return p
}

func crdTypeToRenderType(t string) RenderType {
	switch t {
	case "date":
		return RenderAge
	case "boolean":
		return RenderBadge
	}
	return RenderText
}

// GenerateDescriptor is generator.ts's generateDescriptor: Name, Namespace
// (namespaced kinds), the printer columns whose JSONPath translates and whose
// name is not taken yet, Replicas for a kind with a scale subresource, then
// Age. Column ids are the names.
func GenerateDescriptor(r cluster.APIResource) *Descriptor {
	group, version, res := splitGVR(r.GVR)

	columns := []Column{{Name: "Name", Expr: "metadata.name", RenderType: RenderText}}
	if r.Namespaced {
		columns = append(columns, Column{Name: "Namespace", Expr: "metadata.namespace", RenderType: RenderText})
	}
	taken := map[string]bool{"Age": true}
	for _, c := range columns {
		taken[c.Name] = true
	}
	for _, pc := range r.PrinterColumns {
		expr := JSONPathToCEL(pc.JSONPath)
		if expr == "" || taken[pc.Name] {
			continue
		}
		columns = append(columns, Column{Name: pc.Name, Expr: expr, RenderType: crdTypeToRenderType(pc.Type), Hidden: pc.Priority > 0})
		taken[pc.Name] = true
	}
	if r.Subresources.Scale {
		path := ".spec.replicas"
		if r.ScaleSpec != nil {
			path = r.ScaleSpec.SpecReplicasPath
		}
		if expr := JSONPathToCEL(path); !taken["Replicas"] && expr != "" {
			columns = append(columns, Column{Name: "Replicas", Expr: expr, RenderType: RenderText})
		}
	}
	columns = append(columns, Column{Name: "Age", Expr: "metadata.creationTimestamp", RenderType: RenderAge})

	panels := slices.Clone(universalPanels)
	if r.Subresources.Status {
		panels = append(panels, "status")
	}
	actions := []Action{{Name: "edit-yaml", Label: "Edit YAML"}, {Name: "delete", Label: "Delete"}}
	if r.Subresources.Scale {
		actions = append([]Action{{Name: "scale", Label: "Scale"}}, actions...)
	}
	var overview []OverviewField
	if r.Namespaced {
		overview = append(overview, OverviewField{Label: "Namespace", Expr: "metadata.namespace", RenderType: RenderText})
	}
	overview = append(overview, OverviewField{Label: "Age", Expr: "metadata.creationTimestamp", RenderType: RenderAge})

	return &Descriptor{
		Group:          group,
		Version:        version,
		Resource:       res,
		Kind:           r.Kind,
		Columns:        columns,
		OverviewFields: overview,
		DetailPanels:   panels,
		Actions:        actions,
		ClusterScoped:  !r.Namespaced,
	}
}

// splitGVR is generator.ts's splitGVR; "core" stays the group of core kinds.
func splitGVR(gvr string) (group, version, res string) {
	last := strings.LastIndex(gvr, ".")
	if last < 0 {
		return "", "", gvr
	}
	second := strings.LastIndex(gvr[:last], ".")
	if second < 0 {
		return "", "", gvr
	}
	return gvr[:second], gvr[second+1 : last], gvr[last+1:]
}

// DiscoveryDescriptors derives descriptors from the discovery results of every
// context, one per GVR and not per context, which the frontend's list (keyed
// by GVR) needs. The first context to report a discovery result (in practice
// the first connected) supplies the descriptor of each GVR it lists; a later
// context's printer columns for the same GVR are ignored while it lists it,
// and its own rediscoveries (a CRD changed) replace them. Clusters rarely
// disagree on a CRD's printer columns; when they do, the other contexts
// show the first one's.
type DiscoveryDescriptors struct {
	// check reports whether the Projector compiles an expression; a column
	// whose expression does not compile is left out, so its id is
	// unavailable and the kind's other columns are unaffected.
	check func(expr string) error

	mu sync.Mutex
	// Contexts in the order of their first discovery result.
	order   []string
	byCtx   map[string]map[string]cluster.APIResource
	derived map[string]*Descriptor
	// The GVRs Get was asked for. Only their changes are reported: a kind
	// with a built-in or plugin descriptor is never asked, and its
	// discovery entry changes nothing.
	asked map[string]bool
}

func NewDiscoveryDescriptors(check func(expr string) error) *DiscoveryDescriptors {
	return &DiscoveryDescriptors{check: check, byCtx: map[string]map[string]cluster.APIResource{}, derived: map[string]*Descriptor{}, asked: map[string]bool{}}
}

// Update takes context's latest discovery result and returns the GVRs, among
// those Get was asked for, whose derived descriptor changed, sorted.
func (d *DiscoveryDescriptors) Update(context string, resources []cluster.APIResource) []string {
	next := make(map[string]cluster.APIResource, len(resources))
	for _, r := range resources {
		next[r.GVR] = r
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	prev, known := d.byCtx[context]
	if !known && len(next) == 0 {
		return nil
	}
	affected := map[string]cluster.APIResource{}
	for gvr := range prev {
		affected[gvr], _ = d.winnerLocked(gvr)
	}
	for gvr := range next {
		affected[gvr], _ = d.winnerLocked(gvr)
	}
	if !known {
		d.order = append(d.order, context)
	}
	d.byCtx[context] = next
	var changed []string
	for gvr, before := range affected {
		after, _ := d.winnerLocked(gvr)
		if reflect.DeepEqual(before, after) {
			continue
		}
		delete(d.derived, gvr)
		if d.asked[gvr] {
			changed = append(changed, gvr)
		}
	}
	slices.Sort(changed)
	return changed
}

func (d *DiscoveryDescriptors) winnerLocked(gvr string) (cluster.APIResource, bool) {
	for _, c := range d.order {
		if r, ok := d.byCtx[c][gvr]; ok {
			return r, true
		}
	}
	return cluster.APIResource{}, false
}

// Get returns the derived descriptor of gvr, nil when no context's discovery
// lists it. The result is shared and must not be modified.
func (d *DiscoveryDescriptors) Get(gvr string) *Descriptor {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked[gvr] = true
	if desc, ok := d.derived[gvr]; ok {
		return desc
	}
	r, ok := d.winnerLocked(gvr)
	if !ok {
		return nil
	}
	desc := GenerateDescriptor(r)
	desc.Columns = slices.DeleteFunc(desc.Columns, func(c Column) bool { return d.check(c.Expr) != nil })
	d.derived[gvr] = desc
	return desc
}
