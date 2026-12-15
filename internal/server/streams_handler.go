package server

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/logs"
	"github.com/Vilsol/klados/internal/services"
)

// LogHandler and ExecHandler allocate stream/session ids over Connect; the
// byte planes themselves ride the WebSocket routes registered in server.go.
type LogHandler struct {
	svc *services.LogService
}

func NewLogHandler(svc *services.LogService) *LogHandler {
	return &LogHandler{svc: svc}
}

func (h *LogHandler) StartLogStream(ctx context.Context, req *kladosv1.StartLogStreamRequest) (*kladosv1.StartLogStreamResponse, error) {
	m := req
	o := m.GetOptions()
	opts := logs.LogOptions{}
	if o != nil {
		opts.Follow = o.GetFollow()
		opts.Timestamps = o.GetTimestamps()
		opts.Previous = o.GetPrevious()
		opts.Container = o.GetContainer()
		if o.TailLines != nil {
			tail := o.GetTailLines()
			opts.TailLines = &tail
		}
	}
	id, err := h.svc.StartLogStream(m.GetContext(), m.GetNamespace(), m.GetPodName(), opts)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.StartLogStreamResponse{StreamId: id}, nil
}

func (h *LogHandler) StopLogStream(ctx context.Context, req *kladosv1.StopLogStreamRequest) (*kladosv1.EmptyResponse, error) {
	h.svc.StopLogStream(req.GetStreamId())
	return emptyResponse(nil)
}

type ExecHandler struct {
	svc *services.ExecService
}

func NewExecHandler(svc *services.ExecService) *ExecHandler {
	return &ExecHandler{svc: svc}
}

func (h *ExecHandler) OpenExecSession(ctx context.Context, req *kladosv1.OpenExecSessionRequest) (*kladosv1.OpenExecSessionResponse, error) {
	m := req
	id, err := h.svc.OpenExecSession(m.GetContext(), m.GetNamespace(), m.GetPodName(), m.GetContainer(), m.GetShell())
	if _, ok := errors.AsType[*services.ReadOnlyExecError](err); ok {
		return nil, connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.OpenExecSessionResponse{SessionId: id}, nil
}

func (h *ExecHandler) CloseExecSession(ctx context.Context, req *kladosv1.CloseExecSessionRequest) (*kladosv1.EmptyResponse, error) {
	h.svc.CloseExecSession(req.GetSessionId())
	return emptyResponse(nil)
}
