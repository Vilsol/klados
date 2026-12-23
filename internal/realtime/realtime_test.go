package realtime_test

import (
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// The Go enums are converted to and from the proto ones by cast.
func TestEnumMirrors(t *testing.T) {
	states := map[realtime.SourceState]string{
		realtime.StateUnspecified:  "SOURCE_STATE_UNSPECIFIED",
		realtime.StateSyncing:      "SOURCE_STATE_SYNCING",
		realtime.StateLive:         "SOURCE_STATE_LIVE",
		realtime.StateRelisting:    "SOURCE_STATE_RELISTING",
		realtime.StatePartial:      "SOURCE_STATE_PARTIAL",
		realtime.StateForbidden:    "SOURCE_STATE_FORBIDDEN",
		realtime.StateUnsupported:  "SOURCE_STATE_UNSUPPORTED",
		realtime.StatePolling:      "SOURCE_STATE_POLLING",
		realtime.StateDisconnected: "SOURCE_STATE_DISCONNECTED",
		realtime.StateTooLarge:     "SOURCE_STATE_TOO_LARGE",
		realtime.StateError:        "SOURCE_STATE_ERROR",
		realtime.StateInvalidQuery: "SOURCE_STATE_INVALID_QUERY",
	}
	testza.AssertEqual(t, len(kladosv1.SourceState_name), len(states))
	for v, name := range states {
		testza.AssertEqual(t, kladosv1.SourceState_value[name], int32(v), name)
	}

	fields := map[realtime.FilterField]string{
		realtime.FilterUnspecified: "FIELD_UNSPECIFIED",
		realtime.FilterName:        "FIELD_NAME",
		realtime.FilterNamespace:   "FIELD_NAMESPACE",
		realtime.FilterLabel:       "FIELD_LABEL",
		realtime.FilterAnnotation:  "FIELD_ANNOTATION",
		realtime.FilterOwnerUID:    "FIELD_OWNER_UID",
		realtime.FilterCell:        "FIELD_CELL",
	}
	testza.AssertEqual(t, len(kladosv1.FilterTerm_Field_name), len(fields))
	for v, name := range fields {
		testza.AssertEqual(t, kladosv1.FilterTerm_Field_value[name], int32(v), name)
	}

	facets := map[realtime.FacetKind]string{
		realtime.FacetUnspecified:     "KIND_UNSPECIFIED",
		realtime.FacetLabelKey:        "KIND_LABEL_KEY",
		realtime.FacetLabelValue:      "KIND_LABEL_VALUE",
		realtime.FacetAnnotationKey:   "KIND_ANNOTATION_KEY",
		realtime.FacetAnnotationValue: "KIND_ANNOTATION_VALUE",
		realtime.FacetNamespace:       "KIND_NAMESPACE",
		realtime.FacetCell:            "KIND_CELL",
	}
	testza.AssertEqual(t, len(kladosv1.FacetRequest_Kind_name), len(facets))
	for v, name := range facets {
		testza.AssertEqual(t, kladosv1.FacetRequest_Kind_value[name], int32(v), name)
	}

	codes := map[realtime.ErrorCode]string{
		realtime.CodeUnspecified:        "ERROR_CODE_UNSPECIFIED",
		realtime.CodeInvalidArgument:    "ERROR_CODE_INVALID_ARGUMENT",
		realtime.CodeResourceExhausted:  "ERROR_CODE_RESOURCE_EXHAUSTED",
		realtime.CodeNotFound:           "ERROR_CODE_NOT_FOUND",
		realtime.CodeAlreadyExists:      "ERROR_CODE_ALREADY_EXISTS",
		realtime.CodeFailedPrecondition: "ERROR_CODE_FAILED_PRECONDITION",
		realtime.CodePermissionDenied:   "ERROR_CODE_PERMISSION_DENIED",
		realtime.CodeUnimplemented:      "ERROR_CODE_UNIMPLEMENTED",
		realtime.CodeUnavailable:        "ERROR_CODE_UNAVAILABLE",
		realtime.CodeInternal:           "ERROR_CODE_INTERNAL",
	}
	testza.AssertEqual(t, len(kladosv1.ErrorCode_name), len(codes))
	for v, name := range codes {
		testza.AssertEqual(t, kladosv1.ErrorCode_value[name], int32(v), name)
	}

	panels := map[realtime.PanelStatus]string{
		realtime.PanelUnspecified: "PANEL_STATUS_UNSPECIFIED",
		realtime.PanelLoading:     "PANEL_STATUS_LOADING",
		realtime.PanelLive:        "PANEL_STATUS_LIVE",
		realtime.PanelStale:       "PANEL_STATUS_STALE",
		realtime.PanelError:       "PANEL_STATUS_ERROR",
	}
	testza.AssertEqual(t, len(kladosv1.PanelStatus_name), len(panels))
	for v, name := range panels {
		testza.AssertEqual(t, kladosv1.PanelStatus_value[name], int32(v), name)
	}
}

func TestCompareNatural(t *testing.T) {
	ordered := []string{"a", "B", "web-2", "Web-3", "web-10", "web-010x", "zeta"}
	for i := 1; i < len(ordered); i++ {
		testza.AssertEqual(t, -1, realtime.CompareNatural(ordered[i-1], ordered[i]), ordered[i-1]+" < "+ordered[i])
		testza.AssertEqual(t, 1, realtime.CompareNatural(ordered[i], ordered[i-1]))
	}
	testza.AssertEqual(t, 0, realtime.CompareNatural("x", "x"))
}

func TestCompareRecords(t *testing.T) {
	cols := realtime.NewColumnSet(1, []string{realtime.SortCellID("n")})
	rec := func(uid string, c realtime.Cell) *realtime.Record {
		return &realtime.Record{UID: uid, Columns: cols, Cells: []realtime.Cell{c}}
	}
	sort := realtime.Sort{ColumnID: "n"}
	now := time.Now()
	ordered := []*realtime.Record{
		rec("a", realtime.IntCell(1)),
		rec("b", realtime.DoubleCell(1.5)),
		rec("c", realtime.IntCell(2)),
		rec("d", realtime.TimeCell(now)),
		rec("e", realtime.StringCell("x")),
		rec("f", realtime.BoolCell(false)),
		rec("g", realtime.JSONCell([]byte(`{}`))),
		rec("h", realtime.Cell{}),
		rec("i", realtime.StateCell(realtime.CellPending)),
	}
	for i := 1; i < len(ordered); i++ {
		testza.AssertEqual(t, -1, realtime.CompareRecords(ordered[i-1], ordered[i], sort), ordered[i].UID)
	}
	desc := realtime.Sort{ColumnID: "n", Descending: true}
	testza.AssertEqual(t, -1, realtime.CompareRecords(ordered[2], ordered[0], desc))
	testza.AssertEqual(t, -1, realtime.CompareRecords(ordered[0], ordered[7], desc), "nulls sort last in both directions")
	testza.AssertEqual(t, -1, realtime.CompareRecords(rec("a", realtime.IntCell(1)), rec("b", realtime.IntCell(1)), desc), "UID breaks ties ascending")
}

func TestFilterTermMatches(t *testing.T) {
	r := &realtime.Record{Name: "Web-1", Namespace: "prod", Labels: map[string]string{"app": "web"}, OwnerUIDs: []string{"o1"},
		Columns: realtime.NewColumnSet(1, []string{"phase", "n", "none", "late", "gone", "list"}),
		Cells: []realtime.Cell{
			realtime.StringCell("Running"), realtime.IntCell(3), {}, realtime.StateCell(realtime.CellPending), realtime.StateCell(realtime.CellError), realtime.JSONCell([]byte(`["a"]`)),
		}}
	cell := func(id string, negated bool, values ...string) realtime.FilterTerm {
		return realtime.FilterTerm{Field: realtime.FilterCell, Key: id, Values: values, Negated: negated}
	}
	cases := []struct {
		term realtime.FilterTerm
		want bool
	}{
		{realtime.FilterTerm{Field: realtime.FilterName, Value: "web"}, true},
		{realtime.FilterTerm{Field: realtime.FilterName, Value: "web", Negated: true}, false},
		{realtime.FilterTerm{Field: realtime.FilterNamespace, Value: "pro"}, false},
		{realtime.FilterTerm{Field: realtime.FilterLabel, Value: "app"}, true},
		{realtime.FilterTerm{Field: realtime.FilterLabel, Value: "app=db"}, false},
		{realtime.FilterTerm{Field: realtime.FilterAnnotation, Value: "x"}, false},
		{realtime.FilterTerm{Field: realtime.FilterOwnerUID, Value: "o1"}, true},
		{cell("phase", false, "Pending", "Running"), true},
		{cell("phase", true, "Pending", "Running"), false},
		{cell("phase", false, "running"), false},
		{cell("n", false, "3"), true},
		{cell("none", false, ""), true},
		{cell("phase", true, ""), true},
		{cell("late", false, ""), false},
		{cell("late", true, ""), false},
		{cell("gone", false, ""), false},
		{cell("gone", true, "Running"), true},
		{cell("list", true, `["a"]`), true},
		{cell("nowhere", false, ""), false},
		{cell("nowhere", true, "x"), false},
	}
	for _, tc := range cases {
		testza.AssertEqual(t, tc.want, tc.term.Matches(r), tc.term)
	}
}
