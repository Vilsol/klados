package author

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	k8syaml "sigs.k8s.io/yaml"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
)

// Outcome is one case of `klados plugin test`.
type Outcome struct {
	// Name is the folder of the case.
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	// Problem is why it is not OK: a difference to what is expected, or an error.
	Problem string `json:"problem,omitempty"`
	// Updated are the files that were written.
	Updated []string `json:"updated,omitempty"`
	// Failed are the expressions that failed. A case may expect them to.
	Failed []ui.Diagnostic `json:"failed,omitempty"`
}

// Causes are the failures but for those of expressions that only read what had
// failed before them.
func Causes(failed []ui.Diagnostic) []ui.Diagnostic {
	return slices.DeleteFunc(slices.Clone(failed), func(d ui.Diagnostic) bool {
		return d.Kind == "input" && slices.ContainsFunc(failed, func(o ui.Diagnostic) bool {
			return o.Kind != "input" && strings.Contains(d.Message, fmt.Sprintf("%s:%d:%d: ", o.File, o.Line, o.Column))
		})
	})
}

// The files that say what is expected of a case. One that is not there is not
// compared; a case has at least one.
const (
	modelFile   = "model.json"
	outlineFile = "outline.txt"
	actionsFile = "actions.yaml"
	resultFile  = "result.yaml"
)

// Test runs the cases whose folder's name matches run, all when that is nil. With
// update they write what is expected of them instead.
func (p *Plugin) Test(ctx context.Context, run *regexp.Regexp, update bool) ([]Outcome, error) {
	cases, err := p.Cases()
	if err != nil {
		return nil, err
	}
	calls, err := p.Calls()
	if err != nil {
		return nil, err
	}
	var out []Outcome
	each := func(dir string, names []string, fn func(o *Outcome) (map[string]string, error)) {
		if run != nil && !run.MatchString(dir) {
			return
		}
		o := Outcome{Name: dir}
		got, err := fn(&o)
		if err == nil {
			err = p.compare(&o, names, got, update)
		}
		if err != nil {
			o.Problem = err.Error()
		}
		o.OK = o.Problem == ""
		out = append(out, o)
	}
	for _, c := range cases {
		each(c.Dir, []string{outlineFile, actionsFile, modelFile}, func(o *Outcome) (map[string]string, error) { return p.look(ctx, c, o) })
	}
	for _, c := range calls {
		each(c.Dir, []string{resultFile}, func(*Outcome) (map[string]string, error) {
			got, err := p.Call(ctx, c)
			if err != nil {
				return nil, err
			}
			text, err := k8syaml.Marshal(got)
			return map[string]string{resultFile: string(text)}, err
		})
	}
	return out, nil
}

// look gives the texts of what a case's template shows.
func (p *Plugin) look(ctx context.Context, c Case, o *Outcome) (map[string]string, error) {
	in, err := p.inputs(c.Dir)
	if err != nil {
		return nil, err
	}
	panel, err := p.Evaluate(ctx, c.Template, c.Dir, in)
	if err != nil {
		return nil, err
	}
	defer panel.Close()
	o.Failed = panel.Diagnostics
	return panel.texts(ctx)
}

// texts are what is compared with the files of a case.
func (p *Panel) texts(ctx context.Context) (map[string]string, error) {
	outline, err := p.Outline(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{outlineFile: outline, modelFile: "null\n", actionsFile: "[]\n"}
	if p.Model != nil {
		js, err := json.MarshalIndent(p.Model, "", "  ")
		if err != nil {
			return nil, err
		}
		out[modelFile] = string(js) + "\n"
	}
	if actions := p.Actions(ctx); len(actions) > 0 {
		text, err := k8syaml.Marshal(actions)
		if err != nil {
			return nil, err
		}
		out[actionsFile] = string(text)
	}
	return out, nil
}

// Outline is what the panel tells the user, also when it is not there.
func (p *Panel) Outline(ctx context.Context) (string, error) {
	switch {
	case p.Hidden:
		return "hidden: its when is false\n", nil
	case p.Model == nil:
		word := map[ui.Status]string{ui.StatusPending: "loading", ui.StatusError: "error", ui.StatusUnavailable: "unavailable"}[p.Status]
		return fmt.Sprintf("%s: %s\n", orElse(word, "nothing"), p.Message), nil
	}
	return outlineWith(p.JSON, func(view node, columns []node) []string { return p.rowTexts(ctx, view, columns) })
}

// maxRowTexts is how many rows of a view table an outline has.
const maxRowTexts = 20

// rowTexts are the rows of a view table, as their cells read.
func (p *Panel) rowTexts(ctx context.Context, view node, columns []node) []string {
	if p.world.absent {
		return nil
	}
	var ids []string
	for _, c := range columns {
		cell := obj(c, "cell")
		ids = append(ids, str(obj(cell, "parts"), str(cell, "main")), str(obj(cell, "parts"), "tone"))
	}
	asked := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == "" })
	rows, err := p.world.rows(ctx, asWritten(obj(view, "query")), asked)
	if err != nil {
		return []string{"(error: " + err.Error() + ")"}
	}
	var out []string
	for _, r := range rows[:min(len(rows), maxRowTexts)] {
		texts, next := make([]string, len(columns)), 0
		take := func(id string) (c realtime.Cell) {
			if id != "" {
				c = r.Cells[next]
				next++
			}
			return c
		}
		for i, c := range columns {
			texts[i] = cellText(obj(c, "cell"), take(ids[2*i]))
			if tone := take(ids[2*i+1]); tone.Str() != "" && tone.Str() != "neutral" && !tone.IsState() {
				texts[i] += " (" + tone.Str() + ")"
			}
		}
		out = append(out, strings.Join(texts, " | "))
	}
	return out
}

