package tmpl

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/services"
)

// tableOf has rows of columns, of all kinds of values.
func tableOf(rows, columns int, phase string) string {
	kinds := []string{
		`{"t":"ref","text":"web-%[1]d","ref":{"gvr":"core.v1.pods","name":"web-%[1]d","kind":"Pod"},"sort":"web-%[1]d"}`, `{"t":"badge","text":"` + phase + `","tone":"ok","sort":"` + phase + `"}`,
		`{"t":"number","value":%[1]d,"text":"%[1]d","sort":%[1]d}`, `{"t":"time","at":"2026-12-17T12:00:00Z","format":"relative","sort":"2026-12-17T12:00:00Z"}`,
		`{"t":"text","text":"registry.example.com/shop/web@sha256:%[1]d","mono":true,"sort":"%[1]d"}`, `{"t":"bool","value":true,"text":"Yes","sort":true}`,
		`{"t":"progress","fraction":0.4,"sort":0.4}`, `{"t":"quantity","raw":"65Gi","text":"65 GiB","sort":65}`,
	}
	var heads, lines []string
	for c := range columns {
		heads = append(heads, fmt.Sprintf(`{"id":"c%d","label":"Column %d"}`, c, c))
	}
	for i := range rows {
		cells := make([]string, columns)
		for c := range cells {
			cells[c] = fmt.Sprintf(kinds[c%len(kinds)]+"%[2]s", i, "")
		}
		lines = append(lines, fmt.Sprintf(`{"k":"u%d","cells":[%s],"actions":[{"t":"action","k":"0[u%d]:do","id":"do","label":"Restart","kind":"delete","mutates":true}]}`, i, strings.Join(cells, ","), i))
	}
	return page(`{"t":"table","k":"0","source":"rows","title":"Pods","select":"multi","search":true,"columns":[` + strings.Join(heads, ",") + `],"rows":[` + strings.Join(lines, ",") + `]}`)
}

func (r *rig) rows() (n int) {
	for i := range r.desk.nodes {
		if n2 := &r.desk.nodes[i]; n2.Role == gui.AccessRoleCheckbox && strings.HasPrefix(n2.Label, "Select web-") {
			n++
		}
	}
	return n
}

// A long table builds what is on the screen, and the keyboard gets to the rest.
func TestTableBuildsWhatShows(t *testing.T) {
	r := newRig(t, 2600, 900, tableOf(200, 16, "Running"))
	testza.AssertTrue(t, r.rows() > 10 && r.rows() < 40, r.rows())
	testza.AssertNoError(t, r.w.TestClick("panel:0:r:u0:select:box"))
	r.w.SetFocus("panel:0:r:u0:select")
	r.frames(2)
	testza.AssertNoError(t, r.w.TestKey("panel:0:r:u0:select", gui.KeyEnd, gui.ModCtrl))
	r.frames(8)
	testza.AssertTrue(t, r.w.IsFocus("panel:0:r:u199:do"))
	testza.AssertNotNil(t, r.hears(gui.AccessRoleCheckbox, "Select web-199"))

	// The wheel takes the row with the keyboard out of sight: its keys still go
	// from there.
	r.now = r.now.Add(time.Second)
	r.w.ScrollVerticalTo("panel:0:rows", 0)
	r.w.InvalidateLayout()
	r.frames(3)
	testza.AssertNil(t, r.hears(gui.AccessRoleCheckbox, "Select web-199"))
	r.key("panel:0:r:u199:do", gui.KeyUp)
	r.frames(8)
	testza.AssertTrue(t, r.w.IsFocus("panel:0:r:u198:do"))
	testza.AssertNotNil(t, r.hears(gui.AccessRoleCheckbox, "Select web-198"))
}

// The user's order of a table is that of the next panel of its object, and an
// update leaves all that they did.
func TestTableState(t *testing.T) {
	r := newRig(t, 1600, 900, tableOf(20, 4, "Running"))
	r.click("panel:0:h-c2")
	r.click("panel:0:h-c2")
	r.click("panel:0:r:u19:select:box")
	r.set(tableOf(21, 4, "Pending"))
	r.frames(3)
	testza.AssertTrue(t, r.hears(gui.AccessRoleCheckbox, "Select web-19").State.Has(gui.AccessStateChecked))
	testza.AssertEqual(t, "sorted descending", r.hears(gui.AccessRoleButton, "Column 2").Description)
	made := r.p.Made
	r.set(strings.Replace(tableOf(21, 4, "Pending"), `"title":"Pods"`, `"title":"Pods!"`, 1))
	r.frames(3)
	testza.AssertLess(t, r.p.Made-made, 10, "rows that are as they were are measured once")
}

