package resource

import (
	"fmt"
	"math"
	"sync"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/realtime"
)

type RenderType string

const (
	RenderText         RenderType = "text"
	RenderBadge        RenderType = "badge"
	RenderAge          RenderType = "age"
	RenderProgress     RenderType = "progress"
	RenderContainers   RenderType = "containers"
	RenderControlledBy RenderType = "controlledBy"
	// RenderUsage is of the native client: what a pod or a node uses, which is in
	// no cell of the server's.
	RenderUsage RenderType = "usage"
)

type AlignType string

const (
	AlignLeft   AlignType = "left"
	AlignRight  AlignType = "right"
	AlignCenter AlignType = "center"
)

type Column struct {
	// ID is what views, sorts and column preferences reference; empty means
	// Name (see ColumnID).
	ID         string     `json:"id,omitempty"`
	Name       string     `json:"name"`
	Expr       string     `json:"expr"`
	RenderType RenderType `json:"renderType"`
	Width      int        `json:"width,omitempty"`
	Align      AlignType  `json:"align,omitempty"`
	Hidden     bool       `json:"hidden,omitempty"`
	// SortExpr orders the column by another expression than the one shown;
	// empty sorts by Expr.
	SortExpr string `json:"sortExpr,omitempty"`
	// Inputs are extra named expressions the renderer receives next to the
	// value, as cells "<id>:<name>".
	Inputs map[string]string `json:"inputs,omitempty"`
	// FromJSONPath marks Expr as translated from a CRD printer column's
	// JSONPath (GenerateDescriptor): where the object has a value of another
	// type than the path expects, the cell is empty, as kubectl prints nothing.
	FromJSONPath bool `json:"-"`
	// TemplateOf names the plugin load a template cell comes from (its
	// plugin name, "#", its load number): such a column is the realtime cell
	// cel:<Expr>, its ID, kept in the set while the plugin is loaded
	// (docs/PLUGIN_UI.md, T12). Name, RenderType and the rest are unused.
	TemplateOf string `json:"-"`
}

// ColumnID returns the column's stable id: ID, or Name when ID is empty.
func (c Column) ColumnID() string {
	if c.ID != "" {
		return c.ID
	}
	return c.Name
}

type OverviewField struct {
	Label      string     `json:"label"`
	Expr       string     `json:"expr"`
	RenderType RenderType `json:"renderType"`
	// Plugin is whose descriptor has it; empty for klados' own.
	Plugin string `json:"plugin,omitempty"`
}

// Cell is the id of the cell that the Projector has for the field.
func (f OverviewField) Cell() string { return "overview:" + f.Label }

type Action struct {
	Name           string `json:"name"`
	Label          string `json:"label"`
	DisabledWhen   string `json:"disabledWhen,omitempty"`
	DisabledReason string `json:"disabledReason,omitempty"`
}