// cellText is a cell as both renderers write it, but for times.
func cellText(column node, c realtime.Cell) string {
	options := obj(column, "options")
	switch c.Kind() {
	case realtime.CellPending:
		return "(loading)"
	case realtime.CellUnavailable:
		return "(unavailable)"
	case realtime.CellError:
		return "(error)"
	}
	var v any
	switch c.Kind() {
	case realtime.CellString:
		v = c.Str()
	case realtime.CellInt:
		v = c.Int()
	case realtime.CellDouble:
		v = c.Double()
	case realtime.CellBool:
		v = c.Bool()
	case realtime.CellTime:
		v = c.Time().Format(time.RFC3339)
	case realtime.CellJSON:
		v = string(c.JSON())
	}
	if ui.CellEmpty(v) {
		return orElse(str(options, "empty"), "—")
	}
	switch str(column, "t") {
	case "number":
		return ui.CellNumber(v, str(options, "format"), -1)
	case "quantity":
		if text, _, err := ui.CellQuantity(v, str(options, "unit"), str(options, "base")); err == nil {
			return text
		}
	}
	return fmt.Sprint(v)
}

func (p *Plugin) compare(o *Outcome, names []string, got map[string]string, update bool) error {
	want := map[string]string{}
	for _, name := range names {
		text, err := p.readFile(o.Name, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		want[name] = strings.ReplaceAll(string(text), "\r\n", "\n")
	}
	if update {
		for _, name := range names {
			if old, there := want[name]; len(want) > 0 && !there || there && old == got[name] {
				continue
			}
			if err := p.root.WriteFile(path.Join(o.Name, name), []byte(got[name]), 0o644); err != nil {
				return err
			}
			o.Updated = append(o.Updated, name)
		}
		return nil
	}
	if len(want) == 0 {
		return fmt.Errorf("nothing is expected of it: write %s with --update, and read it", strings.Join(names, ", "))
	}
	var differs []string
	for _, name := range names {
		if text, ok := want[name]; ok && text != got[name] {
			differs = append(differs, name+" differs (- expected, + got):\n"+diff(text, got[name]))
		}
	}
	if len(differs) > 0 {
		return errors.New(strings.Join(differs, "\n"))
	}
	return nil
}

// maxDiffLines bounds the lines compared one by one and those that are shown.
const (
	maxDiffLines  = 2_000
	maxShownLines = 40
)

// diff lists the lines that are not the same in both, each with the last one
// before it that is.
func diff(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	end := 0
	for end < len(a)-start && end < len(b)-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	var out []string
	same, shown := "", true
	if start > 0 {
		same, shown = a[start-1], false
	}
	add := func(mark, line string) {
		if !shown {
			out = append(out, "  "+same)
		}
		out, shown = append(out, mark+" "+line), true
	}
	a, b = a[start:len(a)-end], b[start:len(b)-end]
	if len(a) > maxDiffLines || len(b) > maxDiffLines {
		a, b = a[:min(len(a), maxShownLines/2)], b[:min(len(b), maxShownLines/2)]
	}
	// common[i][j] is how many lines a[i:] and b[j:] have in common, in order.
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			same, shown = a[i], false
			i, j = i+1, j+1
		case j == len(b) || i < len(a) && common[i+1][j] >= common[i][j+1]:
			add("-", a[i])
			i++
		default:
			add("+", b[j])
			j++
		}
	}
	if more := len(out) - maxShownLines; more > 0 {
		out = append(out[:maxShownLines], fmt.Sprintf("  … and %s more", count(more, "line")))
	}
	return strings.Join(out, "\n")
}
