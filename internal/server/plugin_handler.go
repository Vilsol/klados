package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/plugin/ui/panel"
	"github.com/Vilsol/klados/internal/services"
)

type PluginHandler struct {
	svc *services.PluginService
	// Nil without plugin panels.
	panels *panel.Manager
}

func NewPluginHandler(svc *services.PluginService, panels *panel.Manager) *PluginHandler {
	return &PluginHandler{svc: svc, panels: panels}
}

func (h *PluginHandler) InvokeCommand(ctx context.Context, req *kladosv1.PluginInvokeCommandRequest) (*kladosv1.EmptyResponse, error) {
	err := h.svc.InvokeCommand(req.GetContext(), req.GetPluginName(), req.GetCommandId())
	if errors.Is(err, services.ErrNoCommandContext) {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	return emptyResponse(err)
}

func (h *PluginHandler) ReloadPluginManual(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.ReloadPluginManual(req.GetName()))
}

func (h *PluginHandler) EnablePlugin(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.EnablePlugin(req.GetName()))
}

func (h *PluginHandler) DisablePlugin(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DisablePlugin(req.GetName()))
}

func (h *PluginHandler) UninstallPlugin(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.UninstallPlugin(req.GetName()))
}

func (h *PluginHandler) InstallPlugin(ctx context.Context, req *kladosv1.PluginInstallRequest) (*kladosv1.PluginConsentResponse, error) {
	m := req
	if len(m.GetArchiveData()) > 0 {
		name := filepath.Base(m.GetArchiveName())
		if name == "" || name == "." || !strings.HasSuffix(name, ".oci.tar.gz") && !strings.HasSuffix(name, ".oci.tar") {
			name = "upload.oci.tar.gz"
		}
		dir, err := os.MkdirTemp("", "klados-plugin-upload-*")
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		defer os.RemoveAll(dir)
		tmp := filepath.Join(dir, name)
		if err := os.WriteFile(tmp, m.GetArchiveData(), 0o600); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		return consentResponse(h.svc.InstallPlugin(tmp))
	}
	return consentResponse(h.svc.InstallPlugin(m.GetPath()))
}

func consentResponse(answer services.PluginAnswer, err error) (*kladosv1.PluginConsentResponse, error) {
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	resp := &kladosv1.PluginConsentResponse{}
	if answer.Question != nil {
		resp.QuestionJson, err = json.Marshal(answer.Question)
	}
	if err == nil && answer.Installed != nil {
		resp.InstalledJson, err = json.Marshal(answer.Installed)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return resp, nil
}

func (h *PluginHandler) ReviewPlugin(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.PluginConsentResponse, error) {
	return consentResponse(h.svc.ReviewPlugin(req.GetName()))
}

func (h *PluginHandler) AgreeToPlugin(ctx context.Context, req *kladosv1.PluginAgreeRequest) (*kladosv1.PluginConsentResponse, error) {
	return consentResponse(h.svc.AgreeToPlugin(req.GetId(), req.GetComponents()))
}

func (h *PluginHandler) DeclinePlugin(ctx context.Context, req *kladosv1.PluginQuestionRequest) (*kladosv1.EmptyResponse, error) {
	h.svc.DeclinePlugin(req.GetId())
	return emptyResponse(nil)
}

func (h *PluginHandler) TrustPluginComponents(ctx context.Context, req *kladosv1.PluginSwitchRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.TrustPluginComponents(req.GetName(), req.GetOn()))
}

func (h *PluginHandler) DevelopPlugin(ctx context.Context, req *kladosv1.PluginSwitchRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DevelopPlugin(req.GetName(), req.GetOn()))
}

func (h *PluginHandler) UseKladosColumns(ctx context.Context, req *kladosv1.PluginKindRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.UseKladosColumns(req.GetGvr(), req.GetOn()))
}

func (h *PluginHandler) PackPlugin(ctx context.Context, req *kladosv1.PluginPackRequest) (*kladosv1.PluginPackResponse, error) {
	path, err := h.svc.PackPlugin(req.GetPluginDir())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.PluginPackResponse{ArchivePath: path}, nil
}

