package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/Vilsol/klados/internal/plugin/schema"
)

// Pass 2: the template against schemas/ui.v1.json. The validator's error
// tree is flattened into one message per mistake, rewritten for an author:
// an unknown field names its nearest known one, a YAML 1.1 boolean where
// text or an expression belongs says "quote it", and the noise a union
// produces (one "required" per branch it did not take) is folded into one
// line.

// Vocabulary is the newest version of the vocabulary this klados knows
// (schemas.vocabulary; a test compares them).
const Vocabulary = "ui/1.1"

type schemas struct {
	template, fragment *jsonschema.Schema
	doc                map[string]any
	defs               map[string]map[string]any
	// gvr is the pattern of Gvr, for a kind inside an expression.
	gvr *regexp.Regexp
	// vocabulary is the newest x-since of the schema: the minor version of
	// ui/1 this host knows.
	vocabulary int
}

var loadSchemas = sync.OnceValues(func() (*schemas, error) {
	c, err := validatorSchema(nil)
	if err != nil {
		return nil, err
	}
	s := &schemas{}
	if s.template, err = c.Compile(schema.UIName); err != nil {
		return nil, err
	}
	if s.fragment, err = c.Compile(schema.UIName + "#/$defs/Fragment"); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(schema.UI, &s.doc); err != nil {
		return nil, err
	}
	s.defs = map[string]map[string]any{}
	for name, d := range s.doc["$defs"].(map[string]any) {
		s.defs[name] = d.(map[string]any)
		if since, ok := s.defs[name]["x-since"].(string); ok {
			if _, minor, ok := parseVersion("ui/" + since); ok && minor > s.vocabulary {
				s.vocabulary = minor
			}
		}
	}
	s.gvr, err = regexp.Compile(s.defs["Gvr"]["pattern"].(string))
	return s, err
})

// unions are the definitions whose elements have definitions of their own:
// a Block with the key text is a BlockText, and every one has the fields of
// BlockShared.
var unions = []string{"Block", "ValueObject", "Action"}

// validatorSchema compiles schemas/ui.v1.json so that the content of a key
// is validated once. As written, a union describes the fields of all its
// elements (what an editor completes, and the types are generated from) and
// each element describes its own again, so a validator goes through a
// section's blocks twice, the sections in them four times, and so on: every
// level of nesting doubles the work. Where a field can hold another block,
// value or action, one of the two descriptions is left out: the union's when
// the field belongs to an element, the elements' when all share it.
func validatorSchema(engine jsonschema.RegexpEngine) (*jsonschema.Compiler, error) {
	raw, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.UI))
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", schema.UIName, err)
	}
	doc := raw.(map[string]any)
	defs := doc["$defs"].(map[string]any)
	nests := nesting(defs)
	drop := func(props map[string]any, key string) {
		p := props[key].(map[string]any)
		props[key] = map[string]any{"description": p["description"]}
	}
	for _, u := range unions {
		own := defs[u].(map[string]any)["properties"].(map[string]any)
		shared := defs[strings.TrimSuffix(u, "Object")+"Shared"].(map[string]any)["properties"].(map[string]any)
		for key, p := range own {
			if !nests(p) {
				continue
			}
			if _, ok := shared[key]; ok {
				drop(shared, key)
			} else {
				drop(own, key)
			}
		}
	}
	c := jsonschema.NewCompiler()
	if engine != nil {
		c.UseRegexpEngine(engine)
	}
	err = c.AddResource(schema.UIName, doc)
	return c, err
}

