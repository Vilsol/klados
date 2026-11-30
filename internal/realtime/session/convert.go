package session

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
)

func toQuery(q *kladosv1.ViewQuery) realtime.Query {
	out := realtime.Query{
		Scope: realtime.Scope{
			Context:       q.GetContext(),
			GVR:           q.GetGvr(),
			Namespaces:    q.GetNamespaces(),
			FieldSelector: q.GetFieldSelector(),
		},
		Filter: realtime.Filter{CEL: q.GetFilter().GetCel()},
		Sort:   realtime.Sort{ColumnID: q.GetSort().GetColumnId(), Descending: q.GetSort().GetDescending()},
	}
	for _, t := range q.GetFilter().GetTerms() {
		out.Filter.Terms = append(out.Filter.Terms, realtime.FilterTerm{
			Field:   realtime.FilterField(t.GetField()),
			Value:   t.GetValue(),
			Negated: t.GetNegated(),
		})
	}
	return out
}

func toRow(id uint32, rec *realtime.Record, columns []string) *kladosv1.Row {
	row := &kladosv1.Row{
		RowId:     id,
		Uid:       rec.UID,
		Namespace: rec.Namespace,
		Name:      rec.Name,
		Version:   rec.Version,
		Cells:     toCells(rec, columns),
	}
	// Feature load_details (always announced): full rows leave it unset.
	if rec.MetadataOnly {
		row.Fidelity = kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA
	}
	return row
}

func toCells(rec *realtime.Record, ids []string) []*kladosv1.Cell {
	cells := make([]*kladosv1.Cell, len(ids))
	for i, id := range ids {
		c, ok := rec.Cell(id)
		if !ok {
			c = realtime.StateCell(realtime.CellUnavailable)
		}
		cells[i] = toCell(c)
	}
	return cells
}

func toCell(c realtime.Cell) *kladosv1.Cell {
	switch c.Kind() {
	case realtime.CellString:
		return &kladosv1.Cell{V: &kladosv1.Cell_S{S: c.Str()}}
	case realtime.CellInt:
		return &kladosv1.Cell{V: &kladosv1.Cell_I{I: c.Int()}}
	case realtime.CellDouble:
		return &kladosv1.Cell{V: &kladosv1.Cell_D{D: c.Double()}}
	case realtime.CellBool:
		return &kladosv1.Cell{V: &kladosv1.Cell_B{B: c.Bool()}}
	case realtime.CellTime:
		return &kladosv1.Cell{V: &kladosv1.Cell_T{T: timestamppb.New(c.Time())}}
	case realtime.CellJSON:
		return &kladosv1.Cell{V: &kladosv1.Cell_Json{Json: c.JSON()}}
	case realtime.CellPending:
		return &kladosv1.Cell{V: &kladosv1.Cell_State{State: kladosv1.CellState_CELL_STATE_PENDING}}
	case realtime.CellUnavailable:
		return &kladosv1.Cell{V: &kladosv1.Cell_State{State: kladosv1.CellState_CELL_STATE_UNAVAILABLE}}
	case realtime.CellError:
		return &kladosv1.Cell{V: &kladosv1.Cell_State{State: kladosv1.CellState_CELL_STATE_ERROR}}
	default:
		return &kladosv1.Cell{}
	}
}

func toTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}
