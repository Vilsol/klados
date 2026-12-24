// Package detailtest is a cluster for the tests of host blocks: what the
// conformance suite has in a cluster.json (docs/PLUGIN_UI.md 14.5).
package detailtest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/metrics"
	"github.com/Vilsol/klados/internal/plugin"
	"github.com/Vilsol/klados/internal/plugin/types"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/backend/inproc"
	"github.com/Vilsol/klados/internal/ui/detail"
)

// Cluster is a detail.Reads over objects that a test has in its hands.
type Cluster struct {
	Place struct {
		Context string
		Access  json.RawMessage
		Object  struct{ GVR, Namespace, Name string }
	}
	// State is "down", "forbidden", "syncing" or "", which is live.
	State   string
	Objects map[string][]json.RawMessage
	// Read counts the reads of ReadPart.
	Read int
	// Sources are where the cluster has metrics from, and Usage what they are.
	Sources metrics.MetricsCapability
	Usage   func(ref realtime.ObjectRef, minutes int) *metrics.MetricsResponse
	// Post hands over what a watch gives (backend.Post).
	Post func(func())

	watches []*watch
	version uint64
}

type watch struct {
	ctx context.Context
	run func()
}

// Load reads the cluster.json of a case; without one there is no cluster.
func Load(dir string, post func(func())) (*Cluster, error) {
	data, err := os.ReadFile(filepath.Join(dir, "cluster.json"))
	if os.IsNotExist(err) {
		return &Cluster{Post: post}, nil
	}
	c := &Cluster{Post: post}
	if err == nil {
		err = json.Unmarshal(data, c)
	}
	return c, err
}

// Site is where the panel of the case stands.
func (c *Cluster) Site(name string) *detail.Site {
	o := c.Place.Object
	s := &detail.Site{Reads: c, Plugin: name, Object: realtime.ObjectRef{Context: c.Place.Context, GVR: o.GVR, Namespace: o.Namespace, Name: o.Name}, Served: Served}
	if string(c.Place.Access) != `"app"` {
		var p types.Permissions
		_ = json.Unmarshal(c.Place.Access, &p)
		set := plugin.NewPermissionSet(&p)
		s.Access = &set
	}
	return s
}

// Served names the plural as English does.
func Served(apiVersion, kind string) (backend.Kind, bool) {
	if !strings.Contains(apiVersion, "/") {
		apiVersion = "core/" + apiVersion
	}
	return backend.Kind{GVR: strings.ReplaceAll(apiVersion, "/", ".") + "." + strings.ToLower(kind) + "s", Kind: kind, Namespaced: kind != "Node" && kind != "Namespace"}, true
}

// Set changes an object, or adds it; Remove takes one away. Call Changed then.
func (c *Cluster) Set(gvr, object string) {
	name := meta([]byte(object)).Name
	if c.Objects == nil {
		c.Objects = map[string][]json.RawMessage{}
	}
	c.Remove(gvr, name)
	c.Objects[gvr] = append(c.Objects[gvr], json.RawMessage(object))
}

func (c *Cluster) Remove(gvr, name string) {
	c.Objects[gvr] = slices.DeleteFunc(c.Objects[gvr], func(o json.RawMessage) bool { return meta(o).Name == name })
}

// Changed tells whoever watches.
func (c *Cluster) Changed() {
	c.version++
	for _, w := range c.watches {
		c.tell(w)
	}
}

// Watched is how many watches and lists there are.
func (c *Cluster) Watched() (n int) {
	for _, w := range c.watches {
		if w.ctx.Err() == nil {
			n++
		}
	}
	return n
}

func (c *Cluster) tell(w *watch) {
	c.Post(func() {
		if w.ctx.Err() == nil {
			w.run()
		}
	})
}

func (c *Cluster) add(ctx context.Context, run func()) {
	w := &watch{ctx, run}
	c.watches = append(c.watches, w)
	c.tell(w)
}

type named struct {
	UID, Namespace, Name, ResourceVersion string
	Labels, Annotations                   map[string]string
	OwnerReferences                       []struct{ UID string }
}

func meta(object []byte) named {
	var o struct{ Metadata named }
	_ = json.Unmarshal(object, &o)
	return o.Metadata
}

func (c *Cluster) records(gvr string, is func(named, []byte) bool) (out []*realtime.Record) {
	for _, o := range c.Objects[gvr] {
		if m := meta(o); is(m, o) {
			out = append(out, &realtime.Record{UID: m.UID, Namespace: m.Namespace, Name: m.Name, ResourceVersion: m.ResourceVersion, Version: c.version, Labels: m.Labels, Annotations: m.Annotations, Object: realtime.Plain(o)})
		}
	}
	return out
}

