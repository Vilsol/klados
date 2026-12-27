package tmpl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/ui/panelview"
)

// The native third of the conformance suite (PLUGIN_UI.md 14.5): every model
// must read as its a11y.json says, which is written by the web renderer.
//
// Where the toolkit cannot say what the file does, both sides are brought to
// what it can, and only there:
//
//   - roles: go-gui has fewer. region, article, note, status, tabpanel, field,
//     blockquote, row and group are its Group; table is its Grid, and a cell or
//     column header its GridCell; meter is its ProgressBar; text, code and time
//     are its StaticText.
//   - no level of a heading, and no separator: it has neither.
//   - expanded, selected, checked and disabled only when true: its states are
//     flags, and one that is not set says nothing. The current step is selected.
//   - the level of a node of a tree is in its description
//   - the order of a column is in the description of its button: it has no state
//     for it. A table over a view, which is the list of the app, says there too that
//     a column is not sorted or stays in sight, and which one it is.
//   - a cell of a grid has the name of what is in it, because the keyboard stops
//     at it and the toolkit names nothing by its content.
//   - a paragraph with links or code in it is one text, and its links follow:
//     a text of several styles is one shape.
//   - a removed or added line has its sign in the text, "− " or "+ ": there is
//     no role for them, and the colour is not enough.
//   - a stale value says so itself; the file has no element for it beside a copy
//     button.
//   - the table of events has a name, because the keyboard stops at it; and it is
//     drawn where it has room, the short list below that.
//   - what is in a field is a text in it; the file's list of the units of a
//     quantity is a menu that is closed; and what a list of choices has now is in
//     its description.
//   - a radio button or a check box has its label as its name, and no text beside it.
//   - a pressed button is selected.
//   - the times in the words of a chart are those of the user's clock.
//   - on a read-only cluster the inputs of a form can be filled in here, so that
//     the preview shows what a form does: they are not off, and the submit has the
//     reason. This one is klados' choice and not the toolkit's.
//   - strings that YAML has to quote are in ' here and in " there: each has the
//     writer of its app.
//   - a log, an editor and the timeline of events are tools of the app, which the file leaves out.
//     The hint how to leave an editor is there only with an editor.
//   - what there is to choose for a shell is the window's own: the container and
//     the shells are buttons with both in their name, and "Connect" says what it
//     opens.
//   - a tile's label comes after its value, as it is on the screen: there is no
//     order but that. The name of the tile has all three in the file's order.
const suite = "../../../../testdata/ui-conformance"

var toolkit = map[string]string{
	"region": "Group", "article": "Group", "note": "Group", "status": "Group", "tabpanel": "Group", "field": "Group", "blockquote": "Group", "row": "Group", "group": "Group",
	"text": "StaticText", "code": "StaticText", "tablist": "Tab", "tab": "TabItem", "meter": "ProgressBar", "progressbar": "ProgressBar", "table": "Grid",
	"cell": "GridCell", "columnheader": "GridCell", "button": "Button", "link": "Link", "img": "Image", "heading": "Heading", "list": "List", "listitem": "ListItem", "tree": "Tree", "treeitem": "TreeItem",
	"grid": "Grid", "gridcell": "GridCell", "checkbox": "Checkbox", "searchbox": "TextField", "dialog": "Dialog", "textbox": "TextField", "spinbutton": "TextField",
	"switch": "Switch", "radio": "Radio", "radiogroup": "RadioGroup", "combobox": "ComboBox",
}

var roleNames = map[gui.AccessRole]string{
	gui.AccessRoleGroup: "Group", gui.AccessRoleStaticText: "StaticText", gui.AccessRoleTab: "Tab", gui.AccessRoleTabItem: "TabItem", gui.AccessRoleProgressBar: "ProgressBar",
	gui.AccessRoleGrid: "Grid", gui.AccessRoleGridCell: "GridCell", gui.AccessRoleButton: "Button", gui.AccessRoleLink: "Link", gui.AccessRoleImage: "Image",
	gui.AccessRoleHeading: "Heading", gui.AccessRoleList: "List", gui.AccessRoleListItem: "ListItem", gui.AccessRoleTree: "Tree", gui.AccessRoleTreeItem: "TreeItem",
	gui.AccessRoleCheckbox: "Checkbox", gui.AccessRoleTextField: "TextField", gui.AccessRoleTextArea: "TextField", gui.AccessRoleDialog: "Dialog",
	gui.AccessRoleSwitchToggle: "Switch", gui.AccessRoleRadioButton: "Radio", gui.AccessRoleRadioGroup: "RadioGroup", gui.AccessRoleCombobox: "ComboBox",
}

