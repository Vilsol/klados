package author

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/realtime/engine"
	"github.com/Vilsol/klados/internal/resource"
)

// contextID is the context of everything here; its display name is contextName.
const (
	contextID   = "k0a1b2c3d4e"
	contextName = "test"
)

// world is a cluster of some objects, in memory, behind the same engine that the
// app reads its clusters through.
type world struct {
	engine *engine.Engine
	// objects are by GVR, in the order they were given.
	objects map[string][]map[string]any
	kinds   map[string]kindOf
	// known: kinds is all that the cluster serves. Else nobody can tell what else.
	known bool
	// absent: nothing is said of a cluster, so nothing answers for it.
	absent bool
}

// kindOf is what discovery says of a GVR.
type kindOf struct {
	Kind       string `json:"kind"`
	Namespaced bool   `json:"namespaced"`
}

// newWorld makes one of objects. kinds are what the cluster serves besides their
// kinds and those that klados knows; with none it may serve anything.
func newWorld(ctx context.Context, objects []map[string]any, kinds map[string]kindOf) (*world, error) {
	w := &world{objects: map[string][]map[string]any{}, kinds: map[string]kindOf{}, known: len(kinds) > 0}
	for _, d := range resource.BuiltinDescriptors() {
		w.kinds[d.GVR()] = kindOf{d.Kind, !d.ClusterScoped}
	}
	for gvr, k := range kinds {
		w.kinds[gvr] = k
	}
	for i, obj := range objects {
		u := &unstructured.Unstructured{Object: obj}
		if u.GetKind() == "" || u.GetAPIVersion() == "" || u.GetName() == "" {
			return nil, fmt.Errorf("object %d has no apiVersion, kind or metadata.name", i+1)
		}
		gvk := u.GroupVersionKind()
		gvr, ok := w.Resolve(gvk.Group, gvk.Kind)
		if g, err := resource.ParseGVR(gvr); !ok || err != nil || g.Version != gvk.Version {
			plural, _ := meta.UnsafeGuessKindToResource(gvk)
			gvr = gvrText(plural)
			w.kinds[gvr] = kindOf{gvk.Kind, u.GetNamespace() != ""}
		}
		if u.GetUID() == "" {
			// What the engine tells objects apart by.
			u = u.DeepCopy()
			_ = unstructured.SetNestedField(u.Object, fmt.Sprintf("%s/%s/%s", gvr, u.GetNamespace(), u.GetName()), "metadata", "uid")
		}
		w.objects[gvr] = append(w.objects[gvr], u.Object)
	}
	w.engine = engine.New(ctx, engine.Config{Info: w, Sources: w.source, Descriptor: func(gvr string) *resource.Descriptor { return nil }})
	return w, nil
}

func (w *world) close() { w.engine.Close() }

func gvrText(g schema.GroupVersionResource) string {
	group := g.Group
	if group == "" {
		group = "core"
	}
	return group + "." + g.Version + "." + g.Resource
}

// source gives the objects of a kind, once.
func (w *world) source(key realtime.SourceKey, _ realtime.LoadStep) (realtime.Source, error) {
	return source{w.objects[key.GVR], key}, nil
}

type source struct {
	objects []map[string]any
	key     realtime.SourceKey
}

func (s source) Run(ctx context.Context, sink realtime.Sink) {
	sink.BeginReplace()
	for _, obj := range s.objects {
		u := &unstructured.Unstructured{Object: obj}
		if s.key.Namespace == "" || u.GetNamespace() == s.key.Namespace {
			sink.Upsert(u.DeepCopy())
		}
	}
	sink.EndReplace("1")
	sink.SetStatus(realtime.Status{State: realtime.StateLive})
	<-ctx.Done()
}

// The world as the engine's ClusterInfo.

func (w *world) Namespaced(_, gvr string) (namespaced, known bool) {
	k, ok := w.kinds[gvr]
	return k.Namespaced || !ok, ok || !w.known
}

func (w *world) Discovered(string, string) bool { return true }

func (w *world) ListAccess(string, string) realtime.ListAccess {
	return realtime.ListAccess{Known: true, ClusterWide: true}
}

func (w *world) OnChange(func(string)) func() { return func() {} }

// The world as ui.Kinds.

func (w *world) Resolve(group, kind string) (string, bool) {
	if group == "" {
		group = "core"
	}
	var found []string
	for gvr, k := range w.kinds {
		if g, err := resource.ParseGVR(gvr); err == nil && k.Kind == kind && (g.Group == group || g.Group == "" && group == "core") {
			found = append(found, gvr)
		}
	}
	slices.Sort(found)
	if len(found) == 0 {
		return "", false
	}
	return found[0], true
}

