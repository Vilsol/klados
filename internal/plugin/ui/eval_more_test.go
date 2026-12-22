package ui

import (
	"context"
	"strconv"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func asked(t *testing.T, body string, tabs map[string]string) *Result {
	t.Helper()
	b := baseBindings()
	b.Tabs = tabs
	r := Evaluate(context.Background(), tmpl(t, "detailTab", "core.v1.pods", body), b)
	if r.Model == nil {
		t.Fatalf("no model: %s", r.Message)
	}
	assertValidModel(t, r.JSON)
	return r
}

// A window gets as many entries of a list as it asks for, and is told what to
// ask for next until all are there. It never gets fewer than the template shows.
func TestMoreOfAList(t *testing.T) {
	size := func(b *Block) int {
		switch items := b.Items.(type) {
		case []RepeatItem:
			return len(items)
		case []ListItem:
			return len(items)
		case []TimelineItem:
			return len(items)
		}
		return len(b.Rows.([]TableRow))
	}
	for name, body := range map[string]string{
		"repeat":   "blocks:\n  - repeat: lists.range(1000)\n    max: 200\n    blocks: [{text: \"${item}\"}]\n",
		"list":     "blocks:\n  - list: {items: lists.range(1000), max: 200, item: {title: \"${item}\"}}\n",
		"timeline": "blocks:\n  - timeline: {items: lists.range(1000), max: 200, item: {time: \"timestamp(item)\", title: \"${item}\"}}\n",
		"rows":     "blocks:\n  - table: {rows: lists.range(1000), columns: [{label: Nr, value: {number: row}}]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			ask := ""
			for _, want := range [][3]int{{200, 800, 400}, {400, 600, 800}, {800, 200, 1000}, {1000, 0, 0}} {
				b := asked(t, body, map[string]string{"0": ask}).Model.Blocks[0]
				testza.AssertEqual(t, want, [3]int{size(b), b.More, b.Next})
				ask = strconv.Itoa(b.Next)
			}
			for _, odd := range []string{"-4", "7", "nine", "1e3"} {
				testza.AssertEqual(t, 200, size(asked(t, body, map[string]string{"0": odd}).Model.Blocks[0]), odd)
			}
		})
	}
}

// Chips and labels have a key while there is something to ask for.
func TestMoreOfAValue(t *testing.T) {
	body := "blocks:\n  - fields:\n      items:\n        - {label: C, value: {chips: lists.range(300)}}\n"
	value := func(tabs map[string]string) *Value {
		return asked(t, body, tabs).Model.Blocks[0].Items.([]FieldItem)[0].Value
	}
	v := value(nil)
	testza.AssertEqual(t, []any{20, 280, 220}, []any{len(v.d().Items.([]Chip)), v.d().More, v.d().Next})
	v = value(map[string]string{v.K: "300"})
	testza.AssertEqual(t, []any{300, 0, 0, ""}, []any{len(v.d().Items.([]Chip)), v.d().More, v.d().Next, v.K})
}

// What is asked for stays within the model, and leaves the rest of the view its
// place.
func TestMoreIsBounded(t *testing.T) {
	r := asked(t, "blocks:\n  - repeat: lists.range(9000)\n    blocks: [{group: {blocks: [{text: \"${item}\"}, {text: b}]}}]\n  - text: the end\n", map[string]string{"0": "9999999"})
	list := r.Model.Blocks[0]
	n := len(list.Items.([]RepeatItem))
	testza.AssertTrue(t, n > 500 && n < MaxShown, n)
	testza.AssertEqual(t, []int{9000 - n, 0}, []int{list.More, list.Next})
	testza.AssertEqual(t, []string{"No more than " + strconv.Itoa(n) + " entries of a list fit in this view."}, r.Model.Notices)
	testza.AssertEqual(t, "the end", r.Model.Blocks[1].Text)

	list = asked(t, "blocks:\n  - repeat: lists.range(9000)\n    blocks: [{text: a}]\n", map[string]string{"0": "9999999"}).Model.Blocks[0]
	testza.AssertEqual(t, []int{MaxShown, 9000 - MaxShown, 0}, []int{len(list.Items.([]RepeatItem)), list.More, list.Next})
}

// More that is too expensive leaves the window what it had, and says so.
func TestMoreThatIsTooExpensive(t *testing.T) {
	body := "blocks:\n  - repeat: lists.range(2000)\n    max: 10\n    blocks: [{text: \"${size(lists.range(1000).filter(i, i != item))}\"}]\n"
	list := asked(t, body, nil).Model.Blocks[0]
	testza.AssertEqual(t, 210, list.Next)
	r := asked(t, body, map[string]string{"0": "2000"})
	list = r.Model.Blocks[0]
	testza.AssertFalse(t, r.TooExpensive)
	testza.AssertEqual(t, []int{10, 1990, 0}, []int{len(list.Items.([]RepeatItem)), list.More, list.Next})
	testza.AssertEqual(t, []string{"Showing more of a list is too expensive in this view."}, r.Model.Notices)
}
