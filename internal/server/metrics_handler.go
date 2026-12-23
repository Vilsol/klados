package server

import (
	"context"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

type MetricsHandler struct {
	svc *services.MetricsService
}

func NewMetricsHandler(svc *services.MetricsService) *MetricsHandler {
	return &MetricsHandler{svc: svc}
}

func (h *MetricsHandler) GetCapabilities(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetCapabilities(req.GetContext()))
}

func (h *MetricsHandler) GetResourceMetrics(ctx context.Context, req *kladosv1.MetricsResourceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetResourceMetrics(ctx, m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName(), int(m.GetRangeMinutes()))
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}

func (h *MetricsHandler) GetNamespaceMetrics(ctx context.Context, req *kladosv1.MetricsNamespaceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetNamespaceMetrics(m.GetContext(), m.GetNamespace(), int(m.GetRangeMinutes()))
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}

func (h *MetricsHandler) GetListMetrics(ctx context.Context, req *kladosv1.MetricsListRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetListMetrics(m.GetContext(), m.GetGvr(), m.GetNamespace())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}

func (h *MetricsHandler) GetPluginMetrics(ctx context.Context, req *kladosv1.MetricsResourceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetPluginMetrics(ctx, m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName(), int(m.GetRangeMinutes()))
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}

func (h *MetricsHandler) SetPrometheusEndpoint(ctx context.Context, req *kladosv1.MetricsSetPrometheusEndpointRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetPrometheusEndpoint(req.GetContext(), req.GetUrl()))
}

func (h *MetricsHandler) RedetectSources(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	result, err := h.svc.RedetectSources(req.GetContext())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return jsonResponse(result)
}
