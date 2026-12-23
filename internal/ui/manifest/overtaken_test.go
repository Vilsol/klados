package manifest

import (
	"context"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// byHand answers when the test says so.
type byHand struct {
	backend.Backend
	templates func([]resource.Template, error)
	schemas   []func(map[string]any, error)
}

func (b *byHand) WatchKinds(_ context.Context, _ cluster.ContextID, fn func([]backend.Kind)) {
	fn([]backend.Kind{{GVR: "core.v1.pods", Kind: "Pod", Namespaced: true}})
}

func (b *byHand) WatchNamespaces(context.Context, cluster.ContextID, func(backend.Namespaces)) {}

func (b *byHand) Templates(_ context.Context, _ cluster.ContextID, _ backend.Kind, fn func([]resource.Template, error)) {
	b.templates = fn
}

func (b *byHand) Schema(_ context.Context, _ cluster.ContextID, _ backend.Kind, fn func(map[string]any, error)) {
	b.schemas = append(b.schemas, fn)
}

func open(t *testing.T) (*byHand, *Draft) {
	b := &byHand{}
	return b, Open(t.Context(), Options{Backend: b, Create: true, Kind: backend.Kind{GVR: "core.v1.pods", Kind: "Pod"}, Changed: func() {}, Recheck: func() {}})
}

func TestCreate_TemplatesThatComeLateReplaceNothingTyped(t *testing.T) {
	late := []resource.Template{{Name: "Basic Pod", Content: "kind: Pod\n"}}
	b, d := open(t)
	b.templates(late, nil)
	testza.AssertEqual(t, "kind: Pod\n", d.text())

	b, d = open(t)
	d.Session.Doc.Type("mine: 1\n")
	b.templates(late, nil)
	testza.AssertEqual(t, "mine: 1\n", d.text())
	testza.AssertEqual(t, -1, d.Template)
	d.Use(0)
	testza.AssertEqual(t, "kind: Pod\n", d.text())
}

func TestSchema_IsAskedForAgainAfterAnOutage(t *testing.T) {
	b, d := open(t)
	d.schemaOf("v1", "Pod")
	d.schemaOf("v1", "Pod")
	testza.AssertLen(t, b.schemas, 1)
	b.schemas[0](nil, errors.New("unreachable"))
	d.schemaOf("v1", "Pod")
	testza.AssertLen(t, b.schemas, 2)
}