// nesting tells whether a schema can hold a union's element, at any depth.
func nesting(defs map[string]any) func(schema any) bool {
	known := map[string]bool{}
	for _, u := range unions {
		known[u] = true
	}
	var holds func(v any, visiting map[string]bool) bool
	holds = func(v any, visiting map[string]bool) bool {
		switch v := v.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				name := strings.TrimPrefix(ref, "#/$defs/")
				if known[name] {
					return true
				}
				if !visiting[name] {
					visiting[name] = true
					if holds(defs[name], visiting) {
						return true
					}
				}
			}
			for k, x := range v {
				switch k {
				case "examples", "default", "const", "enum":
				default:
					if holds(x, visiting) {
						return true
					}
				}
			}
		case []any:
			for _, x := range v {
				if holds(x, visiting) {
					return true
				}
			}
		}
		return false
	}
	return func(schema any) bool { return holds(schema, map[string]bool{}) }
}

// at returns the schema node a JSON pointer fragment ("/$defs/Block/oneOf/0")
// names, or nil.
func (s *schemas) at(fragment string) map[string]any {
	var cur any = s.doc
	for _, seg := range strings.Split(strings.TrimPrefix(fragment, "/"), "/") {
		if seg == "" {
			continue
		}
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		switch c := cur.(type) {
		case map[string]any:
			cur = c[seg]
		case []any:
			i := 0
			if _, err := fmt.Sscan(seg, &i); err != nil || i < 0 || i >= len(c) {
				return nil
			}
			cur = c[i]
		default:
			return nil
		}
	}
	m, _ := cur.(map[string]any)
	return m
}

// resolve follows pure $ref chains to the schema they name.
func (s *schemas) resolve(m map[string]any) map[string]any {
	for i := 0; m != nil && i < 16; i++ {
		ref, ok := m["$ref"].(string)
		if !ok || hasOwn(m) {
			return m
		}
		next := s.at(strings.TrimPrefix(ref, "#"))
		if next == nil {
			return m
		}
		m = next
	}
	return m
}

func hasOwn(m map[string]any) bool {
	for k := range m {
		switch k {
		case "$ref", "description", "examples", "default", "x-since":
		default:
			return true
		}
	}
	return false
}