type Descriptor struct {
	Group          string          `json:"group"`
	Version        string          `json:"version"`
	Resource       string          `json:"resource"`
	Kind           string          `json:"kind,omitempty"`
	Columns        []Column        `json:"columns"`
	OverviewFields []OverviewField `json:"overviewFields,omitempty"`
	DetailPanels   []string        `json:"detailPanels,omitempty"`
	Actions        []Action        `json:"actions,omitempty"`
	// Without are tabs and actions of klados that a plugin leaves out on the page of
	// a kind that klados knows from the cluster alone (WithPlugins).
	Without       []string `json:"without,omitempty"`
	ClusterScoped bool     `json:"clusterScoped,omitempty"`
	// IsVirtual marks a descriptor as backed by a VirtualBackend rather than
	// the dynamic Kubernetes client. The Engine dispatches to a registered
	// virtual backend when this is true.
	IsVirtual bool `json:"isVirtual,omitempty"`
	// GroupLabel is a synthetic sidebar group label (e.g. "Helm"). Optional.
	GroupLabel string `json:"groupLabel,omitempty"`
	// Available signals whether the descriptor is currently usable on the
	// active cluster. Defaults to true; toggled by the registry via
	// SetAvailable for capability-gated entries (e.g. Helm releases when no
	// helm secrets are present yet).
	//
	// Read this field via Registry.IsAvailable(gvr) — direct access races with
	// concurrent SetAvailable calls. The JSON tag is preserved so the field
	// serializes correctly when the Registry snapshots descriptors for the
	// frontend under its own lock.
	Available bool `json:"available"`
	// LoadPlan is how the realtime engine loads the kind (section 22.3);
	// nil loads it in one full sweep. A plugin's loadPlan counts only for a
	// GVR without a built-in descriptor.
	LoadPlan *LoadPlanSpec `json:"loadPlan,omitempty"`
	// Plugin is the plugin it comes from. klados sets it, whatever the
	// descriptor says.
	Plugin string `json:"plugin,omitempty"`
	// KladosColumns: the user has klados' own columns instead of the plugin's,
	// which are left out.
	KladosColumns bool `json:"kladosColumns,omitempty"`
}

// LoadPlanSpec is a descriptor's loadPlan, data the engine turns into a
// realtime.LoadPlan and checks with realtime.ValidatePlan.
type LoadPlanSpec struct {
	// LoadPlanNever opts the kind out of metadata first; "" lets the
	// settings decide.
	MetadataFirst string `json:"metadataFirst,omitempty"`
	// The steady-state steps; none means one full step.
	Steps []LoadStepSpec `json:"steps,omitempty"`
}

// LoadPlanNever is LoadPlanSpec.MetadataFirst for a kind that never loads
// metadata first (Events).
const LoadPlanNever = "never"

type LoadStepSpec struct {
	// field=value and field!=value terms.
	FieldSelector string `json:"fieldSelector,omitempty"`
	// "full" (default) or "metadata".
	Fidelity string `json:"fidelity,omitempty"`
	// Metadata steps only: constant cells by column id; strings, numbers
	// and bools. A number with no fraction (JSON and YAML decode it as a
	// float64) becomes an IntCell, like the enricher-computed cells it
	// stands in for.
	Cells map[string]any `json:"cells,omitempty"`
}

// Plan is the plan s declares, without a first sweep (the settings add it),
// checked with realtime.ValidatePlan; DefaultPlan for nil s or no steps.
func (s *LoadPlanSpec) Plan() (realtime.LoadPlan, error) {
	if s == nil {
		return realtime.DefaultPlan(), nil
	}
	if s.MetadataFirst != "" && s.MetadataFirst != LoadPlanNever {
		return realtime.LoadPlan{}, fmt.Errorf("metadataFirst %q is neither empty nor %q", s.MetadataFirst, LoadPlanNever)
	}
	if len(s.Steps) == 0 {
		return realtime.DefaultPlan(), nil
	}
	var p realtime.LoadPlan
	for i, spec := range s.Steps {
		step := realtime.LoadStep{FieldSelector: spec.FieldSelector}
		switch spec.Fidelity {
		case "", "full":
			step.Fidelity = realtime.FidelityFull
		case "metadata":
			step.Fidelity = realtime.FidelityMetadata
		default:
			return realtime.LoadPlan{}, fmt.Errorf("step %d: fidelity %q is neither full nor metadata", i, spec.Fidelity)
		}
		for id, v := range spec.Cells {
			c, err := constantCell(v)
			if err != nil {
				return realtime.LoadPlan{}, fmt.Errorf("step %d: cell %q: %w", i, id, err)
			}
			if step.Cells == nil {
				step.Cells = map[string]realtime.Cell{}
			}
			step.Cells[id] = c
		}
		p.Steps = append(p.Steps, step)
	}
	if err := realtime.ValidatePlan(p); err != nil {
		return realtime.LoadPlan{}, err
	}
	return p, nil
}

