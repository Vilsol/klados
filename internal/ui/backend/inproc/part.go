package inproc

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"

	"github.com/Vilsol/klados/internal/celenv"
	"github.com/Vilsol/klados/internal/plugin/ui"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

func (b *Backend) ReadPart(ctx context.Context, ref realtime.ObjectRef, path string, fn func(backend.Part, error)) {
	read(ctx, b, ref.Context, func(ctx context.Context, id string) (backend.Part, error) {
		obj, err := b.resource.For(ctx).GetResourceRaw(id, ref.GVR, ref.Namespace, ref.Name)
		if err != nil {
			return backend.Part{}, err
		}
		data, err := json.Marshal(obj)
		if err != nil {
			return backend.Part{}, err
		}
		return PartOf(data, ref.GVR, path)
	}, fn)
}

const hidden = "(hidden)"

// PartOf is what is at a path of an object, which is JSON.
func PartOf(object []byte, gvr, path string) (backend.Part, error) {
	var obj map[string]any
	if err := json.Unmarshal(object, &obj); err != nil {
		return backend.Part{}, err
	}
	meta, _ := obj["metadata"].(map[string]any)
	delete(meta, "managedFields")
	part := backend.Part{Hidden: gvr == "core.v1.secrets"}
	if part.Hidden {
		// kubectl apply keeps the values in the annotation, too.
		annotations, _ := meta["annotations"].(map[string]any)
		delete(annotations, corev1.LastAppliedConfigAnnotation)
		for _, field := range []string{"data", "stringData"} {
			values, _ := obj[field].(map[string]any)
			for key := range values {
				values[key] = hidden
			}
		}
	}
	at, found, err := celenv.Dig(obj, path)
	if err != nil || !found || at == nil {
		return part, err
	}
	part.Found = true
	text, isText := at.(string)
	switch {
	case !isText:
		part.Language = "yaml"
		if text, err = yamledit.Encode(at); err != nil {
			return backend.Part{}, err
		}
	case gvr == "core.v1.configmaps" && strings.HasPrefix(strings.TrimPrefix(path, "."), "binaryData"):
		part.Language, part.Text = "base64", text // whole, or it could not be decoded
		return part, nil
	default:
		part.Language = "text"
	}
	if n := ui.MaxCodeBytes; len(text) > n {
		for ; !utf8.RuneStart(text[n]); n-- {
		}
		text, part.Truncated = text[:n], true
	}
	part.Text = text
	return part, nil
}