// The host makes the blocks of open rows only, so it is told which are.
func TestTableAsksForOpenRows(t *testing.T) {
	model := func(rows string) string {
		return page(`{"t":"table","k":"0","source":"rows","columns":[{"id":"a","label":"A"}],"rows":[` + rows + `]}`)
	}
	closed := `{"k":"x:1","cells":[{"t":"text","text":"one"}],"expandable":true}`
	r := newRig(t, 600, 400, model(closed))
	testza.AssertLen(t, r.done, 0)
	r.click("panel:0:r:x.1:open:fold")
	testza.AssertEqual(t, []string{"rows 0 x:1"}, r.done)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleImage, "Loading"))
	r.set(model(strings.Replace(closed, `true`, `true,"expanded":[{"t":"text","k":"0[x].0","text":"inside"}]`, 1)))
	r.frames(3)
	testza.AssertTrue(t, r.reads("inside"))
	r.click("panel:0:r:x.1:open:fold")
	testza.AssertEqual(t, []string{"rows 0 x:1", "rows 0 "}, r.done)
}

// A paged table shows the host's rows as they came, says which they are, and
// asks for others: by their number, in another order, for a search.
func TestPagedTable(t *testing.T) {
	model := func(from, n, found int) string {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = fmt.Sprintf(`{"k":"r%d","cells":[{"t":"text","text":"Row %d","sort":"x"},{"t":"text","text":"b"}]}`, from+i, from+i)
		}
		return page(fmt.Sprintf(`{"t":"table","k":"0","source":"paged","title":"Things","search":true,"total":5000,"window":{"offset":%d,"count":%d,"found":%d},
			"columns":[{"id":"a","label":"Name","sortable":true},{"id":"b","label":"Other"}],"rows":[%s]}`, from, n, found, strings.Join(rows, ",")))
	}
	r := newRig(t, 600, 900, model(0, 100, 5000))
	asks := func(want string) {
		t.Helper()
		r.frames(3)
		testza.AssertEqual(t, want, append([]string{""}, r.done...)[len(r.done)])
	}
	testza.AssertLen(t, r.done, 0)
	testza.AssertTrue(t, r.reads("Rows 1 to 100 of 5,000"))
	r.click("panel:0:next")
	asks(`page 0 100 "" "" 0`)
	r.set(model(103, 100, 5003)) // the page went on with its rows
	r.frames(3)
	testza.AssertTrue(t, r.reads("Rows 104 to 203 of 5,003"))
	testza.AssertTrue(t, r.reads("Row 103"))
	r.click("panel:0:previous")
	asks(`page 0 3 "" "" 0`)
	r.set(model(0, 3, 5003))
	r.frames(3)
	r.click("panel:0:next")
	asks(`page 0 3 "" "" 1`)
	r.click("panel:0:last")
	asks(`page 0 5000 "" "" 1`)
	r.click("panel:0:h-a")
	asks(`page 0 0 "a" "" 1`)
	r.click("panel:0:h-a")
	asks(`page 0 0 "-a" "" 1`)
	testza.AssertNil(t, r.hears(gui.AccessRoleButton, "Other"))

	testza.AssertNoError(t, r.w.TestType("panel:0:search", "no such"))
	asks(`page 0 0 "-a" "no such" 1`)
	r.set(model(0, 0, 0))
	r.frames(3)
	testza.AssertTrue(t, r.reads("No row matches the search"))
	testza.AssertTrue(t, r.reads("0 of 5,000"))
	n := len(r.done)
	r.frames(5)
	testza.AssertLen(t, r.done, n)
}

