package server

import (
	"context"
	"encoding/json"
	"errors"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

type VolumeBrowserHandler struct {
	svc *services.VolumeBrowserService
}

func NewVolumeBrowserHandler(svc *services.VolumeBrowserService) *VolumeBrowserHandler {
	return &VolumeBrowserHandler{svc: svc}
}

func decodeSpawnRequest(data []byte) (services.SpawnRequestDTO, error) {
	var req services.SpawnRequestDTO
	err := json.Unmarshal(data, &req)
	return req, err
}

// spawnError preserves the structured CollisionError fields the frontend
// inspects, riding them in the connect error details message.
func spawnError(err error) error {
	var collision *services.CollisionError
	if errors.As(err, &collision) {
		detail, _ := json.Marshal(collision)
		return connect.NewError(connect.CodeAlreadyExists, string(detail))
	}
	return connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
}

func (h *VolumeBrowserHandler) Spawn(ctx context.Context, req *kladosv1.VolumeBrowserSpawnRequest) (*kladosv1.JsonResponse, error) {
	dto, err := decodeSpawnRequest(req.GetRequestJson())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	result, err := h.svc.Spawn(dto)
	if err != nil {
		return nil, spawnError(err)
	}
	return jsonResponse(result)
}

func (h *VolumeBrowserHandler) Stop(ctx context.Context, req *kladosv1.VolumeBrowserIDRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.Stop(req.GetId()))
}

func (h *VolumeBrowserHandler) Replace(ctx context.Context, req *kladosv1.VolumeBrowserReplaceRequest) (*kladosv1.JsonResponse, error) {
	dto, err := decodeSpawnRequest(req.GetRequestJson())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	result, err := h.svc.Replace(req.GetId(), dto)
	if err != nil {
		return nil, spawnError(err)
	}
	return jsonResponse(result)
}

func (h *VolumeBrowserHandler) AttachTab(ctx context.Context, req *kladosv1.VolumeBrowserAttachTabRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.AttachTab(req.GetId(), req.GetTabId()))
}

func (h *VolumeBrowserHandler) ListManaged(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.ListManaged(req.GetContext()))
}

func (h *VolumeBrowserHandler) ScanOrphans(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	result, err := h.svc.ScanOrphans(req.GetContext())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}

func (h *VolumeBrowserHandler) CleanupOrphans(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.CleanupOrphans(req.GetContext()))
}

func (h *VolumeBrowserHandler) TriggerOrphanScan(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	result, err := h.svc.TriggerOrphanScan(req.GetContext())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}
