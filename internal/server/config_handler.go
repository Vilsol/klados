package server

import (
	"context"
	"encoding/json"
	"fmt"

	"connectrpc.com/connect/v2"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
	"github.com/Vilsol/klados/internal/config"
	"github.com/Vilsol/klados/internal/services"
)

type ConfigHandler struct {
	svc *services.ConfigService
}

func NewConfigHandler(svc *services.ConfigService) *ConfigHandler {
	return &ConfigHandler{svc: svc}
}

func (h *ConfigHandler) GetTheme(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.ConfigStringResponse, error) {
	return &kladosv1.ConfigStringResponse{Value: h.svc.GetTheme()}, nil
}

func (h *ConfigHandler) SetTheme(ctx context.Context, req *kladosv1.ConfigSetThemeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetTheme(req.GetTheme()))
}

func (h *ConfigHandler) GetTerminalWebGL(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.ConfigBoolResponse, error) {
	return &kladosv1.ConfigBoolResponse{Value: h.svc.GetTerminalWebGL()}, nil
}

func (h *ConfigHandler) SetTerminalWebGL(ctx context.Context, req *kladosv1.ConfigSetBoolRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetTerminalWebGL(req.GetEnabled()))
}

func (h *ConfigHandler) GetInsecureSkipTLSVerify(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.ConfigBoolResponse, error) {
	return &kladosv1.ConfigBoolResponse{Value: h.svc.GetInsecureSkipTLSVerify()}, nil
}

func (h *ConfigHandler) SetInsecureSkipTLSVerify(ctx context.Context, req *kladosv1.ConfigSetBoolRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetInsecureSkipTLSVerify(req.GetEnabled()))
}

func (h *ConfigHandler) GetCompactRows(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.ConfigBoolResponse, error) {
	return &kladosv1.ConfigBoolResponse{Value: h.svc.GetCompactRows()}, nil
}

func (h *ConfigHandler) SetNewListEngine(ctx context.Context, req *kladosv1.ConfigSetBoolRequest) (*kladosv1.EmptyResponse, error) {
	return nil, connect.NewError(connect.CodeUnimplemented, "the list engine setting is gone; the realtime engine is the only one")
}

func (h *ConfigHandler) SetRealtimeLoading(ctx context.Context, req *kladosv1.ConfigSetRealtimeLoadingRequest) (*kladosv1.EmptyResponse, error) {
	var l config.LoadingConfig
	if len(req.GetLoadingJson()) > 0 {
		if err := json.Unmarshal(req.GetLoadingJson(), &l); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	if err := checkLoading(&l); err != nil {
		return nil, err
	}
	return emptyResponse(h.svc.SetRealtimeLoading(l))
}

// checkLoading refuses a fullSweep that is neither empty nor known.
func checkLoading(l *config.LoadingConfig) error {
	if l == nil || l.FullSweep == "" || config.IsFullSweep(l.FullSweep) {
		return nil
	}
	err := fmt.Errorf("fullSweep must be %q, %q or %q, not %q", config.FullSweepAlways, config.FullSweepOnDemand, config.FullSweepAuto, l.FullSweep)
	return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
}

func (h *ConfigHandler) SetCompactRows(ctx context.Context, req *kladosv1.ConfigSetBoolRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetCompactRows(req.GetEnabled()))
}

func (h *ConfigHandler) SetContextualAutocomplete(ctx context.Context, req *kladosv1.ConfigSetBoolRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetContextualAutocomplete(req.GetEnabled()))
}

func (h *ConfigHandler) GetConfig(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.JsonResponse, error) {
	cfg, err := h.svc.GetConfig()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return jsonResponse(cfg)
}

func (h *ConfigHandler) GetResolvedPrefs(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetResolvedPrefs(req.GetContext()))
}

func (h *ConfigHandler) GetColumnPrefs(ctx context.Context, req *kladosv1.ConfigGVRRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetColumnPrefs(req.GetGvr()))
}

func (h *ConfigHandler) SetColumnPrefs(ctx context.Context, req *kladosv1.ConfigSetColumnPrefsRequest) (*kladosv1.EmptyResponse, error) {
	var prefs *config.GVRColumnPrefs
	if len(req.GetPrefsJson()) > 0 {
		if err := json.Unmarshal(req.GetPrefsJson(), &prefs); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	return emptyResponse(h.svc.SetColumnPrefs(req.GetGvr(), prefs))
}

func (h *ConfigHandler) DeleteColumnPrefs(ctx context.Context, req *kladosv1.ConfigGVRRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DeleteColumnPrefs(req.GetGvr()))
}

