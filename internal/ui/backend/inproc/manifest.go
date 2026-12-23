package inproc

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

func (b *Backend) Try(ctx context.Context, id cluster.ContextID, m backend.Manifest, fn func(backend.Trial, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) (backend.Trial, error) {
		var t services.Trial
		var err error
		if s := b.resource.For(ctx); m.Create {
			t.Result, err = s.TryCreate(id, m.GVR, namespaceOf(m), runtime.DeepCopyJSON(m.Object))
		} else {
			t, err = s.TryApply(id, m.GVR, runtime.DeepCopyJSON(m.Object))
		}
		is := kept(t.Live)
		if untried, no := errors.AsType[*services.UntriedError](err); no {
			sent, err := yamledit.Whole(m.Object)
			return backend.Trial{Untried: untried.Why, Exists: t.Live != nil, Lines: sent, Kept: is}, err
		}
		if err != nil {
			return backend.Trial{}, err
		}
		before, err := settings(t.Live)
		if err != nil {
			return backend.Trial{}, err
		}
		after, err := settings(t.Result)
		return backend.Trial{Exists: t.Live != nil, Lines: yamledit.Compare(before, after, false), Conflicts: t.Conflicts, Kept: is}, err
	}, fn)
}

// settings is the YAML of an object without what the cluster writes in it.
func settings(obj map[string]any) (string, error) {
	if obj == nil {
		return "", nil
	}
	u := unstructured.Unstructured{Object: obj}
	delete(u.Object, "status")
	for _, field := range []string{"managedFields", "resourceVersion", "uid", "generation", "creationTimestamp"} {
		unstructured.RemoveNestedField(u.Object, "metadata", field)
	}
	return yamledit.Encode(u.Object)
}

func namespaceOf(m backend.Manifest) string {
	return (&unstructured.Unstructured{Object: m.Object}).GetNamespace()
}

func kept(obj map[string]any) backend.Kept {
	u := unstructured.Unstructured{Object: obj}
	return backend.Kept{Name: u.GetName(), UID: string(u.GetUID()), ResourceVersion: u.GetResourceVersion()}
}

func (b *Backend) Send(ctx context.Context, id cluster.ContextID, m backend.Manifest, force bool, fn func(backend.Kept, error)) {
	type answer struct {
		kept backend.Kept
		err  error
	}
	once(ctx, b, func(ctx context.Context) answer {
		var stored map[string]any
		var err error
		if s := b.resource.For(ctx); m.Create {
			stored, err = s.CreateResource(string(id), m.GVR, namespaceOf(m), runtime.DeepCopyJSON(m.Object))
		} else {
			stored, err = s.ApplyObject(string(id), m.GVR, runtime.DeepCopyJSON(m.Object), force)
		}
		return answer{kept(stored), err}
	}, func(a answer) { fn(a.kept, a.err) })
}

func (b *Backend) Templates(ctx context.Context, id cluster.ContextID, kind backend.Kind, fn func([]resource.Template, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) ([]resource.Template, error) {
		return b.resource.For(ctx).GetTemplates(id, kind.GVR)
	}, fn)
}

func (b *Backend) Schema(ctx context.Context, id cluster.ContextID, kind backend.Kind, fn func(map[string]any, error)) {
	read(ctx, b, string(id), func(ctx context.Context, id string) (map[string]any, error) {
		return b.schema.For(ctx).GetSchema(id, kind.GVR, kind.Kind)
	}, fn)
}
