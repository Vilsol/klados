package manifest

import (
	"context"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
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

// elsewhere is a cluster whose place in the kubeconfig another one can take.
type elsewhere struct {
	byHand
	server string
	sent   []func(backend.Kept, error)
}

func (b *elsewhere) Server(cluster.ContextID) string { return b.server }

func (b *elsewhere) WatchNamespaces(_ context.Context, _ cluster.ContextID, fn func(backend.Namespaces)) {
	fn(backend.Namespaces{Names: []string{"shop"}, Status: realtime.Status{State: realtime.StateLive}})
}

func (b *elsewhere) Try(_ context.Context, _ cluster.ContextID, _ backend.Manifest, fn func(backend.Trial, error)) {
	fn(backend.Trial{}, nil)
}

func (b *elsewhere) Send(_ context.Context, _ cluster.ContextID, _ backend.Manifest, _ string, fn func(backend.Kept, error)) {
	b.sent = append(b.sent, fn)
}

func TestSend_StopsWhenTheContextIsAnotherCluster(t *testing.T) {
	b, posted := &elsewhere{server: "https://old"}, make(chan func(), 8)
	d := Open(t.Context(), Options{
		Backend: b, Post: func(fn func()) { posted <- fn }, Window: t.Context(), Cluster: "prod", Namespace: "shop",
		Changed: func() {}, Recheck: func() {}, Locked: func() string { return "" },
	})
	d.Put("{apiVersion: v1, kind: Pod, metadata: {name: one}}\n---\n{apiVersion: v1, kind: Pod, metadata: {name: two}}\n")
	d.Check()
	(<-posted)()
	testza.AssertEqual(t, Asking, d.Stage)
	d.Send()
	testza.AssertLen(t, b.sent, 1)
	b.server = "https://new"
	b.sent[0](backend.Kept{Name: "one"}, nil)
	testza.AssertLen(t, b.sent, 1)
	testza.AssertEqual(t, Done, d.Stage)
	testza.AssertEqual(t, "1 created, 1 not sent", d.Summary())
	testza.AssertContains(t, d.Items[0].Says(), "another address")
}
