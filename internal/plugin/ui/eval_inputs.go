package ui

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/api/validation/path"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/Vilsol/klados/internal/celenv"
)

// The values of the input types (4.8.2): how each is read, and what is checked.
// The words are those of the web renderer, which checks the same while the user
// types (frontend/src/lib/plugins/ui/inputs/draft.ts).

// maxRows bounds a list or a map whatever its input allows, so that one that is
// too long can be said to be.
const maxRows = 10_000

var inputDefaults = map[string]map[string]int{
	"text":       {"maxLength": 1024},
	"textarea":   {"maxLength": 65536, "rows": 4},
	"keyValue":   {"maxEntries": 64},
	"stringList": {"maxItems": 64},
	"code":       {"maxLength": 1 << 20},
	"file":       {"maxSize": 1 << 20},
}

// holdsMany: the value is a list.
func holdsMany(n *pnode) bool {
	switch n.litString("type") {
	case "multiSelect", "stringList":
		return true
	case "namespacePicker", "resourcePicker":
		return n.litBool("multi", false)
	}
	return false
}

// zeroValue is the value of an empty input: null for the types that have no
// empty value.
func zeroValue(n *pnode) any {
	if holdsMany(n) {
		return []any{}
	}
	switch n.litString("type") {
	case "text", "textarea", "code", "select", "namespacePicker":
		return ""
	case "toggle":
		return false
	case "keyValue":
		return map[string]any{}
	}
	return nil
}

// typedValue is a JSON value as the input's type has it; false for one of
// another type. Whether it may be submitted is another question (problem).
func typedValue(n *pnode, v any) (any, bool) {
	if v == nil {
		return zeroValue(n), true
	}
	if holdsMany(n) {
		list, ok := v.([]any)
		if !ok || len(list) > maxRows {
			return nil, false
		}
		out := make([]any, len(list))
		for i, x := range list {
			if out[i], ok = readOne(n, x); !ok {
				return nil, false
			}
		}
		return out, true
	}
	return readOne(n, v)
}

func readOne(n *pnode, v any) (any, bool) {
	switch n.litString("type") {
	case "toggle":
		b, ok := v.(bool)
		return b, ok
	case "number":
		return readNumber(v, n.litBool("integer", true))
	case "keyValue":
		m, ok := v.(map[string]any)
		if !ok || len(m) > maxRows {
			return nil, false
		}
		out := make(map[string]any, len(m))
		for k, x := range m {
			if out[k], ok = x.(string); !ok {
				return nil, false
			}
		}
		return out, true
	case "resourcePicker":
		return readRef(v, n.litString("gvr"))
	}
	s, ok := v.(string)
	return s, ok
}

// readNumber gives a whole number as an int only where the input asks for one,
// as CEL does not mix them. One that is not whole is the input's problem.
func readNumber(v any, whole bool) (any, bool) {
	switch x := v.(type) {
	case int64:
		if whole {
			return x, true
		}
		return float64(x), true
	case float64:
		if whole && x == math.Trunc(x) && math.Abs(x) < 1<<63 {
			return int64(x), true
		}
		return x, true
	}
	return nil, false
}

func readRef(v any, gvr string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	if g, given := m["gvr"]; given && g != gvr {
		return nil, false
	}
	name, ok := m["name"].(string)
	if !ok || name == "" {
		return nil, false
	}
	ref := map[string]any{"gvr": gvr, "name": name}
	switch ns := m["namespace"].(type) {
	case nil:
	case string:
		if ns != "" {
			ref["namespace"] = ns
		}
	default:
		return nil, false
	}
	return ref, true
}

// defaultValue turns what CEL gives for a default into JSON of the input's
// type, where that is only another way to write it.
func defaultValue(n *pnode, v any) any {
	text := func(v any) any {
		switch t := v.(type) {
		case time.Time:
			return t.UTC().Format(time.RFC3339)
		case time.Duration:
			return t.String()
		case int64, uint64, float64, bool:
			return fmt.Sprint(t)
		}
		return v
	}
	switch t := v.(type) {
	case map[string]any:
		if n.litString("type") != "keyValue" {
			return v
		}
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = text(x)
		}
		return out
	case []any:
		if n.litString("type") == "resourcePicker" {
			return v
		}
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = text(x)
		}
		return out
	}
	switch n.litString("type") {
	case "toggle", "number":
		return v
	}
	return text(v)
}

func isEmptyValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

// input draws one input with the value that counts, and says what is wrong with
// that.
func (r *formRun) input(f *fieldRun, k string, readOnly bool) *FormInput {
	ev, n, s, id := r.ev, f.n, r.s, f.id
	typ := n.litString("type")
	in := &FormInput{T: "input", K: ev.out(k + ":" + id), ID: id, Type: typ, Sensitive: n.litBool("sensitive", false)}
	var e el
	e.take(f.when)
	text := func(key string) string {
		f := n.get(key)
		if f == nil {
			return ""
		}
		r := ev.text(f, s)
		if !e.take(r) {
			return ""
		}
		return ev.out(r.str())
	}
	in.Label, in.Help, in.Placeholder = text("label"), text("help"), text("placeholder")
	v := s.input[id]
	switch disabled := f.off.v == true; {
	case in.Sensitive:
	case f.sent && !disabled:
		in.Value = ev.echo(v)
	case !e.take(f.def), n.get("default") == nil && !f.set:
	default:
		var fits bool
		if in.Value, fits = ev.jsonValue(v); !fits {
			e.take(res{st: stError, msg: "The value is too large to be shown here."})
		}
	}
	if rf := n.get("required"); rf != nil {
		if b, ok := rf.lit.(bool); ok {
			in.Required = b
		} else if rf.expr != nil {
			if r := ev.eval(rf.expr, s); e.take(r) {
				in.Required = r.v == true
			}
		}
	}
	if r.savedSecret(f) {
		in.Required, in.Help = false, ev.out(strings.TrimSpace("Saved. Type to replace it. "+in.Help))
	}
	switch off := f.off.ok() && f.off.v == true; {
	case off:
		in.Disabled, in.DisabledReason = true, text("disabledReason")
	case readOnly:
		in.Disabled, in.DisabledReason = true, ev.readOnly().Reason
	default:
		e.take(f.off)
	}
	intp := func(key string) *int {
		if n.has(key) {
			v := n.litInt(key, 0)
			return &v
		}
		if d, ok := inputDefaults[typ][key]; ok {
			return &d
		}
		return nil
	}
	in.MinLength, in.MaxLength, in.Rows = intp("minLength"), intp("maxLength"), intp("rows")
	in.MaxEntries, in.MaxSize, in.MinItems = intp("maxEntries"), intp("maxSize"), intp("minItems")
	in.MaxItems = intp("maxItems")
	in.Pattern, in.Format, in.Unit = n.litString("pattern"), n.litString("format"), n.litString("unit")
	in.Style, in.GVR = n.litString("style"), n.litString("gvr")
	in.KeyFormat, in.ValueFormat, in.ItemFormat = n.litString("keyFormat"), n.litString("valueFormat"), n.litString("itemFormat")
	in.Language, in.As = n.litString("language"), n.litString("as")
	in.DateOnly, in.AllowCustom, in.Multi = n.litBool("dateOnly", false), n.litBool("allowCustom", false), n.litBool("multi", false)
	if f := n.get("accept"); f != nil {
		in.Accept = f.strs
	}
	if f := n.get("schema"); f != nil {
		in.Schema, _ = ev.jsonValue(normalise(f.raw))
	}
	if typ == "number" {
		step, _ := n.litFloat("step")
		if !n.has("step") {
			step = 1
		}
		integer := n.litBool("integer", true)
		in.Step, in.Integer = &step, &integer
	}
	for _, key := range []string{"min", "max"} {
		f := n.get(key)
		if f == nil {
			continue
		}
		var v any
		if f.expr != nil {
			r := ev.eval(f.expr, s)
			if !e.take(r) {
				continue
			}
			v, _ = ev.jsonValue(r.v)
		} else {
			v = normalise(f.lit)
		}
		if key == "min" {
			in.Min = v
		} else {
			in.Max = v
		}
	}
	if f := n.get("options"); f != nil {
		in.Options = ev.options(f, s, &e)
	}
	if typ == "resourcePicker" {
		if q, ok := ev.viewQuery(n, s, &e); ok {
			in.View = q
		}
	}
	if e.failed() {
		if e.st != stPending && r.check != nil && e.msg == "" {
			e.msg = "This field could not be loaded."
		}
		return &FormInput{T: "input", K: in.K, ID: id, Type: typ, Label: orText(in.Label, id), State: e.st.state(), Error: ev.why(e.msg), Disabled: true}
	}
	if f.off.v != true {
		in.Error = ev.out(r.problem(in, n, v))
	}
	return in
}

