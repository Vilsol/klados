package inproc

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

func (b *Backend) ReadDrift(ctx context.Context, ref realtime.ObjectRef, fn func(backend.Drift, error)) {
	read(ctx, b, ref.Context, func(ctx context.Context, id string) (backend.Drift, error) {
		obj, err := b.resource.For(ctx).GetResourceRaw(id, ref.GVR, ref.Namespace, ref.Name)
		if err != nil {
			return backend.Drift{}, err
		}
		u := unstructured.Unstructured{Object: obj}
		out := backend.Drift{UID: string(u.GetUID()), ResourceVersion: u.GetResourceVersion()}
		applied, now, unset := yamledit.Drift(obj, false)
		if applied == nil {
			return out, nil
		}
		_, all, _ := yamledit.Drift(obj, true)
		var errs [3]error
		out.Applied, errs[0] = yamledit.Encode(applied)
		out.Now, errs[1] = yamledit.Encode(now)
		out.All, errs[2] = yamledit.Encode(all)
		out.Unset = unset
		return out, errors.Join(errs[:]...)
	}, fn)
}