// item is a word of the page, or a node as one line with what it holds.
type item struct {
	word     string
	children []item
	missing  string // the type of an element that is not drawn
}

var word = regexp.MustCompile(`[\pL\pN]+|[^\pL\pN\s]`)

var clocks = regexp.MustCompile(`^From [^.]* to [^.]*\.`)

func words(s string) (out []item) {
	for _, w := range word.FindAllString(strings.ReplaceAll(s, "'", `"`), -1) {
		out = append(out, item{word: w})
	}
	return out
}

func line(role, name, description string, value *float64, states ...string) string {
	out := role + " " + strings.Join(strings.Fields(name), " ")
	if d := strings.Join(strings.Fields(description), " "); d != "" && !strings.Contains(name, d) {
		out += " (" + d + ")"
	}
	if value != nil {
		out += fmt.Sprintf(" = %g", float32(*value))
	}
	for _, s := range states {
		if s != "" {
			out += " [" + s + "]"
		}
	}
	return out
}

func when(yes any, state string) string {
	if yes == true {
		return state
	}
	return ""
}

// fillable is a read-only form whose inputs are not off.
func fillable(nodes []any) (out []any) {
	const why = "Read-only mode is on for prod"
	for _, n := range nodes {
		m, ok := n.(map[string]any)
		if !ok {
			if n != why {
				out = append(out, n)
			}
			continue
		}
		switch {
		case m["role"] == "note":
			out = append(out, n)
			continue
		case m["description"] == why:
			delete(m, "description")
			delete(m, "disabled")
		case m["role"] == "textbox":
			delete(m, "disabled")
		case m["disabled"] == true:
			m["description"] = why
		}
		if children, ok := m["children"].([]any); ok {
			m["children"] = fillable(children)
		}
		out = append(out, n)
	}
	return out
}

// shells brings the choice of one to the words of the window.
func shells(nodes []any) []any {
	button := func(name string, is map[string]any) any {
		out := map[string]any{"role": "button", "name": name}
		maps.Copy(out, is)
		return out
	}
	on := map[string]any{"selected": true}
	var caption, names []any
	container, runs := "", ""
	for i, n := range nodes {
		m, ok := n.(map[string]any)
		switch {
		case !ok && i == 0:
			caption = append(caption, n)
		case !ok:
		case m["role"] == "combobox":
			container = nodes[i+1].(string)
		case m["role"] == "code":
			runs = m["name"].(string)
			caption = append(caption, "Runs "+runs)
		case m["pressed"] == true:
			runs = m["name"].(string)
			names = append(names, button("Shell: "+runs, on))
		case m["pressed"] == false:
			names = append(names, button("Shell: "+m["name"].(string), nil))
		case m["name"] == "Connect":
			if runs == "Automatic" {
				runs = "a shell"
			}
			none := map[string]any{"role": "group", "name": nothingRuns, "children": []any{nothingRuns, button("Open "+runs+" in "+container, on)}}
			return slices.Concat(caption, names, []any{"in", button("Container: "+container, nil), none})
		}
	}
	return nodes
}

const nothingRuns = "Nothing runs in the pod until you open a shell. What you do there changes the container."

// leaves have a name and nothing else to say.
var leaves = []string{"Button", "Link", "Image", "TabItem", "ProgressBar", "Checkbox", "TextField", "Switch", "Radio", "ComboBox"}

