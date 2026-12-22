package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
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

var actionStatuses = map[services.ActionStatus]kladosv1.PluginRunActionResponse_Status{
	services.ActionDone:      kladosv1.PluginRunActionResponse_STATUS_OK,
	services.ActionSent:      kladosv1.PluginRunActionResponse_STATUS_SENT,
	services.ActionConfirm:   kladosv1.PluginRunActionResponse_STATUS_CONFIRM,
	services.ActionRefused:   kladosv1.PluginRunActionResponse_STATUS_REFUSED,
	services.ActionFailed:    kladosv1.PluginRunActionResponse_STATUS_ERROR,
	services.ActionUncertain: kladosv1.PluginRunActionResponse_STATUS_UNCERTAIN,
}

var actionRefusals = map[services.RefusalCode]kladosv1.PluginRunActionResponse_Refusal{
	services.RefusedInvalid:     kladosv1.PluginRunActionResponse_REFUSAL_INVALID,
	services.RefusedPlugin:      kladosv1.PluginRunActionResponse_REFUSAL_PLUGIN,
	services.RefusedReloaded:    kladosv1.PluginRunActionResponse_REFUSAL_RELOADED,
	services.RefusedTemplate:    kladosv1.PluginRunActionResponse_REFUSAL_TEMPLATE,
	services.RefusedRevision:    kladosv1.PluginRunActionResponse_REFUSAL_REVISION,
	services.RefusedNoAction:    kladosv1.PluginRunActionResponse_REFUSAL_GONE,
	services.RefusedAmbiguous:   kladosv1.PluginRunActionResponse_REFUSAL_AMBIGUOUS,
	services.RefusedContext:     kladosv1.PluginRunActionResponse_REFUSAL_CONTEXT,
	services.RefusedUnavailable: kladosv1.PluginRunActionResponse_REFUSAL_UNAVAILABLE,
	services.RefusedReadOnly:    kladosv1.PluginRunActionResponse_REFUSAL_READ_ONLY,
	services.RefusedPermission:  kladosv1.PluginRunActionResponse_REFUSAL_PERMISSION,
	services.RefusedObject:      kladosv1.PluginRunActionResponse_REFUSAL_OBJECT,
	services.RefusedDisabled:    kladosv1.PluginRunActionResponse_REFUSAL_DISABLED,
	services.RefusedChanged:     kladosv1.PluginRunActionResponse_REFUSAL_CHANGED,
	services.RefusedTyped:       kladosv1.PluginRunActionResponse_REFUSAL_TYPED,
	services.RefusedUnsupported: kladosv1.PluginRunActionResponse_REFUSAL_UNSUPPORTED,
	services.RefusedBusy:        kladosv1.PluginRunActionResponse_REFUSAL_BUSY,
	services.RefusedEvaluation:  kladosv1.PluginRunActionResponse_REFUSAL_EVALUATION,
}

// RunAction only translates: PluginService.RunAction, which a frontend in the
// same process calls directly, checks and decides everything.
func (h *PluginHandler) RunAction(ctx context.Context, req *kladosv1.PluginRunActionRequest) (*kladosv1.PluginRunActionResponse, error) {
	p := req.GetPanel()
	in := services.ActionRequest{
		Invocation: req.GetInvocationId(),
		Plugin:     p.GetPluginName(), Slot: p.GetSlot(), Template: p.GetTemplateId(), Context: p.GetContext(),
		Revision: p.GetRevision(), TargetUID: p.GetTargetUid(),
		Action: req.GetAction(), Input: req.GetInputJson(),
		Confirms: req.GetConfirms(), Typed: req.GetTyped(),
		Client: "rpc",
	}
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		// A browser is one client, however many connections it has.
		host, _, err := net.SplitHostPort(info.PeerAddr)
		if err != nil {
			host = info.PeerAddr
		}
		in.Client = "rpc " + host
	}
	if r := req.GetRow(); r != nil {
		in.Row = &services.ActionRow{Namespace: r.GetNamespace(), Name: r.GetName(), UID: r.GetUid(), Version: r.GetVersion()}
	}
	res := h.svc.RunAction(ctx, in)
	out := &kladosv1.PluginRunActionResponse{Status: actionStatuses[res.Status], Refusal: actionRefusals[res.Refusal], Message: res.Message}
	for _, part := range []struct {
		to   *[]byte
		from any
		set  bool
	}{
		{&out.ConfirmationJson, res.Confirmation, res.Confirmation != nil},
		{&out.PerformJson, res.Perform, res.Perform != nil},
		{&out.SuccessJson, res.Success, res.Status == services.ActionDone || res.Status == services.ActionSent},
	} {
		if !part.set {
			continue
		}
		b, err := json.Marshal(part.from)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		*part.to = b
	}
	return out, nil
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

func (h *PluginHandler) InstallPlugin(ctx context.Context, req *kladosv1.PluginInstallRequest) (*kladosv1.EmptyResponse, error) {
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
		return emptyResponse(h.svc.InstallPlugin(tmp))
	}
	return emptyResponse(h.svc.InstallPlugin(m.GetPath()))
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
	plugins := h.svc.ListPlugins()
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
	val, err := h.svc.GetPluginSettings(req.GetName())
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
