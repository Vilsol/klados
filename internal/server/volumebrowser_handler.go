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
	svc      *services.VolumeBrowserService
	contexts contextIDs
}

func NewVolumeBrowserHandler(svc *services.VolumeBrowserService, contexts contextIDs) *VolumeBrowserHandler {
	return &VolumeBrowserHandler{svc: svc, contexts: contexts}
}

func decodeSpawnRequest(data []byte) (services.SpawnRequestDTO, error) {
	var req services.SpawnRequestDTO
	err := json.Unmarshal(data, &req)
	return req, err
}

// spawnRequest decodes a spawn request and resolves its context to the id.
func (h *VolumeBrowserHandler) spawnRequest(data []byte) (services.SpawnRequestDTO, error) {
	dto, err := decodeSpawnRequest(data)
	if err != nil {
		return dto, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	id, ok := h.contexts.resolve(dto.ContextName)
	if !ok {
		return dto, contextNotFound(dto.ContextName)
	}
	dto.ContextName = id
	return dto, nil
}

// spawnError carries a CollisionError as a VolumeBrowserCollision detail so
// the frontend can offer to attach to or replace the existing pod.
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
	if _, ok := errors.AsType[*services.ReadOnlyError](err); ok {
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	}
	return connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
}

func (h *VolumeBrowserHandler) Spawn(ctx context.Context, req *kladosv1.VolumeBrowserSpawnRequest) (*kladosv1.JsonResponse, error) {
	dto, err := h.spawnRequest(req.GetRequestJson())
	if err != nil {
		return nil, err
	}
	result, err := h.svc.Serve(ctx, dto.ContextName, func(svc *services.VolumeBrowserService) (services.SpawnResult, error) { return svc.Spawn(dto) })
	if err != nil {
		return nil, unavailableError(spawnError(err))
	}
	return jsonResponse(result)
}

func (h *VolumeBrowserHandler) Stop(ctx context.Context, req *kladosv1.VolumeBrowserIDRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.For(ctx).Stop(req.GetId()))
}

func (h *VolumeBrowserHandler) Replace(ctx context.Context, req *kladosv1.VolumeBrowserReplaceRequest) (*kladosv1.JsonResponse, error) {
	dto, err := h.spawnRequest(req.GetRequestJson())
	if err != nil {
		return nil, err
	}
	result, err := h.svc.Serve(ctx, dto.ContextName, func(svc *services.VolumeBrowserService) (services.SpawnResult, error) {
		return svc.Replace(req.GetId(), dto)
	})
	if err != nil {
		return nil, unavailableError(spawnError(err))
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
	result, err := h.svc.For(ctx).ScanOrphans(req.GetContext())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}

func (h *VolumeBrowserHandler) CleanupOrphans(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.For(ctx).CleanupOrphans(req.GetContext()))
}

func (h *VolumeBrowserHandler) TriggerOrphanScan(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	result, err := h.svc.For(ctx).TriggerOrphanScan(req.GetContext())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}
