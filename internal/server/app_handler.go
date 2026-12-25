package server

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

// Capabilities describes what this deployment supports so the frontend can
// hide features that make no sense for the transport (port-forwarding to a
// remote server's loopback, native dialogs, OS windows).
type Capabilities struct {
	PortForwarding bool
	OSWindows      bool
	NativeDialogs  bool
	Mode           string // "desktop" | "server"
	// ReadOnly makes every cluster read-only (services.AppService.ForceReadOnly).
	ReadOnly bool
	// AskedForwards starts a port-forward only when the user says so, and none by a
	// connect (portforward.Manager.OnlyWhenAsked).
	AskedForwards bool
	// Imports is the folder beside config.json that kubeconfigs are imported into,
	// "" for "kubeconfigs".
	Imports string
	// NoPlugins loads none (services.PluginService.Disable).
	NoPlugins bool
	// NoOrphanScan: a new connection does not set off the search for volume
	// browser pods that other klados left. The native client asks for it itself.
	NoOrphanScan bool
	// LogFile is where this process logs to, "" for stderr only.
	LogFile string
}

type AppHandler struct {
	svc     *services.AppService
	caps    Capabilities
	desktop Desktop
}

func NewAppHandler(svc *services.AppService, caps Capabilities, desktop Desktop) *AppHandler {
	return &AppHandler{svc: svc, caps: caps, desktop: desktop}
}

func (h *AppHandler) GetSession(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	sess, err := h.svc.GetSession()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return jsonResponse(sess)
}

func (h *AppHandler) SaveUIState(ctx context.Context, req *kladosv1.SaveUIStateRequest) (*kladosv1.EmptyResponse, error) {
	h.svc.SaveUIState(req.GetSidebarCollapsed(), int(req.GetTerminalFontSize()), int(req.GetSidebarWidth()))
	return emptyResponse(nil)
}

func (h *AppHandler) LogFrontend(ctx context.Context, req *kladosv1.LogFrontendRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	h.svc.LogFrontend(m.GetLevel(), m.GetMessage(), m.GetAttrsJson())
	return emptyResponse(nil)
}

func (h *AppHandler) SetReadOnly(ctx context.Context, req *kladosv1.SetReadOnlyRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetReadOnly(ctx, req.GetEnabled()))
}

func (h *AppHandler) SetLastActiveContext(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetLastActiveContext(req.GetContext()))
}

func (h *AppHandler) GetClusterHealth(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	health, err := h.svc.GetClusterHealth(ctx, req.GetContext())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(health)
}

// refusalPatience is how long an answer is waited for: a button is on until then.
const refusalPatience = 3 * time.Second

func (h *AppHandler) GetRefusals(ctx context.Context, req *kladosv1.GetRefusalsRequest) (*kladosv1.GetRefusalsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, refusalPatience)
	defer cancel()
	objects := make([]services.ObjectName, len(req.GetObjects()))
	for i, o := range req.GetObjects() {
		objects[i] = services.ObjectName{Namespace: o.GetNamespace(), Name: o.GetName()}
	}
	return &kladosv1.GetRefusalsResponse{Refusals: h.svc.Refusals(ctx, req.GetContext(), req.GetGvr(), objects, req.GetActions(), req.GetSome())}, nil
}

func (h *AppHandler) GetCapabilities(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.GetCapabilitiesResponse, error) {
	return &kladosv1.GetCapabilitiesResponse{
		PortForwarding: h.caps.PortForwarding,
		OsWindows:      h.caps.OSWindows,
		NativeDialogs:  h.caps.NativeDialogs,
		Mode:           h.caps.Mode,
		LogFile:        h.caps.LogFile,
		Second:         h.svc.Second(),
	}, nil
}
