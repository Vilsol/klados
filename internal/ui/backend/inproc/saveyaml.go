package inproc

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

func (b *Backend) SaveYAML(ctx context.Context, ref realtime.ObjectRef, base backend.YAML, text string, managedFields bool, fn func(backend.YAML, error)) {
	type answer struct {
		saved backend.YAML
		err   error
	}
	once(ctx, b, func(ctx context.Context) answer {
		obj, err := toSave(ref, base, text)
		if err != nil {
			return answer{err: err}
		}
		if obj, err = b.resource.For(ctx).UpdateResourceRaw(ref.Context, ref.GVR, ref.Namespace, obj); err != nil {
			return answer{err: yamledit.Locate(text, err)}
		}
		saved, err := toYAML(obj, managedFields)
		return answer{saved, err}
	}, func(a answer) { fn(a.saved, a.err) })
}

// toSave is the object that text describes, as the version that base is. It is
// the object of ref, or an error.
func toSave(ref realtime.ObjectRef, base backend.YAML, text string) (map[string]any, error) {
	obj, err := yamledit.Parse(text)
	if err != nil {
		return nil, err
	}
	for field, want := range map[string]string{"name": ref.Name, "namespace": ref.Namespace} {
		if is, _, _ := unstructured.NestedFieldNoCopy(obj, "metadata", field); is != want && (is != nil || field == "name") {
			path := "metadata." + field
			return nil, &yamledit.Error{Line: yamledit.LineOf(text, path), Text: fmt.Sprintf("%s has to stay %q: with another one this is another object", path, want)}
		}
	}
	return obj, unstructured.SetNestedField(obj, base.ResourceVersion, "metadata", "resourceVersion")
}
