package server

import (
	"context"
	"encoding/json"
	"errors"

	"connectrpc.com/connect"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/portforward"
	"github.com/Vilsol/klados/internal/services"
)

func portForwardingDisabled() error {
	return connect.NewError(connect.CodeUnimplemented, errors.New("port forwarding is not available in server mode"))
}

type PortForwardHandler struct {
	svc     *services.PortForwardService
	enabled bool
}

// NewPortForwardHandler serves the port-forward RPCs. With enabled false
// (server mode) every change is refused and the lists are empty.
func NewPortForwardHandler(svc *services.PortForwardService, enabled bool) *PortForwardHandler {
	return &PortForwardHandler{svc: svc, enabled: enabled}
}

func (h *PortForwardHandler) StartForward(ctx context.Context, req *connect.Request[kladosv1.PortForwardStartRequest]) (*connect.Response[kladosv1.JsonResponse], error) {
	if !h.enabled {
		return nil, portForwardingDisabled()
	}
	m := req.Msg
	spec, err := h.svc.StartForward(
		m.GetContext(), m.GetNamespace(),
		portforward.TargetKind(m.GetTargetKind()),
		m.GetTargetName(), m.GetTargetGvr(),
		int(m.GetLocalPort()), int(m.GetRemotePort()),
	)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err)
	}
	return jsonResponse(spec)
}

func (h *PortForwardHandler) StopForward(ctx context.Context, req *connect.Request[kladosv1.PortForwardIDRequest]) (*connect.Response[kladosv1.EmptyResponse], error) {
	if !h.enabled {
		return nil, portForwardingDisabled()
	}
	return emptyResponse(h.svc.StopForward(req.Msg.GetForwardId()))
}

func (h *PortForwardHandler) ConnectSavedForward(ctx context.Context, req *connect.Request[kladosv1.PortForwardSavedRequest]) (*connect.Response[kladosv1.JsonResponse], error) {
	if !h.enabled {
		return nil, portForwardingDisabled()
	}
	spec, err := h.svc.ConnectSavedForward(req.Msg.GetContext(), req.Msg.GetSavedId())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err)
	}
	return jsonResponse(spec)
}

func (h *PortForwardHandler) ListForwards(ctx context.Context, req *connect.Request[kladosv1.ContextRequest]) (*connect.Response[kladosv1.JsonResponse], error) {
	if !h.enabled {
		return jsonResponse([]portforward.ForwardSpec{})
	}
	return jsonResponse(h.svc.ListForwards(req.Msg.GetContext()))
}

func (h *PortForwardHandler) SavePortForward(ctx context.Context, req *connect.Request[kladosv1.PortForwardSaveRequest]) (*connect.Response[kladosv1.EmptyResponse], error) {
	if !h.enabled {
		return nil, portForwardingDisabled()
	}
	var fwd config.SavedPortForward
	if err := json.Unmarshal(req.Msg.GetForwardJson(), &fwd); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	return emptyResponse(h.svc.SavePortForward(req.Msg.GetContext(), fwd))
}

func (h *PortForwardHandler) RemoveSavedPortForward(ctx context.Context, req *connect.Request[kladosv1.PortForwardSavedRequest]) (*connect.Response[kladosv1.EmptyResponse], error) {
	if !h.enabled {
		return nil, portForwardingDisabled()
	}
	return emptyResponse(h.svc.RemoveSavedPortForward(req.Msg.GetContext(), req.Msg.GetSavedId()))
}

func (h *PortForwardHandler) SetPortForwardEnabled(ctx context.Context, req *connect.Request[kladosv1.PortForwardSetEnabledRequest]) (*connect.Response[kladosv1.EmptyResponse], error) {
	if !h.enabled {
		return nil, portForwardingDisabled()
	}
	m := req.Msg
	return emptyResponse(h.svc.SetPortForwardEnabled(m.GetContext(), m.GetId(), m.GetEnabled()))
}

func (h *PortForwardHandler) ListSavedPortForwards(ctx context.Context, req *connect.Request[kladosv1.ContextRequest]) (*connect.Response[kladosv1.JsonResponse], error) {
	if !h.enabled {
		return jsonResponse([]config.SavedPortForward{})
	}
	return jsonResponse(h.svc.ListSavedPortForwards(req.Msg.GetContext()))
}
