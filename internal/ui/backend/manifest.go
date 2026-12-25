package backend

import (
	"errors"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/services"
	"github.com/Vilsol/klados/internal/ui/yamledit"
)

// What a Backend over the services of this process does for a manifest.Draft.

// KindsOf is WatchKinds for what was discovered.
func KindsOf(found []cluster.APIResource) (out []Kind) {
	for _, r := range found {
		out = append(out, Kind{GVR: r.GVR, Kind: r.Kind, Namespaced: r.Namespaced, Unlisted: r.Unlisted})
	}
	return out
}

// NamespacesOf is WatchNamespaces for a view of them.
func NamespacesOf(view realtime.View) Namespaces {
	// The status first: a view that is live has all its rows.
	out := Namespaces{Status: view.Status()}
	keys, _, _ := view.Keys(0, 0)
	for _, k := range keys {
		out.Names = append(out.Names, k.Name)
	}
	slices.Sort(out.Names)
	return out
}

// FindKinds is Backend.FindKinds.
func FindKinds(s *services.ResourceService, id string, names []KindName) (map[KindName]Found, error) {
	out := map[KindName]Found{}
	for _, name := range names {
		gvr, namespaced, err := s.FindKind(id, name.APIVersion, name.Kind)
		if _, down := cluster.Unavailable(err); down {
			return nil, err
		}
		out[name] = Found{Kind: Kind{GVR: gvr, Kind: name.Kind, Namespaced: namespaced}, Err: err}
	}
	return out, nil
}

// TryManifest is Backend.Try.
func TryManifest(s *services.ResourceService, id string, m Manifest) (Trial, error) {
	var t services.Trial
	var err error
	if m.Create {
		t.Result, err = s.TryCreate(id, m.GVR, m.namespace(), runtime.DeepCopyJSON(m.Object))
	} else {
		t, err = s.TryApply(id, m.GVR, runtime.DeepCopyJSON(m.Object))
		if _, untried := errors.AsType[*services.UntriedError](err); (err == nil || untried) && t.Live == nil && len(m.Left) > 0 {
			err = services.ErrGone
		}
	}
	is := kept(t.Live)
	if untried, no := errors.AsType[*services.UntriedError](err); no {
		sent, err := yamledit.Whole(m.Object)
		return Trial{Untried: untried.Why, Exists: t.Live != nil, Lines: sent, Kept: is}, err
	}
	if err != nil {
		return Trial{}, err
	}
	before, err := settings(t.Live)
	if err != nil {
		return Trial{}, err
	}
	after, err := settings(t.Result)
	return Trial{Exists: t.Live != nil, Lines: yamledit.Compare(before, after, false), Conflicts: t.Conflicts, Ticket: t.Ticket, Kept: is}, err
}

// SendManifest is Backend.Send.
func SendManifest(s *services.ResourceService, id string, m Manifest, ticket string) (Kept, error) {
	var stored map[string]any
	var err error
	if m.Create {
		stored, err = s.CreateResource(id, m.GVR, m.namespace(), runtime.DeepCopyJSON(m.Object))
	} else {
		stored, err = s.ApplyObject(id, m.GVR, runtime.DeepCopyJSON(m.Object), services.ManifestAnswer{Ticket: ticket, Left: m.Left})
	}
	return kept(stored), err
}

// settings is the YAML of an object without what the cluster writes in it.
func settings(obj map[string]any) (string, error) {
	if obj == nil {
		return "", nil
	}
	return yamledit.Encode(services.Settings(obj))
}

func (m Manifest) namespace() string {
	return (&unstructured.Unstructured{Object: m.Object}).GetNamespace()
}

func kept(obj map[string]any) Kept {
	u := unstructured.Unstructured{Object: obj}
	return Kept{Name: u.GetName(), UID: string(u.GetUID()), ResourceVersion: u.GetResourceVersion()}
}
