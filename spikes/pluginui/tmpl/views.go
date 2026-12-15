package tmpl

import (
	"cmp"
	"slices"
	"time"
)

// FixtureViews answers view tables from objects held in memory, applying
// the query as a realtime View would: namespaces, CEL filter, CEL sort
// (name order otherwise), a window of Limit rows and the total.
type FixtureViews map[string][]map[string]any

func (f FixtureViews) Query(q ViewQuery) ([]map[string]any, int, error) {
	type keyed struct {
		obj map[string]any
		key any
	}
	var match []keyed
	for _, obj := range f[q.GVR] {
		meta, _ := obj["metadata"].(map[string]any)
		if len(q.Namespaces) > 0 {
			ns, _ := meta["namespace"].(string)
			if !slices.Contains(q.Namespaces, ns) {
				continue
			}
		}
		if q.Filter != nil {
			v, err := q.Filter.Eval(obj)
			if err != nil || v != true {
				continue
			}
		}
		k := keyed{obj: obj, key: meta["name"]}
		if q.Sort != nil {
			k.key, _ = q.Sort.Eval(obj)
		}
		match = append(match, k)
	}
	slices.SortStableFunc(match, func(a, b keyed) int {
		c := compareAny(a.key, b.key)
		if q.Desc {
			return -c
		}
		return c
	})
	total := len(match)
	if q.Limit > 0 && len(match) > q.Limit {
		match = match[:q.Limit]
	}
	out := make([]map[string]any, len(match))
	for i, m := range match {
		out[i] = m.obj
	}
	return out, total, nil
}

func compareAny(a, b any) int {
	switch x := a.(type) {
	case string:
		if y, ok := b.(string); ok {
			return cmp.Compare(x, y)
		}
	case int64:
		if y, ok := b.(int64); ok {
			return cmp.Compare(x, y)
		}
	case float64:
		if y, ok := b.(float64); ok {
			return cmp.Compare(x, y)
		}
	case time.Time:
		if y, ok := b.(time.Time); ok {
			return x.Compare(y)
		}
	}
	return cmp.Compare(textOf(a), textOf(b))
}