func (h *PluginHandler) SaveRegistryCredentials(ctx context.Context, req *kladosv1.PluginSaveRegistryCredentialsRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return emptyResponse(h.svc.SaveRegistryCredentials(m.GetHost(), m.GetUsername(), m.GetPassword()))
}

func (h *PluginHandler) AddInsecureRegistry(ctx context.Context, req *kladosv1.PluginHostRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.AddInsecureRegistry(req.GetHost()))
}

func (h *PluginHandler) EmitClusterEvent(ctx context.Context, req *kladosv1.PluginEmitClusterEventRequest) (*kladosv1.EmptyResponse, error) {
	h.svc.EmitClusterEvent(req.GetEventName(), req.GetPayloadJson())
	return emptyResponse(nil)
}

func (h *PluginHandler) GetPluginStorageKey(ctx context.Context, req *kladosv1.PluginStorageKeyRequest) (*kladosv1.PluginStorageValueResponse, error) {
	val, err := h.svc.GetPluginStorageKey(req.GetPluginName(), req.GetKey())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.PluginStorageValueResponse{Value: val}, nil
}

func (h *PluginHandler) SetPluginStorageKey(ctx context.Context, req *kladosv1.PluginSetStorageKeyRequest) (*kladosv1.EmptyResponse, error) {
	m := req
	return emptyResponse(h.svc.SetPluginStorageKey(m.GetPluginName(), m.GetKey(), m.GetValue()))
}

func (h *PluginHandler) DeletePluginStorageKey(ctx context.Context, req *kladosv1.PluginStorageKeyRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DeletePluginStorageKey(req.GetPluginName(), req.GetKey()))
}

func (h *PluginHandler) ListPluginStorageKeys(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.StringListResponse, error) {
	keys, err := h.svc.ListPluginStorageKeys(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.StringListResponse{Values: keys}, nil
}

func (h *PluginHandler) ListPlugins(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	plugins := h.svc.DescribePlugins()
	if h.panels != nil {
		for i := range plugins {
			plugins[i].Failures = h.panels.Failures(plugins[i].Name, plugins[i].Load)
		}
	}
	return jsonResponse(plugins)
}

func (h *PluginHandler) GetPluginDescriptors(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginDescriptors())
}

func (h *PluginHandler) GetPluginSidebarEntries(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginSidebarEntries())
}

func (h *PluginHandler) GetPluginDetailTabs(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginDetailTabs())
}

func (h *PluginHandler) GetPluginCommands(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginCommands())
}

func (h *PluginHandler) GetPluginOverviewFields(ctx context.Context, req *kladosv1.PluginGVRRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginOverviewFields(req.GetGvr()))
}

func (h *PluginHandler) GetPluginListColumns(ctx context.Context, req *kladosv1.PluginGVRRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginListColumns(req.GetGvr()))
}

func (h *PluginHandler) GetPluginContextMenuItems(ctx context.Context, req *kladosv1.PluginGVRRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginContextMenuItems(req.GetGvr()))
}

func (h *PluginHandler) GetPluginHeaderWidgets(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginHeaderWidgets())
}

func (h *PluginHandler) GetPluginStatusBarWidgets(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginStatusBarWidgets())
}

func (h *PluginHandler) GetPluginMetricQueries(ctx context.Context, req *kladosv1.PluginGVRRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetPluginMetricQueries(req.GetGvr()))
}

func (h *PluginHandler) GetPluginSettings(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.PluginSettingsResponse, error) {
	val, err := h.svc.PluginSettingsForUser(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.PluginSettingsResponse{Value: val}, nil
}

func (h *PluginHandler) SetPluginSettings(ctx context.Context, req *kladosv1.PluginSetSettingsRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetPluginSettings(req.GetName(), req.GetSettingsJson()))
}

func (h *PluginHandler) GetPluginSettingsSchema(ctx context.Context, req *kladosv1.PluginNameRequest) (*kladosv1.PluginSettingsResponse, error) {
	val, err := h.svc.GetPluginSettingsSchema(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeUnknown, err.Error()).WithCause(err)
	}
	return &kladosv1.PluginSettingsResponse{Value: val}, nil
}
