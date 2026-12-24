package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const heat = `data:
  heat: {fn: stats}
blocks:
  - picture: data.heat
    size: full
    regions:
      - {id: pod, label: "Open ${item.pod}", open: "ref('core.v1.pods', 'shop', item.pod)"}
      - {id: gone, label: Gone, when: "false", copy: item.label}
`

func pictured(t testing.TB, r DataResult) (*Block, *Result) {
	t.Helper()
	b := baseBindings()
	b.Data = map[string]DataResult{"heat": r}
	res := Evaluate(t.Context(), tmpl(t, "detailTab", "core.v1.pods", heat), b)
	testza.AssertNotNil(t, res.Model, res.Message)
	assertValidModel(t, res.JSON)
	return res.Model.Blocks[0], res
}

func region(label string, x, y, w, h any, more ...string) map[string]any {
	m := map[string]any{"label": label, "x": x, "y": y, "w": w, "h": h, "action": "pod", "pod": "pod-" + label}
	for i := 0; i+1 < len(more); i += 2 {
		m[more[i]] = more[i+1]
	}
	return m
}

func ready(svg string, regions ...any) DataResult {
	return DataResult{State: DataReady, Value: map[string]any{"svg": svg, "alt": " Load of the pods ", "regions": regions}}
}

func TestPictureBlock(t *testing.T) {
	// The viewBox begins at 10, 0 and is drawn at twice its size.
	b, r := pictured(t, ready(`<svg width="200" height="100" viewBox="10 0 100 50"><rect x="10" width="100" height="50"/><blink/></svg>`,
		region("below", int64(10), int64(20), int64(20), 10.5), region("right", int64(60), int64(0), int64(999), int64(10)), region("left", int64(0), int64(0), int64(20), int64(10)),
		region("outside", int64(200), int64(0), int64(5), int64(5)), region("hidden", int64(10), int64(0), int64(5), int64(5), "action", "gone"), region("left", int64(10), int64(30), int64(5), int64(5))))
	p := b.Picture
	testza.AssertEqual(t, "", b.State)
	testza.AssertEqual(t, []any{"Load of the pods", "full", 200.0, 100.0}, []any{p.Alt, p.Size, p.Width, p.Height})
	testza.AssertContains(t, p.SVG, `<path d="M0 0L200 0L200 100L0 100Z" fill="currentColor"/>`)
	var got []string
	for _, g := range p.Regions {
		got = append(got, fmt.Sprint(g.K, "|", g.Label, " ", g.X, g.Y, g.W, g.H, " ", jsonOf(t, g.Action)))
	}
	opens := func(k, pod string) string {
		return fmt.Sprintf(`{"t":"action","k":"0[%s]:pod","id":"pod","label":"Open %s","kind":"open","intent":"default","mutates":false,"ref":{"gvr":"core.v1.pods","namespace":"shop","name":"%[2]s","text":"%[2]s"},"in":"drawer"}`, k, pod)
	}
	testza.AssertEqual(t, []string{
		"left|left 0 0 20 20 " + opens("left", "pod-left"), "right|right 100 0 100 20 " + opens("right", "pod-right"),
		"below|below 0 40 40 21 " + opens("below", "pod-below"), "left~2|left 0 60 10 10 " + opens("left~2", "pod-left"),
	}, got)
	testza.AssertEqual(t, []string{"Not drawn in a picture: <blink>."}, r.Model.Notices)
}

