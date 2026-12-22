package server

import (
	"context"
	"errors"
	"sync"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
)

// connectionProcedures work on the connection itself and never wait for the
// cluster: they are always answered by their handler.
var connectionProcedures = map[string]bool{
	kladosv1connect.ClusterServiceConnectProcedure:            true,
	kladosv1connect.ClusterServiceDisconnectProcedure:         true,
	kladosv1connect.ClusterServiceActivateProcedure:           true,
	kladosv1connect.ClusterServiceDeactivateProcedure:         true,
	kladosv1connect.ClusterServiceGetStatusProcedure:          true,
	kladosv1connect.ClusterServiceApplyParkedStateProcedure:   true,
	kladosv1connect.ClusterServiceDiscardParkedStateProcedure: true,
	kladosv1connect.ClusterServicePreviewParkedStateProcedure: true,
}

// localProcedures klados answers by itself, some with the cluster's help:
// they work while it is down (cluster.Request.Local). Every other RPC that
// names a context needs its cluster.
var localProcedures = map[string]bool{
	kladosv1connect.ClusterServiceGetClusterInfoProcedure:        true,
	kladosv1connect.DrainServiceCancelDrainProcedure:             true,
	kladosv1connect.DrainServiceGetReportProcedure:               true,
	kladosv1connect.DrainServiceIsActiveProcedure:                true,
	kladosv1connect.DrainServiceListActiveProcedure:              true,
	kladosv1connect.LogServiceStartLogStreamProcedure:            true,
	kladosv1connect.MetricsServiceGetCapabilitiesProcedure:       true,
	kladosv1connect.PluginServiceInvokeCommandProcedure:          true,
	kladosv1connect.PortForwardServiceStartForwardProcedure:      true,
	kladosv1connect.ResourceServiceGetTemplatesProcedure:         true,
	kladosv1connect.ResourceServiceGetAllTemplateGVRsProcedure:   true,
	kladosv1connect.VolumeBrowserServiceListManagedProcedure:     true,
	kladosv1connect.MetricsServiceSetPrometheusEndpointProcedure: true,
}

// clusterInterceptor serves the unary RPCs with a "context" field through
// services.AppService.Serve, the entry point it shares with a frontend in the
// same process: the context reference is resolved to its id, a cluster write
// (writeAction) on a read-only cluster is refused, and a cluster that is down
// never holds up the browser. A browser opens six connections to an HTTP/1.1
// origin, and each unary RPC occupies one until it is answered: five that
// wait for a silent cluster would stall every request of the app, whatever
// cluster it is for.
//
// It gives a refusal one code and message, whichever handler the call passed
// through.
func clusterInterceptor(app *services.AppService) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			field := contextField(spec)
			if field == nil {
				return refusalError(next(ctx, spec, stream))
			}
			kind, err := protoregistry.GlobalTypes.FindMessageByName(field.ContainingMessage().FullName())
			if err != nil {
				return err
			}
			msg := kind.New()
			if err := stream.Receive(msg.Interface()); err != nil {
				return err
			}
			call := &servedStream{ServerStream: stream, request: msg.Interface()}
			handle := func(ctx context.Context, id string) error {
				msg.Set(field, protoreflect.ValueOfString(id))
				return next(ctx, spec, call)
			}
			ref, write := msg.Get(field).String(), writeAction(spec.Procedure)
			switch {
			case stateProcedures[spec.Procedure] && write == "":
				id, ok := contextIDs(app.StateContextID).resolve(ref)
				if !ok {
					return contextNotFound(ref)
				}
				err = handle(ctx, id)
			case connectionProcedures[spec.Procedure]:
				var id string
				if id, err = app.Admit(ref, write); err == nil {
					err = handle(ctx, id)
				}
			default:
				err = app.Serve(ctx, cluster.Request{
					Context: ref,
					Write:   write,
					Local:   localProcedures[spec.Procedure],
					// Its answer follows as an event.
					NoWait: spec.Procedure == kladosv1connect.AppServiceGetClusterHealthProcedure,
					Detach: call.detach,
				}, handle)
			}
			return refusalError(err)
		}
	}
}

// refusalError gives what AppService.Serve refuses its code: CodeNotFound for
// a context that is not loaded, CodePermissionDenied for a write on a
// read-only cluster, and unavailableError's.
func refusalError(err error) error {
	if _, ok := errors.AsType[*connect.Error](err); !ok {
		if unknown, ok := errors.AsType[*services.UnknownContextError](err); ok {
			return connect.NewError(connect.CodeNotFound, unknown.Error()).WithCause(err)
		}
		if refused, ok := errors.AsType[*services.ReadOnlyError](err); ok {
			return connect.NewError(connect.CodePermissionDenied, refused.Error()).WithCause(err)
		}
	}
	return unavailableError(err)
}

// unavailableError answers a refused call with CodeUnavailable and the
// message for the user, without what client-go and the services wrapped
// around it, and says of a failed write that it may have taken effect.
func unavailableError(err error) error {
	uncertain, isUncertain := errors.AsType[*cluster.UncertainWriteError](err)
	refusal, isRefusal := cluster.Unavailable(err)
	if !isUncertain && !isRefusal {
		return err
	}
	code, msg := connect.CodeUnavailable, ""
	if isRefusal {
		msg = refusal.Error()
	} else if failed, ok := errors.AsType[*connect.Error](uncertain.Err); ok {
		code, msg = failed.Code(), failed.Message()
	} else {
		code, msg = connect.CodeUnknown, uncertain.Err.Error()
	}
	if isUncertain {
		msg += "; " + uncertain.Note()
	}
	return connect.NewError(code, msg).WithCause(err)
}

var errDetached = errors.New("the RPC was already answered")

// servedStream is the stream of a handler whose request was read before it,
// and whose RPC may be answered before it returns: from then on it is cut
// off from the client.
type servedStream struct {
	connect.ServerStream
	request proto.Message

	mu       sync.Mutex
	sent     bool
	detached bool
}

func (s *servedStream) Receive(msg any) error {
	s.mu.Lock()
	request, detached := s.request, s.detached
	s.request = nil
	s.mu.Unlock()
	if detached {
		return errDetached
	}
	if to, ok := msg.(proto.Message); ok && request != nil {
		proto.Merge(to, request)
		return nil
	}
	return s.ServerStream.Receive(msg)
}

func (s *servedStream) Send(msg any) error {
	return s.answer(func() error { return s.ServerStream.Send(msg) })
}

func (s *servedStream) SendHeaders() error { return s.answer(s.ServerStream.SendHeaders) }

func (s *servedStream) answer(send func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return errDetached
	}
	s.sent = true
	return send()
}

// detach cuts the handler off; false when it has begun to answer.
func (s *servedStream) detach() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sent {
		return false
	}
	s.detached = true
	return true
}
