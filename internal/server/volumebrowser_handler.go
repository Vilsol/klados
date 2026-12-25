package server

import (
	"context"
	"encoding/json"
	"errors"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

type VolumeBrowserHandler struct {
	svc *services.VolumeBrowserService
}

func NewVolumeBrowserHandler(svc *services.VolumeBrowserService) *VolumeBrowserHandler {
	return &VolumeBrowserHandler{svc: svc}
}

// start runs a start of a volume browser, whose request is JSON.
func spawnError(err error) error {
	var collision *services.CollisionError
	if errors.As(err, &collision) {
		detail, detailErr := connectproto.NewErrorDetail(&kladosv1.VolumeBrowserCollision{
			ExistingPodName: collision.ExistingPodName,
			ExistingId:      collision.ExistingID,
		})
		if detailErr != nil {
			return connect.NewError(connect.CodeInternal, detailErr.Error()).WithCause(detailErr)
		}
		return connect.NewError(connect.CodeAlreadyExists, collision.Error()).WithCause(err).WithDetail(detail)
	}
	if refused, ok := errors.AsType[*connect.Error](refusalError(err)); ok {
		return refused
	}
	return apiError(err)
}

func (h *VolumeBrowserHandler) Spawn(ctx context.Context, req *kladosv1.VolumeBrowserSpawnRequest) (*kladosv1.JsonResponse, error) {
	var spawn services.SpawnRequestDTO
	if err := json.Unmarshal(req.GetRequestJson(), &spawn); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	result, err := h.svc.For(ctx).Spawn(spawn)
	if err != nil {
		return nil, spawnError(err)
	}
	return jsonResponse(result)
}

func (h *VolumeBrowserHandler) Stop(ctx context.Context, req *kladosv1.VolumeBrowserIDRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.For(ctx).Stop(req.GetId()))
}

func (h *VolumeBrowserHandler) Replace(ctx context.Context, req *kladosv1.VolumeBrowserReplaceRequest) (*kladosv1.JsonResponse, error) {
	var spawn services.SpawnRequestDTO
	if err := json.Unmarshal(req.GetRequestJson(), &spawn); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	result, err := h.svc.For(ctx).Replace(req.GetId(), spawn)
	if err != nil {
		return nil, spawnError(err)
	}
	return jsonResponse(result)
}

func (h *VolumeBrowserHandler) AttachTab(ctx context.Context, req *kladosv1.VolumeBrowserAttachTabRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.AttachTab(req.GetId(), req.GetTabId()))
}

func (h *VolumeBrowserHandler) CleanupOrphans(ctx context.Context, req *kladosv1.VolumeBrowserCleanupRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.For(ctx).CleanupOrphans(req.GetContext(), req.GetAsked()))
}

func (h *VolumeBrowserHandler) TriggerOrphanScan(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	result, err := h.svc.For(ctx).TriggerOrphanScan(req.GetContext())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}
