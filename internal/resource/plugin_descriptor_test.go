package resource

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
)

// registry/__tests__/plugins.test.ts holds the frontend to the same file.
func TestWithPlugins(t *testing.T) {
	data, err := os.ReadFile("testdata/plugin_descriptors.json")
	testza.AssertNoError(t, err)
	type page struct {
		Kind           string   `json:"kind"`
		ClusterScoped  bool     `json:"clusterScoped"`
		Columns        []string `json:"columns"`
		OverviewFields []string `json:"overviewFields"`
		DetailPanels   []string `json:"detailPanels"`
		Actions        []string `json:"actions"`
	}
	var cases []struct {
		Name     string               `json:"name"`
		Resource *cluster.APIResource `json:"resource"`
		Plugins  []*Descriptor        `json:"plugins"`
		Want     page                 `json:"want"`
	}
	testza.AssertNoError(t, json.Unmarshal(data, &cases))
	testza.AssertEqual(t, 4, len(cases))
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			var own *Descriptor
			if tc.Resource != nil {
				own = GenerateDescriptor(*tc.Resource)
			}
			before, _ := json.Marshal(own)
			d := WithPlugins("x.io.v1.things", own, tc.Plugins)
			got := page{Kind: d.Kind, ClusterScoped: d.ClusterScoped, DetailPanels: d.DetailPanels}
			for _, c := range d.Columns {
				got.Columns = append(got.Columns, c.Name)
			}
			for _, f := range d.OverviewFields {
				got.OverviewFields = append(got.OverviewFields, f.Label)
			}
			for _, a := range d.Actions {
				got.Actions = append(got.Actions, a.Name)
			}
			testza.AssertEqual(t, tc.Want, got)
			testza.AssertEqual(t, "x.io.v1.things", d.GVR())
			after, _ := json.Marshal(own)
			testza.AssertEqual(t, string(before), string(after), "klados' own descriptor is shared")
		})
	}
}
