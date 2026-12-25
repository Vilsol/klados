package reference

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/plugin/author"
	"github.com/Vilsol/klados/internal/plugin/ui"
)

// templates writes the fields of a template and what each slot takes. Its examples
// are those of the node annotator, which klados' tests load.
func (g *generator) templates(b *strings.Builder) error {
	fmt.Fprintf(b, "%s\n\n", g.schema.str("description"))
	table(b, g.fields(g.schema, "", "1.0", maxDepth))
	b.WriteString("## Slots\n\n")
	where, err := slotPlaces(g.root)
	if err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(g.root, "examples", "plugin-node-annotator", "ui", "*.yaml"))
	if err != nil {
		return err
	}
	for _, slot := range g.schema.get("properties").get("slot").get("enum").words() {
		takes, not := g.slotRules(slot)
		if where[slot] == ownSlot {
			fmt.Fprintf(b, "### %s\n\nklados' own: `check` refuses it in a plugin. What there is to say of an object goes into a `detailTab`, an `overviewField` or, for the whole kind, a `listBanner`.\n\n", slot)
			continue
		}
		if where[slot] == "" {
			return fmt.Errorf("the table of 4.11 does not have the slot %s", slot)
		}
		fmt.Fprintf(b, "### %s\n\n%s. Needs %s.", slot, where[slot], takes)
		var also []string
		for _, name := range []string{"sortBy", "width", "align", "hidden", "group", "keywords", "target", "onClick", "actions", "steps"} {
			if !slices.Contains(not, name) {
				also = append(also, "`"+name+"`")
			}
		}
		if len(also) > 0 {
			fmt.Fprintf(b, " Also takes %s.", strings.Join(also, ", "))
		}
		if kinds, of := ui.SlotTakes(slot); len(kinds) > 0 {
			fmt.Fprintf(b, " Of the %s only `%s`.", of, strings.Join(kinds, "`, `"))
		}
		if max := ui.SlotLimits[slot]; max > 0 {
			fmt.Fprintf(b, " At most %d in a plugin.", max)
		}
		b.WriteString("\n\n")
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			if strings.Contains(string(src), "\nslot: "+slot+"\n") {
				fmt.Fprintf(b, "```yaml\n%s```\n\n", src)
				break
			}
		}
	}
	return nil
}

// slotRules reads which content a slot must have, and what it cannot.
func (g *generator) slotRules(slot string) (takes string, not []string) {
	for _, rule := range g.defs.get("SlotRules").get("allOf").list() {
		is := rule.get("if").get("properties").get("slot")
		if is.str("const") != slot && !slices.Contains(is.get("enum").words(), slot) {
			continue
		}
		then := rule.get("then")
		var need []string
		for _, from := range append(then.get("allOf").list(), then) {
			var one []string
			for _, o := range from.get("oneOf").list() {
				one = append(one, strings.Join(o.get("required").words(), " and "))
			}
			if len(one) > 0 {
				need = append(need, strings.Join(one, "` or `"))
			}
		}
		need = append(need, then.get("required").words()...)
		then.get("properties").each(func(name string, v schema) {
			if v.n.Value == "false" {
				not = append(not, name)
			}
		})
		return "`" + strings.Join(need, "`, `") + "`", not
	}
	return "nothing", nil
}

// ownSlot marks a slot that the loader refuses to plugins.
const ownSlot = "**(klados' own only)**"

// slotPlaces reads the column "Where" of the table in 4.11, or gives ownSlot.
func slotPlaces(root string) (map[string]string, error) {
	rows, err := specTable(root, "### 4.11 Slots")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range rows {
		if name, own := strings.CutSuffix(strings.TrimSpace(r[0]), ownSlot); own {
			out[strings.Trim(name, "` ")] = ownSlot
		} else if len(r) > 1 {
			out[strings.Trim(strings.TrimSuffix(strings.TrimSpace(r[0]), "**(new)**"), "` ")] = r[1]
		}
	}
	return out, nil
}

