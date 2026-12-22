package yamledit

import (
	"errors"
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

func TestLocate(t *testing.T) {
	root := field.NewPath
	kind := schema.GroupKind{Group: "apps", Kind: "Deployment"}
	err := apierrors.NewInvalid(kind, "web", field.ErrorList{
		field.Invalid(root("spec", "replicas"), -1, "must not be negative"),
		field.Required(root("spec", "template", "spec", "containers").Index(0).Child("ports").Index(1), ""),
		field.Invalid(root("metadata", "labels").Key("app"), "?", "no label"),
		field.Required(root("roleRef"), ""),
	})
	refused, is := errors.AsType[*Refused](Locate(object, fmt.Errorf("updating it: %w", err)))
	testza.AssertTrue(t, is)
	var lines []int
	for _, at := range refused.At {
		lines = append(lines, at.Line)
	}
	testza.AssertEqual(t, []int{10, 14, 6, 0}, lines)
	testza.AssertContains(t, refused.At[0].Text, "spec.replicas: ")
	testza.AssertContains(t, refused.At[0].Text, "must not be negative")
	testza.AssertTrue(t, apierrors.IsInvalid(refused), "it is still that error")

	wrong := apierrors.NewBadRequest(`Deployment in version "v1" cannot be handled as a Deployment: json: cannot unmarshal string into Go struct field Container.spec.template.spec.containers.image of type int32`)
	refused, is = errors.AsType[*Refused](Locate(object, wrong))
	testza.AssertTrue(t, is)
	testza.AssertEqual(t, []Error{{14, "spec.template.spec.containers.image: cannot unmarshal string into int32"}}, refused.At)

	for _, other := range []error{
		errors.New("no answer"),
		apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "web", errors.New("exceeded quota: mem")),
	} {
		testza.AssertTrue(t, Locate(object, other) == other)
	}
}