// echo is a value that the window sent, for a renderer that draws the form
// anew. A long text is left out: the window has it, and it would come back with
// every keystroke.
func (ev *ev) echo(v any) any {
	if !echoes(v) || ev.bytes > MaxModelBytes/2 {
		return nil
	}
	v, _ = ev.jsonValue(v)
	return v
}

func echoes(v any) bool { return celenv.SizeOf(v, MaxStringBytes) <= MaxStringBytes }

const required = "This field is required."

// problem is what is wrong with the value of an input, or "". The template's
// rules are asked last, of a value that reads as its type; of none at all,
// where the type has no empty value, there is nothing to ask.
func (r *formRun) problem(in *FormInput, n *pnode, v any) string {
	if isEmptyValue(v) {
		if in.Required {
			return required
		}
	} else if !r.ev.spendOn(v, 1) {
		return "This is too large to be checked."
	} else if msg := r.ev.valueProblem(in, v); msg != "" {
		return msg
	}
	if v == nil {
		return ""
	}
	for _, rule := range n.list("validate") {
		if msg := r.rule(rule); msg != "" {
			return msg
		}
	}
	return ""
}

// CheckInput is what is wrong with the value of an input by its type and bounds,
// or "", for a renderer in the same process. Its pattern and the rules of the
// template are asked by the evaluation alone.
func CheckInput(in FormInput, v any) string {
	if isEmptyValue(v) {
		if in.Required {
			return required
		}
		return ""
	}
	in.Pattern = ""
	return (*ev)(nil).valueProblem(&in, v)
}

func (ev *ev) valueProblem(in *FormInput, v any) string {
	switch v := v.(type) {
	case int64:
		return numberProblem(in, float64(v))
	case float64:
		return numberProblem(in, v)
	case string:
		return ev.textProblem(in, v)
	case []any:
		return ev.listProblem(in, v)
	case map[string]any:
		if in.Type == "resourcePicker" {
			return refProblem(in, v)
		}
		return pairsProblem(in, v)
	}
	return ""
}

func numberProblem(in *FormInput, v float64) string {
	if in.Integer != nil && *in.Integer && v != math.Trunc(v) {
		return "Must be a whole number."
	}
	if low, ok := number(in.Min); ok && v < low {
		return fmt.Sprintf("Must be at least %v.", in.Min)
	}
	if high, ok := number(in.Max); ok && v > high {
		return fmt.Sprintf("Must be at most %v.", in.Max)
	}
	return ""
}

func number(v any) (float64, bool) {
	switch t := v.(type) {
	case int64:
		return float64(t), true
	case float64:
		return t, true
	}
	return 0, false
}

// maxScalarText is longer than any quantity, duration or time.
const maxScalarText = 128

func (ev *ev) textProblem(in *FormInput, v string) string {
	switch in.Type {
	case "text", "textarea", "code":
		n := utf8.RuneCountInString(v)
		if in.MinLength != nil && n < *in.MinLength {
			return "At least " + count(*in.MinLength, "character", "characters") + "."
		}
		if in.MaxLength != nil && n > *in.MaxLength {
			return "At most " + count(*in.MaxLength, "character", "characters") + "."
		}
		if msg := formatProblem(in.Format, v); msg != "" || in.Pattern == "" {
			return msg
		}
		switch matches, ok := ev.matches(v, in.Pattern); {
		case !ok:
			return "This could not be checked against its pattern."
		case !matches:
			return "Does not match the pattern " + in.Pattern
		}
		return ""
	case "select":
		return choiceProblem(in, v)
	case "namespacePicker":
		return namespaceProblem(in, v)
	case "file":
		return fileProblem(in, v)
	}
	if len(v) > maxScalarText {
		return "Too long."
	}
	switch in.Type {
	case "quantity":
		return quantityProblem(in, v)
	case "duration":
		return durationProblem(in, v)
	case "datetime":
		return datetimeProblem(in, v)
	}
	return ""
}

