package panelview

import (
	"encoding/base64"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/model"
	"github.com/Vilsol/klados/internal/ui/list"
)

// Draft is what the user has put into an input: their own text, whether it
// reads as a value or not. Which fields count depends on the type.
type Draft struct {
	// Text of most types, the number of a quantity, the date of a datetime.
	Text string
	// Part is the unit of a quantity, the time of a datetime.
	Part string
	On   bool
	// List is what is chosen of a multiSelect or a namespacePicker.
	List []string
	Refs []Object
	Rows []Entry
	File *File
}

// Object is one that was picked.
type Object struct{ Namespace, Name string }

// Key is "namespace/name", or "name" for a cluster-scoped one.
func (o Object) Key() string {
	if o.Namespace == "" {
		return o.Name
	}
	return o.Namespace + "/" + o.Name
}

// Entry of a keyValue, or of a stringList, which has a Value only. Its N stays
// while it is there.
type Entry struct {
	N          int
	Key, Value string
}

// File is one that was chosen, with its content as the input wants it.
type File struct {
	Name, Content string
	Size          int
}

func (r Entry) empty() bool { return r.Key == "" && r.Value == "" }

func filled(rows []Entry) []Entry {
	return slices.DeleteFunc(slices.Clone(rows), Entry.empty)
}

func textOf(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func listOf(v any) []any {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		return t
	case string:
		if t == "" {
			return nil
		}
	}
	return []any{v}
}

func isMulti(in *model.Input) bool {
	return in.Type == model.InputTypeMultiSelect || in.Type == model.InputTypeNamespacePicker && Or(in.Multi, false)
}

// draftOf is what an input shows for a value.
func (f *Form) draftOf(in *model.Input, value any) (d Draft) {
	switch in.Type {
	case model.InputTypeToggle:
		d.On = value == true
	case model.InputTypeQuantity:
		if d.Text, d.Part = SplitQuantity(textOf(value)); d.Text == "" && Or(in.Unit, "") == "bytes" {
			d.Part = "Mi"
		}
	case model.InputTypeDatetime:
		if at, err := time.Parse(time.RFC3339, textOf(value)); err == nil {
			if Or(in.DateOnly, false) {
				d.Text = at.UTC().Format(time.DateOnly)
				break
			}
			at = at.In(f.host.zone())
			d.Text, d.Part = at.Format(time.DateOnly), at.Format("15:04")
			if at.Second() != 0 {
				d.Part = at.Format(time.TimeOnly)
			}
		}
	case model.InputTypeResourcePicker:
		for _, v := range listOf(value) {
			m, _ := v.(map[string]any)
			if name := textOf(m["name"]); name != "" {
				d.Refs = append(d.Refs, Object{Namespace: textOf(m["namespace"]), Name: name})
			}
		}
	case model.InputTypeKeyValue:
		m, _ := value.(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(m)) {
			d.Rows = append(d.Rows, f.NewEntry(k, textOf(m[k])))
		}
	case model.InputTypeStringList:
		for _, v := range listOf(value) {
			d.Rows = append(d.Rows, f.NewEntry("", textOf(v)))
		}
	case model.InputTypeFile:
		if s := textOf(value); s != "" {
			d.File = &File{Name: "Current content", Content: s, Size: len(s)}
			if Or(in.As, "") == model.InputAsBase64 {
				d.File.Size = base64.StdEncoding.DecodedLen(len(s))
			}
		}
	default:
		if !isMulti(in) {
			d.Text = textOf(value)
			break
		}
		for _, v := range listOf(value) {
			d.List = append(d.List, textOf(v))
		}
	}
	return d
}

