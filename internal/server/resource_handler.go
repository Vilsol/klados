package server

import (
	"context"
	"encoding/json"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

// ResourceHandler adapts services.ResourceService to the Connect interface.
// Pattern for all klados.v1 handlers: unwrap typed request fields, call the
// existing service method, JSON-marshal structured results into the
// response's *_json field. Errors map to connect.CodeUnknown unless a more
// specific code applies; this handler's go through apiError, which keeps the
// meaning of Kubernetes API errors.
type ResourceHandler struct {
	svc *services.ResourceService
}

func NewResourceHandler(svc *services.ResourceService) *ResourceHandler {
	return &ResourceHandler{svc: svc}
}

func jsonResponse(v any) (*kladosv1.JsonResponse, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &kladosv1.JsonResponse{ResultJson: data}, nil
}

func emptyResponse(err error) (*kladosv1.EmptyResponse, error) {
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}

func apiEmpty(err error) (*kladosv1.EmptyResponse, error) {
	if err != nil {
		return nil, apiError(err)
	}
	return &kladosv1.EmptyResponse{}, nil
}

func (h *ResourceHandler) ListResourcesWithVersion(ctx context.Context, req *kladosv1.ListResourcesWithVersionRequest) (*kladosv1.ListResourcesWithVersionResponse, error) {
	m := req
	result, err := h.svc.ListResourcesWithVersion(m.GetContext(), m.GetGvr(), m.GetNamespace())
	if err != nil {
		return nil, apiError(err)
	}
	items, err := json.Marshal(result.Items)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return &kladosv1.ListResourcesWithVersionResponse{
		ItemsJson:       items,
		ResourceVersion: result.ResourceVersion,
	}, nil
}

func (h *ResourceHandler) GetResource(ctx context.Context, req *kladosv1.GetResourceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	obj, err := h.svc.GetResource(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(obj)
}

func (h *ResourceHandler) DeleteResource(ctx context.Context, req *kladosv1.ResourceRefRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.DeleteResource(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) ForceDeleteResource(ctx context.Context, req *kladosv1.ResourceRefRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.ForceDeleteResource(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) CreateResource(ctx context.Context, req *kladosv1.MutateResourceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	var obj map[string]any
	if err := json.Unmarshal(m.GetObjectJson(), &obj); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	result, err := h.svc.CreateResource(m.GetContext(), m.GetGvr(), m.GetNamespace(), obj)
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}

func (h *ResourceHandler) UpdateResource(ctx context.Context, req *kladosv1.MutateResourceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	var obj map[string]any
	if err := json.Unmarshal(m.GetObjectJson(), &obj); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	result, err := h.svc.UpdateResource(m.GetContext(), m.GetGvr(), m.GetNamespace(), obj)
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}

func (h *ResourceHandler) GetResourceRaw(ctx context.Context, req *kladosv1.GetResourceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	obj, err := h.svc.GetResourceRaw(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(obj)
}

func (h *ResourceHandler) UpdateResourceRaw(ctx context.Context, req *kladosv1.MutateResourceRequest) (*kladosv1.JsonResponse, error) {
	m := req
	var obj map[string]any
	if err := json.Unmarshal(m.GetObjectJson(), &obj); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	result, err := h.svc.UpdateResourceRaw(m.GetContext(), m.GetGvr(), m.GetNamespace(), obj)
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}

func (h *ResourceHandler) StartWatch(ctx context.Context, req *kladosv1.StartWatchRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.StartWatch(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetResourceVersion()))
}

func (h *ResourceHandler) StopWatch(ctx context.Context, req *kladosv1.StopWatchRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	h.svc.StopWatch(m.GetContext(), m.GetGvr(), m.GetNamespace())
	return emptyResponse(nil)
}

func (h *ResourceHandler) ListAPIResources(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	result, err := h.svc.ListAPIResources(req.GetContext())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}

func (h *ResourceHandler) GetDescriptors(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetDescriptors())
}

func (h *ResourceHandler) GetEvents(ctx context.Context, req *kladosv1.GetEventsRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetEvents(m.GetContext(), m.GetNamespace(), m.GetUid())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}

func (h *ResourceHandler) ScaleResource(ctx context.Context, req *kladosv1.ScaleResourceRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.ScaleResource(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName(), m.GetReplicas()))
}

func (h *ResourceHandler) ExpandPVC(ctx context.Context, req *kladosv1.ExpandPVCRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.ExpandPVC(m.GetContext(), m.GetNamespace(), m.GetName(), m.GetNewSize()))
}

func (h *ResourceHandler) RestartResource(ctx context.Context, req *kladosv1.ResourceRefRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.RestartResource(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) PauseRollout(ctx context.Context, req *kladosv1.NamespacedNameRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.PauseRollout(m.GetContext(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) ResumeRollout(ctx context.Context, req *kladosv1.NamespacedNameRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.ResumeRollout(m.GetContext(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) GetRolloutHistory(ctx context.Context, req *kladosv1.ResourceRefRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetRolloutHistory(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}

func (h *ResourceHandler) RollbackToRevision(ctx context.Context, req *kladosv1.RollbackToRevisionRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.RollbackToRevision(m.GetContext(), m.GetGvr(), m.GetNamespace(), m.GetName(), m.GetRevision()))
}

func (h *ResourceHandler) DeleteJobCascade(ctx context.Context, req *kladosv1.NamespacedNameRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.DeleteJobCascade(m.GetContext(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) DeleteJobOrphan(ctx context.Context, req *kladosv1.NamespacedNameRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.DeleteJobOrphan(m.GetContext(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) TriggerCronJob(ctx context.Context, req *kladosv1.NamespacedNameRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.TriggerCronJob(m.GetContext(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) SuspendCronJob(ctx context.Context, req *kladosv1.NamespacedNameRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.SuspendCronJob(m.GetContext(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) ResumeCronJob(ctx context.Context, req *kladosv1.NamespacedNameRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return apiEmpty(h.svc.ResumeCronJob(m.GetContext(), m.GetNamespace(), m.GetName()))
}

func (h *ResourceHandler) GetTemplates(ctx context.Context, req *kladosv1.GetTemplatesRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.GetTemplates(m.GetContext(), m.GetGvr())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}

func (h *ResourceHandler) GetAllTemplateGVRs(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.StringListResponse, error) {
	result, err := h.svc.GetAllTemplateGVRs(req.GetContext())
	if err != nil {
		return nil, apiError(err)
	}
	return &kladosv1.StringListResponse{Values: result}, nil
}

func (h *ResourceHandler) ApplyManifest(ctx context.Context, req *kladosv1.ApplyManifestRequest) (*kladosv1.JsonResponse, error) {
	m := req
	result, err := h.svc.ApplyManifest(m.GetContext(), m.GetYamlContent())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(result)
}
