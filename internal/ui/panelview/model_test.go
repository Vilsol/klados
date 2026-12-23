package panelview

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

func decode(t testing.TB, data string) *Model {
	t.Helper()
	m, err := Decode([]byte(data))
	testza.AssertNoError(t, err)
	return m
}

func TestDecode(t *testing.T) {
	m := decode(t, `{"model":"model/1.0","blocks":[
		{"t":"section","k":"0","title":"Spec","collapsed":true,"blocks":[{"t":"text","k":"0.0","text":"hi"}]},
		{"t":"fields","k":"1","items":[{"label":"Up","value":{"t":"time","at":"2026-12-20T12:00:00Z","copy":"x","tone":"ok"}}]},
		{"t":"repeat","k":"2","empty":{"t":"emptyState","k":"2.e","title":"None"}},
		{"t":"hologram","k":"3"}]}`)
	testza.AssertLen(t, m.Blocks, 4)
	section := m.Blocks[0].(*Block)
	testza.AssertEqual(t, "section", section.Type)
	testza.AssertEqual(t, "Spec", *section.V.(*model.BlockSection).Title)
	testza.AssertEqual(t, "hi", *section.V.(*model.BlockSection).Blocks[0].(*Block).V.(*model.BlockText).Text)
	up := m.Blocks[1].(*Block).V.(*model.BlockFields).Items[0].Value.(*Value)
	testza.AssertEqual(t, "ok", up.Tone)
	testza.AssertEqual(t, "x", *up.Copy)
	testza.AssertEqual(t, 2026, up.V.(*model.ValueTime).At.Year())
	testza.AssertEqual(t, "None", *m.Blocks[2].(*Block).V.(*model.BlockRepeat).Empty.(*Block).V.(*model.BlockEmptyState).Title)
	testza.AssertEqual(t, &Block{Type: "hologram", Key: "3"}, m.Blocks[3])
}

// What has the wrong type is left out; the rest is still there.
func TestDecode_Hostile(t *testing.T) {
	m := decode(t, `{"blocks":[7,null,"x",{"k":"no type"},
		{"t":"fields","k":"0","layout":7,"items":["x",{"label":3,"value":{"t":"text","text":["a"]}},{"label":"b","value":5}]},
		{"t":"code","k":"1","maxLines":1e300,"text":{}},
		{"t":"progress","k":"2"}]}`)
	testza.AssertLen(t, m.Blocks, 3)
	items := m.Blocks[0].(*Block).V.(*model.BlockFields).Items
	testza.AssertLen(t, items, 2)
	testza.AssertNil(t, items[0].Value.(*Value).V.(*model.ValueText).Text)
	testza.AssertNil(t, items[1].Value)
	testza.AssertNil(t, m.Blocks[2].(*Block).V)

	_, err := Decode([]byte(`[1]`))
	testza.AssertNotNil(t, err)
	deep := strings.Repeat(`{"t":"group","k":"g","blocks":[`, 2000) + strings.Repeat(`]}`, 2000)
	decode(t, `{"blocks":[`+deep+`]}`)
}

func TestShare(t *testing.T) {
	const a = `{"blocks":[{"t":"text","k":"a","text":"1"},{"t":"section","k":"b","blocks":[{"t":"text","k":"b0","text":"x"},{"t":"text","k":"b1","text":"y"}]}]}`
	first := decode(t, a)
	testza.AssertTrue(t, Share(first, decode(t, a)) == first)
	testza.AssertTrue(t, Share(nil, first) == first)

	// b moved to the front, and one of its two texts changed.
	next := Share(first, decode(t, `{"blocks":[{"t":"section","k":"b","blocks":[{"t":"text","k":"b0","text":"x"},{"t":"text","k":"b1","text":"z"}]},{"t":"text","k":"a","text":"1"},{"t":"text","k":"c","text":"1"}]}`))
	in := func(m *Model, i int) []model.Block { return m.Blocks[i].(*Block).V.(*model.BlockSection).Blocks }
	testza.AssertFalse(t, next == first)
	testza.AssertFalse(t, next.Blocks[0] == first.Blocks[1])
	testza.AssertTrue(t, in(next, 0)[0] == in(first, 1)[0])
	testza.AssertFalse(t, in(next, 0)[1] == in(first, 1)[1])
	testza.AssertTrue(t, next.Blocks[1] == first.Blocks[0])
	testza.AssertEqual(t, "c", next.Blocks[2].(*Block).Key)
}

// Models are those of the conformance suite.
func models(t testing.TB, each func(name string, data []byte)) {
	root := "../../../testdata/ui-conformance"
	n := 0
	testza.AssertNoError(t, filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || filepath.Base(path) != "model.json" {
			return err
		}
		data, err := os.ReadFile(path)
		n++
		each(filepath.Dir(path), data)
		return err
	}))
	testza.AssertGreater(t, n, 80)
}

// Every element of the suite is of a type known here, a second reading of a
// model is shared whole, and none of the fields it has was left out.
func TestConformanceModels(t *testing.T) {
	models(t, func(name string, data []byte) {
		m := decode(t, string(data))
		testza.AssertTrue(t, Share(m, decode(t, string(data))) == m, name)
		var doc any
		testza.AssertNoError(t, json.Unmarshal(data, &doc))
		var check func(v any)
		check = func(v any) {
			switch v := v.(type) {
			case []any:
				for _, e := range v {
					check(e)
				}
			case map[string]any:
				kind, ok := v["t"].(string)
				if _, err := time.Parse(time.RFC3339, kind); err == nil {
					ok = false // a point of a chart
				}
				if ok && kind != "action" && kind != "dialog" && kind != "input" {
					_, block := blockTypes[kind]
					_, value := valueTypes[kind]
					testza.AssertTrue(t, block || value, name+": "+kind)
				}
				for _, e := range v {
					check(e)
				}
			}
		}
		check(doc)
	})
}
