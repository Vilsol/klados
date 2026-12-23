package panelview

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/klados/internal/plugin/ui/model"
)

// Model is a resolved panel. Wherever the generated types have a model.Block,
// it holds a *Block, for a model.Value a *Value, and for a model.Empty a string
// or a *Block of type emptyState.
type Model = model.UiModelV1Json

// Block is a block of any type.
type Block struct {
	Type, Key    string
	State, Error string
	// V is the *model.BlockText (…) of the Type, nil for one that the schema
	// does not have.
	V any
}

// Value is a value of any type, with the fields that all have.
type Value struct {
	Type         string
	State, Error string
	Tone         string
	Tooltip      string
	// Empty is shown for StateEmpty.
	Empty string
	// Copy is what the copy button takes, if there is one.
	Copy    *string
	OnClick *model.Action
	// Sort is what a cell of a table is sorted by: a bool, a float64, a string,
	// or nil.
	Sort any
	// V is the *model.ValueText (…) of the Type, nil for one that the schema
	// does not have.
	V any
}

// States of blocks and values. An unknown one is drawn as none.
const (
	Pending     = "pending"
	Failed      = "error"
	Unavailable = "unavailable"
	Empty       = "empty"
	Stale       = "stale"
)

// maxDepth is how deep elements may stand in each other: more than the host
// lets a template have, and little enough to walk.
const maxDepth = 64

var blockTypes = map[string]reflect.Type{
	"actions": reflect.TypeFor[model.BlockActions](), "callout": reflect.TypeFor[model.BlockCallout](),
	"card": reflect.TypeFor[model.BlockCard](), "chart": reflect.TypeFor[model.BlockChart](),
	"code": reflect.TypeFor[model.BlockCode](), "columns": reflect.TypeFor[model.BlockColumns](),
	"conditions": reflect.TypeFor[model.BlockConditions](), "diff": reflect.TypeFor[model.BlockDiff](),
	"emptyState": reflect.TypeFor[model.BlockEmptyState](), "events": reflect.TypeFor[model.BlockEvents](),
	"fields": reflect.TypeFor[model.BlockFields](), "form": reflect.TypeFor[model.BlockForm](),
	"graph": reflect.TypeFor[model.BlockGraph](), "grid": reflect.TypeFor[model.BlockGrid](), "picture": reflect.TypeFor[model.BlockPicture](), "group": reflect.TypeFor[model.BlockGroup](),
	"list": reflect.TypeFor[model.BlockList](), "logs": reflect.TypeFor[model.BlockLogs](),
	"markdown": reflect.TypeFor[model.BlockMarkdown](), "metadata": reflect.TypeFor[model.BlockMetadata](), "overview": reflect.TypeFor[model.BlockOverview](),
	"related": reflect.TypeFor[model.BlockRelated](), "repeat": reflect.TypeFor[model.BlockRepeat](),
	"section": reflect.TypeFor[model.BlockSection](), "stats": reflect.TypeFor[model.BlockStats](),
	"steps": reflect.TypeFor[model.BlockSteps](), "table": reflect.TypeFor[model.BlockTable](),
	"tabs": reflect.TypeFor[model.BlockTabs](), "terminal": reflect.TypeFor[model.BlockTerminal](),
	"text": reflect.TypeFor[model.BlockText](), "timeline": reflect.TypeFor[model.BlockTimeline](),
	"tree": reflect.TypeFor[model.BlockTree](), "yaml": reflect.TypeFor[model.BlockYaml](),
}

var valueTypes = map[string]reflect.Type{
	"badge": reflect.TypeFor[model.ValueBadge](), "bool": reflect.TypeFor[model.ValueBool](),
	"chips": reflect.TypeFor[model.ValueChips](), "duration": reflect.TypeFor[model.ValueDuration](),
	"icon": reflect.TypeFor[model.ValueIcon](), "image": reflect.TypeFor[model.ValueImage](),
	"labels": reflect.TypeFor[model.ValueLabels](), "link": reflect.TypeFor[model.ValueLink](),
	"meter": reflect.TypeFor[model.ValueMeter](), "number": reflect.TypeFor[model.ValueNumber](),
	"progress": reflect.TypeFor[model.ValueProgress](), "quantity": reflect.TypeFor[model.ValueQuantity](),
	"ref": reflect.TypeFor[model.ValueRef](), "secret": reflect.TypeFor[model.ValueSecret](),
	"sparkline": reflect.TypeFor[model.ValueSparkline](), "text": reflect.TypeFor[model.ValueText](),
	"time": reflect.TypeFor[model.ValueTime](),
}

// BlockTypes are those of the schema, in order.
func BlockTypes() []string { return slices.Sorted(maps.Keys(blockTypes)) }

// Decode reads the JSON of a model.
func Decode(data []byte) (*Model, error) {
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("the panel's model: %w", err)
	}
	m := &Model{}
	fill(reflect.ValueOf(m).Elem(), doc, 0)
	return m, nil
}

var (
	blockSlot = reflect.TypeFor[model.Block]()
	valueSlot = reflect.TypeFor[model.Value]()
	emptySlot = reflect.TypeFor[model.Empty]()
	timeType  = reflect.TypeFor[time.Time]()
)

