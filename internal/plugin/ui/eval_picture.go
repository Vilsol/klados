package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// MaxRegions bounds the regions of a picture (4.4.9).
const MaxRegions = 500

// svgFactor is what reading an SVG costs, in celenv's work units for each of its
// bytes.
const svgFactor = 4

// Picture is a drawing as klados wrote it (svg.go).
type Picture struct {
	SVG     string           `json:"svg"`
	Width   float64          `json:"width"`
	Height  float64          `json:"height"`
	Alt     string           `json:"alt"`
	Size    string           `json:"size"`
	Regions []*PictureRegion `json:"regions,omitzero"`
}

// PictureRegion is a rectangle of the drawing that does something.
type PictureRegion struct {
	K      string  `json:"k"`
	Label  string  `json:"label"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Action *Action `json:"action"`
}

// picture draws what a data function gave: {svg, alt, regions?}. The SVG in the
// model is written by klados, and what a region does by the template.
func (ev *ev) picture(n *pnode, s *bind, k string) *Block {
	b := &Block{T: "picture", K: k}
	var e el
	f := n.get("picture")
	r := ev.eval(f.expr, s)
	if !e.take(r) {
		return ev.failed(b, &e)
	}
	wrong := func(format string, args ...any) *Block {
		e.take(ev.fail(f.expr, stError, "the picture cannot be drawn: "+fmt.Sprintf(format, args...), "type"))
		return ev.failed(b, &e)
	}
	from, ok := r.v.(map[string]any)
	if !ok {
		return wrong("it is %s, not {svg, alt, regions?}", describeValue(r.v))
	}
	src, _ := from["svg"].(string)
	alt, _ := from["alt"].(string)
	if alt = strings.TrimSpace(alt); alt == "" {
		return wrong("it has no alt that says what it shows")
	}
	if !ev.spendOn(src, svgFactor) {
		return wrong("its svg is too large")
	}
	p, err := readPicture(src)
	if err != nil {
		return wrong("%s", err)
	}
	if len(p.left) > 0 {
		ev.notice("Not drawn in a picture: " + strings.Join(p.left, ", ") + ".")
	}
	b.Picture = &Picture{Width: p.width, Height: p.height, Alt: ev.out(alt), Size: orText(n.litString("size"), "l")}
	if size := jsonLen(p.svg); ev.bytes+size > MaxModelBytes-modelSlack {
		return wrong("the view has no room for its svg of %d KiB", size>>10)
	}
	b.Picture.SVG = ev.ident(p.svg)
	if e.stale {
		b.State = stateStale
	}
	if err := ev.regions(b, n, from["regions"], p, s); err != nil {
		return wrong("%s", err)
	}
	return b
}

// regions reads the rectangles, in the coordinates of the SVG that the plugin
// wrote, and what each of them does.
func (ev *ev) regions(b *Block, n *pnode, v any, p *picture, s *bind) error {
	list, ok := v.([]any)
	if !ok && v != nil {
		return fmt.Errorf("its regions are %s, not a list", describeValue(v))
	}
	if len(list) > MaxRegions {
		ev.notice(fmt.Sprintf("Only %d of the %d regions of a picture are here.", MaxRegions, len(list)))
		list = list[:MaxRegions]
	}
	does := map[string]*pnode{}
	for _, a := range n.list("regions") {
		does[actionID(a)] = a
	}
	keys := map[string]bool{}
	for i, x := range list {
		m, _ := x.(map[string]any)
		label, _ := m["label"].(string)
		if label = strings.TrimSpace(label); label == "" {
			return fmt.Errorf("region %d has no label", i)
		}
		name, _ := m["action"].(string)
		a := does[name]
		if a == nil {
			return fmt.Errorf("region %d does %s, which is no id in the block's regions", i, describeValue(m["action"]))
		}
		var at [4]float64
		for j, key := range []string{"x", "y", "w", "h"} {
			if at[j], ok = number(m[key]); !ok {
				return fmt.Errorf("region %d has no %s", i, key)
			}
		}
		x0, y0 := p.at.apply(at[0], at[1])
		x1, y1 := p.at.apply(at[0]+at[2], at[1]+at[3])
		x0, y0, x1, y1 = svgRound(max(x0, 0)), svgRound(max(y0, 0)), svgRound(min(x1, p.width)), svgRound(min(y1, p.height))
		if !(x1 > x0 && y1 > y0) {
			continue // nothing of it is in the drawing
		}
		if !ev.node() {
			break
		}
		key := uniqueKey(keys, label)
		act := ev.action(a, s.withItem(nItem, x, i), b.K+"["+key+"]", actionCtx{})
		if act == nil {
			continue
		}
		b.Picture.Regions = append(b.Picture.Regions, &PictureRegion{K: ev.out(key), Label: ev.out(label), X: x0, Y: y0, W: svgRound(x1 - x0), H: svgRound(y1 - y0), Action: act})
	}
	// As one reads: those that begin above come first, of those that begin at one
	// height the left ones.
	slices.SortStableFunc(b.Picture.Regions, func(a, b *PictureRegion) int { return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X)) })
	return nil
}