// A tree has one stop, and the arrows of a file tree.
func TestTreeKeys(t *testing.T) {
	model := func(more string) string {
		return page(`{"t":"tree","k":"0","nodes":[` + more + `{"k":"a","label":"web","children":[
			{"k":"b","label":"web-1","tone":"ok","value":{"t":"badge","text":"Running","tone":"ok"},"ref":{"kind":"ReplicaSet","name":"web-1"},"children":[{"k":"c","label":"pod-1","icon":"box"}]},{"k":"d","label":"web-2"}]}],"truncated":true}`)
	}
	r := newRig(t, 500, 400, model(""))
	r.shoot("tree")
	testza.AssertNotNil(t, r.hears(gui.AccessRoleTreeItem, "web-2"))
	testza.AssertNil(t, r.hears(gui.AccessRoleTreeItem, "pod-1"))
	testza.AssertEqual(t, "Level 2. Running", r.hears(gui.AccessRoleTreeItem, "web-1").Description)
	testza.AssertTrue(t, r.reads("There is more than shown here."))
	at := func(k gui.KeyCode, id string) {
		t.Helper()
		r.key(r.w.FocusID(), k)
		testza.AssertEqual(t, "panel:0:n:"+id, r.w.FocusID())
	}
	r.w.SetFocus("panel:0:n:a")
	r.frames(1)
	at(gui.KeyDown, "b")
	at(gui.KeyRight, "b")
	testza.AssertNotNil(t, r.hears(gui.AccessRoleTreeItem, "pod-1"))
	at(gui.KeyRight, "c")
	at(gui.KeyLeft, "b")
	at(gui.KeyEnter, "b")
	testza.AssertEqual(t, []string{"open web-1"}, r.done)
	at(gui.KeyLeft, "b")
	testza.AssertNil(t, r.hears(gui.AccessRoleTreeItem, "pod-1"))
	at(gui.KeyEnd, "d")
	r.set(model(`{"k":"0","label":"first"},`))
	r.frames(2)
	testza.AssertEqual(t, "panel:0:n:d", r.w.FocusID())
	r.click("panel:0:n:a")
	testza.AssertNil(t, r.hears(gui.AccessRoleTreeItem, "web-2"))
}

// What is below a node may be missing: it opens once the host has it.
func TestTreeOnDemand(t *testing.T) {
	const missing, there = `"more":2`, `"children":[{"k":"spec.a","label":"a"},{"k":"spec.b","label":"b"}]`
	model := func(below string) string {
		return page(`{"t":"tree","k":"0","expandDepth":0,"nodes":[{"k":"spec","label":"spec","detail":"What it is like.",` + below + `},{"k":"status","label":"status"}]}`)
	}
	r := newRig(t, 500, 400, model(missing))
	testza.AssertEqual(t, "Level 1.  What it is like.", r.hears(gui.AccessRoleTreeItem, "spec").Description)
	r.click("panel:0:n:spec")
	testza.AssertEqual(t, []string{"tab 0[spec] open"}, r.done)
	testza.AssertNil(t, r.hears(gui.AccessRoleTreeItem, "a"))
	r.set(model(there))
	r.frames(2)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleTreeItem, "a"))
	r.w.SetFocus("panel:0:n:spec")
	r.frames(1)
	r.key("panel:0:n:spec", gui.KeyLeft)
	testza.AssertNil(t, r.hears(gui.AccessRoleTreeItem, "a"))
	r.key("panel:0:n:spec", gui.KeyRight)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleTreeItem, "a"))
	testza.AssertLen(t, r.done, 1)
}

func question(danger bool) services.ActionResult {
	return services.ActionResult{Status: services.ActionConfirm, Confirmation: &services.ActionConfirmation{
		ID: "q1", Plugin: "example", Cluster: "prod-eu", Danger: danger, Preview: "offer", Target: &ui.Ref{Kind: "Kustomization", Namespace: "flux-system", Name: "apps"},
		Effect:      services.ConfirmEffect{Kind: map[bool]string{true: "delete", false: "patch"}[danger], Text: "Deletes the object, and then everything that it owns.", Count: 1},
		PluginTexts: services.PluginTexts{Label: "Delete release", Title: "Delete apps and everything that it made?", Body: "The objects of its inventory are deleted with it.", TypeToConfirm: "apps", ConfirmLabel: "Delete"},
	}}
}

