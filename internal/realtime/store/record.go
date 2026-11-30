package store

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/realtime"
)

const lastApplied = "kubectl.kubernetes.io/last-applied-configuration"

// strip removes what a Store never keeps (section 5.3): managedFields, the
// last-applied annotation, Secret values and ConfigMap binary values. Key
// names stay so lists can still count them. Whether an object is a Secret is
// decided by its own apiVersion and kind, as the API server sent them, or by
// the Store's resource in any version, never by how the request spelled it.
// It returns how many Secret values it blanked.
func strip(gr schema.GroupResource, obj map[string]any) int {
	if meta, ok := obj["metadata"].(map[string]any); ok {
		delete(meta, "managedFields")
		if ann, ok := meta["annotations"].(map[string]any); ok {
			delete(ann, lastApplied)
			if len(ann) == 0 {
				delete(meta, "annotations")
			}
		}
	}
	secretValues := 0
	if is(gr, obj, "secrets", "Secret") {
		secretValues = blank(obj, "data") + blank(obj, "stringData")
	}
	if is(gr, obj, "configmaps", "ConfigMap") {
		blank(obj, "binaryData")
	}
	return secretValues
}

// is reports whether obj is the core-group kind, served as resource.
func is(gr schema.GroupResource, obj map[string]any, resource, kind string) bool {
	if gr.Group == "" && gr.Resource == resource {
		return true
	}
	apiVersion, _ := obj["apiVersion"].(string)
	k, _ := obj["kind"].(string)
	return k == kind && !strings.Contains(apiVersion, "/")
}

func blank(obj map[string]any, field string) int {
	m, ok := obj[field].(map[string]any)
	if !ok {
		return 0
	}
	for k := range m {
		m[k] = ""
	}
	return len(m)
}

// internMax bounds an interner; past it the tables restart, so values no
// longer in use cannot accumulate. Records keep the strings they hold.
const internMax = 1 << 16

// interner deduplicates the strings and label sets many Records share
// (namespaces, label keys and values, owner UIDs, status cells). Each ingest
// worker owns one, so it needs no lock.
type interner struct {
	strs   map[string]string
	maps   map[string]map[string]string
	owners map[string][]string
	key    strings.Builder
	keys   []string
}

func newInterner() *interner {
	return &interner{strs: map[string]string{}, maps: map[string]map[string]string{}, owners: map[string][]string{}}
}

func (in *interner) str(s string) string {
	if s == "" || len(s) > 128 {
		return s
	}
	if v, ok := in.strs[s]; ok {
		return v
	}
	if len(in.strs) >= internMax {
		in.strs = map[string]string{}
	}
	in.strs[s] = s
	return s
}

// stringMap converts a decoded label or annotation map into a shared,
// immutable map[string]string; nil when empty.
func (in *interner) stringMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	in.keys = in.keys[:0]
	size := 0
	for k, v := range m {
		s, _ := v.(string)
		in.keys = append(in.keys, k)
		size += len(k) + len(s)
	}
	if size > 4096 {
		out := make(map[string]string, len(m))
		for k, v := range m {
			s, _ := v.(string)
			out[in.str(k)] = s
		}
		return out
	}
	slices.Sort(in.keys)
	in.key.Reset()
	for _, k := range in.keys {
		s, _ := m[k].(string)
		in.key.WriteString(k)
		in.key.WriteByte(0)
		in.key.WriteString(s)
		in.key.WriteByte(0)
	}
	if shared, ok := in.maps[in.key.String()]; ok {
		return shared
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		s, _ := v.(string)
		out[in.str(k)] = in.str(s)
	}
	if len(in.maps) >= internMax {
		in.maps = map[string]map[string]string{}
	}
	in.maps[in.key.String()] = out
	return out
}

func (in *interner) ownerUIDs(v any) []string {
	refs, ok := v.([]any)
	if !ok || len(refs) == 0 {
		return nil
	}
	if len(refs) == 1 {
		ref, _ := refs[0].(map[string]any)
		uid, _ := ref["uid"].(string)
		if uid == "" {
			return nil
		}
		if shared, ok := in.owners[uid]; ok {
			return shared
		}
		out := []string{uid}
		if len(in.owners) >= internMax {
			in.owners = map[string][]string{}
		}
		in.owners[uid] = out
		return out
	}
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		ref, _ := r.(map[string]any)
		if uid, _ := ref["uid"].(string); uid != "" {
			out = append(out, in.str(uid))
		}
	}
	return out
}