func (w *world) Served(gvr string) bool { _, ok := w.kinds[gvr]; return ok || !w.known }

func (w *world) ClusterScoped(gvr string) bool {
	k, ok := w.kinds[gvr]
	return ok && !k.Namespaced
}

// The world as the ui.Resolver of lookups.

func (w *world) Get(_ context.Context, ref ui.ObjectRef) (map[string]any, error) {
	if !w.Served(ref.GVR) {
		return nil, ui.ErrUnserved
	}
	return w.find(ref.GVR, ref.Namespace, ref.Name), nil
}

func (w *world) find(gvr, namespace, name string) map[string]any {
	for _, obj := range w.objects[gvr] {
		if u := (&unstructured.Unstructured{Object: obj}); u.GetName() == name && (u.GetNamespace() == namespace || u.GetNamespace() == "") {
			return obj
		}
	}
	return nil
}

func (w *world) List(ctx context.Context, q ui.ListQuery) (out []map[string]any, incomplete string, err error) {
	if !w.Served(q.GVR) {
		return nil, "", ui.ErrUnserved
	}
	selector, err := labels.Parse(q.LabelSelector)
	if err != nil {
		return nil, "", err
	}
	var sift *ui.Sift
	if q.Filter != nil {
		sift = q.Filter.Sift(ctx)
	}
	for _, obj := range w.objects[q.GVR] {
		u := &unstructured.Unstructured{Object: obj}
		if q.Namespace != "" && u.GetNamespace() != q.Namespace || !selector.Matches(labels.Set(u.GetLabels())) {
			continue
		}
		if q.OwnerUID != "" && !slices.ContainsFunc(u.GetOwnerReferences(), func(r metav1.OwnerReference) bool { return string(r.UID) == q.OwnerUID }) {
			continue
		}
		if sift != nil && !sift.Wants(obj) {
			continue
		}
		if len(out) == q.Max {
			return out, fmt.Sprintf("Only the first %d are shown", q.Max), nil
		}
		out = append(out, obj)
	}
	if sift != nil {
		incomplete = sift.Problem
	}
	return out, incomplete, nil
}

// bind reads what is not given of what the cluster has: lookups and views.
func (w *world) bind(ctx context.Context, t *ui.Template, b *ui.Bindings, perms ui.Permissions) {
	if w.known {
		b.Kinds = w
	}
	if w.absent {
		return
	}
	for name, r := range ui.ResolveSources(ctx, ui.Sources(ctx, t, b), w, perms) {
		if _, given := b.Data[name]; !given {
			if b.Data == nil {
				b.Data = map[string]ui.DataResult{}
			}
			b.Data[name] = r
		}
	}
	for name, v := range panel.CountOnce(ctx, w.engine.Views, w.engine.Columns, t, b) {
		if _, given := b.Views[name]; !given {
			if b.Views == nil {
				b.Views = map[string]ui.ViewSummary{}
			}
			b.Views[name] = v
		}
	}
}

// evaluate gives the panel for b, with the sizes of its tables where its words
// have them.
func (w *world) evaluate(ctx context.Context, t *ui.Template, dialog string, b *ui.Bindings) *ui.Result {
	r := evaluate(ctx, t, dialog, b)
	for k, table := range r.Tables {
		if _, given := b.Tables[k]; w.absent || given || !table.Total {
			continue
		}
		rows, err := w.rows(ctx, table.Query, nil)
		if err != nil {
			continue
		}
		if b.Tables == nil {
			b.Tables = map[string]ui.TableState{}
		}
		n := len(rows)
		b.Tables[k] = ui.TableState{Total: &n}
		r = nil
	}
	if r == nil {
		r = evaluate(ctx, t, dialog, b)
	}
	return r
}

// rows are those of a view table with that query, with their cells ids.
func (w *world) rows(ctx context.Context, query map[string]any, ids []string) ([]panel.OnceRow, error) {
	return panel.RowsOnce(ctx, w.engine.Views, w.engine.Columns, query, ids)
}

func evaluate(ctx context.Context, t *ui.Template, dialog string, b *ui.Bindings) *ui.Result {
	if dialog != "" {
		return ui.EvaluateDialog(ctx, t, dialog, b)
	}
	return ui.Evaluate(ctx, t, b)
}

func templateName(t *ui.Template) string { return strings.Join([]string{t.Slot, t.ID}, "/") }