func (h *ConfigHandler) SetAccentColor(ctx context.Context, req *kladosv1.ConfigSetStringRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetAccentColor(req.GetValue()))
}

func (h *ConfigHandler) SetFontSize(ctx context.Context, req *kladosv1.ConfigSetFontSizeRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetFontSize(int(req.GetSize())))
}

func (h *ConfigHandler) SetStartupBehavior(ctx context.Context, req *kladosv1.ConfigSetStartupBehaviorRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetStartupBehavior(req.GetBehavior(), req.GetCluster()))
}

func (h *ConfigHandler) SetKeybinding(ctx context.Context, req *kladosv1.ConfigSetKeybindingRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.SetKeybinding(req.GetActionId(), req.GetKeys()))
}

func (h *ConfigHandler) ResetKeybindings(ctx context.Context, req *kladosv1.EmptyRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.ResetKeybindings())
}

func (h *ConfigHandler) GetClusterPrefs(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetClusterPrefs(req.GetContext()))
}

func (h *ConfigHandler) SetClusterPrefs(ctx context.Context, req *kladosv1.ConfigSetClusterPrefsRequest) (*kladosv1.EmptyResponse, error) {
	var prefs *config.ClusterPrefs
	if len(req.GetPrefsJson()) > 0 {
		if err := json.Unmarshal(req.GetPrefsJson(), &prefs); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	if prefs != nil && prefs.Realtime != nil {
		if err := checkLoading(prefs.Realtime.Loading); err != nil {
			return nil, err
		}
	}
	return emptyResponse(h.svc.SetClusterPrefs(req.GetContext(), prefs))
}

func (h *ConfigHandler) UpdateClusterSettings(ctx context.Context, req *kladosv1.ConfigUpdateClusterSettingsRequest) (*kladosv1.EmptyResponse, error) {
	var patch config.ClusterSettingsPatch
	if len(req.GetPatchJson()) > 0 {
		if err := json.Unmarshal(req.GetPatchJson(), &patch); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	if v := patch.FullSweep.Value; v != nil {
		if err := checkLoading(&config.LoadingConfig{FullSweep: *v}); err != nil {
			return nil, err
		}
	}
	return emptyResponse(h.svc.UpdateClusterSettings(req.GetContext(), patch))
}

func (h *ConfigHandler) DeleteClusterPrefs(ctx context.Context, req *kladosv1.ContextRequest) (*kladosv1.EmptyResponse, error) {
	return emptyResponse(h.svc.DeleteClusterPrefs(req.GetContext()))
}

func (h *ConfigHandler) GetSavedFilters(ctx context.Context, req *kladosv1.ConfigGVRRequest) (*kladosv1.JsonResponse, error) {
	return jsonResponse(h.svc.GetSavedFilters(req.GetGvr()))
}

func (h *ConfigHandler) SetSavedFilters(ctx context.Context, req *kladosv1.ConfigSetSavedFiltersRequest) (*kladosv1.EmptyResponse, error) {
	var filters []config.SavedFilter
	if len(req.GetFiltersJson()) > 0 {
		if err := json.Unmarshal(req.GetFiltersJson(), &filters); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	return emptyResponse(h.svc.SetSavedFilters(req.GetGvr(), filters))
}

func (h *ConfigHandler) SetClusterSavedFilters(ctx context.Context, req *kladosv1.ConfigSetClusterSavedFiltersRequest) (*kladosv1.EmptyResponse, error) {
	var filters []config.SavedFilter
	if len(req.GetFiltersJson()) > 0 {
		if err := json.Unmarshal(req.GetFiltersJson(), &filters); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	return emptyResponse(h.svc.SetClusterSavedFilters(req.GetContext(), req.GetGvr(), filters))
}

func (h *ConfigHandler) SetVolumeBrowser(ctx context.Context, req *kladosv1.ConfigSetVolumeBrowserRequest) (*kladosv1.EmptyResponse, error) {
	var vb *config.VolumeBrowserConfig
	if len(req.GetConfigJson()) > 0 {
		if err := json.Unmarshal(req.GetConfigJson(), &vb); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	return emptyResponse(h.svc.SetVolumeBrowser(vb))
}

func (h *ConfigHandler) SetContainerStateColors(ctx context.Context, req *kladosv1.ConfigSetContainerStateColorsRequest) (*kladosv1.EmptyResponse, error) {
	var colors *config.ContainerStateColors
	if len(req.GetColorsJson()) > 0 {
		if err := json.Unmarshal(req.GetColorsJson(), &colors); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
	}
	return emptyResponse(h.svc.SetContainerStateColors(colors))
}