// specTable gives the rows of the tables below a heading of docs/PLUGIN_UI.md.
func specTable(root, heading string) (rows [][]string, err error) {
	src, err := os.ReadFile(filepath.Join(root, "docs", "PLUGIN_UI.md"))
	if err != nil {
		return nil, err
	}
	_, rest, ok := strings.Cut(string(src), "\n"+heading+"\n")
	if !ok {
		return nil, fmt.Errorf("docs/PLUGIN_UI.md has no %q", heading)
	}
	for line := range strings.Lines(rest) {
		if strings.HasPrefix(line, "### ") {
			break
		}
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "|") {
			// \| in a cell is no border.
			cells := strings.Split(strings.Trim(strings.ReplaceAll(line, `\|`, "\x00"), "|"), "|")
			for i, c := range cells {
				cells[i] = strings.ReplaceAll(strings.TrimSpace(c), "\x00", `\|`)
			}
			rows = append(rows, cells)
		} else if strings.HasPrefix(line, "**") {
			rows = append(rows, []string{line})
		}
	}
	return rows, nil
}

// shapes writes the parts that are neither a block, a value, an input nor an action.
func (g *generator) shapes(b *strings.Builder) error {
	b.WriteString("## Data sources\n\nThe map `data` of a template names them; expressions read `data.<name>`, and `sources.<name>` about them.\n\n")
	for _, name := range []string{"DataFn", "DataLookup", "DataLookupAll", "DataMetric", "DataConst"} {
		if err := g.shape(b, name, "### "+name[len("Data"):]); err != nil {
			return err
		}
	}
	for _, name := range []string{"View", "Column", "Dialog", "DialogForm", "DialogStep", "ValidateRule", "Options", "Confirm", "OnSuccess", "NavigateSpec", "SidebarEntry", "Fragment", "Include", "ValueInclude", "ActionInclude"} {
		if err := g.shape(b, name, "## "+name); err != nil {
			return err
		}
	}
	b.WriteString("## Small types\n\n")
	g.defs.each(func(name string, def schema) {
		if def.str("type") != "string" || def.get("x-cel").is() || def.get("enum").is() {
			return
		}
		fmt.Fprintf(b, "### %s\n\n%s", name, def.str("description"))
		if e := def.get("examples").list(); len(e) > 0 {
			fmt.Fprintf(b, " As `%s`.", strings.TrimSpace(flow(e[0].n)))
		}
		b.WriteString("\n\n")
	})
	icons := g.defs.get("Icon").get("enum").words()
	fmt.Fprintf(b, "### Icon\n\n%s\n\n`%s`\n\n", g.defs.get("Icon").str("description"), strings.Join(icons, "` `"))
	return nil
}

func (g *generator) shape(b *strings.Builder, name, heading string) error {
	def := g.defs.get(name)
	if !def.is() {
		return fmt.Errorf("the schema has no %s", name)
	}
	fmt.Fprintf(b, "%s\n\n%s\n\n", heading, def.str("description"))
	if def.get("properties").is() {
		table(b, g.fields(def, "", "1.0", 0))
	} else if in, _ := g.inner(def); in.is() {
		fmt.Fprintf(b, "%s.\n\n", strings.ToUpper(g.kind(def)[:1])+g.kind(def)[1:])
		table(b, g.fields(in, "", "1.0", 0))
	}
	for _, e := range def.get("examples").list() {
		fmt.Fprintf(b, "```yaml\n%s```\n\n", block(e.n))
	}
	return nil
}

var code = regexp.MustCompile("^`([^`]+)`(?:, `([^`]+)`)?$")

