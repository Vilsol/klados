package panel

import (
	"encoding/json"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

// overviewFields are those of the object's kind, if the template shows them.
func (in *inputs) overviewFields() []resource.OverviewField {
	if !in.deps.Overview || in.m.cfg.Descriptors == nil {
		return nil
	}
	if d := in.m.cfg.Descriptors.Descriptor(in.req.Target.GVR); d != nil {
		return d.OverviewFields
	}
	return nil
}

func fieldCells(fields []resource.OverviewField) []string {
	var ids []string
	for _, f := range fields {
		ids = append(ids, f.Cell())
	}
	return ids
}

// overviewOf is the fields as the Projector computed them for rec.
func overviewOf(rec *realtime.Record, fields []resource.OverviewField) []ui.OverviewField {
	out := make([]ui.OverviewField, len(fields))
	for i, f := range fields {
		o := ui.OverviewField{Label: f.Label, Plugin: f.Plugin, Expr: f.Expr, As: string(f.RenderType)}
		switch cell, ok := rec.Cell(f.Cell()); {
		case !ok, cell.Kind() == realtime.CellUnavailable, cell.Kind() == realtime.CellError:
			o.State = "unavailable"
		case cell.Kind() == realtime.CellPending:
			o.State = "pending"
		default:
			o.Value = valueOf(cell)
		}
		out[i] = o
	}
	return out
}

func valueOf(c realtime.Cell) (v any) {
	switch c.Kind() {
	case realtime.CellString:
		return c.Str()
	case realtime.CellInt:
		return c.Int()
	case realtime.CellDouble:
		return c.Double()
	case realtime.CellBool:
		return c.Bool()
	case realtime.CellTime:
		return c.Time()
	case realtime.CellJSON:
		_ = json.Unmarshal(c.JSON(), &v)
	}
	return v
}