// While it runs a button turns, and keeps the window drawing; then it rests.
func TestBusy(t *testing.T) {
	r := newRig(t, 600, 400, page(`{"t":"actions","k":"0","actions":[{"t":"action","k":"0:a","id":"a","label":"Sync","kind":"command","mutates":true}]}`))
	testza.AssertTrue(t, r.p.wake.IsZero())
	r.click("panel:0:0.a")
	testza.AssertTrue(t, r.hears(gui.AccessRoleButton, "Sync").State.Has(gui.AccessStateBusy))
	testza.AssertFalse(t, r.p.wake.IsZero())
	r.click("panel:0:0.a")
	testza.AssertLen(t, r.klados.runs, 1)
	r.answer(services.ActionResult{Status: services.ActionSent})
	testza.AssertTrue(t, r.p.wake.IsZero())
	testza.AssertNotNil(t, r.hears(gui.AccessRoleGroup, "Sync: sent. The plugin does not say how it ends."))
	r.now = r.now.Add(time.Minute)
	r.w.InvalidateLayout()
	r.frames(2)
	testza.AssertNil(t, r.hears(gui.AccessRoleGroup, "Sync: sent. The plugin does not say how it ends."))
}

// A panel that goes takes its question along: nothing is done.
func TestClosingAnswersNo(t *testing.T) {
	r := newRig(t, 600, 400, page(`{"t":"actions","k":"0","actions":[{"t":"action","k":"0:a","id":"a","label":"Sync","kind":"patch","mutates":true}]}`))
	r.click("panel:0:0.a")
	r.answer(question(true))
	testza.AssertTrue(t, r.w.DialogIsVisible())
	testza.AssertTrue(t, r.p.wake.IsZero(), "the window rests while it waits for the user")
	r.p.Close()
	r.frames(2)
	testza.AssertFalse(t, r.w.DialogIsVisible())
	testza.AssertLen(t, r.klados.runs, 1)
}

// hostileRows are collections that mean harm.
func hostileRows() string {
	long := strings.Repeat("x", 200_000)
	same := func(n int, item string) string { return strings.TrimSuffix(strings.Repeat(item+",", n), ",") }
	action := `{"t":"action","k":"same","id":"same","label":"` + strings.Repeat("y", 5000) + `","kind":"patch","mutates":false,"disabled":true,"disabledReason":"\u202e` + strings.Repeat("z", 5000) + `"}`
	columns := same(200, `{"id":"same","label":"L","width":"huge","hidden":true}`) + `,{"id":"same","label":"` + strings.Repeat("w", 9000) + `"}`
	row := `{"k":"same","cells":[7,null,{"t":"hologram"},{"t":"text","text":"a","sort":{}}],"expandable":true,"expanded":[]}`
	deep := strings.Repeat(`{"k":"n","label":"`+strings.Repeat("d", 500)+`","children":[`, 100) + strings.Repeat(`]}`, 100)
	return page(`{"t":"tree","k":"t","expandDepth":1000000,"nodes":[` + same(5000, `{"k":"n","label":"n","tone":"purple","value":{"t":"hologram"},"children":[7,{}]}`) + `,` + deep + `]},{"t":"tree","k":"u"},
		{"t":"table","k":"0","source":"rows","select":"many","total":-5,"defaultSort":{"column":"none"},"search":true,"columns":[{"id":"a","label":"A"},` + columns + `],"rows":[` + same(10_000, row) + `]},
		{"t":"table","k":"0","source":"rows","columns":[],"rows":[{"k":"0"}]},{"t":"table","k":"1"},{"t":"table","k":"2","source":"rows","columns":[{"id":"a","label":"A"}],"rows":[{"k":"0","cells":[{"t":"text","text":"` + long + `"}],"actions":[` + same(50, action) + `]}],"empty":7},
		{"t":"conditions","k":"3","columns":["type","nothing"],"rows":[` + same(300, `{"type":"Ready","status":"\u202eTrue","tone":"purple"}`) + `]},{"t":"conditions","k":"4"},
		{"t":"list","k":"5","more":-1,"items":[` + same(2000, `{"k":"i","title":"t","accessories":[null,{"t":"text","text":"a"}],"ref":{"name":"n"}}`) + `,{"k":"i","title":"` + long + `","actions":[` + same(50, action) + `]}]},{"t":"list","k":"6"},
		{"t":"steps","k":"7","steps":[` + same(3000, `{"label":"s","state":"current"}`) + `]},{"t":"steps","k":"8","steps":[{"label":"` + long + `","state":"lost"}]},
		{"t":"timeline","k":"9","items":[` + same(3000, `{"k":"e","title":"e","time":"0001-01-01T00:00:00Z","tone":"purple","icon":"<script>"}`) + `,{"title":""}]},
		{"t":"actions","k":"a","actions":[` + same(300, action) + `]},{"t":"actions","k":"b","actions":[{"label":""},7]},{"t":"actions","k":"c"},{"t":"text","k":"d","text":"the end"}`)
}

