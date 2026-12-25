package author

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"github.com/Vilsol/klados/internal/celenv"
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
	w := &world{objects: map[string][]map[string]any{}, kinds: maps.Clone(builtinKinds()), known: len(kinds) > 0}
	maps.Copy(w.kinds, kinds)
	for i, obj := range objects {
		u := &unstructured.Unstructured{Object: obj}
		if u.GetKind() == "" || u.GetAPIVersion() == "" || u.GetName() == "" {
			return nil, fmt.Errorf("object %d has no apiVersion, kind or metadata.name", i+1)
		}
		gvr := gvrIn(w.kinds, obj)
		if _, ok := w.kinds[gvr]; !ok {
			w.kinds[gvr] = kindOf{u.GetKind(), u.GetNamespace() != ""}
		}
		w.objects[gvr] = append(w.objects[gvr], identified(gvr, obj))
	}
	w.engine = engine.New(ctx, engine.Config{Info: w, Sources: w.source, Descriptor: func(gvr string) *resource.Descriptor { return nil }})
	return w, nil
}

var builtinKinds = sync.OnceValue(func() map[string]kindOf {
	out := map[string]kindOf{}
	for _, d := range resource.BuiltinDescriptors() {
		out[d.GVR()] = kindOf{d.Kind, !d.ClusterScoped}
	}
	return out
})

// gvrOf is the GVR of an object, by what klados knows of kinds; of others it takes
// the usual plural.
func gvrOf(o map[string]any) string { return gvrIn(builtinKinds(), o) }

func gvrIn(kinds map[string]kindOf, o map[string]any) string {
	u := unstructured.Unstructured{Object: o}
	gvk := u.GroupVersionKind()
	if gvr, ok := resolve(kinds, gvk.Group, gvk.Kind); ok {
		if g, err := resource.ParseGVR(gvr); err == nil && g.Version == gvk.Version {
			return gvr
		}
	}
	plural, _ := meta.UnsafeGuessKindToResource(gvk)
	return cmp.Or(plural.Group, "core") + "." + plural.Version + "." + plural.Resource
}

// identified is o with a uid, by which the engine tells objects apart.
func identified(gvr string, o map[string]any) map[string]any {
	u := &unstructured.Unstructured{Object: o}
	if u.GetUID() != "" {
		return o
	}
	u = u.DeepCopy()
	u.SetUID(types.UID(gvr + "/" + u.GetNamespace() + "/" + u.GetName()))
	return u.Object
}

func (w *world) close() { w.engine.Close() }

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
	gvr, ok := resolve(w.kinds, group, kind)
	if !ok && !w.known && group != "" {
		// It may be there, in a version that nothing says here.
		plural, _ := meta.UnsafeGuessKindToResource(schema.GroupVersionKind{Group: group, Version: "v1", Kind: kind})
		return plural.Group + "." + plural.Version + "." + plural.Resource, true
	}
	return gvr, ok
}

func resolve(kinds map[string]kindOf, group, kind string) (string, bool) {
	var found []string
	for gvr, k := range kinds {
		if k.Kind == kind && strings.HasPrefix(gvr, cmp.Or(group, "core")+".v") {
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

func (w *world) Kind(gvr string) string { return w.kinds[gvr].Kind }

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

func (w *world) Health(_ context.Context, ref ui.ObjectRef, _ int) (*ui.Health, error) {
	if !w.Served(ref.GVR) {
		return nil, ui.ErrUnserved
	}
	obj := w.find(ref.GVR, ref.Namespace, ref.Name)
	if obj == nil {
		return &ui.Health{Level: ui.Missing, Reason: "Does not exist"}, nil
	}
	level, reason := celenv.Health(obj["status"])
	if level == "" {
		return nil, nil
	}
	return &ui.Health{Level: level, Reason: reason}, nil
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
	// What follows references has to find the kinds of the objects by name. Links
	// are drawn as they are written while nobody says what the cluster serves.
	if w.known || slices.ContainsFunc(t.Uses, func(u ui.Use) bool { return u.GVR == ui.AnyKind }) {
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
func (w *world) evaluate(ctx context.Context, t *ui.Template, dialog string, b *ui.Bindings, perms ui.Permissions, loading bool) *ui.Result {
	evaluate := func(ctx context.Context, t *ui.Template, dialog string, b *ui.Bindings) *ui.Result {
		if w.absent || loading {
			return evaluate(ctx, t, dialog, b)
		}
		return ui.WithReads(ctx, b, w, perms, func() *ui.Result { return evaluate(ctx, t, dialog, b) })
	}
	r := evaluate(ctx, t, dialog, b)
	for k, table := range r.Tables {
		if w.absent || loading || !table.Total || b.Tables[k].Total != nil {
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
		state := b.Tables[k]
		state.Total = &n
		b.Tables[k] = state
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