func constantCell(v any) (realtime.Cell, error) {
	switch v := v.(type) {
	case string:
		return realtime.StringCell(v), nil
	case bool:
		return realtime.BoolCell(v), nil
	case int:
		return realtime.IntCell(int64(v)), nil
	case int64:
		return realtime.IntCell(v), nil
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
			return realtime.IntCell(int64(v)), nil
		}
		return realtime.DoubleCell(v), nil
	}
	return realtime.Cell{}, fmt.Errorf("%T is not a string, number or bool", v)
}

func (d *Descriptor) GVR() string {
	g := d.Group
	if g == "" {
		g = "core"
	}
	return fmt.Sprintf("%s.%s.%s", g, d.Version, d.Resource)
}

type Registry struct {
	mu          sync.RWMutex
	descriptors map[string]*Descriptor
}

func NewRegistry() (*Registry, error) {
	return &Registry{descriptors: make(map[string]*Descriptor)}, nil
}

func (r *Registry) Register(d *Descriptor) error {
	if err := r.Validate(d); err != nil {
		return err
	}
	// A copy: klados' own are the same for every registry, and each has its own
	// Available.
	own := *d
	own.Available = true
	r.mu.Lock()
	r.descriptors[d.GVR()] = &own
	r.mu.Unlock()
	return nil
}

// SetAvailable toggles the Available flag for a registered descriptor. Safe
// for concurrent use. No-op if the GVR isn't registered.
func (r *Registry) SetAvailable(gvr string, available bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d, ok := r.descriptors[gvr]; ok {
		d.Available = available
	}
}

// IsAvailable returns the current Available flag for the registered
// descriptor. Returns false if the GVR isn't registered. This is the
// race-free way to read availability — direct access to Descriptor.Available
// races with SetAvailable.
func (r *Registry) IsAvailable(gvr string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.descriptors[gvr]
	return ok && d.Available
}

// Validate checks all CEL expressions in d without storing it.
func (r *Registry) Validate(d *Descriptor) error {
	for _, col := range d.Columns {
		if err := r.parse(col.Expr); err != nil {
			return fmt.Errorf("column %q expr %q: %w", col.Name, col.Expr, err)
		}
		if col.SortExpr != "" {
			if err := r.parse(col.SortExpr); err != nil {
				return fmt.Errorf("column %q sortExpr %q: %w", col.Name, col.SortExpr, err)
			}
		}
		for name, expr := range col.Inputs {
			if err := r.parse(expr); err != nil {
				return fmt.Errorf("column %q input %q expr %q: %w", col.Name, name, expr, err)
			}
		}
	}
	for _, f := range d.OverviewFields {
		if err := r.parse(f.Expr); err != nil {
			return fmt.Errorf("overview field %q expr %q: %w", f.Label, f.Expr, err)
		}
	}
	for _, a := range d.Actions {
		if a.DisabledWhen == "" {
			continue
		}
		if err := r.parse(a.DisabledWhen); err != nil {
			return fmt.Errorf("action %q disabledWhen %q: %w", a.Name, a.DisabledWhen, err)
		}
	}
	return nil
}

func (r *Registry) parse(expr string) error {
	return celenv.Default().Syntax(expr)
}

func (r *Registry) Get(gvr string) (*Descriptor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.descriptors[gvr]
	return d, ok
}

func (r *Registry) List() []*Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Descriptor, 0, len(r.descriptors))
	for _, d := range r.descriptors {
		out = append(out, d)
	}
	return out
}

// Snapshot returns a value-copy of every registered descriptor under the
// registry's read lock. Use this when serializing descriptors to the frontend
// or any other consumer that needs a stable read of dynamic fields like
// Available without racing concurrent SetAvailable calls.
func (r *Registry) Snapshot() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Descriptor, 0, len(r.descriptors))
	for _, d := range r.descriptors {
		out = append(out, *d)
	}
	return out
}