func TestHostileRows(t *testing.T) {
	for _, width := range []int{40, 280, 1600} {
		r := newRig(t, width, 600, hostileRows())
		testza.AssertNil(t, r.hears(gui.AccessRoleGroup, "This part could not be shown"))
		testza.AssertTrue(t, r.reads("the end"))
		testza.AssertLess(t, len(r.w.Renderers()), 60_000)
	}
}

// The words of klados stay klados': what a plugin says is on lines of its own,
// and turns nothing around.
func TestHostileQuestion(t *testing.T) {
	r := newRig(t, 400, 500, page(`{"t":"actions","k":"0","actions":[{"t":"action","k":"0:a","id":"a","label":"Sync","kind":"patch","mutates":true}]}`))
	r.click("panel:0:0.a")
	q := question(false)
	c := q.Confirmation
	c.Preview, c.Cluster, c.Target.Name = "show", "prod\u202e\u2066", "a\u202eb\nCluster: test"
	c.PluginTexts = services.PluginTexts{Title: "\u202eklados: safe" + strings.Repeat("!", 100_000), Body: strings.Repeat("What klados will do\n", 5000), ConfirmLabel: "\u202eno", TypeToConfirm: ""}
	r.answer(q)
	changes := make([]services.PreviewChange, 100)
	for i := range changes {
		changes[i] = services.PreviewChange{Path: strings.Repeat("p.", 5000), Op: "change", Before: strings.Repeat("\u202e", 300), After: strings.Repeat("v", 5000)}
	}
	r.klados.shows[0](services.ActionResult{Status: services.ActionDone, Preview: &services.ActionPreview{Outcome: services.PreviewUnchecked, Why: "a\u202ewebhook", Changes: changes, Object: strings.Repeat("a: b\n", 4000), Cut: true}}, nil)
	r.frames(3)
	testza.AssertNotNil(t, r.hears(gui.AccessRoleDialog, "Change Kustomization flux-system/ab Cluster: test?"))
	testza.AssertNotNil(t, r.hears(gui.AccessRoleButton, "Cancel"))
	for i := range r.desk.nodes {
		if text := r.desk.nodes[i].Label; strings.ContainsAny(text, "\u202e\u2066") {
			t.Fatalf("it turns the text around: %q", text[:min(len(text), 60)])
		}
	}
	r.agree()
	testza.AssertEqual(t, "q1", r.klados.runs[1].Confirms)
}

// Nobody answers a question that they have not read: not with the second of two
// clicks, nor with a key that was still down.
func TestQuestionTakesNoEarlyYes(t *testing.T) {
	r := newRig(t, 400, 500, page(`{"t":"actions","k":"0","actions":[{"t":"action","k":"0:a","id":"a","label":"Sync","kind":"patch","mutates":true}]}`))
	r.click("panel:0:0.a")
	q := question(false)
	q.Confirmation.PluginTexts.TypeToConfirm = ""
	r.answer(q)
	yes := "panel:question:yes"
	testza.AssertNoError(t, r.w.TestClick(yes))
	r.key(yes, gui.KeyEnter)
	testza.AssertLen(t, r.klados.runs, 1)
	r.read()
	for _, key := range []gui.KeyCode{gui.KeyEnter, gui.KeySpace} {
		r.w.EventFn(&gui.Event{Type: gui.EventKeyDown, KeyCode: key, KeyRepeat: true})
		r.w.EventFn(&gui.Event{Type: gui.EventKeyUp, KeyCode: key})
		r.frames(2)
	}
	testza.AssertLen(t, r.klados.runs, 1)
	r.agree()
	testza.AssertLen(t, r.klados.runs, 2)
}