// propertyNames lists the fields a definition takes: its own and its base's
// ($ref), for near-match suggestions.
func (s *schemas) propertyNames(m map[string]any) []string {
	var out []string
	for i := 0; m != nil && i < 4; i++ {
		if props, ok := m["properties"].(map[string]any); ok {
			for k, v := range props {
				if v == false {
					continue
				}
				out = append(out, k)
			}
		}
		ref, ok := m["$ref"].(string)
		if !ok {
			break
		}
		m = s.at(strings.TrimPrefix(ref, "#"))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// unionKeys lists the type keys of a union definition (Block, ValueObject,
// Action, DataSource): the keys its oneOf branches require.
func unionKeys(m map[string]any) []string {
	var out []string
	branches, _ := m["oneOf"].([]any)
	for _, b := range branches {
		bm, _ := b.(map[string]any)
		req, _ := bm["required"].([]any)
		for _, r := range req {
			out = append(out, r.(string))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// defOf names the $defs entry a schema fragment lies in, or "" for the
// root.
func defOf(fragment string) string {
	const p = "/$defs/"
	if !strings.HasPrefix(fragment, p) {
		return ""
	}
	rest := fragment[len(p):]
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return rest[:i]
	}
	return rest
}

// describe names what a definition is, for messages: "a text block", "a
// table", "the template".
func (s *schemas) describe(def string) string {
	if def == "" {
		return "a template"
	}
	d := s.defs[def]
	if el, ok := d["x-element"].(string); ok {
		switch {
		case strings.HasPrefix(def, "Block"):
			return "a " + el + " block"
		case strings.HasPrefix(def, "Value"):
			return "a " + el + " value"
		case strings.HasPrefix(def, "Action"):
			return "a " + el + " action"
		case strings.HasPrefix(def, "Input"):
			return "a " + el + " input"
		}
	}
	switch def {
	case "Block", "BlockShared":
		return "a block"
	case "ValueObject", "ValueShared", "Value":
		return "a value"
	case "Action", "ActionShared":
		return "an action"
	case "Input", "InputShared":
		return "an input"
	case "DataSource", "DataShared":
		return "a data source"
	case "Fragment":
		return "a fragment"
	}
	words := strings.TrimSuffix(def, "Spec")
	var b strings.Builder
	for i, r := range words {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteByte(' ')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	w := b.String()
	if strings.ContainsRune("aeiou", rune(w[0])) {
		return "an " + w
	}
	return "a " + w
}

// schemaErr is one humanised validation error.
type schemaErr struct {
	loc []string
	// key is set when the error concerns a key of the map at loc (an unknown
	// or forbidden field): the message points at the key.
	key      string
	msg, fix string
	class    string
	// specific marks an unknown field found by an element's own definition,
	// which knows the element's fields better than its union.
	specific bool
}

func (e schemaErr) path() string {
	segs := e.loc
	if e.key != "" {
		segs = append(slices.Clone(segs), e.key)
	}
	return pointer(segs)
}

func pointer(segs []string) string {
	if len(segs) == 0 {
		return "/"
	}
	var b strings.Builder
	for _, s := range segs {
		b.WriteByte('/')
		b.WriteString(strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1"))
	}
	return b.String()
}

var printer = message.NewPrinter(language.English)

// validate runs the schema on the tree and returns the errors, humanised and
// deduplicated.
func (s *schemas) validate(root *node, sch *jsonschema.Schema, slot string) []schemaErr {
	err := sch.Validate(root.instance())
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		if err != nil {
			return []schemaErr{{msg: err.Error(), class: "other"}}
		}
		return nil
	}
	h := &humanizer{s: s, root: root, slot: slot}
	h.walk(ve)
	return h.finish()
}

type humanizer struct {
	s    *schemas
	root *node
	slot string
	out  []schemaErr
}

func fragmentOf(url string) string {
	if i := strings.IndexByte(url, '#'); i >= 0 {
		return url[i+1:]
	}
	return ""
}

// unwrap descends single-cause wrappers ($ref, groups) at the same place.
func unwrap(e *jsonschema.ValidationError) *jsonschema.ValidationError {
	for len(e.Causes) == 1 && slices.Equal(e.Causes[0].InstanceLocation, e.InstanceLocation) {
		switch e.ErrorKind.(type) {
		case *kind.Reference, *kind.Schema, *kind.Group, *kind.AllOf:
			e = e.Causes[0]
			continue
		}
		break
	}
	return e
}

// maxSchemaErrors is how many errors of one file are worked out; more are
// not listed anyway (MaxFileProblems).
const maxSchemaErrors = 10 * MaxFileProblems

func (h *humanizer) walk(e *jsonschema.ValidationError) {
	if len(h.out) >= maxSchemaErrors {
		return
	}
	switch k := e.ErrorKind.(type) {
	case *kind.OneOf:
		if len(k.Subschemas) > 1 {
			h.multiple(e)
			return
		}
		h.union(e)
		return
	case *kind.AnyOf:
		h.union(e)
		return
	}
	if len(e.Causes) > 0 {
		for _, c := range e.Causes {
			h.walk(c)
		}
		return
	}
	h.leaf(e)
}

// union handles a oneOf or anyOf no branch matched: branches that failed on
// the JSON type alone are set aside while another branch fits the type, and
// branches that only miss their type key become one "needs one of" line.
func (h *humanizer) union(e *jsonschema.ValidationError) {
	var typed []*jsonschema.ValidationError
	var wants []string
	for _, c := range e.Causes {
		u := unwrap(c)
		if t, ok := u.ErrorKind.(*kind.Type); ok && len(u.Causes) == 0 && slices.Equal(u.InstanceLocation, e.InstanceLocation) {
			wants = append(wants, t.Want...)
			continue
		}
		typed = append(typed, c)
	}
	if len(typed) == 0 {
		h.typeError(e.InstanceLocation, gotType(h.root.at(e.InstanceLocation)), wants, fragmentOf(e.SchemaURL))
		return
	}
	var deep []*jsonschema.ValidationError
	var keys []string
	for _, c := range typed {
		u := unwrap(c)
		if r, ok := u.ErrorKind.(*kind.Required); ok && len(u.Causes) == 0 && slices.Equal(u.InstanceLocation, e.InstanceLocation) {
			keys = append(keys, r.Missing...)
			continue
		}
		deep = append(deep, c)
	}
	if len(deep) == 0 {
		slices.Sort(keys)
		keys = slices.Compact(keys)
		def := defOf(fragmentOf(e.SchemaURL))
		fix := fmt.Sprintf("%s takes one of these keys to say what it is", h.s.describe(def))
		if def == "SlotRules" {
			if slices.Contains(keys, "gvr") {
				h.required(e.InstanceLocation, "gvr", fragmentOf(e.SchemaURL))
				return
			}
			fix = slotContent(h.slot)
		}
		h.add(schemaErr{loc: e.InstanceLocation, class: "oneof", msg: fmt.Sprintf("needs exactly one of: %s", listWords(keys)), fix: fix})
		return
	}
	for _, c := range deep {
		h.walk(c)
	}
}

// multiple reports a value that matched more than one branch of a oneOf:
// two type keys in one block, value or action.
func (h *humanizer) multiple(e *jsonschema.ValidationError) {
	n := h.root.at(e.InstanceLocation)
	m := h.s.at(fragmentOf(e.SchemaURL))
	var present []string
	for _, k := range unionKeys(m) {
		if n.has(k) {
			present = append(present, k)
		}
	}
	def := defOf(fragmentOf(e.SchemaURL))
	msg := "matches more than one form"
	if len(present) > 1 {
		msg = fmt.Sprintf("has both %s", strings.Join(present, " and "))
	}
	fix := fmt.Sprintf("%s takes exactly one of them; split it in two", h.s.describe(def))
	if slices.Contains(present, "kinds") {
		fix = "write gvr for one kind, or kinds for several"
	}
	h.add(schemaErr{loc: e.InstanceLocation, class: "multiple", msg: msg, fix: fix})
}

func (h *humanizer) add(e schemaErr) { h.out = append(h.out, e) }

func (h *humanizer) leaf(e *jsonschema.ValidationError) {
	loc := e.InstanceLocation
	frag := fragmentOf(e.SchemaURL)
	def := defOf(frag)
	switch k := e.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		m := h.s.at(frag)
		for _, p := range k.Properties[:min(len(k.Properties), maxSchemaErrors)] {
			h.unknown(loc, p, def, m, false)
		}
	case *kind.FalseSchema:
		h.falseSchema(loc, frag, def)
	case *kind.Required:
		for _, missing := range k.Missing {
			h.required(loc, missing, frag)
		}
	case *kind.Type:
		h.typeError(loc, k.Got, k.Want, frag)
	case *kind.Enum:
		var words []string
		for _, w := range k.Want {
			words = append(words, fmt.Sprint(w))
		}
		got := fmt.Sprint(k.Got)
		fix := didYouMean(got, words)
		if fix == "" {
			fix = "write one of: " + listWords(words)
		}
		h.add(schemaErr{loc: loc, class: "enum", msg: fmt.Sprintf("%s is not one of the words %s takes", quoteWord(got), fieldName(loc)), fix: fix})
	case *kind.Const:
		h.constError(loc, k, frag)
	case *kind.Pattern:
		msg, fix := patternMessage(def, frag, k.Got)
		h.add(schemaErr{loc: loc, class: "pattern", msg: msg, fix: fix})
	case *kind.MaxItems:
		h.add(schemaErr{loc: loc, class: "size", msg: fmt.Sprintf("has %d items; at most %d are allowed", k.Got, k.Want), fix: "remove some"})
	case *kind.MinItems:
		h.add(schemaErr{loc: loc, class: "size", msg: fmt.Sprintf("has %d items; it needs at least %d", k.Got, k.Want), fix: "add more, or remove the key"})
	case *kind.MaxProperties:
		h.add(schemaErr{loc: loc, class: "size", msg: fmt.Sprintf("has %d entries; at most %d are allowed", k.Got, k.Want), fix: "remove some"})
	case *kind.MaxLength:
		h.add(schemaErr{loc: loc, class: "size", msg: fmt.Sprintf("is %d characters long; at most %d are allowed", k.Got, k.Want), fix: "shorten it; move work into let or a helper"})
	case *kind.MinLength:
		h.add(schemaErr{loc: loc, class: "size", msg: "is empty", fix: "give it a value or remove the key"})
	case *kind.Maximum:
		h.add(schemaErr{loc: loc, class: "range", msg: fmt.Sprintf("is %s; at most %s is allowed", ratString(k.Got), ratString(k.Want)), fix: fmt.Sprintf("use %s or less", ratString(k.Want))})
	case *kind.Minimum:
		h.add(schemaErr{loc: loc, class: "range", msg: fmt.Sprintf("is %s; at least %s is needed", ratString(k.Got), ratString(k.Want)), fix: fmt.Sprintf("use %s or more", ratString(k.Want))})
	case *kind.DependentRequired:
		h.add(schemaErr{loc: loc, class: "required", msg: fmt.Sprintf("%s needs %s next to it", k.Prop, strings.Join(k.Missing, " and ")), fix: fmt.Sprintf("add %s, or remove %s", strings.Join(k.Missing, " and "), k.Prop)})
	case *kind.Not:
		h.notError(loc, frag)
	case *kind.UniqueItems:
		h.add(schemaErr{loc: loc, class: "unique", msg: fmt.Sprintf("lists the same item twice (items %d and %d)", k.Duplicates[0], k.Duplicates[1]), fix: "remove one"})
	default:
		h.add(schemaErr{loc: loc, class: "other", msg: e.ErrorKind.LocalizedString(printer)})
	}
}

func ratString(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	f, _ := r.Float64()
	return fmt.Sprint(f)
}

func quoteWord(s string) string { return "`" + s + "`" }

func fieldName(loc []string) string {
	if len(loc) == 0 {
		return "the template"
	}
	return loc[len(loc)-1]
}

// unknown reports a key no definition takes.
func (h *humanizer) unknown(loc []string, key, def string, m map[string]any, specific bool) {
	if strings.HasPrefix(key, "x-") {
		return
	}
	// A map of names (data, views, let, dialogs) refuses a malformed name.
	props, _ := m["properties"].(map[string]any)
	if pp, ok := m["patternProperties"].(map[string]any); ok && len(props) == 0 {
		for pat := range pp {
			if pat != "^x-" {
				h.add(schemaErr{loc: loc, key: key, class: "name", msg: fmt.Sprintf("%s is not a valid name", quoteWord(key)), fix: "use letters, digits and _, starting with a letter or _"})
				return
			}
		}
	}
	candidates := h.s.propertyNames(m)
	what := h.s.describe(def)
	var union []string
	switch def {
	case "Block", "ValueObject", "Action", "DataSource":
		union = unionKeys(m)
	}
	fix := didYouMean(key, candidates)
	msg := fmt.Sprintf("%s is not a field of %s", quoteWord(key), what)
	if len(union) > 0 && !specific {
		kindWord := strings.TrimPrefix(strings.TrimPrefix(what, "an "), "a ")
		if n := nearest(key, union); n != "" {
			fix = fmt.Sprintf("did you mean %s?", n)
		}
		msg = fmt.Sprintf("%s is not a field of %s, nor a %s type", quoteWord(key), what, kindWord)
	}
	if fix == "" {
		if len(candidates) <= 12 {
			fix = fmt.Sprintf("%s takes: %s", what, strings.Join(candidates, ", "))
		} else {
			fix = "remove it, or write x-" + key + " for a note of your own"
		}
	}
	h.add(schemaErr{loc: loc, key: key, class: "unknown", msg: msg, fix: fix, specific: specific})
}

func (h *humanizer) falseSchema(loc []string, frag, def string) {
	if len(loc) == 0 {
		h.add(schemaErr{class: "other", msg: "not allowed"})
		return
	}
	parent, key := loc[:len(loc)-1], loc[len(loc)-1]
	switch {
	case strings.HasSuffix(frag, "/unevaluatedProperties"):
		// The fields of the definition's base count as unevaluated as soon as one of
		// them is wrong, which is said of that one.
		if slices.Contains(h.s.propertyNames(h.s.defs[def]), key) {
			return
		}
		h.unknown(parent, key, def, h.s.defs[def], true)
	case def == "SlotRules":
		h.add(schemaErr{loc: parent, key: key, class: "slot", msg: fmt.Sprintf("%s does not belong in a %s template", quoteWord(key), h.slot), fix: slotContent(h.slot)})
	case def == "FormSpec":
		h.add(schemaErr{loc: parent, key: key, class: "forbidden", msg: fmt.Sprintf("a live form has no %s", key), fix: "remove it, or remove live: true"})
	default:
		h.add(schemaErr{loc: parent, key: key, class: "forbidden", msg: fmt.Sprintf("%s is not allowed here", quoteWord(key)), fix: "remove it"})
	}
}

// slotContent says what a slot's template holds (section 4.11).
func slotContent(slot string) string {
	switch slot {
	case "sidebarEntry":
		return "a sidebarEntry template holds entry"
	case "page", "overviewCard", "listBanner", "settings":
		return fmt.Sprintf("a %s template holds blocks", slot)
	case "detailTab", "detailBanner":
		return fmt.Sprintf("a %s template holds gvr or kinds, and blocks", slot)
	case "overviewField":
		return "an overviewField template holds gvr or kinds, and value"
	case "listColumn":
		return "a listColumn template holds gvr or kinds, value, and optionally sortBy, width, align and hidden"
	case "contextMenu":
		return "a contextMenu template holds gvr or kinds, action or actions, and optionally group"
	case "objectAction":
		return "an objectAction template holds gvr or kinds, and action"
	case "command":
		return "a command template holds action, and optionally keywords, target and gvr"
	case "statusBar", "headerWidget":
		return fmt.Sprintf("a %s template holds value, and optionally onClick", slot)
	case "createForm":
		return "a createForm template holds gvr, and blocks with a form or steps with submit"
	}
	return "docs/plugin-ui/templates.md has what each slot takes"
}

func (h *humanizer) required(loc []string, missing, frag string) {
	def := defOf(frag)
	if def == "SlotRules" {
		why := ""
		switch missing {
		case "gvr":
			why = ", the kind it attaches to (as apps.v1.deployments)"
			if h.slot != "createForm" {
				why += ", or kinds, several of them"
			}
		}
		h.add(schemaErr{loc: loc, class: "required", msg: fmt.Sprintf("a %s template needs %s%s", h.slot, missing, why), fix: slotContent(h.slot)})
		return
	}
	what := h.s.describe(def)
	if def == "" && len(loc) > 0 {
		what = "this"
	}
	h.add(schemaErr{loc: loc, class: "required", msg: fmt.Sprintf("%s needs %s", what, missing), fix: fmt.Sprintf("add %s", missing)})
}

func gotType(n *node) string {
	if n == nil {
		return "null"
	}
	switch n.kind {
	case mapNode:
		return "object"
	case seqNode:
		return "array"
	}
	switch n.value.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	}
	return "string"
}

var typeWords = map[string]string{"object": "a map", "array": "a list", "string": "text", "boolean": "a boolean", "number": "a number", "integer": "a whole number", "null": "empty"}

func (h *humanizer) typeError(loc []string, got string, want []string, frag string) {
	slices.Sort(want)
	want = slices.Compact(want)
	n := h.root.at(loc)
	field := fieldName(loc)
	wantString := slices.Contains(want, "string")
	if wantString && n != nil && n.kind == scalarNode && (got == "boolean" || got == "number" || got == "null") {
		raw := n.raw
		m := h.s.resolve(h.s.at(frag))
		cel := m != nil && m["x-cel"] != nil
		var msg string
		switch {
		case got == "null":
			h.add(schemaErr{loc: loc, class: "type", msg: "is empty", fix: fmt.Sprintf("give %s a value, or remove the key", field)})
			return
		case got == "boolean" && raw != "true" && raw != "false":
			b := "false"
			if v, _ := n.value.(bool); v {
				b = "true"
			}
			msg = fmt.Sprintf("%s is read as the boolean %s (YAML 1.1)", quoteWord(raw), b)
		case got == "boolean":
			msg = fmt.Sprintf("%s is a YAML boolean", quoteWord(raw))
		default:
			msg = fmt.Sprintf("%s is a YAML number", quoteWord(raw))
		}
		if cel {
			msg += ", but this field takes an expression, which is text"
		} else {
			msg += ", but this field takes text"
		}
		h.add(schemaErr{loc: loc, class: "type", msg: msg, fix: fmt.Sprintf("quote it: %s: %q", field, raw)})
		return
	}
	var words []string
	for _, w := range want {
		words = append(words, typeWords[w])
	}
	h.add(schemaErr{loc: loc, class: "type", msg: fmt.Sprintf("is %s; it must be %s", typeWords[got], strings.Join(words, " or ")), fix: typeFix(field, want)})
}

func typeFix(field string, want []string) string {
	switch {
	case slices.Contains(want, "array"):
		return fmt.Sprintf("write %s as a list: one item per line starting with -", field)
	case slices.Contains(want, "object"):
		return fmt.Sprintf("write %s as a map of key: value lines", field)
	case slices.Contains(want, "boolean"):
		return fmt.Sprintf("write %s: true or %s: false", field, field)
	case slices.Contains(want, "integer"), slices.Contains(want, "number"):
		return fmt.Sprintf("write %s as a number, without quotes", field)
	}
	return ""
}

func (h *humanizer) constError(loc []string, k *kind.Const, frag string) {
	field := fieldName(loc)
	switch {
	case field == "mutates":
		h.add(schemaErr{loc: loc, class: "const", msg: "mutates is fixed for this kind of action: patch, apply and delete always change the cluster, and the other kinds never do (except command)", fix: "remove mutates"})
	case field == "select":
		h.add(schemaErr{loc: loc, class: "const", msg: "bulkActions need select: multi", fix: "set select: multi, or remove bulkActions"})
	default:
		want, _ := json.Marshal(k.Want)
		h.add(schemaErr{loc: loc, class: "const", msg: fmt.Sprintf("must be %s here", want), fix: fmt.Sprintf("write %s: %s, or remove it", field, want)})
	}
}

func (h *humanizer) notError(loc []string, frag string) {
	// dependentSchemas/<key>/not: key excludes what the not requires.
	segs := strings.Split(frag, "/")
	m := h.s.at(frag)
	if n, ok := m["not"].(map[string]any); ok {
		m = n
	}
	var excluded []string
	if req, ok := m["required"].([]any); ok {
		for _, r := range req {
			excluded = append(excluded, r.(string))
		}
	}
	// The validator reports the dependent schema's own location, with or
	// without the trailing /not.
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] == "dependentSchemas" && (i+2 == len(segs) || segs[i+2] == "not") {
			key := segs[i+1]
			msg := fmt.Sprintf("%s cannot be used together with %s", key, strings.Join(excluded, " or "))
			fix := fmt.Sprintf("remove %s or %s", key, strings.Join(excluded, " or "))
			switch key {
			case "paged", "expand":
				fix = fmt.Sprintf("%s needs a rows table; a view table is paged and searched by the host already", key)
			case "let":
				msg = "a view table's columns are cells computed for each object, so they cannot read let"
				fix = "write the expression in each column, or use a rows table"
			}
			h.add(schemaErr{loc: loc, key: key, class: "not", msg: msg, fix: fix})
			return
		}
	}
	h.add(schemaErr{loc: loc, class: "not", msg: "this combination of fields is not allowed", fix: ""})
}

func patternMessage(def, frag, got string) (string, string) {
	q := quoteWord(got)
	switch def {
	case "Gvr", "GvrOrAny":
		return q + " is not a GVR", "write group.version.resource in lowercase, as apps.v1.deployments, or core.v1.pods for the core group" + gvrHint(got)
	case "Id":
		return q + " is not an id", "use letters, digits, - and _, starting with a letter or digit, up to 63 characters"
	case "Ident":
		return q + " is not a name", "use letters, digits and _, starting with a letter or _"
	case "TemplateId", "FragmentName":
		return q + " is not an id", "use lowercase letters, digits and -, starting with a letter or digit, up to 63 characters"
	case "Duration":
		return q + " is not a duration", "write it as 30s, 5m or 1h30m"
	case "SchemaVersion":
		return q + " is not a vocabulary version", "write schema: ui/1.0"
	}
	if strings.Contains(frag, "ValueImage") {
		return q + " is not an image under assets/", "write the path of a .png, .webp or .svg file under assets/, as assets/logo.svg"
	}
	return q + " has the wrong form", ""
}

func gvrHint(got string) string {
	parts := strings.FieldsFunc(strings.ToLower(got), func(r rune) bool { return r == '/' || r == '.' })
	if len(parts) == 2 && strings.HasPrefix(parts[0], "v") {
		return fmt.Sprintf(" (here: core.%s.%s)", parts[0], parts[1])
	}
	if len(parts) >= 3 {
		return fmt.Sprintf(" (here: %s)", strings.Join(parts, "."))
	}
	return ""
}

// finish drops the echoes one mistake produces in several places and sorts
// nothing (the caller sorts by position).
func (h *humanizer) finish() []schemaErr {
	type k struct{ path, class, msg string }
	unknownAt := map[string][]string{}
	specificUnknown := map[string]bool{}
	multipleAt := map[string]bool{}
	for _, e := range h.out {
		if e.class == "multiple" {
			multipleAt[pointer(e.loc)] = true
		}
	}
	for _, e := range h.out {
		if e.class == "unknown" {
			unknownAt[pointer(e.loc)] = append(unknownAt[pointer(e.loc)], e.key)
			if e.specific {
				specificUnknown[e.path()] = true
			}
		}
	}
	var out []schemaErr
	seen := map[k]bool{}
	for _, e := range h.out {
		at := pointer(e.loc)
		switch e.class {
		case "oneof":
			if len(unknownAt[at]) > 0 {
				continue
			}
		case "required":
			skip := false
			for _, u := range unknownAt[at] {
				for _, m := range strings.Fields(e.msg) {
					if nearest(u, []string{m}) == m && len(m) > 2 {
						skip = true
					}
				}
			}
			if skip {
				continue
			}
		case "unknown":
			if !e.specific && specificUnknown[e.path()] || multipleAt[at] {
				continue
			}
		}
		key := k{e.path(), e.class, e.msg}
		if e.class == "unknown" {
			key = k{e.path(), e.class, ""}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
	}
	// A field that failed is reported as unevaluated by its element too, as
	// an unknown one. Keep the unknown only when nothing else is wrong at or
	// under it.
	wrong := map[string]bool{}
	for _, e := range out {
		if e.class == "unknown" && e.specific {
			continue
		}
		for p := e.path(); !wrong[p]; {
			wrong[p] = true
			i := strings.LastIndexByte(p, '/')
			if i <= 0 {
				break
			}
			p = p[:i]
		}
	}
	return slices.DeleteFunc(out, func(e schemaErr) bool { return e.class == "unknown" && e.specific && wrong[e.path()] })
}