// fill sets dst to what src says, as far as it has dst's type.
func fill(dst reflect.Value, src any, depth int) {
	if src == nil || depth > 8*maxDepth {
		return
	}
	switch dst.Type() {
	case blockSlot:
		if b := toBlock(src, depth); b != nil {
			dst.Set(reflect.ValueOf(b))
		}
		return
	case valueSlot:
		if v := toValue(src, depth); v != nil {
			dst.Set(reflect.ValueOf(v))
		}
		return
	case emptySlot:
		if s, ok := src.(string); ok {
			dst.Set(reflect.ValueOf(s))
		} else if b := toBlock(src, depth); b != nil {
			dst.Set(reflect.ValueOf(b))
		}
		return
	case timeType:
		if s, ok := src.(string); ok {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				dst.Set(reflect.ValueOf(t))
			}
		}
		return
	}
	switch dst.Kind() {
	case reflect.Pointer:
		if !fits(dst.Type().Elem(), src) {
			return
		}
		p := reflect.New(dst.Type().Elem())
		fill(p.Elem(), src, depth+1)
		dst.Set(p)
	case reflect.Struct:
		if m, ok := src.(map[string]any); ok {
			for i, name := range fieldsOf(dst.Type()).json {
				fill(dst.Field(i), m[name], depth+1)
			}
		}
	case reflect.Slice:
		if list, ok := src.([]any); ok {
			out := reflect.MakeSlice(dst.Type(), len(list), len(list))
			n := 0
			for _, v := range list {
				// The place of a value among others may be its column.
				if fits(dst.Type().Elem(), v) || dst.Type().Elem() == valueSlot {
					fill(out.Index(n), v, depth+1)
					n++
				}
			}
			dst.Set(out.Slice(0, n))
		}
	case reflect.Map:
		if m, ok := src.(map[string]any); ok {
			out := reflect.MakeMapWithSize(dst.Type(), len(m))
			for k, v := range m {
				if fits(dst.Type().Elem(), v) {
					e := reflect.New(dst.Type().Elem()).Elem()
					fill(e, v, depth+1)
					out.SetMapIndex(reflect.ValueOf(k).Convert(dst.Type().Key()), e)
				}
			}
			dst.Set(out)
		}
	case reflect.Interface:
		dst.Set(reflect.ValueOf(src))
	case reflect.String:
		if s, ok := src.(string); ok {
			dst.SetString(s)
		}
	case reflect.Bool:
		if b, ok := src.(bool); ok {
			dst.SetBool(b)
		}
	case reflect.Int:
		if f, ok := src.(float64); ok {
			dst.SetInt(int64(min(max(f, math.MinInt32), math.MaxInt32)))
		}
	case reflect.Float64:
		if f, ok := src.(float64); ok {
			dst.SetFloat(f)
		}
	}
}

// fits: src can be a t, or something in it at least.
func fits(t reflect.Type, src any) bool {
	switch t {
	case blockSlot, valueSlot:
		m, ok := src.(map[string]any)
		_, typed := m["t"].(string)
		return ok && typed
	case timeType:
		s, _ := src.(string)
		_, err := time.Parse(time.RFC3339, s)
		return err == nil
	}
	ok := false
	switch t.Kind() {
	case reflect.Struct, reflect.Map:
		_, ok = src.(map[string]any)
	case reflect.Slice:
		_, ok = src.([]any)
	case reflect.String:
		_, ok = src.(string)
	case reflect.Bool:
		_, ok = src.(bool)
	case reflect.Int, reflect.Float64:
		_, ok = src.(float64)
	default:
		ok = src != nil
	}
	return ok
}

func toBlock(src any, depth int) *Block {
	m, _ := src.(map[string]any)
	b := &Block{Type: str(m, "t"), Key: str(m, "k"), State: str(m, "state"), Error: str(m, "error")}
	if b.Type == "" {
		return nil
	}
	if t, ok := blockTypes[b.Type]; ok && depth <= maxDepth*4 {
		v := reflect.New(t)
		fill(v.Elem(), src, depth+1)
		b.V = v.Interface()
	}
	return b
}

func toValue(src any, depth int) *Value {
	m, _ := src.(map[string]any)
	v := &Value{
		Type: str(m, "t"), State: str(m, "state"), Error: str(m, "error"),
		Tone: str(m, "tone"), Tooltip: str(m, "tooltip"), Empty: str(m, "empty"),
	}
	if v.Type == "" {
		return nil
	}
	if s, ok := m["copy"].(string); ok {
		v.Copy = &s
	}
	switch by := m["sort"].(type) {
	case bool, float64, string:
		v.Sort = by
	}
	fill(reflect.ValueOf(&v.OnClick).Elem(), m["onClick"], depth+1)
	if t, ok := valueTypes[v.Type]; ok && depth <= maxDepth*4 {
		p := reflect.New(t)
		fill(p.Elem(), src, depth+1)
		v.V = p.Interface()
	}
	return v
}

func str(m map[string]any, name string) string {
	s, _ := m[name].(string)
	return s
}

// layout is what reflection has to know of a struct.
type layout struct {
	json []string // the name of each field in JSON
	key  int      // the field that names an element among its siblings, -1 for none
}

var layouts sync.Map // reflect.Type to *layout

func fieldsOf(t reflect.Type) *layout {
	if l, ok := layouts.Load(t); ok {
		return l.(*layout)
	}
	l := &layout{key: -1}
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		l.json = append(l.json, name)
	}
	for _, name := range []string{"k", "id", "label"} {
		for i, n := range l.json {
			if n == name && l.key < 0 && t.Field(i).Type.Kind() == reflect.String {
				l.key = i
			}
		}
	}
	layouts.Store(t, l)
	return l
}

// Or is what p points to, or d.
func Or[T any](p *T, d T) T {
	if p == nil {
		return d
	}
	return *p
}