// value is what a draft reads as, nil for none, and what is wrong with a text
// that does not read.
func (f *Form) value(in *model.Input, d Draft) (any, string) {
	text := strings.TrimSpace(d.Text)
	switch in.Type {
	case model.InputTypeToggle:
		return d.On, ""
	case model.InputTypeNumber:
		if text == "" {
			return nil, ""
		}
		return number(text)
	case model.InputTypeQuantity:
		q := JoinQuantity(text, d.Part)
		if q == "" {
			return nil, ""
		}
		if _, err := celenv.ParseQuantity(q); err != nil {
			return nil, ui.CheckInput(ui.FormInput{Type: "quantity"}, q)
		}
		return q, ""
	case model.InputTypeDuration:
		if text == "" {
			return nil, ""
		}
		if _, err := time.ParseDuration(text); err != nil {
			return nil, noDuration(text)
		}
		return text, ""
	case model.InputTypeDatetime:
		return f.moment(in, text, strings.TrimSpace(d.Part))
	case model.InputTypeResourcePicker:
		refs := make([]any, len(d.Refs))
		for i, o := range d.Refs {
			ref := map[string]any{"gvr": Or(in.Gvr, ""), "name": o.Name}
			if o.Namespace != "" {
				ref["namespace"] = o.Namespace
			}
			refs[i] = ref
		}
		if Or(in.Multi, false) {
			return refs, ""
		}
		if len(refs) == 0 {
			return nil, ""
		}
		return refs[0], ""
	case model.InputTypeKeyValue:
		m := map[string]any{}
		for _, r := range filled(d.Rows) {
			m[r.Key] = r.Value
		}
		return m, ""
	case model.InputTypeStringList:
		out := []any{}
		for _, r := range filled(d.Rows) {
			out = append(out, r.Value)
		}
		return out, ""
	case model.InputTypeFile:
		if d.File == nil {
			return nil, ""
		}
		return d.File.Content, ""
	}
	if !isMulti(in) {
		return d.Text, ""
	}
	out := make([]any, len(d.List))
	for i, s := range d.List {
		out[i] = s
	}
	return out, ""
}

// maxWhole is the largest whole number that every part of the way keeps.
const maxWhole = 1 << 53

func number(text string) (any, string) {
	n, err := strconv.ParseFloat(text, 64)
	switch {
	case err != nil || math.IsInf(n, 0) || math.IsNaN(n) || strings.ContainsAny(text, "xX_"):
		return nil, "Not a number."
	case n == math.Trunc(n) && math.Abs(n) >= maxWhole:
		return nil, "Too large."
	case n == math.Trunc(n):
		return int64(n), ""
	}
	return n, ""
}

var (
	longDuration = regexp.MustCompile(`(?i)^(\d+(?:\.\d+)?)\s*([dw])$`)
	bareNumber   = regexp.MustCompile(`^\d+(\.\d+)?$`)
)

func noDuration(text string) string {
	if m := longDuration.FindStringSubmatch(text); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		what, hours := "Days", 24.0
		if strings.EqualFold(m[2], "w") {
			what, hours = "Weeks", 168
		}
		return what + " are not supported. Write " + strconv.FormatFloat(n*hours, 'f', -1, 64) + "h."
	}
	if bareNumber.MatchString(text) {
		return "Add a unit, such as " + text + "m or " + text + "s."
	}
	return ui.CheckInput(ui.FormInput{Type: "duration"}, text)
}

func (f *Form) moment(in *model.Input, date, clock string) (any, string) {
	dateOnly := Or(in.DateOnly, false)
	switch {
	case date == "" && (clock == "" || dateOnly):
		return nil, ""
	case date == "":
		return nil, "Add the date."
	}
	day, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return nil, "Not a complete date. Write it like 2026-12-31."
	}
	if dateOnly {
		return day.Format(time.RFC3339), ""
	}
	if clock == "" {
		return nil, "Add the time."
	}
	for _, layout := range []string{"2006-01-02 15:04", time.DateTime} {
		t, err := time.Parse(layout, date+" "+clock)
		if err != nil {
			continue
		}
		at := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, f.host.zone())
		if at.Hour() != t.Hour() || at.Minute() != t.Minute() {
			return nil, "The clock skips this time on that day."
		}
		return at.UTC().Format(time.RFC3339), ""
	}
	return nil, "Not a time. Write it like 14:30."
}