func (ev *ev) listProblem(in *FormInput, list []any) string {
	most := func(one, many string) string {
		if in.MaxItems != nil && len(list) > *in.MaxItems {
			return count(*in.MaxItems, one, many)
		}
		return ""
	}
	if in.Type == "stringList" {
		if n := most("item", "items"); n != "" {
			return "At most " + n + "."
		}
	}
	offered := map[string]bool{}
	for _, o := range in.Options {
		offered[o.Value] = true
	}
	for _, x := range list {
		msg := ""
		switch v := x.(type) {
		case map[string]any:
			msg = refProblem(in, v)
		case string:
			switch in.Type {
			case "multiSelect":
				if !offered[v] {
					msg = choiceProblem(in, v)
				}
			case "namespacePicker":
				msg = namespaceProblem(in, v)
			case "stringList":
				if msg = formatProblem(in.ItemFormat, v); msg != "" {
					msg = quoted(in, "", v, msg)
				}
			}
		}
		if msg != "" {
			return msg
		}
	}
	if in.Type == "multiSelect" {
		if in.MinItems != nil && len(list) < *in.MinItems {
			return fmt.Sprintf("Choose at least %d.", *in.MinItems)
		}
		if n := most("", ""); n != "" {
			return fmt.Sprintf("Choose at most %d.", *in.MaxItems)
		}
	}
	return ""
}

func pairsProblem(in *FormInput, m map[string]any) string {
	if in.MaxEntries != nil && len(m) > *in.MaxEntries {
		return "At most " + count(*in.MaxEntries, "entry", "entries") + "."
	}
	for _, k := range sortedKeys(m) {
		if k == "" {
			return "Add the key."
		}
		if msg := formatProblem(in.KeyFormat, k); msg != "" {
			return quoted(in, "Key ", k, msg)
		}
		if msg := formatProblem(in.ValueFormat, m[k].(string)); msg != "" {
			return quoted(in, "Value of ", k, msg)
		}
	}
	return ""
}

// quoted names the row that a message is about, unless the input is sensitive.
func quoted(in *FormInput, what, row, msg string) string {
	if in.Sensitive {
		return msg
	}
	return what + "“" + cutString(row, 60) + "”: " + msg
}

func choiceProblem(in *FormInput, v string) string {
	if in.AllowCustom || slices.ContainsFunc(in.Options, func(o Option) bool { return o.Value == v }) {
		return ""
	}
	if in.Sensitive {
		return "This is no longer available. Choose again."
	}
	return "“" + cutString(v, 60) + "” is no longer available. Choose again."
}

func namespaceProblem(in *FormInput, v string) string {
	if !isLabel(v) {
		return quoted(in, "", v, "Not a namespace's name.")
	}
	return ""
}

func refProblem(in *FormInput, v map[string]any) string {
	name, _ := v["name"].(string)
	ns, _ := v["namespace"].(string)
	if len(name) > maxName || len(path.IsValidPathSegmentName(name)) > 0 || ns != "" && !isLabel(ns) {
		return "This is no object's name."
	}
	if from, ok := in.View["namespaces"].([]any); ok && len(from) > 0 && !slices.Contains(from, any(ns)) {
		return quoted(in, "", name, "Not in one of the namespaces to choose from.")
	}
	return ""
}

func fileProblem(in *FormInput, v string) string {
	size := int64(len(v))
	if in.As == "base64" {
		var err error
		if size, err = io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(v))); err != nil {
			return "The file did not arrive in one piece. Choose it again."
		}
	}
	if in.MaxSize != nil && size > int64(*in.MaxSize) {
		return "The file is larger than " + count(*in.MaxSize, "byte", "bytes") + "."
	}
	return ""
}

var quantitySuffix = regexp.MustCompile(`(?i)([a-z]*)$`)

