package server

import (
	"context"
	"errors"
	"sync"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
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

// unmarkedWrites do not use their RPC's context for their calls, so what
// became of those is not known (cluster.Request.Unmarked).
var unmarkedWrites = map[string]bool{
	kladosv1connect.DrainServiceCordonNodeProcedure:   true,
	kladosv1connect.DrainServiceUncordonNodeProcedure: true,
}

// availabilityInterceptor serves the RPCs that name a context through
// cluster.Manager.Serve, so that a cluster that is down never holds up the
// browser. A browser opens six connections to an HTTP/1.1 origin, and each
// unary RPC occupies one until it is answered: five that wait for a silent
// cluster would stall every request of the app, whatever cluster it is for.
//
// It gives the refusal of a call one code and message, whichever handler it
// passed through. It must come after contextInterceptor, which puts the
// context's id into the request.
func availabilityInterceptor(app *services.AppService) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			field := contextField(spec)
			if field == nil || stateProcedures[spec.Procedure] || connectionProcedures[spec.Procedure] || app.ClusterManager() == nil {
				return unavailableError(next(ctx, spec, stream))
			}
			kind, err := protoregistry.GlobalTypes.FindMessageByName(field.ContainingMessage().FullName())
			if err != nil {
				return err
			}
			msg := kind.New().Interface()
			if err := stream.Receive(msg); err != nil {
				return err
			}
			call := &servedStream{ServerStream: stream, request: msg}
			return unavailableError(app.ClusterManager().Serve(ctx, cluster.Request{
				Context:  msg.ProtoReflect().Get(field).String(),
				Write:    writeAction(spec.Procedure),
				Unmarked: unmarkedWrites[spec.Procedure],
				Local:    localProcedures[spec.Procedure],
				// Its answer follows as an event.
				NoWait: spec.Procedure == kladosv1connect.AppServiceGetClusterHealthProcedure,
				Detach: call.detach,
			}, func(ctx context.Context) error { return next(ctx, spec, call) }))
		}
	}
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