func (in *interner) cells(cells []realtime.Cell) []realtime.Cell {
	for i, c := range cells {
		if c.Kind() == realtime.CellString && len(c.Str()) <= 64 {
			cells[i] = realtime.StringCell(in.str(c.Str()))
		}
	}
	return cells
}

// identity fills a Record's identity from the stripped object.
func (in *interner) identity(rec *realtime.Record, obj map[string]any) {
	meta, _ := obj["metadata"].(map[string]any)
	rec.UID, _ = meta["uid"].(string)
	ns, _ := meta["namespace"].(string)
	rec.Namespace = in.str(ns)
	rec.Name, _ = meta["name"].(string)
	rec.ResourceVersion, _ = meta["resourceVersion"].(string)
	rec.Labels = in.stringMap(meta["labels"])
	rec.Annotations = in.stringMap(meta["annotations"])
	rec.OwnerUIDs = in.ownerUIDs(meta["ownerReferences"])
}

// build turns an object the Store now owns into a Record against cols: strip,
// serialise the stripped object (before the Projector's enrichers write into
// it), then project. ws, while debug logging is on, collects the times.
func build(key realtime.SourceKey, gr schema.GroupResource, obj *unstructured.Unstructured, cols *realtime.ColumnSet, proj realtime.Projector, partial *realtime.Partial, in *interner, ws *workerStats) *realtime.Record {
	var t time.Time
	if ws != nil {
		t = time.Now()
	}
	secretValues := strip(gr, obj.Object)
	raw, err := json.Marshal(obj.Object)
	if err != nil {
		raw = nil
	}
	rec := &realtime.Record{Columns: cols, Object: raw, MetadataOnly: partial != nil}
	in.identity(rec, obj.Object)
	if ws == nil {
		rec.Cells = in.cells(proj.Project(key.Context, key.GVR, cols, obj, partial))
		return rec
	}
	prep := time.Since(t)
	t = time.Now()
	cells := ws.project(proj, key, cols, obj, partial)
	ws.built(prep, time.Since(t), secretValues, len(raw))
	rec.Cells = in.cells(cells)
	return rec
}

// decode parses stored object bytes back into an object to project.
func decode(raw []byte) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON(raw); err != nil {
		obj.Object = nil
		if err := json.Unmarshal(raw, &obj.Object); err != nil {
			return nil, err
		}
	}
	return obj, nil
}

// remap rebuilds base's cells for cols without projecting, when every id of
// cols is already computed in base. ok is false otherwise.
func remap(base *realtime.Record, cols *realtime.ColumnSet) ([]realtime.Cell, bool) {
	cells := make([]realtime.Cell, len(cols.IDs))
	for i, id := range cols.IDs {
		c, ok := base.Cell(id)
		if !ok {
			return nil, false
		}
		cells[i] = c
	}
	return cells, true
}

// Size estimate per Record (section 3.3): the Record struct, its index
// entries and slot overhead, plus everything it owns.
const (
	recordOverhead = 288
	cellSize       = 32
	mapEntrySize   = 32
)

func estimate(r *realtime.Record) int64 {
	if r == nil {
		return 0
	}
	n := recordOverhead + len(r.UID) + len(r.Name) + len(r.ResourceVersion) + cellSize*len(r.Cells) + len(r.Object)
	n += mapEntrySize * (len(r.Labels) + len(r.Annotations))
	for _, c := range r.Cells {
		if k := c.Kind(); k == realtime.CellString || k == realtime.CellJSON {
			n += len(c.Str())
		}
	}
	return int64(n)
}

// withCells returns a copy of base carrying cells for cols; the caller sets
// the Version at commit.
func withCells(base *realtime.Record, cols *realtime.ColumnSet, cells []realtime.Cell) *realtime.Record {
	cp := *base
	cp.Columns = cols
	cp.Cells = cells
	cp.Version = 0
	return &cp
}
