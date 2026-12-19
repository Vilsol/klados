package server

import (
	"context"
	"fmt"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/services"
)

// Context references reach the server as context ids; a context name is no
// reference. They are checked at the boundary, so the services work in ids
// of loaded or connected contexts: every unary RPC whose request has a
// top-level string field "context" by contextInterceptor, the paths that
// carry a context elsewhere (the volume browser's spawn request, bulk
// actions, log downloads) by their handlers. Views and object watches of an
// unknown context answer unsupported. An empty context passes as it is (it
// means none, or all, to the services that accept it).

// stateProcedures read or write a context's stored state, which exists for
// contexts that are not loaded too: they also accept a remembered id and a
// held name (services.AppService.StateContextID).
var stateProcedures = map[string]bool{
	kladosv1connect.AppServiceSetLastActiveContextProcedure:           true,
	kladosv1connect.ClusterServiceSwitchNamespaceProcedure:            true,
	kladosv1connect.ClusterServiceGetActiveNamespaceProcedure:         true,
	kladosv1connect.ConfigServiceGetResolvedPrefsProcedure:            true,
	kladosv1connect.ConfigServiceGetClusterPrefsProcedure:             true,
	kladosv1connect.ConfigServiceSetClusterPrefsProcedure:             true,
	kladosv1connect.ConfigServiceUpdateClusterSettingsProcedure:       true,
	kladosv1connect.ConfigServiceDeleteClusterPrefsProcedure:          true,
	kladosv1connect.ConfigServiceSetClusterSavedFiltersProcedure:      true,
	kladosv1connect.MetricsServiceSetPrometheusEndpointProcedure:      true,
	kladosv1connect.PortForwardServiceListForwardsProcedure:           true,
	kladosv1connect.PortForwardServiceListSavedPortForwardsProcedure:  true,
	kladosv1connect.PortForwardServiceSavePortForwardProcedure:        true,
	kladosv1connect.PortForwardServiceRemoveSavedPortForwardProcedure: true,
	kladosv1connect.PortForwardServiceSetPortForwardEnabledProcedure:  true,
	kladosv1connect.PortForwardServiceConnectSavedForwardProcedure:    true,
}

// contextIDs resolves a context reference to an id; false for one no loaded
// or connected context has. Nil resolves nothing (references pass as they
// are).
type contextIDs func(ref string) (string, bool)

func (f contextIDs) resolve(ref string) (string, bool) {
	if f == nil || ref == "" {
		return ref, true
	}
	return f(ref)
}

// orRef is the id ref resolves to, else ref itself.
func (f contextIDs) orRef(ref string) string {
	if id, ok := f.resolve(ref); ok {
		return id
	}
	return ref
}

func contextNotLoaded(ref string) string {
	return fmt.Sprintf("context %q is not loaded", ref)
}

func contextNotFound(ref string) error {
	return connect.NewError(connect.CodeNotFound, contextNotLoaded(ref))
}

// contextInterceptor resolves the "context" field of unary requests, by
// stateProcedures' rule for those, and answers an unknown reference with
// CodeNotFound before the handler runs. A cluster write (writeAction) to a
// read-only context is answered with CodePermissionDenied, naming the
// cluster by its display name.
func contextInterceptor(app *services.AppService) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			field := contextField(spec)
			if field == nil {
				return next(ctx, spec, stream)
			}
			resolve := contextIDs(app.ContextID)
			if stateProcedures[spec.Procedure] {
				resolve = app.StateContextID
			}
			cs := contextStream{ServerStream: stream, field: field, resolve: resolve}
			if action := writeAction(spec.Procedure); action != "" {
				cs.writable = func(id string) error { return app.CheckWritable(id, action) }
			}
			return next(ctx, spec, cs)
		}
	}
}

// contextField is the request's top-level string field "context" of a unary
// method, else nil.
func contextField(spec connect.Spec) protoreflect.FieldDescriptor {
	md, ok := spec.Schema.(protoreflect.MethodDescriptor)
	if !ok || spec.StreamType != connect.StreamTypeUnary {
		return nil
	}
	fd := md.Input().Fields().ByName("context")
	if fd == nil || fd.Kind() != protoreflect.StringKind || fd.IsList() {
		return nil
	}
	return fd
}

type contextStream struct {
	connect.ServerStream
	field   protoreflect.FieldDescriptor
	resolve contextIDs
	// writable refuses a write to a read-only context; nil for a safe RPC.
	writable func(id string) error
}

func (s contextStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	m, ok := msg.(proto.Message)
	if !ok {
		return nil
	}
	r := m.ProtoReflect()
	ref := r.Get(s.field).String()
	id, ok := s.resolve.resolve(ref)
	if !ok {
		return contextNotFound(ref)
	}
	r.Set(s.field, protoreflect.ValueOfString(id))
	if s.writable != nil {
		if err := s.writable(id); err != nil {
			return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
		}
	}
	return nil
}