func quantityProblem(in *FormInput, v string) string {
	q, err := celenv.ParseQuantity(v)
	if err != nil {
		return "Not a quantity. Write a number and a unit, such as 512Mi, 1.5Gi or 100m."
	}
	suffix := quantitySuffix.FindString(v)
	switch in.Unit {
	case "cpu":
		if strings.HasSuffix(suffix, "i") {
			return suffix + " is not a CPU unit. Use cores (0.5) or m (500m)."
		}
		if milli := resource.NewMilliQuantity(q.MilliValue(), resource.DecimalSI); q.Cmp(*milli) != 0 {
			return "CPU cannot be finer than 1m."
		}
	case "bytes":
		if suffix == "m" || suffix == "u" || suffix == "n" {
			return suffix + " is a fraction of a byte. Use Mi or M."
		}
	}
	if (in.Unit == "cpu" || in.Unit == "bytes") && q.Sign() < 0 {
		return "Must not be negative."
	}
	return rangeProblem(in, q, celenv.ParseQuantity, func(a, b resource.Quantity) int { return a.Cmp(b) })
}

func durationProblem(in *FormInput, v string) string {
	d, err := time.ParseDuration(v)
	if err != nil {
		return "Not a duration. Write it like 30s, 10m or 1h30m."
	}
	return rangeProblem(in, d, time.ParseDuration, cmp.Compare[time.Duration])
}

func datetimeProblem(in *FormInput, v string) string {
	at, err := time.Parse(time.RFC3339, v)
	if err != nil || in.DateOnly && !at.Equal(at.UTC().Truncate(24*time.Hour)) {
		return "Not a complete date."
	}
	show := func(t time.Time) string {
		if in.DateOnly {
			return t.UTC().Format(time.DateOnly)
		}
		return t.UTC().Format("2006-01-02 15:04 UTC")
	}
	if low, err := time.Parse(time.RFC3339, fmt.Sprint(in.Min)); err == nil && at.Before(low) {
		return "Must not be before " + show(low) + "."
	}
	if high, err := time.Parse(time.RFC3339, fmt.Sprint(in.Max)); err == nil && at.After(high) {
		return "Must not be after " + show(high) + "."
	}
	return ""
}

// rangeProblem checks v against the bounds; the loader took care that they read.
func rangeProblem[T any](in *FormInput, v T, parse func(string) (T, error), compare func(a, b T) int) string {
	if low, err := parse(fmt.Sprint(in.Min)); err == nil && compare(v, low) < 0 {
		return fmt.Sprintf("Must be at least %v.", in.Min)
	}
	if high, err := parse(fmt.Sprint(in.Max)); err == nil && compare(v, high) > 0 {
		return fmt.Sprintf("Must be at most %v.", in.Max)
	}
	return ""
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return message.NewPrinter(language.English).Sprintf("%d %s", n, many)
}

var emailShape, urlShape = regexp.MustCompile(`^[^\s@]+@[^\s@]+$`), regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://[^\s/?#]+\S*$`)

// isLabel looks at no more of v than a label may have.
func isLabel(v string) bool {
	return len(v) <= validation.DNS1123LabelMaxLength && len(validation.IsDNS1123Label(v)) == 0
}

// maxFormatted is longer than any text with a format, but for a URL that nobody
// types: a longer one is not looked through.
const maxFormatted = 8 << 10

// formatProblem checks a text format as Kubernetes does.
func formatProblem(format, v string) string {
	if format != "" && format != "any" && len(v) > maxFormatted {
		return "Too long."
	}
	switch format {
	case "dns1123Label":
		if !isLabel(v) {
			return "Use at most 63 lowercase letters, digits and “-”, starting and ending with a letter or digit."
		}
	case "dns1123Subdomain":
		if len(validation.IsDNS1123Subdomain(v)) > 0 {
			return "Use at most 253 lowercase letters, digits, “-” and “.”; each part starts and ends with a letter or digit."
		}
	case "labelKey":
		if len(validation.IsQualifiedName(v)) > 0 {
			return "Not a label key. Use letters, digits, “-”, “_” and “.”, after a DNS name and “/” if it has a prefix."
		}
	case "labelValue":
		if len(validation.IsValidLabelValue(v)) > 0 {
			return "Use at most 63 letters, digits, “-”, “_” and “.”, starting and ending with a letter or digit."
		}
	case "email":
		if !emailShape.MatchString(v) {
			return "Not an email address."
		}
	case "url":
		if !urlShape.MatchString(v) {
			return "Not a full URL, such as https://example.com."
		}
	}
	return ""
}