func TestPictureBlock_States(t *testing.T) {
	const one = `<svg width="9" height="9"/>`
	for name, c := range map[string]struct {
		r    DataResult
		want string
	}{
		"loading":                  {DataResult{State: DataPending}, "pending"},
		"failed":                   {DataResult{State: DataError, Error: "no such table"}, "no such table"},
		"no picture":               {DataResult{State: DataReady, Value: "x"}, "it is \"x\", not {svg, alt, regions?}"},
		"nothing":                  {DataResult{State: DataReady}, "not {svg, alt, regions?}"},
		"no alt":                   {DataResult{State: DataReady, Value: map[string]any{"svg": one, "alt": " "}}, "it has no alt that says what it shows"},
		"no svg":                   {DataResult{State: DataReady, Value: map[string]any{"alt": "A"}}, "its svg is empty"},
		"no xml":                   {ready(`<svg width="9" height="9"><g></svg>`), "its svg cannot be read"},
		"regions that are no list": {DataResult{State: DataReady, Value: map[string]any{"svg": one, "alt": "A", "regions": "x"}}, "not a list"},
		"a region without a name":  {ready(one, region("", int64(0), int64(0), int64(1), int64(1))), "region 0 has no label"},
		"a region without a size":  {ready(one, region("a", int64(0), int64(0), nil, int64(1))), "region 0 has no w"},
		"an unknown action":        {ready(one, region("a", int64(0), int64(0), int64(1), int64(1), "action", "delete")), `region 0 does "delete", which is no id in the block's regions`},
		"no region at all":         {ready(one, "x"), "region 0 has no label"},
		"no room":                  {ready(`<svg width="99" height="99">` + strings.Repeat(`<path d="m0 0h1"/>`, 4_900) + `</svg>`), ""},
	} {
		b, _ := pictured(t, c.r)
		if c.want == "" {
			testza.AssertNotNil(t, b.Picture, name)
			continue
		}
		testza.AssertContains(t, fmt.Sprint(b.State, ": ", b.Error), c.want, name)
		testza.AssertNil(t, b.Picture, name)
	}
}

func TestPictureBlock_Bounds(t *testing.T) {
	regions := make([]any, MaxRegions+10)
	for i := range regions {
		regions[i] = region(fmt.Sprint(i), int64(i%50), int64(i/50), int64(1), int64(1))
	}
	b, r := pictured(t, ready(`<svg width="50" height="50"/>`, regions...))
	testza.AssertLen(t, b.Picture.Regions, MaxRegions)
	testza.AssertEqual(t, []string{"Only 500 of the 510 regions of a picture are here."}, r.Model.Notices)

	// Two that do not fit together: the first is whole, the second says why it is not.
	svg := `<svg width="99" height="99">` + strings.Repeat(`<path d="m0 0h1"/>`, 4_900) + `</svg>`
	res := Evaluate(t.Context(), tmpl(t, "detailTab", "core.v1.pods", "blocks:\n  - picture: \"{'svg': spec.svg, 'alt': 'A'}\"\n  - picture: \"{'svg': spec.svg, 'alt': 'B'}\"\n"), podInputs(map[string]any{"svg": svg}))
	testza.AssertNotNil(t, res.Model, res.Message)
	testza.AssertNotNil(t, res.Model.Blocks[0].Picture)
	testza.AssertContains(t, res.Model.Blocks[1].Error, "no room for its svg")
	testza.AssertTrue(t, len(res.JSON) <= MaxModelBytes)
}

// What a region does is resolved again as it is clicked.
func TestPictureBlock_Resolve(t *testing.T) {
	in := baseBindings()
	in.Data = map[string]DataResult{"heat": ready(`<svg width="9" height="9"/>`, region("a", int64(0), int64(0), int64(1), int64(1)), region("b", int64(0), int64(0), int64(1), int64(1), "action", "gone"))}
	tm := tmpl(t, "detailTab", "core.v1.pods", heat)
	a, err := ResolveAction(t.Context(), tm, "", in, "0[a]:pod", nil)
	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "pod-a", a.Effect.Ref.Name)
	_, err = ResolveAction(t.Context(), tm, "", in, "0[b]:gone", nil)
	testza.AssertErrorIs(t, err, ErrNoAction)
}

func BenchmarkPicture(b *testing.B) {
	for name, svg := range map[string]string{
		"5000 cells":  `<svg width="1000" height="500">` + strings.Repeat(`<rect x="10" y="20" width="9" height="9" fill="#123456"/>`, 4_500) + `</svg>`,
		"a long path": `<svg width="1000" height="500"><path d="M0 0` + strings.Repeat("h1", 25_000) + `"/></svg>`,
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := readPicture(svg); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
