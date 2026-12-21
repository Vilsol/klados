package server

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/Vilsol/slox"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/Vilsol/klados/gen/klados/v1/kladosv1connect"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
)

// connectionProcedures work on the connection itself and never wait for the
// cluster: they are always answered by their handler.
var connectionProcedures = map[string]bool{
	kladosv1connect.ClusterServiceConnectProcedure:    true,
	kladosv1connect.ClusterServiceDisconnectProcedure: true,
	kladosv1connect.ClusterServiceActivateProcedure:   true,
	kladosv1connect.ClusterServiceDeactivateProcedure: true,
}

// availabilityInterceptor keeps a cluster that stops answering from holding
// up the browser. A browser opens six connections to an HTTP/1.1 origin, and
// each unary RPC occupies one until it is answered: five that wait for a
// silent cluster stall every request of the app, whatever cluster it is for.
//
// New calls to such a cluster are refused by its connection (cluster.link).
// This interceptor is for those sent before: when the context's cluster turns
// unreachable while its RPC runs, the client is told so at once. The call to
// the cluster is not cut. A write goes on to its end, and its answer says so.
//
// It also gives the refusal of a call one code and message, whichever handler
// it passed through. It must come after contextInterceptor, which puts the
// context's id into the request.
func availabilityInterceptor(app *services.AppService) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			field := contextField(spec)
			if field == nil || stateProcedures[spec.Procedure] || connectionProcedures[spec.Procedure] || app.ClusterManager() == nil {
				return refusalError(next(ctx, spec, stream))
			}

			action := writeAction(spec.Procedure)
			callCtx, cancel := ctx, func() {}
			if action != "" {
				// The client leaving ends a write; an early answer does not.
				callCtx, cancel = context.WithCancel(context.WithoutCancel(ctx))
				defer context.AfterFunc(ctx, cancel)()
			}

			call := &detachableStream{ServerStream: stream, field: field, context: make(chan string, 1)}
			result := make(chan outcome, 1)
			go func() {
				defer cancel()
				var o outcome
				defer func() {
					if o.panicked = recover(); o.panicked != nil {
						slox.Error(ctx, "RPC handler panicked", "procedure", spec.Procedure, "panic", o.panicked, "stack", string(debug.Stack()))
					}
					result <- o
				}()
				o.err = next(callCtx, spec, call)
			}()

			watch, stop := context.WithCancel(ctx)
			defer stop()
			refused := make(chan error, 1)
			for {
				select {
				case o := <-result:
					if o.panicked != nil {
						panic(o.panicked)
					}
					return refusalError(o.err)
				case id := <-call.context:
					go func() { refused <- app.ClusterManager().AwaitRefusal(watch, id) }()
				case err := <-refused:
					if err == nil || !call.detach() {
						// The client left, the connection closed, or the
						// answer is on its way: the handler ends by itself.
						refused = nil
						continue
					}
					msg := err.Error()
					if action != "" {
						msg = fmt.Sprintf("%s; %s was already sent and may still take effect", msg, action)
					}
					return connect.NewError(connect.CodeUnavailable, msg).WithCause(err)
				}
			}
		}
	}
}

type outcome struct {
	err      error
	panicked any
}

// refusalError answers a refused call with CodeUnavailable and the message
// for the user, without what client-go and the services wrapped around it.
func refusalError(err error) error {
	if u, ok := cluster.Unavailable(err); ok {
		return connect.NewError(connect.CodeUnavailable, u.Error()).WithCause(err)
	}
	return err
}

var errDetached = errors.New("the RPC was already answered")

// detachableStream is the stream of a handler whose RPC may be answered
// before it returns: from then on it is cut off from the client.
type detachableStream struct {
	connect.ServerStream
	field   protoreflect.FieldDescriptor
	context chan string

	mu       sync.Mutex
	sent     bool
	detached bool
}

func (s *detachableStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	if m, ok := msg.(proto.Message); ok {
		select {
		case s.context <- m.ProtoReflect().Get(s.field).String():
		default:
		}
	}
	return nil
}

func (s *detachableStream) Send(msg any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return errDetached
	}
	s.sent = true
	return s.ServerStream.Send(msg)
}

func (s *detachableStream) SendHeaders() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return errDetached
	}
	s.sent = true
	return s.ServerStream.SendHeaders()
}

// detach cuts the handler off; false when it has begun to answer.
func (s *detachableStream) detach() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sent {
		return false
	}
	s.detached = true
	return true
}
