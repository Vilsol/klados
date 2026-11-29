package server

import (
	"context"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

type DrainHandler struct {
	svc *services.DrainService
}

func NewDrainHandler(svc *services.DrainService) *DrainHandler {
	return &DrainHandler{svc: svc}
}

func (h *DrainHandler) StartDrain(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.StartDrain(req.GetContext(), req.GetNodeName()))
}

func (h *DrainHandler) CancelDrain(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.CancelDrain(req.GetContext(), req.GetNodeName()))
}

func (h *DrainHandler) IsActive(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.DrainIsActiveResponse, error) {
	return &kladosv1.DrainIsActiveResponse{
		Active: h.svc.IsActive(req.GetContext(), req.GetNodeName()),
	}, nil
}

func (h *DrainHandler) ListActive(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.StringListResponse, error) {
	return &kladosv1.StringListResponse{
		Values: h.svc.ListActive(req.GetContext()),
	}, nil
}

func (h *DrainHandler) CordonNode(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.CordonNode(req.GetContext(), req.GetNodeName()))
}

func (h *DrainHandler) UncordonNode(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.UncordonNode(req.GetContext(), req.GetNodeName()))
}