// expected is what a11y.json says, for this toolkit.
func expected(nodes []any, tile bool) (out []item) {
	nodes = paragraphs(nodes)
	label := "" // of the choice before
	for _, n := range nodes {
		if s, ok := n.(string); ok {
			if !tile && s != label {
				out = append(out, words(s)...)
			}
			label = ""
			continue
		}
		m := n.(map[string]any)
		str := func(k string) string { s, _ := m[k].(string); return s }
		children, _ := m["children"].([]any)
		role := str("role")
		switch role {
		case "separator":
			continue
		case "missing":
			out = append(out, item{missing: str("missing")})
			continue
		case "time":
			at, err := time.Parse(time.RFC3339, str("at"))
			if err != nil {
				panic(err)
			}
			out = append(out, item{word: "time " + panelview.Words(at, noon)})
			continue
		case "text":
			if str("description") == "" {
				out = append(out, words(str("name"))...)
				continue
			}
		case "code":
			if len(children) == 0 {
				out = append(out, words(str("name"))...)
			} else {
				out = append(out, expected(children, false)...)
			}
			continue
		case "deletion":
			out = append(out, words("− "+str("name"))...)
			continue
		case "insertion":
			out = append(out, words("+ "+str("name"))...)
			continue
		}
		if sort := str("sort"); (sort == "ascending" || sort == "descending") && len(children) > 0 {
			children[0].(map[string]any)["description"] = "sorted " + sort
		}
		kind, ok := toolkit[role]
		if !ok {
			kind = "?" + role
		}
		var value *float64
		if v, ok := m["value"].(float64); ok {
			value = &v
		}
		name, description := str("name"), str("description")
		switch role {
		case "textbox", "spinbutton":
			description = strings.TrimSpace(str("value") + " " + description)
		case "combobox":
			if _, ok := m["expanded"]; !ok { // the list of units
				children = nil
				break
			}
			for _, c := range slices.Backward(children) {
				description = strings.TrimSpace(c.(string) + " " + description)
			}
		case "radio":
			label = name
			for i := range nodes[:len(nodes)-1] {
				if next, ok := nodes[i+1].(string); ok && reflect.DeepEqual(nodes[i], n) {
					name, label = next, next
				}
			}
		}
		if role == "region" {
			children = shells(children)
			if len(children) > 1 && reflect.DeepEqual(children[1], map[string]any{"role": "button", "name": "Show the values and edit"}) {
				children[0] = strings.TrimSuffix(children[0].(string), leavesYAML)
			}
		}
		i := item{word: line(kind, name, description, value, when(m["required"], "required"), when(m["invalid"], "invalid"), when(m["expanded"], "expanded"), when(m["selected"] == true || m["current"] == true || m["pressed"] == true, "selected"), when(m["checked"], "checked"), when(m["disabled"], "disabled"), when(m["busy"], "busy"))}
		if !slices.Contains(leaves, kind) {
			i.children = expected(children, role == "group" && tiles(nodes))
		}
		out = append(out, i)
	}
	return out
}

// tiles: the nodes are the tiles of a stats block.
func tiles(nodes []any) bool {
	for _, n := range nodes {
		m, ok := n.(map[string]any)
		name, _ := m["name"].(string)
		if !ok || m["role"] != "group" || name == "" || strings.HasPrefix(name, "Code") || name == "Table" || isField(m) {
			return false
		}
	}
	return true
}

// isField: the group is an input, whose first two parts are its label and its control.
func isField(m map[string]any) bool {
	children, _ := m["children"].([]any)
	return len(children) > 1 && (children[0] == m["name"] || children[1] == m["name"])
}

// paragraphs joins the pieces of a text with links and code in it.
func paragraphs(nodes []any) (out []any) {
	inline := func(n any) (text string, link, ok bool) {
		if s, ok := n.(string); ok {
			return s, false, true
		}
		m := n.(map[string]any)
		text, _ = m["name"].(string)
		where, _ := m["description"].(string) // any other link is no part of a text
		link = m["role"] == "link" && strings.Contains(where, "://")
		return text, link, link || m["role"] == "code"
	}
	for i := 0; i < len(nodes); {
		from, texts, plain := i, []string{}, 0
		var links []any
		for ; i < len(nodes); i++ {
			text, link, ok := inline(nodes[i])
			_, isText := nodes[i].(string)
			if !ok || isText && i > from && wasText(nodes[i-1]) {
				break
			}
			if texts = append(texts, text); link {
				links = append(links, nodes[i])
			}
			if isText {
				plain++
			}
		}
		if plain > 0 && i-from > 1 {
			out = append(append(out, strings.Join(texts, " ")), links...)
			continue
		}
		if i == from {
			i++
		}
		out = append(out, nodes[from:i]...)
	}
	return out
}

// moment is a time in words, which may say the clock after them.
var moment = regexp.MustCompile(`^(in \d+ (?:second|minute|hour|day)s?|\d+ (?:second|minute|hour|day)s? ago)(?:, .*)?$`)

