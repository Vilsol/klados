package list

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/resource"
)

var noon = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

func cellOf(c realtime.Cell, as resource.RenderType, metadataOnly bool, d realtime.Details) Cell {
	rec := &realtime.Record{Columns: realtime.NewColumnSet(1, []string{"c"}), Cells: []realtime.Cell{c}, MetadataOnly: metadataOnly}
	out := (&formatter{details: d}).cell(rec, Column{ID: "c", Type: as})
	out.tick(noon)
	return out
}

func TestCells(t *testing.T) {
	str, js := realtime.StringCell, func(s string) realtime.Cell { return realtime.JSONCell([]byte(s)) }
	for name, tc := range map[string]struct {
		cell realtime.Cell
		as   resource.RenderType
		kind Kind
		text string
		tone Tone
	}{
		"text":                 {str("abc"), resource.RenderText, Text, "abc", NoTone},
		"int":                  {realtime.IntCell(-3), resource.RenderText, Text, "-3", NoTone},
		"double":               {realtime.DoubleCell(1.5), resource.RenderText, Text, "1.5", NoTone},
		"not a number":         {realtime.DoubleCell(math.NaN()), resource.RenderText, Text, "", NoTone},
		"bool":                 {realtime.BoolCell(true), resource.RenderText, Text, "true", NoTone},
		"time as text":         {realtime.TimeCell(noon), resource.RenderText, Text, "2026-01-02T12:00:00Z", NoTone},
		"json":                 {js(`{"a":1}`), resource.RenderText, Text, `{"a":1}`, NoTone},
		"json string":          {js(`"a"`), resource.RenderText, Text, "a", NoTone},
		"json null":            {js(`null`), resource.RenderText, Text, "", NoTone},
		"null":                 {realtime.Cell{}, resource.RenderText, Text, "", NoTone},
		"badge":                {str("Running"), resource.RenderBadge, Badge, "Running", OK},
		"bad badge":            {str("Init:CrashLoopBackOff"), resource.RenderBadge, Badge, "Init:CrashLoopBackOff", Bad},
		"false badge":          {realtime.BoolCell(false), resource.RenderBadge, Badge, "false", Bad},
		"badge without tone":   {str("ClusterIP"), resource.RenderBadge, Badge, "ClusterIP", NoTone},
		"empty badge":          {str(""), resource.RenderBadge, Text, "", NoTone},
		"age":                  {realtime.TimeCell(noon.Add(-90 * time.Minute)), resource.RenderAge, Age, "1h", NoTone},
		"age from a string":    {str("2026-01-01T11:00:00Z"), resource.RenderAge, Age, "1d", NoTone},
		"no age":               {realtime.Cell{}, resource.RenderAge, Text, "", NoTone},
		"progress":             {str("3/4"), resource.RenderProgress, Progress, "3/4", NoTone},
		"progress in words":    {str("some"), resource.RenderProgress, Text, "some", NoTone},
		"owner":                {js(`{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"x"}`), resource.RenderControlledBy, Text, "ReplicaSet", NoTone},
		"no owner":             {realtime.Cell{}, resource.RenderControlledBy, Text, "", NoTone},
		"containers as number": {realtime.IntCell(2), resource.RenderContainers, Text, "2", NoTone},
		"pending":              {realtime.StateCell(realtime.CellPending), resource.RenderBadge, Pending, "…", NoTone},
		"unavailable":          {realtime.StateCell(realtime.CellUnavailable), resource.RenderAge, Unavailable, "—", NoTone},
		"error":                {realtime.StateCell(realtime.CellError), resource.RenderContainers, Failed, "!", Bad},
	} {
		t.Run(name, func(t *testing.T) {
			c := cellOf(tc.cell, tc.as, false, realtime.Details{})
			testza.AssertEqual(t, tc.kind, c.Kind)
			testza.AssertEqual(t, tc.text, c.Text)
			testza.AssertEqual(t, tc.tone, c.Tone)
		})
	}
}

func TestCellsOfAMetadataRow(t *testing.T) {
	pending := realtime.StateCell(realtime.CellPending)
	testza.AssertEqual(t, Loading, cellOf(pending, resource.RenderText, true, realtime.Details{Pending: 3}).Kind)
	testza.AssertEqual(t, NotLoaded, cellOf(pending, resource.RenderText, true, realtime.Details{Pending: 3, OnDemand: true}).Kind)
	absent := (&formatter{}).cell(&realtime.Record{Columns: realtime.NewColumnSet(1, nil)}, Column{ID: "x"})
	testza.AssertEqual(t, Unavailable, absent.Kind)
}