// wrong is what is wrong with the draft, as far as the window can tell, and at
// which row.
func (f *Field) wrong() (text string, row int) {
	in := f.Input
	v, unread := f.form.value(in, f.Draft)
	if unread != "" {
		return unread, 0
	}
	if in.Type == model.InputTypeKeyValue {
		seen := map[string]bool{}
		for _, r := range filled(f.Draft.Rows) {
			switch {
			case r.Key == "":
				return "Add the key.", r.N
			case seen[r.Key] && f.check.Sensitive:
				return "A key is there twice.", r.N
			case seen[r.Key]:
				return "The key “" + Head(r.Key, 60) + "” is there twice.", r.N
			}
			seen[r.Key] = true
		}
	}
	if text = ui.CheckInput(f.check, v); text == "" || in.Type != model.InputTypeKeyValue && in.Type != model.InputTypeStringList {
		return text, 0
	}
	for _, r := range filled(f.Draft.Rows) {
		var one any = []any{r.Value}
		if in.Type == model.InputTypeKeyValue {
			one = map[string]any{r.Key: r.Value}
		}
		if text := ui.CheckInput(f.check, one); text != "" {
			return text, r.N
		}
	}
	return text, 0
}

// checkOf is the input as klados' own checks take it.
func checkOf(in *model.Input) ui.FormInput {
	out := ui.FormInput{
		Type: string(in.Type), Required: Or(in.Required, false), Sensitive: Or(in.Sensitive, false), MinLength: in.MinLength, MaxLength: in.MaxLength,
		Format: Or(in.Format, ""), Min: in.Min, Max: in.Max, Integer: in.Integer, Unit: Or(in.Unit, ""), DateOnly: Or(in.DateOnly, false),
		AllowCustom: Or(in.AllowCustom, false), MinItems: in.MinItems, MaxItems: in.MaxItems, GVR: Or(in.Gvr, ""), View: in.View,
		KeyFormat: Or(in.KeyFormat, ""), ValueFormat: Or(in.ValueFormat, ""), MaxEntries: in.MaxEntries, ItemFormat: Or(in.ItemFormat, ""),
		MaxSize: in.MaxSize, As: string(Or(in.As, "")),
	}
	for _, o := range in.Options {
		out.Options = append(out.Options, ui.Option{Value: o.Value})
	}
	return out
}

var quantityShape = regexp.MustCompile(`(?s)^([+-]?(?:\d+(?:\.\d*)?|\.\d+))(.*)$`)

// Units are those that an input for a kind of quantity offers.
func Units(kind string) []string {
	switch kind {
	case "cpu":
		return []string{"", "m"}
	case "bytes":
		return []string{"Ki", "Mi", "Gi", "Ti", "Pi", "", "k", "M", "G", "T", "P"}
	}
	return []string{"", "m", "k", "M", "G", "T", "P", "E", "Ki", "Mi", "Gi", "Ti", "Pi", "Ei", "u", "n"}
}

// SplitQuantity is the number and the unit of a quantity. An exponent stays with
// the number.
func SplitQuantity(text string) (n, unit string) {
	text = strings.TrimSpace(text)
	if m := quantityShape.FindStringSubmatch(text); m != nil && slices.Contains(Units("any"), m[2]) {
		return m[1], m[2]
	}
	return text, ""
}

// JoinQuantity is a quantity from both; a unit that was typed with the number
// wins.
func JoinQuantity(n, unit string) string {
	n = strings.TrimSpace(n)
	if m := quantityShape.FindStringSubmatch(n); n == "" || m != nil && m[2] != "" {
		return n
	}
	return n + unit
}

const defaultFile = 1 << 20

// MaxFile is how many bytes a file for an input may have.
func MaxFile(in *model.Input) int { return Or(in.MaxSize, defaultFile) }

// ReadFile is a file as the input wants it, or why it cannot be used.
func ReadFile(in *model.Input, name string, data []byte) (*File, string) {
	name = Plain(filepath.Base(name))
	fits := func(ext string) bool { return strings.HasSuffix(strings.ToLower(name), strings.ToLower(ext)) }
	most := MaxFile(in)
	switch {
	case len(in.Accept) > 0 && !slices.ContainsFunc(in.Accept, fits):
		return nil, name + " is not a " + strings.Join(in.Accept, " or ") + " file."
	case len(data) > most:
		return nil, fmt.Sprintf("%s is too large: at most %s bytes are allowed.", name, list.Count(most))
	case Or(in.As, "") == model.InputAsBase64:
		return &File{Name: name, Content: base64.StdEncoding.EncodeToString(data), Size: len(data)}, ""
	case !utf8.Valid(data):
		return nil, name + " is not a text file."
	}
	return &File{Name: name, Content: string(data), Size: len(data)}, ""
}