// treeLevel begins what a node of a tree says of itself.
var treeLevel = regexp.MustCompile(`^Level \d+\. ?`)

// columnTitle is what the title of a column of a list says of it.
// columnTitle is what the title of a column of a list says of it.
var columnTitle = regexp.MustCompile(`^(not sorted|sorted (?:up|down)wards)(?:, pinned)?, column \d+ of \d+$`)

func wasText(n any) bool { _, ok := n.(string); return ok }

// heard is what the toolkit tells a screen reader.
func heard(nodes []gui.A11yNode, parent int, tile bool) (out []item) {
	for i, n := range nodes {
		if n.ParentIdx != parent {
			continue
		}
		role := roleNames[n.Role]
		if role == "" {
			role = fmt.Sprintf("?%d", n.Role)
		}
		has := func(s gui.AccessState, name string) string { return when(n.State.Has(s), name) }
		if kind, ok := strings.CutPrefix(n.Label, missingLabel); ok && role == "Group" {
			out = append(out, item{missing: kind})
			continue
		}
		if role == "Grid" && n.Label == eventsLabel {
			n.Label = ""
		}
		n.Description = treeLevel.ReplaceAllString(strings.TrimSuffix(n.Description, ", updating"), "")
		if m := columnTitle.FindStringSubmatch(n.Description); m != nil && role == "Button" {
			n.Description = map[string]string{"sorted upwards": "sorted ascending", "sorted downwards": "sorted descending"}[m[1]]
		}
		if (role == "Image" || role == "StaticText") && n.Label == "" || role == "Button" && n.Label == "Help" || n.Role == gui.AccessRoleScrollBar {
			continue // decoration; what the description of the field says; the toolkit's own
		}
		if n.Role == gui.AccessRoleSlider && strings.HasSuffix(n.Label, "events were") {
			continue // the timeline, a tool of the app
		}
		if role == "StaticText" {
			switch {
			case moment.MatchString(n.Label):
				out = append(out, item{word: "time " + moment.FindStringSubmatch(n.Label)[1]})
			case moment.MatchString(n.Description):
				out = append(out, item{word: "time " + n.Description})
			case n.Description != "" && !strings.Contains(n.Label, n.Description):
				out = append(out, item{word: line(role, n.Label, n.Description, nil)})
			case !tile:
				out = append(out, words(n.Label)...)
			}
			continue
		}
		var value *float64
		if role == "ProgressBar" && !n.State.Has(gui.AccessStateBusy) {
			v := float64(n.ValueNum)
			value = &v
		}
		if role == "TextField" && i+1 < len(nodes) && nodes[i+1].ParentIdx == i && nodes[i+1].Label != n.Label {
			n.Description = strings.TrimSpace(nodes[i+1].Label + " " + n.Description)
		}
		if role == "Image" {
			n.Description = clocks.ReplaceAllString(n.Description, "From <time> to <time>.")
		}
		if role == "ComboBox" && strings.HasPrefix(n.Label, "Unit of ") {
			n.Description = ""
		}
		it := item{word: line(role, n.Label, n.Description, value, has(gui.AccessStateRequired, "required"), has(gui.AccessStateInvalid, "invalid"), has(gui.AccessStateExpanded, "expanded"), has(gui.AccessStateSelected, "selected"), has(gui.AccessStateChecked, "checked"), has(gui.AccessStateDisabled, "disabled"), has(gui.AccessStateBusy, "busy"))}
		switch {
		case role == "GridCell":
			it.word = line(role, "", "", nil)
			if it.children = heard(nodes, i, false); len(it.children) == 0 && n.Label != nothingHere {
				it.children = words(n.Label)
			}
		case role == "Heading":
			it.children = heard(nodes, i, true)
		case !slices.Contains(leaves, role):
			group := parent >= 0 && role == "Group" && nodes[parent].Role == gui.AccessRoleGroup && nodes[parent].Label == ""
			it.children = heard(nodes, i, group)
		}
		out = append(out, it)
	}
	return out
}

