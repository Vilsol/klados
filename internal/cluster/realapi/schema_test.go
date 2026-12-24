//go:build realapi && linux

package realapi_test

import (
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/cluster/realapi"
)

// specOf are the names of the fields of a kind's spec.
func (a *app) specOf(gvr, kind string) []string {
	a.t.Helper()
	schema, err := a.Schema.GetSchema(a.id, gvr, kind)
	if apierrors.IsNotFound(err) || err != nil && strings.Contains(err.Error(), "no schema") {
		return nil // the API server takes a moment to publish that of a new kind
	}
	must(a.t, err)
	spec, _, err := unstructured.NestedMap(schema, "properties", "spec")
	must(a.t, err)
	if ref, ok := spec["$ref"].(string); ok {
		spec, _, err = unstructured.NestedMap(schema, "definitions", strings.TrimPrefix(ref, "#/definitions/"))
		must(a.t, err)
	}
	fields, _, err := unstructured.NestedMap(spec, "properties")
	must(a.t, err)
	var out []string
	for name := range fields {
		out = append(out, name)
	}
	return out
}

// The schema of a custom kind changes under the same version of the API server,
// when its operator is upgraded.
func TestSchemaFollowsItsKind(t *testing.T) {
	a := connected(t, realapi.Admin)
	testza.AssertContains(t, a.specOf("apps.v1.deployments", "Deployment"), "minReadySeconds")

	gadgets := strings.NewReplacer("widget", "gadget", "Widget", "Gadget").Replace(widgets)
	crds := a.dyn.Resource(parse(t, "apiextensions.k8s.io.v1.customresourcedefinitions"))
	made := a.put("apiextensions.k8s.io.v1.customresourcedefinitions", "", gadgets)
	const gvr = "shop.example.com.v1.gadgets"
	a.eventually("the schema", func() bool { return len(a.specOf(gvr, "Gadget")) == 2 })

	made = a.get("apiextensions.k8s.io.v1.customresourcedefinitions", "", made.GetName())
	versions, _, _ := unstructured.NestedSlice(made.Object, "spec", "versions")
	must(t, unstructured.SetNestedMap(versions[0].(map[string]any), map[string]any{"type": "string"}, "schema", "openAPIV3Schema", "properties", "spec", "properties", "size"))
	must(t, unstructured.SetNestedSlice(made.Object, versions, "spec", "versions"))
	_, err := crds.Update(a.ctx, made, metav1.UpdateOptions{})
	must(t, err)
	a.eventually("the new field", func() bool { return len(a.specOf(gvr, "Gadget")) == 3 })
}
