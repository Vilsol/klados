package celenv

import (
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
)

// controllerRef(metadata) is the owner reference with controller: true as
// {apiVersion, kind, name, uid}, or null.
func controllerRef(v ref.Val) ref.Val {
	meta, ok := asMap(v)
	if !ok {
		return types.NullValue
	}
	refs, _ := meta["ownerReferences"].([]any)
	for _, r := range refs {
		owner, ok := r.(map[string]any)
		if !ok || owner["controller"] != true {
			continue
		}
		out := make(map[string]any, 4)
		for _, k := range []string{"apiVersion", "kind", "name", "uid"} {
			if s, ok := owner[k].(string); ok {
				out[k] = s
			}
		}
		return types.DefaultTypeAdapter.NativeToValue(out)
	}
	return types.NullValue
}