// matches compares both, where an element that is not drawn stands for anything.
func matches(want, got []item) bool {
	// ok[j]: what is left of want from the last i on is got from j on.
	ok := make([]bool, len(got)+1)
	for i := len(want); i >= 0; i-- {
		next := slices.Clone(ok)
		for j := len(got); j >= 0; j-- {
			switch {
			case j == len(got):
				ok[j] = i == len(want)
			case got[j].missing != "":
				ok[j] = ok[j+1] || i < len(want) && next[j]
			default:
				ok[j] = i < len(want) && next[j+1] && want[i].missing == "" && want[i].word == got[j].word && matches(want[i].children, got[j].children)
			}
		}
	}
	return ok[0]
}

func missingIn(items []item) (out []string) {
	for _, i := range items {
		if i.missing != "" {
			out = append(out, i.missing)
		}
		out = append(out, missingIn(i.children)...)
	}
	return out
}

func outline(items []item, indent string) string {
	var b strings.Builder
	var text []string
	flush := func() {
		if len(text) > 0 {
			b.WriteString(indent + strings.Join(text, " ") + "\n")
		}
		text = nil
	}
	for _, i := range items {
		if i.children == nil && i.missing == "" && !strings.Contains(i.word, " ") {
			text = append(text, i.word)
			continue
		}
		flush()
		if i.missing != "" {
			i.word = "(missing: " + i.missing + ")"
		}
		b.WriteString(indent + "* " + i.word + "\n" + outline(i.children, indent+"    "))
	}
	flush()
	return b.String()
}

func difference(want, got string) string {
	var b strings.Builder
	_, _, rows := panelview.Diff(panelview.Code(want, ""), panelview.Code(got, ""), false)
	for _, r := range rows {
		b.WriteString(map[panelview.RowKind]string{panelview.Removed: "-", panelview.Added: "+", panelview.Gap: "~"}[r.Kind] + "\t" + r.Line.Text() + "\n")
	}
	return b.String()
}

// cases are the models of the suite.
func cases(t testing.TB, each func(name, dir string, data []byte)) {
	t.Helper()
	testza.AssertNoError(t, filepath.WalkDir(suite, func(path string, _ fs.DirEntry, err error) error {
		if err != nil || filepath.Base(path) != "model.json" {
			return err
		}
		data, err := os.ReadFile(path)
		dir := filepath.Dir(path)
		each(strings.TrimPrefix(dir, suite+"/"), dir, data)
		return err
	}))
}

// A case with elements of tasks to come (Missing) has to be right around them.
func TestConformance(t *testing.T) {
	whole, parts := 0, map[string][]string{}
	cases(t, func(name, dir string, data []byte) {
		t.Run(name, func(t *testing.T) {
			golden, err := os.ReadFile(filepath.Join(dir, "a11y.json"))
			testza.AssertNoError(t, err)
			var want []any
			testza.AssertNoError(t, json.Unmarshal(golden, &want))
			if text := string(data); strings.Contains(text, `"readOnly": {`) && strings.Contains(text, `"inputs": [`) {
				want = fillable(want)
			}
			width := 1800 // the file has every table with room for its columns
			if strings.Contains(string(data), `"mode": "split"`) {
				width = 320 // but both sides of a diff in one
			}
			r := newRigIn(t, width, 800, string(data), dir)
			if strings.Contains(string(data), "/assets/") {
				var logo bytes.Buffer
				testza.AssertNoError(t, png.Encode(&logo, image.NewGray(image.Rect(0, 0, 16, 8))))
				file := filepath.Join(t.TempDir(), "logo.png")
				testza.AssertNoError(t, os.WriteFile(file, logo.Bytes(), 0o600))
				r.p.opt.Handlers.Asset = func(string) string { return file }
				r.w.InvalidateLayout()
				r.frames(3)
			}
			a, b := expected(want, false), heard(r.desk.nodes, 0, false)
			if !matches(a, b) {
				t.Fatalf("the file and what is drawn differ:\n%s", difference(outline(a, ""), outline(b, "")))
			}
			missing := missingIn(b)
			for _, kind := range missing {
				testza.AssertContains(t, append(Missing(), "dialog"), kind)
			}
			if len(missing) == 0 {
				whole++
				return
			}
			slices.Sort(missing)
			lacks := strings.Join(slices.Compact(missing), ", ")
			parts[lacks] = append(parts[lacks], name)
		})
	})
	t.Logf("%d cases pass whole; the others but for:", whole)
	for _, lacks := range slices.Sorted(maps.Keys(parts)) {
		t.Logf("%s: %d", lacks, len(parts[lacks]))
	}
}
