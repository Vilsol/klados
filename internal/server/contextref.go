package server

import (
	"fmt"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
)

// Context references reach the server as context ids; a context name is no
// reference. They are checked at the boundary, so the services work in ids
// of loaded or connected contexts: every unary RPC whose request has a
// top-level string field "context" by clusterInterceptor, the paths that
// carry a context elsewhere (the volume browser's spawn request, bulk
// actions, log downloads) by their handlers. Views and object watches of an
// unknown context answer unsupported. An empty context passes as it is (it
// means none, or all, to the services that accept it).

// stateProcedures read or write a context's stored state, which exists for
// contexts that are not loaded too: they also accept a remembered id
// (services.AppService.StateContextID).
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
