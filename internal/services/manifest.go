package services

import (
	"strings"

	errors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
)

// Trial is what applying an object would do.
type Trial struct {
	// Live is the object as it is, nil if there is none.
	Live map[string]any
	// Result is what it would be, with the Conflicts taken over.
	Result map[string]any
	// Conflicts are the fields to be changed that others manage.
	Conflicts []FieldConflict
}

// FieldConflict is a field, as "spec.replicas", and who manages it.
type FieldConflict struct{ Field, Manager string }

// TryApply asks the cluster what ApplyObject would do, which changes nothing. An
// *UntriedError comes with what there is.
func (s *ResourceService) TryApply(contextName, gvr string, obj map[string]any) (Trial, error) {
	ctx := cluster.DryRuns(s.ctx)
	var t Trial
	namespace, name := namesOf(obj)
	live, err := s.engine.GetRaw(ctx, contextName, gvr, namespace, name)
	if err != nil && !errors.IsNotFound(err) {
		return t, err
	}
	t.Live = live
	if err := s.canTry(contextName, gvr); err != nil {
		return t, err
	}
	try := func(force bool) error {
		t.Result, err = s.engine.ServerSideApply(ctx, contextName, gvr, obj, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}, Force: &force})
		return err
	}
	err = try(false)
	if t.Conflicts = conflictsOf(err); len(t.Conflicts) > 0 {
		err = try(true)
	}
	return t, err
}

// ApplyObject applies one object, on the server side as ApplyManifest does, and
// returns it as it is then. Without force it is refused if it would change
// fields that others manage.
func (s *ResourceService) ApplyObject(contextName, gvr string, obj map[string]any, force bool) (map[string]any, error) {
	return writeObject(s, contextName, applyingManifest, func(s *ResourceService, id string) (map[string]any, error) {
		return s.engine.ServerSideApply(s.ctx, id, gvr, obj, metav1.PatchOptions{Force: &force})
	})
}

// TryCreate asks the cluster what CreateResource would make, which makes
// nothing. A field that the kind does not have is an error; so is a kind that
// cannot be tried, an *UntriedError.
func (s *ResourceService) TryCreate(contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	if err := s.canTry(contextName, gvr); err != nil {
		return nil, err
	}
	return s.engine.TryCreate(cluster.DryRuns(s.ctx), contextName, gvr, s.sanitizeNamespace(contextName, gvr, namespace), obj)
}

// canTry refuses a trial that might write, with an *UntriedError.
func (s *ResourceService) canTry(contextName, gvr string) error {
	kind, err := resource.ParseGVR(gvr)
	if err != nil {
		return err
	}
	return s.appService.keepsDryRuns(s.ctx, contextName, kind)
}

func namesOf(obj map[string]any) (namespace, name string) {
	namespace, _, _ = nestedString(obj, "metadata", "namespace")
	name, _, _ = nestedString(obj, "metadata", "name")
	return namespace, name
}

func conflictsOf(err error) []FieldConflict {
	status, ok := err.(errors.APIStatus)
	if !ok || !errors.IsConflict(err) || status.Status().Details == nil {
		return nil
	}
	var out []FieldConflict
	for _, c := range status.Status().Details.Causes {
		if c.Type == metav1.CauseTypeFieldManagerConflict {
			who := c.Message // conflict with "kubectl" with subresource "scale" using apps/v1
			if parts := strings.Split(c.Message, `"`); len(parts) >= 3 {
				who = parts[1]
			}
			out = append(out, FieldConflict{strings.TrimPrefix(c.Field, "."), who})
		}
	}
	return out
}
