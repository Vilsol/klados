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

var drainOutcomes = map[services.DrainOutcome]kladosv1.DrainOutcome{
	services.DrainSucceeded:    kladosv1.DrainOutcome_DRAIN_OUTCOME_SUCCEEDED,
	services.DrainFailed:       kladosv1.DrainOutcome_DRAIN_OUTCOME_FAILED,
	services.DrainCancelled:    kladosv1.DrainOutcome_DRAIN_OUTCOME_CANCELLED,
	services.DrainReadOnly:     kladosv1.DrainOutcome_DRAIN_OUTCOME_READ_ONLY,
	services.DrainDisconnected: kladosv1.DrainOutcome_DRAIN_OUTCOME_DISCONNECTED,
}

func (h *DrainHandler) GetReport(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.DrainReport, error) {
	report, known := h.svc.Report(req.GetContext(), req.GetNodeName())
	res := &kladosv1.DrainReport{
		Known:        known,
		Active:       report.Active,
		Log:          report.Log,
		DroppedLines: int32(report.Dropped),
		Outcome:      drainOutcomes[report.Outcome],
		Message:      report.Message,
	}
	for _, p := range report.PodsLeft {
		res.PodsLeft = append(res.PodsLeft, &kladosv1.DrainPodLeft{Namespace: p.Namespace, Name: p.Name, Reason: p.Reason})
	}
	return res, nil
}

func (h *DrainHandler) CordonNode(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.CordonNode(ctx, req.GetContext(), req.GetNodeName()))
}

func (h *DrainHandler) UncordonNode(ctx context.Context, req *kladosv1.DrainNodeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.UncordonNode(ctx, req.GetContext(), req.GetNodeName()))
}