func (c *Cluster) status() realtime.Status {
	return realtime.Status{State: map[string]realtime.SourceState{
		"": realtime.StateLive, "down": realtime.StateDisconnected, "forbidden": realtime.StateForbidden, "syncing": realtime.StateSyncing,
	}[c.State]}
}

func (c *Cluster) WatchObject(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Object)) {
	c.add(ctx, func() {
		o := backend.Object{Status: c.status()}
		if found := c.records(ref.GVR, func(m named, _ []byte) bool { return m.Name == ref.Name && m.Namespace == ref.Namespace }); len(found) > 0 {
			o.Record = found[0]
		}
		fn(o)
	})
}

func (c *Cluster) ReadPart(ctx context.Context, ref realtime.ObjectRef, path string, fn func(backend.Part, error)) {
	c.Read++
	c.Post(func() {
		if ctx.Err() != nil {
			return
		}
		part, err := backend.Part{}, errors.New("the cluster cannot be reached")
		if found := c.records(ref.GVR, func(m named, _ []byte) bool { return m.Name == ref.Name && m.Namespace == ref.Namespace }); c.State != "down" && len(found) > 0 {
			part, err = inproc.PartOf(found[0].Object.JSON(), ref.GVR, path)
		}
		fn(part, err)
	})
}

func (c *Cluster) WatchMetrics(ctx context.Context, _ cluster.ContextID, fn func(metrics.MetricsCapability)) {
	c.add(ctx, func() { fn(c.Sources) })
}

func (c *Cluster) ReadMetrics(ctx context.Context, ref realtime.ObjectRef, minutes int, fn func(*metrics.MetricsResponse, error)) {
	c.Post(func() {
		if ctx.Err() == nil {
			fn(c.Usage(ref, minutes), nil)
		}
	})
}

func (c *Cluster) ReadRowMetrics(context.Context, cluster.ContextID, string, []realtime.ObjectKey, func(map[realtime.ObjectKey][]metrics.MetricResult, error)) {
}

func (c *Cluster) ReadPluginMetrics(context.Context, realtime.ObjectRef, int, func(map[string][]metrics.MetricResult, error)) {
}

func (c *Cluster) OpenList(ctx context.Context, _ cluster.ContextID, gvr string, q backend.Query, changed func()) backend.List {
	c.add(ctx, changed)
	return &list{c: c, gvr: gvr, q: q}
}

type list struct {
	backend.List
	c   *Cluster
	gvr string
	q   backend.Query
}

func (l *list) records() []*realtime.Record {
	out := l.c.records(l.gvr, func(m named, o []byte) bool {
		if len(l.q.Namespaces) > 0 && !slices.Contains(l.q.Namespaces, m.Namespace) {
			return false
		}
		if uid, ok := strings.CutPrefix(l.q.FieldSelector, "involvedObject.uid="); ok {
			var e struct{ InvolvedObject struct{ UID string } }
			_ = json.Unmarshal(o, &e)
			return e.InvolvedObject.UID == uid
		}
		return !slices.ContainsFunc(l.q.Filter.Terms, func(t realtime.FilterTerm) bool {
			if t.Field == realtime.FilterCell {
				return !slices.Contains(t.Values, eventCell(o, t.Key))
			}
			return !slices.ContainsFunc(m.OwnerReferences, func(r struct{ UID string }) bool { return r.UID == t.Value })
		})
	})
	slices.SortFunc(out, func(a, b *realtime.Record) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// eventCell are the cells by which the host selects the events of many objects
// (eval_host.go).
func eventCell(o []byte, key string) string {
	var e struct {
		Type           string
		InvolvedObject struct{ APIVersion, Kind, UID string }
	}
	_ = json.Unmarshal(o, &e)
	group, _, grouped := strings.Cut(e.InvolvedObject.APIVersion, "/")
	switch {
	case key == "cel:self.?type.orValue('')":
		return e.Type
	case strings.Contains(key, ".?uid"):
		return e.InvolvedObject.UID
	case !grouped:
		group = ""
	}
	return e.InvolvedObject.Kind + "." + group
}

func (l *list) Status() realtime.Status  { return l.c.status() }
func (l *list) Pending() bool            { return false }
func (l *list) LoadDetails()             {}
func (l *list) SetQuery(q backend.Query) { l.q = q }

func (l *list) Window(req realtime.WindowRequest) realtime.WindowResult {
	all := l.records()
	return realtime.WindowResult{Total: len(all), Records: all[:min(req.Limit, len(all))]}
}

func (l *list) Keys(offset, limit int) (keys []realtime.ObjectKey, total int, version uint64) {
	all := l.records()
	for _, r := range all[min(offset, len(all)):min(offset+limit, len(all))] {
		keys = append(keys, realtime.ObjectKey{UID: r.UID, Namespace: r.Namespace, Name: r.Name})
	}
	return keys, len(all), 1
}