func TestContainersCell(t *testing.T) {
	c := cellOf(realtime.JSONCell([]byte(`{"terminating":true,"containers":[
		{"name":"a","group":"init","state":"completed","restarts":0,"message":"done"},
		{"name":"b","group":"main","state":"crashloop","restarts":4,"message":""}]}`)), resource.RenderContainers, false, realtime.Details{})
	testza.AssertEqual(t, Containers, c.Kind)
	testza.AssertTrue(t, c.Terminating)
	testza.AssertEqual(t, []Container{
		{Name: "a", Group: "init", State: "completed", Message: "done"},
		{Name: "b", Group: "main", State: "crashloop", Restarts: 4},
	}, c.Containers)
	testza.AssertEqual(t, "a done, b crashloop, restarted ×4", c.Text)
}

func TestFraction(t *testing.T) {
	for s, want := range map[string]float32{"3/4": 0.75, "50%": 0.5, "5/4": 1, "0/3": 0, "120 %": 1} {
		f, ok := fraction(s)
		testza.AssertTrue(t, ok, s)
		testza.AssertEqual(t, want, f, s)
	}
	for _, s := range []string{"", "x", "1/0", "a/b", "-1/3", "NaN/2", "7"} {
		_, ok := fraction(s)
		testza.AssertFalse(t, ok, s)
	}
}

// The text is right until the instant age gives, and another one from then on.
func TestAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0s", 59 * time.Second: "59s", time.Minute: "1m", time.Hour - time.Second: "59m", time.Hour: "1h", day - 1: "23h", 30 * day: "30d",
		-30 * time.Second: "0s", -59*time.Second - time.Millisecond: "in 1m", -time.Minute: "in 1m", -90 * time.Minute: "in 1h", -3 * day: "in 3d",
	} {
		at := noon.Add(-d)
		text, until := age(at, noon)
		testza.AssertEqual(t, want, text, d.String())
		testza.AssertTrue(t, until.After(noon), d.String())
		before, _ := age(at, until.Add(-1))
		testza.AssertEqual(t, want, before, d.String())
		after, _ := age(at, until)
		if d >= 0 {
			testza.AssertNotEqual(t, want, after, d.String())
		}
	}
}

func TestCut(t *testing.T) {
	measure := func(s string) float32 { return float32(len([]rune(s))) }
	testza.AssertEqual(t, "abcdef", Cut("abcdef", 6, measure))
	testza.AssertEqual(t, "abcd…", Cut("abcdef", 5, measure))
	testza.AssertEqual(t, "…", Cut("abcdef", 1, measure))
	testza.AssertEqual(t, "åäö…", Cut("åäöüß", 4, measure))
	testza.AssertEqual(t, "a…", Cut("a bcdef", 3, measure))
	// Drawn as it is, the second line would be in the next row.
	testza.AssertEqual(t, "Error Running", Cut("Error\r\n\n\u202eRunning", 40, measure))
	testza.AssertEqual(t, "Error R…", Cut("Error\nRunning", 8, measure))

	asked := 0
	c := Cell{Text: strings.Repeat("x", 50)}
	fit := func(w float32) string {
		return c.Fit(w, func(s string) float32 { asked++; return measure(s) })
	}
	testza.AssertEqual(t, 10, len([]rune(fit(10))))
	n := asked
	fit(10)
	testza.AssertEqual(t, n, asked)
	testza.AssertEqual(t, 20, len([]rune(fit(20))))
}

func TestRowSaysItselfInWords(t *testing.T) {
	rec := &realtime.Record{
		UID: "u", Namespace: "ns", Name: "web",
		Columns: realtime.NewColumnSet(1, []string{"Name", "Name:health", "Status", "Age", "IP"}),
		Cells: []realtime.Cell{
			realtime.StringCell("web"), realtime.JSONCell([]byte(`{"level":"unhealthy","reason":"0 of 1 ready"}`)), realtime.StringCell("Failed"),
			realtime.TimeCell(noon), realtime.StateCell(realtime.CellPending),
		},
	}
	cols := []Column{{ID: "Name", Title: "Name"}, {ID: "Status", Title: "Status", Type: resource.RenderBadge}, {ID: "Age", Title: "Age", Type: resource.RenderAge}, {ID: "IP", Title: "IP"}}
	r := (&formatter{}).row(rec, cols)
	testza.AssertEqual(t, "web, Status Failed", r.Label)
	testza.AssertEqual(t, Unhealthy, r.Health)
	testza.AssertEqual(t, "0 of 1 ready", r.HealthReason)
	testza.AssertEqual(t, realtime.ObjectKey{UID: "u", Namespace: "ns", Name: "web"}, r.Key)
}