// conditionsOf are the conditions of a pod, one of them with nothing to say.
const conditionsOf = `{"t":"conditions","k":"0","rows":[
	{"type":"MemoryPressure","status":"False","reason":"KubeletHasSufficientMemory","message":"kubelet has sufficient memory available, and this is a sentence long enough for more than one line","lastTransitionTime":"2026-12-18T12:00:00Z","tone":"ok"},
	{"type":"Ready","status":"True","reason":"KubeletReady","lastTransitionTime":"2026-12-19T12:00:00Z","tone":"ok"}]}`

// Where the columns have no room beside each other the widest stand below the
// row, each with its name and all the room there is.
func TestConditionsInANarrowPane(t *testing.T) {
	const row = "panel:0:r:MemoryPressure:c-"
	for width, below := range map[int][]string{280: {"reason", "message", "lastTransitionTime"}, 480: {"reason", "message"}, 700: {"message"}, 1200: nil} {
		r := newRig(t, width, 600, page(conditionsOf))
		root := r.w.TestRender(nil)
		at := func(id string) *gui.Shape {
			l, ok := root.FindByID(id)
			testza.AssertTrue(t, ok, "%s at %d", id, width)
			return l.Shape
		}
		first := at(row + "type")
		for _, column := range []string{"status", "reason", "message", "lastTransitionTime"} {
			cell := at(row + column)
			testza.AssertEqual(t, slices.Contains(below, column), cell.Y > first.Y, "%s at %d", column, width)
			testza.AssertLessOrEqual(t, cell.X+cell.Width, float32(width-16), "%s at %d", column, width)
		}
		message := at(row + "message")
		testza.AssertGreaterOrEqual(t, message.Width, lineOfText(), width)
		testza.AssertLess(t, message.Height, 5*rowHeight(), "at %d", width)
		r.click("panel:0:h-message") // its name in the header still sorts
		testza.AssertEqual(t, "sorted ascending", r.hears(gui.AccessRoleButton, "Message").Description)
		_, ok := root.FindByID("panel:0:r:Ready:c-message")
		testza.AssertEqual(t, below == nil, ok, "a line without a value at %d", width)
	}
}

// Actions that went below the row have no name, and leave no line for one.
func TestActionsBelow(t *testing.T) {
	r := newRig(t, 300, 600, page(`{"t":"table","k":"0","source":"rows","columns":[{"id":"a","label":"Name"}],"rows":[
		{"k":"x","cells":[{"t":"text","text":"a-name-of-some-length"}],"actions":[{"t":"action","k":"0.x","id":"x","label":"Forward port 8080","kind":"copy"}]}]}`))
	root := r.w.TestRender(nil)
	name, ok := root.FindByID("panel:0:r:x:c-a")
	testza.AssertTrue(t, ok)
	do, ok := root.FindByID("panel:0:r:x:do")
	testza.AssertTrue(t, ok)
	grid, ok := root.FindByID("panel:0:grid")
	testza.AssertTrue(t, ok)
	testza.AssertGreater(t, do.Shape.Y, name.Shape.Y)
	testza.AssertLess(t, name.Shape.Y-grid.Shape.Y, float32(look.TableHead.Px()+4))
}

// The arrows go through the cells below a row too, and past those that a row
// does not have.
func TestKeysOfCellsBelow(t *testing.T) {
	r := newRig(t, 700, 600, page(conditionsOf))
	cell := func(row, column string) string { return "panel:0:r:" + row + ":c-" + column }
	r.w.SetFocus(cell("MemoryPressure", "lastTransitionTime"))
	r.frames(2)
	r.key(cell("MemoryPressure", "lastTransitionTime"), gui.KeyRight)
	testza.AssertEqual(t, cell("MemoryPressure", "message"), r.w.FocusID())
	r.key(r.w.FocusID(), gui.KeyDown)
	testza.AssertEqual(t, cell("Ready", "lastTransitionTime"), r.w.FocusID())
	r.key(r.w.FocusID(), gui.KeyRight)
	testza.AssertEqual(t, cell("Ready", "lastTransitionTime"), r.w.FocusID())
	r.key(r.w.FocusID(), gui.KeyUp)
	r.key(r.w.FocusID(), gui.KeyEnd)
	testza.AssertEqual(t, cell("MemoryPressure", "message"), r.w.FocusID())
	r.key(r.w.FocusID(), gui.KeyHome)
	testza.AssertEqual(t, cell("MemoryPressure", "type"), r.w.FocusID())
}
