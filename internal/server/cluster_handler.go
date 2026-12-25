package server

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/services"
)

type ClusterHandler struct {
	svc *services.ClusterService
}

func NewClusterHandler(svc *services.ClusterService) *ClusterHandler {
	return &ClusterHandler{svc: svc}
}

func (h *ClusterHandler) ListContexts(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.ListContexts())
}

func (h *ClusterHandler) Connect(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.Connect(req.GetContext()))
}

func (h *ClusterHandler) Visit(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.Visit(req.GetContext()))
}

func (h *ClusterHandler) Disconnect(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.Disconnect(req.GetContext()))
}

func (h *ClusterHandler) Activate(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.Activate(req.GetContext()))
}

func (h *ClusterHandler) Deactivate(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.Deactivate(req.GetContext()))
}

func (h *ClusterHandler) ListNamespaces(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.StringListResponse, error) {
	namespaces, err := h.svc.For(ctx).ListNamespaces(req.GetContext())
	if err != nil {
		return nil, apiError(err)
	}
	return &kladosv1.StringListResponse{Values: namespaces}, nil
}

func (h *ClusterHandler) SwitchNamespace(ctx context.Context, req *kladosv1.SwitchNamespaceRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SwitchNamespace(req.GetContext(), req.GetNamespace()))
}

func (h *ClusterHandler) GetActiveNamespace(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.GetActiveNamespaceResponse, error) {
	return &kladosv1.GetActiveNamespaceResponse{
		Namespace: h.svc.GetActiveNamespace(req.GetContext()),
	}, nil
}

func (h *ClusterHandler) CreateNamespace(ctx context.Context, req *kladosv1.NamespaceNameRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.For(ctx).CreateNamespace(req.GetContext(), req.GetName()))
}

func (h *ClusterHandler) DeleteNamespace(ctx context.Context, req *kladosv1.NamespaceNameRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.For(ctx).DeleteNamespace(req.GetContext(), req.GetName()))
}

func (h *ClusterHandler) AddKubeconfigPath(ctx context.Context, req *kladosv1.KubeconfigPathRequest) (*kladosv1.JsonResponse, error) {
	contexts, err := h.svc.AddKubeconfigPath(req.GetPath())
	if err != nil {
		return nil, kubeconfigError(err)
	}
	return jsonResponse(contexts)
}

func (h *ClusterHandler) ImportKubeconfigContent(ctx context.Context, req *kladosv1.ImportKubeconfigContentRequest) (*kladosv1.JsonResponse, error) {
	contexts, err := h.svc.ImportKubeconfigContent(req.GetContent())
	if err != nil {
		return nil, kubeconfigError(err)
	}
	return jsonResponse(contexts)
}

func (h *ClusterHandler) RemoveKubeconfigPath(ctx context.Context, req *kladosv1.KubeconfigPathRequest) (*kladosv1.JsonResponse, error) {
	contexts, err := h.svc.RemoveKubeconfigPath(req.GetPath())
	if err != nil {
		return nil, kubeconfigError(err)
	}
	return jsonResponse(contexts)
}

func (h *ClusterHandler) PreviewKubeconfigRemoval(ctx context.Context, req *kladosv1.KubeconfigPathRequest) (*kladosv1.PreviewKubeconfigRemovalResponse, error) {
	return &kladosv1.PreviewKubeconfigRemovalResponse{Text: h.svc.PreviewKubeconfigRemoval(req.GetPath())}, nil
}

func (h *ClusterHandler) DeleteKubeconfigCopy(ctx context.Context, req *kladosv1.KubeconfigPathRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DeleteKubeconfigCopy(req.GetPath()))
}

func (h *ClusterHandler) ListKubeconfigIssues(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.ListKubeconfigIssues())
}

func (h *ClusterHandler) ApplyParkedState(ctx context.Context, req *kladosv1.ParkedStateRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.ApplyParkedState(req.GetName(), req.GetContext()))
}

func (h *ClusterHandler) DiscardParkedState(ctx context.Context, req *kladosv1.ParkedStateRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DiscardParkedState(req.GetName()))
}

func (h *ClusterHandler) DismissTLSNotice(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DismissTLSNotice())
}

func (h *ClusterHandler) PreviewParkedState(ctx context.Context, req *kladosv1.ParkedStateRequest) (*kladosv1.JsonResponse, error) {
	summary, err := h.svc.PreviewParkedState(req.GetName(), req.GetContext())
	if err != nil {
		_, e := emptyResponse(err)
		return nil, e
	}
	return jsonResponse(summary)
}

// kubeconfigError marks a kubeconfig the user supplied that cannot be used as
// InvalidArgument; the message names the file and the problem.
func kubeconfigError(err error) error {
	if _, ok := errors.AsType[*services.InvalidKubeconfigError](err); ok {
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	return apiError(err)
}

func (h *ClusterHandler) GetClusterInfo(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	info, err := h.svc.For(ctx).GetClusterInfo(req.GetContext())
	if err != nil {
		return nil, apiError(err)
	}
	return jsonResponse(info)
}
