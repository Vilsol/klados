package ui

import (
	"encoding/json"
	"sort"
	"time"
)

// Data sources (sections 3.4 and 6.1). The evaluator reads their results;
// it never fetches them.

// DataState is what is known of a data source's result.
type DataState uint8

const (
	// DataPending: no result yet.
	DataPending DataState = iota
	// DataReady: Value is the result. A result kept while it is computed
	// again carries Since.
	DataReady
	// DataError: the source failed; Error says why.
	DataError
	// DataUnavailable: the source cannot run here (plugin degraded, kind not
	// served); Error says why.
	DataUnavailable
)

// DataResult is one data source's result, as data.<name> reads it.
type DataResult struct {
	State DataState
	Value any
	Error string
	// Since, for a ready result that is being computed again, is when it
	// became outdated; values that read it are stale once that is StaleAfter
	// old.
	Since time.Time
}

// bindData binds data.<name>: each declared source's result, null for a
// source whose when is false; a source without a result is pending.
func (ev *ev) bindData(root *pnode, s *bind) {
	ev.data = map[string]any{}
	decl := root.child("data")
	if decl == nil {
		return
	}
	for name := range decl.f {
		ev.dataOrder = append(ev.dataOrder, name)
	}
	sortStrings(ev.dataOrder)
	for _, name := range ev.dataOrder {
		src := decl.child(name)
		if w := src.get("when"); w != nil && w.expr != nil {
			r := ev.eval(w.expr, s)
			if !r.ok() {
				ev.blockSource(name, r)
				continue
			}
			if r.v != true {
				ev.data[name] = nil
				continue
			}
		}
		ev.bindSource(name, src, s)
	}
}

func (ev *ev) bindSource(name string, src *pnode, s *bind) {
	r, ok := ev.in.Data[name]
	if !ok {
		ev.blockSource(name, res{st: stPending})
		return
	}
	switch r.State {
	case DataReady:
		ev.data[name] = normalise(r.Value)
		if !r.Since.IsZero() && ev.in.Host.Now.Sub(r.Since) >= StaleAfter {
			if ev.dataStale == nil {
				ev.dataStale = map[string]bool{}
			}
			ev.dataStale[name] = true
		}
	case DataError:
		ev.blockSource(name, res{st: stError, msg: "data source " + name + " failed: " + orText(r.Error, "unknown error")})
	case DataUnavailable:
		ev.blockSource(name, res{st: stUnavailable, msg: "data source " + name + " is unavailable: " + orText(r.Error, "unknown reason")})
	default:
		ev.blockSource(name, res{st: stPending})
	}
}

// block records a source that did not resolve: expressions that read it
// take its state.
func (ev *ev) blockSource(name string, r res) {
	if ev.dataSt == nil {
		ev.dataSt = map[string]res{}
	}
	ev.dataSt[name] = r
}

// normalise turns JSON numbers (and Go ints) into int64 or float64, as
// Kubernetes objects decode, all the way down. A value that has none is
// returned as it is, not copied.
func normalise(v any) any {
	if !needsNormalise(v, 0) {
		return v
	}
	return normalised(v, 0)
}

func needsNormalise(v any, depth int) bool {
	if depth > 64 {
		return false
	}
	switch t := v.(type) {
	case json.Number, int, int32, float32:
		return true
	case map[string]any:
		for _, x := range t {
			if needsNormalise(x, depth+1) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if needsNormalise(x, depth+1) {
				return true
			}
		}
	}
	return false
}

func normalised(v any, depth int) any {
	if depth > 64 {
		return nil
	}
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	case int:
		return int64(t)
	case int32:
		return int64(t)
	case float32:
		return float64(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = normalised(x, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = normalised(x, depth+1)
		}
		return out
	}
	return v
}

func sortStrings(s []string) { sort.Strings(s) }
