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
			Key:     t.GetKey(),
			Values:  t.GetValues(),
		})
	}
	return out
}

// toRow is rec as a client sees it while latest is the newest column set.
func toRow(id uint32, rec *realtime.Record, latest *realtime.ColumnSet, columns []string) *kladosv1.Row {
	row := &kladosv1.Row{
		RowId:     id,
		Uid:       rec.UID,
		Namespace: rec.Namespace,
		Name:      rec.Name,
		Version:   rec.Version,
		Cells:     toCells(rec, latest, columns),
	}
	// Feature load_details (always announced): full rows leave it unset.
	if rec.MetadataOnly {
		row.Fidelity = kladosv1.ObjectFidelity_OBJECT_FIDELITY_METADATA
	}
	return row
}

func toCells(rec *realtime.Record, latest *realtime.ColumnSet, ids []string) []*kladosv1.Cell {
	cells := make([]*kladosv1.Cell, len(ids))
	for i, id := range ids {
		cells[i] = toCell(cellIn(rec, latest, id))
	}
	return cells
}

func cellIn(rec *realtime.Record, latest *realtime.ColumnSet, id string) realtime.Cell {
	if c, ok := rec.CellIn(latest, id); ok {
		return c
	}
	return realtime.StateCell(realtime.CellUnavailable)
}

// outdated reports whether a client that was sent rec's cells while held was
// the newest set must be sent them again now that latest is. The set then
// returned to one rec was computed on (a plugin reloaded with the same
// templates), so no new Record will bring them. Every other change of the set
// ends in a new Record.Version once the Store's backfill reached rec
// (store/backfill.go); until then the client keeps what it shows.
func outdated(rec *realtime.Record, held, latest *realtime.ColumnSet, ids []string) bool {
	if held == latest {
		return false
	}
	behind := rec.Columns != latest
	for _, id := range ids {
		now := cellIn(rec, latest, id)
		if behind && now.IsState() {
			continue
		}
		if now != cellIn(rec, held, id) {
			return true
		}
	}
	return false
}

// Row is rec as a Session sends it, with these columns.
func Row(id uint32, rec *realtime.Record, columns []string) *kladosv1.Row {
	return toRow(id, rec, rec.Columns.Latest(), columns)
}

// Status is st as a Session sends it.
func Status(viewID, queryRev uint32, st realtime.Status) *kladosv1.ViewStatus {
	return &kladosv1.ViewStatus{
		ViewId:          viewID,
		QueryRev:        queryRev,
		State:           kladosv1.SourceState(st.State),
		Message:         st.Message,
		Synced:          uint32(st.Synced),
		Since:           toTimestamp(st.Since),
		Loaded:          clampCount(st.Loaded),
		Expected:        clampCount(st.Expected),
		DetailsPending:  clampCount(st.Details.Pending),
		DetailsLoaded:   clampCount(st.Details.Loaded),
		DetailsOnDemand: st.Details.OnDemand,
		DetailsState:    kladosv1.SourceState(st.Details.State),
		DetailsMessage:  st.Details.Message,
	}
}

// Cell is a cell as a Session sends it.
func Cell(c realtime.Cell) *kladosv1.Cell { return toCell(c) }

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
