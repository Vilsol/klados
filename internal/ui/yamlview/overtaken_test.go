package yamlview

import (
	"context"
	"errors"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/realtime"
	"github.com/Vilsol/klados/internal/ui/backend"
)

// byHand answers when the test says so.
type byHand struct {
	backend.Backend
	watch func(backend.Object)
	reads []func(error)
	// schemas are the ones asked for.
	schemas []func(error)
}

func (b *byHand) Schema(_ context.Context, _ cluster.ContextID, _ backend.Kind, fn func(map[string]any, error)) {
	b.schemas = append(b.schemas, func(err error) { fn(nil, err) })
}

func (b *byHand) ReadDrift(_ context.Context, _ realtime.ObjectRef, fn func(backend.Drift, error)) {
	b.reads = append(b.reads, func(err error) { fn(backend.Drift{UID: "u1", ResourceVersion: "7"}, err) })
}

func (b *byHand) ReadYAML(_ context.Context, _ realtime.ObjectRef, _ bool, fn func(backend.YAML, error)) {
	b.reads = append(b.reads, func(err error) { fn(backend.YAML{Text: "a: 1\n", ResourceVersion: "7"}, err) })
}

func (b *byHand) WatchObject(_ context.Context, _ realtime.ObjectRef, fn func(backend.Object)) {
	b.watch = fn
}

func (b *byHand) WatchContexts(context.Context, func([]cluster.KubeContext)) {}

// A click connects a cluster and opens an object in it, in no order: the first
// read may fail for want of a connection after the watch has the object.
func TestAReadThatCameTooEarlyIsRepeated(t *testing.T) {
	early := errors.New(`not connected to "prod"`)
	for name, open := range map[string]func(backend.Backend) func() Body{
		"drift": func(b backend.Backend) func() Body {
			return OpenDrift(t.Context(), b, realtime.ObjectRef{}, func() {}).Body
		},
		"yaml": func(b backend.Backend) func() Body {
			return Open(t.Context(), b, realtime.ObjectRef{}, Options{Changed: func() {}}).Body
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := &byHand{}
			body := open(b)
			b.watch(backend.Object{Status: realtime.Status{}})
			b.watch(backend.Object{Record: &realtime.Record{UID: "u1", ResourceVersion: "7"}, Status: realtime.Status{State: realtime.StateLive}})
			b.reads[0](early)
			testza.AssertLen(t, b.reads, 2)
			testza.AssertEqual(t, Loading, body())
			b.reads[1](nil)
			testza.AssertEqual(t, Text, body())
			testza.AssertLen(t, b.reads, 2)

			b = &byHand{}
			body = open(b)
			b.watch(backend.Object{Record: &realtime.Record{UID: "u1", ResourceVersion: "7"}, Status: realtime.Status{State: realtime.StateLive}})
			b.reads[0](early)
			b.reads[1](early)
			testza.AssertLen(t, b.reads, 2, "once, and not for ever")
			testza.AssertEqual(t, Failed, body())
		})
	}
}

func TestTheSchemaIsAskedForAgainAfterAnOutage(t *testing.T) {
	b := &byHand{}
	v := Open(t.Context(), b, realtime.ObjectRef{}, Options{Kind: "Pod", Changed: func() {}, Recheck: func() {}})
	v.wantSchema()
	v.wantSchema()
	testza.AssertLen(t, b.schemas, 1)
	b.schemas[0](errors.New("unreachable"))
	v.wantSchema()
	testza.AssertLen(t, b.schemas, 2)
}
