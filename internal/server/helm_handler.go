package server

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/services"
)

// helmError reports a context whose kubeconfig cluster or user cannot be
// resolved as FailedPrecondition, with the reason as the message.
func helmError(err error) error {
	code := connect.CodeUnknown
	if _, ok := errors.AsType[*cluster.UnusableContextError](err); ok {
		code = connect.CodeFailedPrecondition
	}
	return connect.NewError(code, err.Error()).WithCause(err)
}

func helmEmpty(err error) (*kladosv1.EmptyResponse, error) {
	if err != nil {
		return nil, helmError(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}

type HelmHandler struct {
	svc *services.HelmService
}

func NewHelmHandler(svc *services.HelmService) *HelmHandler {
	return &HelmHandler{svc: svc}
}

func (h *HelmHandler) Rollback(ctx context.Context, req *kladosv1.HelmRollbackRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return helmEmpty(h.svc.Rollback(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), int(m.GetRevision()), services.HelmRollbackOpts{
		Wait:         m.GetWait(),
		Timeout:      int(m.GetTimeout()),
		DisableHooks: m.GetDisableHooks(),
	}))
}

func (h *HelmHandler) Uninstall(ctx context.Context, req *kladosv1.HelmUninstallRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return helmEmpty(h.svc.Uninstall(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), services.HelmUninstallOpts{
		Wait:         m.GetWait(),
		Timeout:      int(m.GetTimeout()),
		DisableHooks: m.GetDisableHooks(),
		KeepHistory:  m.GetKeepHistory(),
	}))
}

func (h *HelmHandler) Test(ctx context.Context, req *kladosv1.HelmTestRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.Test(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), services.HelmTestOpts{
		Timeout: int(m.GetTimeout()),
		Filters: m.GetFilters(),
	})
	if err != nil {
		return nil, helmError(err)
	}
	return jsonResponse(result)
}

func (h *HelmHandler) ForceDeleteReleaseSecret(ctx context.Context, req *kladosv1.HelmRevisionRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return helmEmpty(h.svc.ForceDeleteReleaseSecret(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), int(m.GetRevision())))
}

func (h *HelmHandler) GetValues(ctx context.Context, req *kladosv1.HelmGetValuesRequest) (*kladosv1.HelmTextResponse, error) {
	m := req
	text, err := h.svc.GetValues(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), m.GetComputed(), int(m.GetRevision()))
	if err != nil {
		return nil, helmError(err)
	}
	return &kladosv1.HelmTextResponse{Text: text}, nil
}

func (h *HelmHandler) GetManifest(ctx context.Context, req *kladosv1.HelmRevisionRequest) (*kladosv1.HelmTextResponse, error) {
	m := req
	text, err := h.svc.GetManifest(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), int(m.GetRevision()))
	if err != nil {
		return nil, helmError(err)
	}
	return &kladosv1.HelmTextResponse{Text: text}, nil
}

func (h *HelmHandler) GetHistory(ctx context.Context, req *kladosv1.HelmReleaseRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetHistory(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName())
	if err != nil {
		return nil, helmError(err)
	}
	return jsonResponse(result)
}

func (h *HelmHandler) GetNotes(ctx context.Context, req *kladosv1.HelmRevisionRequest) (*kladosv1.HelmTextResponse, error) {
	m := req
	text, err := h.svc.GetNotes(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), int(m.GetRevision()))
	if err != nil {
		return nil, helmError(err)
	}
	return &kladosv1.HelmTextResponse{Text: text}, nil
}

func (h *HelmHandler) GetHooks(ctx context.Context, req *kladosv1.HelmRevisionRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetHooks(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), int(m.GetRevision()))
	if err != nil {
		return nil, helmError(err)
	}
	return jsonResponse(result)
}

func (h *HelmHandler) GetOwnedResources(ctx context.Context, req *kladosv1.HelmGetOwnedResourcesRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetOwnedResources(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), m.GetScanAll())
	if err != nil {
		return nil, helmError(err)
	}
	return jsonResponse(result)
}

func (h *HelmHandler) DiffRevisions(ctx context.Context, req *kladosv1.HelmDiffRevisionsRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.DiffRevisions(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName(), int(m.GetFrom()), int(m.GetTo()))
	if err != nil {
		return nil, helmError(err)
	}
	return jsonResponse(result)
}

func (h *HelmHandler) GetReleasePermissions(ctx context.Context, req *kladosv1.HelmReleaseRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetReleasePermissions(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName())
	if err != nil {
		return nil, helmError(err)
	}
	return jsonResponse(result)
}

func (h *HelmHandler) CleanupTestPods(ctx context.Context, req *kladosv1.HelmReleaseRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return helmEmpty(h.svc.CleanupTestPods(ctx, m.GetContext(), m.GetNamespace(), m.GetReleaseName()))
}