// functions writes the helpers of klados, with what their examples give here.
func (g *generator) functions(b *strings.Builder) error {
	b.WriteString("Expressions are [CEL](https://cel.dev). They have its standard library, optionals (`?.`, `orValue`), the extensions for strings, lists, math, sets, encoders, regular expressions and two-variable comprehensions, the Kubernetes functions for quantities, URLs, formats and semantic versions, and the helpers of klados below, since ui/1.0. None of them reads the clock: pass `host.now`.\n\n")
	rows, err := specTable(g.root, "### 5.3 The klados helper library")
	if err != nil {
		return err
	}
	for i, r := range rows {
		switch {
		case len(r) == 2:
			if len(rows[i-1]) != 2 {
				b.WriteString("\n")
			}
			fmt.Fprintf(b, "| %s | %s |\n", r[0], r[1])
		case len(r) == 1:
			title, _, _ := strings.Cut(strings.Trim(r[0], "* "), "**")
			fmt.Fprintf(b, "## %s\n\n", title)
			if strings.HasPrefix(r[0], "**") {
				b.WriteString("| Function | Example | Gives | |\n|---|---|---|---|\n")
			}
		case len(r) == 3 && strings.HasPrefix(r[0], "`"):
			example, gives := r[1], ""
			if m := code.FindStringSubmatch(example); m != nil {
				if gives, err = g.examples.evaluate(m[1]); err != nil {
					return fmt.Errorf("the example of %s: %w", r[0], err)
				}
			}
			says := r[2]
			if code.MatchString(says) {
				// It is the result, which stands there already.
				says = ""
			}
			// The specification's word for what was there before it.
			example, says = notExisting(example), notExisting(says)
			fmt.Fprintf(b, "| %s | %s | %s | %s |\n", r[0], example, gives, says)
		}
	}
	text := regexp.MustCompile(`(?m)([^|\n])\n(## )`).ReplaceAllString(strings.ReplaceAll(b.String(), "|\n## ", "|\n\n## "), "$1\n\n$2")
	b.Reset()
	b.WriteString(text)
	return nil
}

func notExisting(s string) string {
	if strings.HasPrefix(s, "existing") {
		return ""
	}
	return s
}

// gallery writes the templates of the conformance suite with what they tell the
// user in each of their cases, and then the states and elements drawn by hand.
func (g *generator) gallery(b *strings.Builder) error {
	b.WriteString("What the templates of the [conformance suite](../PLUGIN_UI.md#145-the-conformance-suite) tell the user, case by case: the outline that `klados plugin test` compares and a screen reader reads. `mise run ui:gallery` draws the same models as pictures into `frontend/gallery/out`, wide and narrow, dark and light.\n\n")
	suite := filepath.Join(g.root, "testdata", "ui-conformance")
	templates, err := filepath.Glob(filepath.Join(suite, "templates", "*", "*.yaml"))
	if err != nil {
		return err
	}
	for _, file := range templates {
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		id := regexp.MustCompile(`(?m)^id: (\S+)$`).FindSubmatch(src)
		if id == nil {
			return fmt.Errorf("%s has no id", file)
		}
		set := filepath.Base(filepath.Dir(file))
		fmt.Fprintf(b, "## %s: %s\n\n```yaml\n%s```\n\n", set, id[1], src)
		fragments, err := filepath.Glob(filepath.Join(filepath.Dir(file), "fragments", "*.yaml"))
		if err != nil {
			return err
		}
		for _, fragment := range fragments {
			src, err := os.ReadFile(fragment)
			if err != nil {
				return err
			}
			fmt.Fprintf(b, "Its fragment `%s`:\n\n```yaml\n%s```\n\n", strings.TrimSuffix(filepath.Base(fragment), ".yaml"), src)
		}
		if err := g.cases(b, filepath.Join(suite, "models", set, string(id[1]))); err != nil {
			return err
		}
	}
	b.WriteString("## klados' own panels\n\nThe tabs of klados that are templates, too (`internal/plugin/ui/builtin`).\n\n")
	panels, err := filepath.Glob(filepath.Join(suite, "models", "klados", "*"))
	if err != nil {
		return err
	}
	for _, dir := range panels {
		name := filepath.Base(dir)
		fmt.Fprintf(b, "### %s\n\n[%s.yaml](../../internal/plugin/ui/builtin/%s.yaml)\n\n", name, name, name)
		if err := g.cases(b, dir); err != nil {
			return err
		}
	}
	b.WriteString("## Elements and states\n\nModels written by hand, for what no template above shows.\n\n")
	return g.cases(b, filepath.Join(suite, "render"))
}

func (g *generator) cases(b *strings.Builder, dir string) error {
	models, err := filepath.Glob(filepath.Join(dir, "*", "model.json"))
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return fmt.Errorf("%s has no cases", dir)
	}
	for _, file := range models {
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		outline, err := author.Outline(src)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(g.root, filepath.Dir(file))
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "<details><summary><a href=\"../../%s\">%s</a></summary>\n\n```text\n%s```\n\n</details>\n\n", filepath.ToSlash(rel), filepath.Base(filepath.Dir(file)), outline)
	}
	return nil
}
